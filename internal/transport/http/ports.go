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
	// Get возвращает привычку по (id, userID) или domain.ErrNotFound.
	// Инвариант: HTTP-слой никогда не оперирует привычкой чужого пользователя.
	Get(ctx context.Context, userID, id string) (domain.Habit, error)
	Update(ctx context.Context, userID, id string, p domain.HabitPatch) (domain.Habit, error)
	Archive(ctx context.Context, userID, id string) error
	Delete(ctx context.Context, userID, id string) error
	Reorder(ctx context.Context, userID string, orderedIDs []string) error
}

// CompletionStore — операции с отметками, нужные HTTP-слою.
type CompletionStore interface {
	Upsert(ctx context.Context, c domain.Completion) error
	Delete(ctx context.Context, userID, habitID, localDate string) error
	// Range возвращает отметки пользователя за [from, to] (включительно),
	// опционально по одной привычке (habitID == "" → по всем).
	Range(ctx context.Context, userID, habitID, from, to string) ([]domain.Completion, error)
}

// CategoryStore — CRUD категорий.
type CategoryStore interface {
	List(ctx context.Context, userID string) ([]domain.Category, error)
	Create(ctx context.Context, c domain.Category) error
	Update(ctx context.Context, userID, id, name, color string) (domain.Category, error)
	Delete(ctx context.Context, userID, id string) error
}

// Cache — кэш произвольных JSON-значений (cache-aside).
type Cache interface {
	GetJSON(ctx context.Context, key string, dst any) (bool, error)
	SetJSON(ctx context.Context, key string, val any, ttl time.Duration) error
	Del(ctx context.Context, keys ...string) error
}

// Idempotency — защита от повторной обработки запроса по client_id.
// Протокол: Acquire (короткий TTL на время обработки) -> запись в БД ->
// Confirm (полное окно) при успехе / Release при неуспехе.
type Idempotency interface {
	Acquire(ctx context.Context, clientID string, ttl time.Duration) (bool, error)
	Confirm(ctx context.Context, clientID string, ttl time.Duration) error
	Release(ctx context.Context, clientID string) error
}

// Publisher — публикация доменного события в шину.
type Publisher interface {
	Publish(ctx context.Context, key string, value any) error
}

// Pinger - тип, умеющий проверить себя
type Pinger interface {
	Ping(ctx context.Context) error
}

// StreakReader — чтение кэшированных стриков (пишет их notifier).
type StreakReader interface {
	// GetMany возвращает известные стрики; отсутствующие ключи опускаются.
	GetMany(ctx context.Context, habitIDs []string) (map[string]int, error)
}

// ShareStore — публичные ссылки на привычки.
type ShareStore interface {
	// Create идемпотентно вставляет ссылку; при существующей (userID, habitID)
	// возвращает уже созданную (стабильный shareID).
	Create(ctx context.Context, s domain.HabitShare) (domain.HabitShare, error)
	// GetByID — публичное чтение по неугадываемому shareID (или ErrNotFound).
	GetByID(ctx context.Context, shareID string) (domain.HabitShare, error)
	// DeleteByHabit — отзыв владельцем; идемпотентно (нет строки ≠ ошибка).
	DeleteByHabit(ctx context.Context, userID, habitID string) error
}
