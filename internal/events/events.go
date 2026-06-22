// Package events описывает порты шины (Publisher/Consumer/Handler).
// Конкретная реализация (Kafka) — в kafka.go. Сами события — в domain.
package events

import "context"

// Publisher — порт записи в шину.
type Publisher interface {
	Publish(ctx context.Context, key string, value any) error
	Close() error
}

// Handler обрабатывает одно сообщение. Возврат ошибки => offset не
// коммитится и сообщение переобработается (at-least-once).
type Handler func(ctx context.Context, key, value []byte) error

// Consumer — порт чтения из шины.
type Consumer interface {
	Run(ctx context.Context, handle Handler) error
	Close() error
}
