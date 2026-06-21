// Package logger — тонкая обёртка над stdlib log/slog.
//
// slog (Go 1.21+) — структурное логирование из коробки, аналог pino/winston
// в Node, но без зависимостей. В prod пишем JSON, в dev — человекочитаемый текст.
package logger

import (
	"log/slog"
	"os"
)

// New возвращает *slog.Logger, настроенный под окружение
func New(env string) *slog.Logger {
	level := slog.LevelDebug
	if env == "prod" {
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}

	var h slog.Handler
	if env == "prod" {
		h = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		h = slog.NewTextHandler(os.Stdout, opts)
	}
	return slog.New(h)
}
