// Command api — REST API сервис Pulse (за KrakenD-гейтвеем).
package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/auth"
	"github.com/FlamesNekys/pulse-backend/internal/config"
	"github.com/FlamesNekys/pulse-backend/internal/events"
	"github.com/FlamesNekys/pulse-backend/internal/logger"
	"github.com/FlamesNekys/pulse-backend/internal/observability"
	"github.com/FlamesNekys/pulse-backend/internal/store/postgres"
	"github.com/FlamesNekys/pulse-backend/internal/store/rediscache"
	httpx "github.com/FlamesNekys/pulse-backend/internal/transport/http"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}
	log := logger.New(cfg.Env)

	adminMux := http.NewServeMux()
	adminMux.Handle("/metrics", promhttp.Handler())
	adminMux.HandleFunc("/debug/pprof/", pprof.Index)
	adminMux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	adminMux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	adminMux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	adminMux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	adminSrv := &http.Server{
		Addr:        cfg.AdminAddr,
		Handler:     adminMux,
		ReadTimeout: 5 * time.Second,
	}

	go func() {
		log.Info("admin listening", "addr", cfg.AdminAddr)
		if er := adminSrv.ListenAndServe(); er != nil && !errors.Is(er, http.ErrServerClosed) {
			log.Error("admin listen", "err", er)
		}
	}()
	defer func() {
		shCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = adminSrv.Shutdown(shCtx)
	}()

	// ctx отменится по Ctrl+C / SIGTERM — это и есть graceful shutdown.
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

	pub := events.NewKafkaPublisher(cfg.Kafka.Brokers, cfg.Kafka.CompletionsTopic)
	defer func() { _ = pub.Close() }()

	// --- auth issuer ---
	keys, err := auth.NewKeySet(cfg.Auth.KeyID, cfg.Auth.PrivateKeyPEM)
	if err != nil {
		log.Error("auth", "err", err)
		os.Exit(1)
	}
	authSvc := auth.New(pg.Auth(), keys, auth.TokenParams{
		Issuer:       cfg.Auth.Issuer,
		Audience:     cfg.Auth.Audience,
		RefreshTTL:   cfg.Auth.RefreshTTL,
		AccessTTL:    cfg.Auth.AccessTTL,
		RefreshGrace: cfg.Auth.RefreshGrace,
	}, cfg.Telegram.BotToken)
	authAPI := httpx.NewAuthAPI(log, authSvc, pg.Auth(), cfg.Auth.ServiceKey)

	api := httpx.NewAPI(log, pg.Habits(), pg.Completions(), rds.Cache(),
		rds.Idempotency(), pub, pg, rds, rds.Streaks(), authAPI, pg.Categories(), pg.Shares(),
		pg.Auth(), auth.NewLinkCodes(rds.Cache()), auth.NewLoginCodes(rds.Cache()))

	// трейсинг (endpoint — коллектор OTLP, напр. "otel-collector:4318")
	if ep := cfg.OTLPEndpoint; ep != "" {
		shutdown, initErr := observability.InitTracer(ctx, "pulse-api", ep)
		if initErr != nil {
			log.Error("tracing", "err", initErr)
		} else {
			defer func() {
				_ = shutdown(context.Background())
			}()
		}
	}

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           otelhttp.NewHandler(api.Router(), "http"), // ← оборачиваем роутер
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second, // всё тело запроса
		WriteTimeout:      15 * time.Second, // формирование ответа
		IdleTimeout:       60 * time.Second, // keep-alive простой
	}

	go func() {
		log.Info("api listening", "addr", cfg.HTTPAddr)
		if er := srv.ListenAndServe(); er != nil && !errors.Is(er, http.ErrServerClosed) {
			log.Error("listen", "err", er)
			stop()
		}
	}()

	<-ctx.Done() // блокируемся, пока не придёт сигнал
	log.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err = srv.Shutdown(shutdownCtx); err != nil {
		log.Error("shutdown", "err", err)
	} // даём активным запросам доработать
}
