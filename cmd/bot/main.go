// Command bot — Telegram-бот Pulse: команды чата + доставка уведомлений
// (консьюмер pulse.notifications.v1 живёт здесь же — у бота единственный
// экземпляр telebot-клиента).
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	// Встроенная база таймзон: per-user IANA-зоны (time.LoadLocation) должны
	// работать в scratch/distroless-образе без системного tzdata.
	_ "time/tzdata"

	"github.com/FlamesNekys/pulse-backend/internal/auth"
	"github.com/FlamesNekys/pulse-backend/internal/config"
	"github.com/FlamesNekys/pulse-backend/internal/events"
	"github.com/FlamesNekys/pulse-backend/internal/logger"
	"github.com/FlamesNekys/pulse-backend/internal/notifier"
	"github.com/FlamesNekys/pulse-backend/internal/store/postgres"
	"github.com/FlamesNekys/pulse-backend/internal/store/rediscache"
	"github.com/FlamesNekys/pulse-backend/internal/telegram"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.Env)

	if cfg.Telegram.BotToken == "" {
		log.Error("PULSE_TG_BOT_TOKEN is required")
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pub := events.NewKafkaPublisher(cfg.Kafka.Brokers, cfg.Kafka.CompletionsTopic)
	defer func() { _ = pub.Close() }()

	pg, err := postgres.New(ctx, cfg.Postgres.DSN, cfg.Postgres.MaxConns)
	if err != nil {
		log.Error("postgres", "err", err)
		os.Exit(1)
	}
	defer pg.Close()

	rds, err := rediscache.New(ctx, cfg.Redis.Addr, cfg.Redis.Password, cfg.Redis.DB)
	if err != nil {
		log.Error("redis", "err", err)
		os.Exit(1)
	}
	defer func() { _ = rds.Close() }()

	var webhook *telegram.WebhookOptions
	if cfg.Telegram.WebhookURL != "" {
		webhook = &telegram.WebhookOptions{
			PublicURL: cfg.Telegram.WebhookURL,
			Addr:      cfg.Telegram.WebhookAddr,
			Secret:    cfg.Telegram.WebhookSecret,
		}
	}

	bot, err := telegram.New(cfg.Telegram.BotToken, telegram.Deps{
		Log:       log,
		Pub:       pub,
		Habits:    pg.Habits(),
		Comps:     pg.Completions(),
		Streaks:   rds.Streaks(),
		Cache:     rds.Cache(),
		Dedup:     rds.Cache(),
		Prefs:     pg.Auth(),
		Users:     pg.Auth(),
		Idents:    pg.Auth(),
		Links:     auth.NewLinkCodes(rds.Cache()),
		Logins:    auth.NewLoginCodes(rds.Cache()),
		Locales:   rds.Locales(),
		WebAppURL: cfg.Telegram.WebAppURL,
		Webhook:   webhook,
		Scheduler: telegram.SchedulerConfig{
			NudgeHour:     cfg.Telegram.NudgeHour,
			DigestWeekday: cfg.Telegram.DigestWeekday,
			DigestHour:    cfg.Telegram.DigestHour,
		},
	})
	if err != nil {
		log.Error("telegram", "err", err)
		os.Exit(1)
	}

	// Меню команд (EN/RU) + web_app menu-button + профиль. Не фатально при сбое.
	cfgCtx, cfgCancel := context.WithTimeout(ctx, 10*time.Second)
	if err := bot.Configure(cfgCtx); err != nil {
		log.Warn("bot configure", "err", err)
	}
	cfgCancel()

	go bot.Start()
	if webhook != nil {
		// В webhook-режиме HTTP-сервер приёма апдейтов поднимаем отдельно
		// (constant-time secret, 403, /healthz). Запускать ПОСЛЕ go bot.Start().
		go func() {
			if serveErr := bot.ServeWebhook(ctx); serveErr != nil {
				log.Error("bot webhook server", "err", serveErr)
			}
		}()
		log.Info("bot started (webhook)", "addr", cfg.Telegram.WebhookAddr, "url", cfg.Telegram.WebhookURL)
	} else {
		log.Info("bot started (long polling)")
	}
	bot.StartScheduler(ctx)

	// Доставка уведомлений: тот же внешний ретрай-цикл, что у notifier —
	// на невосстановимой ошибке пересоздаём консьюмер (at-least-once).
	sender := notifier.NewSender(log, bot, pg.Auth())
	go func() {
		log.Info("sender started", "topic", cfg.Kafka.NotificationsTopic, "group", cfg.Kafka.SenderGroup)
		for {
			consumer := events.NewKafkaConsumer(cfg.Kafka.Brokers, cfg.Kafka.NotificationsTopic,
				cfg.Kafka.SenderGroup, cfg.Kafka.NotificationsDLQ)
			err := consumer.Run(ctx, sender.Handle)
			_ = consumer.Close()
			if err == nil || ctx.Err() != nil {
				return // штатная остановка по сигналу
			}
			log.Warn("sender consumer error, recreating", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()

	<-ctx.Done()
	log.Info("stopping bot")
	bot.Stop()
}
