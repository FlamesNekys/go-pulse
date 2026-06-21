package domain

import "time"

// CompletionStatus — итог дня по привычке.
type CompletionStatus string

const (
	StatusDone    CompletionStatus = "done"
	StatusPartial CompletionStatus = "partial"
	StatusSkipped CompletionStatus = "skipped"
)

// Completion — отметка выполнения за конкретный локальный день.
//
// ClientID нужен для идемпотентности: клиент (PWA в офлайне) генерирует
// UUID и ретраит запрос — сервер не должен создать дубль.
type Completion struct {
	ID        string
	HabitID   string
	UserID    string
	LocalDate string // YYYY-MM-DD в таймзоне пользователя
	Value     int
	Status    CompletionStatus
	Note      string
	ClientID  string
	CreatedAt time.Time
}
