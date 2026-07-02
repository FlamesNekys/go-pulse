// Command bot — Telegram-бот Pulse.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/FlamesNekys/pulse-backend/internal/config"
	"github.com/FlamesNekys/pulse-backend/internal/events"
	"github.com/FlamesNekys/pulse-backend/internal/logger"
	"github.com/FlamesNekys/pulse-backend/internal/store/postgres"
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

	bot, err := telegram.New(cfg.Telegram.BotToken, log, pub, pg.Habits())
	if err != nil {
		log.Error("telegram", "err", err)
		os.Exit(1)
	}

	go bot.Start()
	log.Info("bot started (long polling)")

	<-ctx.Done()
	log.Info("stopping bot")
	bot.Stop()
}
