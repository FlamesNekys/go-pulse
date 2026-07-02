// Package events описывает порты шины (Publisher/Consumer/Handler).
// Конкретная реализация (Kafka) — в kafka.go. Сами события — в domain.
package events

import "context"

// PermanentError помечает ошибку как невосстановимую: ретраить бесполезно
// (битый JSON, невалидные данные) → сразу в DLQ, без попыток.
type PermanentError struct {
	Err error
}

func (e *PermanentError) Error() string {
	return e.Err.Error()
}
func (e *PermanentError) Unwrap() error {
	return e.Err
}

// Permanent оборачивает ошибку как невосстановимую.
func Permanent(err error) error {
	return &PermanentError{Err: err}
}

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
