// Command notifier — Kafka-консьюмер: пересчёт стриков и заявки на уведомления.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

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
	defer rds.Close()

	pub := events.NewKafkaPublisher(cfg.Kafka.Brokers, cfg.Kafka.NotificationsTopic)
	defer pub.Close()

	consumer := events.NewKafkaConsumer(cfg.Kafka.Brokers, cfg.Kafka.CompletionsTopic, cfg.Kafka.ConsumerGroup)
	defer consumer.Close()

	n := notifier.New(log, pg.Completions(), rds.Streaks(), pub)

	log.Info("notifier started", "topic", cfg.Kafka.CompletionsTopic, "group", cfg.Kafka.ConsumerGroup)
	if err := consumer.Run(ctx, n.Handle); err != nil {
		log.Error("consumer", "err", err)
		os.Exit(1)
	}
	log.Info("notifier stopped")
}
