// Package config загружает конфигурацию из окружения.
//
// Идиома Go: конфиг — обычная struct, заполняется один раз на старте
// и передаётся в сервисы явно (никаких глобальных синглтонов).
package config

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config — корневая конфигурация. Каждый сервис берёт нужный ему кусок.
type Config struct {
	Env             string // dev | staging | prod
	HTTPAddr        string // ":8080"
	AdminAddr       string // ":6060" — /metrics и pprof (внутренний порт)
	OTLPEndpoint    string
	Postgres        Postgres
	Redis           Redis
	Kafka           Kafka
	Telegram        Telegram
	Auth            Auth
	JWTSecret       string
	ShutdownTimeout time.Duration
}

// Auth — параметры эмитента токенов.
type Auth struct {
	PrivateKeyPEM string        // RS256 приватный ключ (PKCS#8 PEM) из секрета
	KeyID         string        // kid текущего ключа (должен совпасть с JWKS/токеном)
	Issuer        string        // iss, напр. "pulse-auth"
	Audience      string        // aud, напр. "pulse-api"
	AccessTTL     time.Duration // время жизни access-JWT
	RefreshTTL    time.Duration // время жизни refresh
	ServiceKey    string        // общий секрет канала /internal/auth/exchange
}

type Postgres struct {
	DSN      string // postgres://user:pass@host:5432/db?sslmode=disable
	MaxConns int32
}

type Redis struct {
	Addr     string // "localhost:6379"
	Password string
	DB       int
}

type Kafka struct {
	Brokers            []string
	CompletionsTopic   string
	NotificationsTopic string
	ConsumerGroup      string
	DLQTopic           string
}

type Telegram struct {
	BotToken string
	// WebhookURL пуст => long polling (удобно в dev).
	WebhookURL string
}

// Load читает окружение. Падает с понятной ошибкой, если обязательное
// значение отсутствует — fail fast лучше, чем nil panic в рантайме.
func Load() (Config, error) {
	cfg := Config{
		Env:             getStr("PULSE_ENV", "dev"),
		HTTPAddr:        getStr("PULSE_HTTP_ADDR", ":8080"),
		AdminAddr:       getStr("PULSE_ADMIN_ADDR", ":6060"),
		OTLPEndpoint:    getStr("PULSE_OTLP_ENDPOINT", ""),
		JWTSecret:       getStr("PULSE_JWT_SECRET", "dev-only-insecure-secret"),
		ShutdownTimeout: getDur("PULSE_SHUTDOWN_TIMEOUT", 10*time.Second),
		Postgres: Postgres{
			DSN:      getStr("PULSE_PG_DSN", "postgres://pulse:pulse@localhost:5432/pulse?sslmode=disable"),
			MaxConns: getInt32("PULSE_PG_MAX_CONNS", 10),
		},
		Redis: Redis{
			Addr:     getStr("PULSE_REDIS_ADDR", "localhost:6379"),
			Password: getStr("PULSE_REDIS_PASSWORD", ""),
			DB:       getInt("PULSE_REDIS_DB", 0),
		},
		Kafka: Kafka{
			Brokers:            []string{getStr("PULSE_KAFKA_BROKER", "localhost:9092")},
			CompletionsTopic:   getStr("PULSE_KAFKA_COMPLETIONS_TOPIC", "pulse.completions.v1"),
			NotificationsTopic: getStr("PULSE_KAFKA_NOTIFICATIONS_TOPIC", "pulse.notifications.v1"),
			ConsumerGroup:      getStr("PULSE_KAFKA_GROUP", "pulse-notifier"),
			DLQTopic:           getStr("PULSE_KAFKA_DLQ", "pulse.completions.dlq.v1"),
		},
		Telegram: Telegram{
			BotToken:   getStr("PULSE_TG_BOT_TOKEN", ""),
			WebhookURL: getStr("PULSE_TG_WEBHOOK_URL", ""),
		},
		Auth: Auth{
			PrivateKeyPEM: loadKeyPEM(),
			KeyID:         getStr("PULSE_AUTH_KID", "pulse-rs256-1"),
			Issuer:        getStr("PULSE_AUTH_ISSUER", "pulse-auth"),
			Audience:      getStr("PULSE_AUTH_AUDIENCE", "pulse-api"),
			AccessTTL:     getDur("PULSE_AUTH_ACCESS_TTL", 5*time.Minute),
			RefreshTTL:    getDur("PULSE_AUTH_REFRESH_TTL", 30*24*time.Hour),
			ServiceKey:    getStr("PULSE_AUTH_SERVICE_KEY", "dev-only-insecure-service-key"),
		},
	}
	if err := cfg.validateProd(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// loadKeyPEM берёт приватный ключ из PULSE_AUTH_PRIVATE_KEY (PEM целиком),
// а в dev — из файла private.pem рядом с бинарём (его пишет cmd/genjwks).
func loadKeyPEM() string {
	if v := os.Getenv("PULSE_AUTH_PRIVATE_KEY"); v != "" {
		return v
	}
	if b, err := os.ReadFile("private.pem"); err == nil {
		return string(b)
	}
	return ""
}

// validateProd — fail-fast на dev-значения в прод-окружении.
func (c Config) validateProd() error {
	if c.Env != "prod" {
		return nil
	}
	var errs []error
	if c.JWTSecret == "dev-only-insecure-secret" {
		errs = append(errs, errors.New("config: PULSE_JWT_SECRET must be set in prod"))
	}
	if strings.Contains(c.Postgres.DSN, "sslmode=disable") {
		errs = append(errs, errors.New("config: PULSE_PG_DSN must not use sslmode=disable in prod"))
	}
	if c.Auth.PrivateKeyPEM == "" {
		errs = append(errs, errors.New("config: PULSE_AUTH_PRIVATE_KEY must be set in prod"))
	}
	if c.Auth.ServiceKey == "dev-only-insecure-service-key" {
		errs = append(errs, errors.New("config: PULSE_AUTH_SERVICE_KEY must be set in prod"))
	}
	return errors.Join(errs...)
}

func getStr(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func getInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func getInt32(key string, def int32) int32 {
	if v, ok := os.LookupEnv(key); ok {
		// ParseInt с bitSize=32 сам гарантирует, что значение влезает в int32,
		// поэтому конверсия ниже безопасна и gosec (G109/G115) её не флагует.
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n > 0 {
			return int32(n)
		}
	}
	return def
}

func getDur(key string, def time.Duration) time.Duration {
	if v, ok := os.LookupEnv(key); ok {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}
