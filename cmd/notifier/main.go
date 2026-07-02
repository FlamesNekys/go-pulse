// Command notifier — Kafka-консьюмер: пересчёт стриков и заявки на уведомления.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/config"
	"github.com/FlamesNekys/pulse-backend/internal/events"
	"github.com/FlamesNekys/pulse-backend/internal/logger"
	"github.com/FlamesNekys/pulse-backend/internal/notifier"
	"github.com/FlamesNekys/pulse-backend/internal/store/postgres"
	"github.com/FlamesNekys/pulse-backend/internal/store/rediscache"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.Env)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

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

	pub := events.NewKafkaPublisher(cfg.Kafka.Brokers, cfg.Kafka.NotificationsTopic)
	defer func() { _ = pub.Close() }()

	n := notifier.New(log, pg.Completions(), rds.Streaks(), pub, pg.Habits())

	log.Info("notifier started", "topic", cfg.Kafka.CompletionsTopic, "group", cfg.Kafka.ConsumerGroup)
	// Внешний ретрай-цикл: на ошибке уровня соединения/DLQ/коммита ПЕРЕСОЗДАЁМ
	// консьюмер. Новый Reader после join группы читает с последнего
	// ЗАКОММИЧЕННОГО оффсета — упавшее сообщение доставляется повторно
	// (at-least-once без «зависших» сообщений).
	for {
		consumer := events.NewKafkaConsumer(cfg.Kafka.Brokers, cfg.Kafka.CompletionsTopic, cfg.Kafka.ConsumerGroup, cfg.Kafka.DLQTopic)
		err := consumer.Run(ctx, n.Handle)
		_ = consumer.Close()
		if err == nil || ctx.Err() != nil {
			break // штатная остановка по сигналу
		}
		log.Warn("consumer error, recreating", "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	log.Info("notifier stopped")
}
