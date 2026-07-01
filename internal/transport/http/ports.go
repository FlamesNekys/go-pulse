package http

import (
	"context"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// Порты HTTP-слоя: он зависит от интерфейсов, а не от конкретных
// адаптеров. Это «accept interfaces» + Dependency Inversion (SOLID).
// Реализации появляются в следующих фазах (memory → postgres → redis → kafka),
// и каждая удовлетворяет нужный интерфейс НЕЯВНО (структурная типизация).

// HabitStore — что HTTP-слою нужно от хранилища привычек.
type HabitStore interface {
	ListActive(ctx context.Context, userID string) ([]domain.Habit, error)
	Create(ctx context.Context, h domain.Habit) error
}

// CompletionStore — операции с отметками, нужные HTTP-слою.
type CompletionStore interface {
	Upsert(ctx context.Context, c domain.Completion) error
	Delete(ctx context.Context, userID, habitID, localDate string) error
}

// Cache — кэш произвольных JSON-значений (cache-aside).
type Cache interface {
	GetJSON(ctx context.Context, key string, dst any) (bool, error)
	SetJSON(ctx context.Context, key string, val any, ttl time.Duration) error
	Del(ctx context.Context, keys ...string) error
}

// Idempotency — защита от повторной обработки запроса по client_id.
type Idempotency interface {
	Acquire(ctx context.Context, clientID string, ttl time.Duration) (bool, error)
}

// Publisher — публикация доменного события в шину.
type Publisher interface {
	Publish(ctx context.Context, key string, value any) error
}

// Pinger - тип, умеющий проверить себя
type Pinger interface {
	Ping(ctx context.Context) error
}
