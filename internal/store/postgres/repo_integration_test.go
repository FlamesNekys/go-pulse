//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	tcpg "github.com/testcontainers/testcontainers-go/modules/postgres"
)

// newStore поднимает временный Postgres, открывает Store и создаёт схему.
// Схему в тестах ставим через AutoMigrate (в проде — миграции Atlas, см. G16).
func newStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()

	c, err := tcpg.Run(ctx, "postgres:16-alpine",
		tcpg.WithDatabase("pulse"),
		tcpg.WithUsername("pulse"),
		tcpg.WithPassword("pulse"),
		tcpg.BasicWaitStrategies(),
	)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	t.Cleanup(func() { _ = c.Terminate(ctx) })

	dsn, err := c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("dsn: %v", err)
	}

	store, err := New(ctx, dsn, 5)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { store.Close() })

	// белый ящик (тот же пакет) → доступ к store.db; ставим схему для теста
	if err := store.db.AutoMigrate(AtlasModels()...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return store
}

func TestHabitRepo_CreateAndList(t *testing.T) {
	ctx := context.Background()
	repo := newStore(t).Habits()

	h := domain.Habit{
		ID:        "h1",
		UserID:    "u1",
		Title:     "Бег",
		Frequency: domain.Frequency{Kind: domain.FrequencyDaily},
	}
	if err := repo.Create(ctx, h); err != nil {
		t.Fatalf("create: %v", err)
	}

	got, err := repo.ListActive(ctx, "u1")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(got) != 1 || got[0].Title != "Бег" {
		t.Fatalf("ListActive = %+v, want 1 привычку 'Бег'", got)
	}

	// чужой пользователь не видит привычку
	if other, _ := repo.ListActive(ctx, "u2"); len(other) != 0 {
		t.Fatalf("изоляция по user_id нарушена: %+v", other)
	}
}

func TestCompletionRepo_UpsertIdempotent(t *testing.T) {
	ctx := context.Background()
	repo := newStore(t).Completions()

	c := domain.Completion{
		ID:        "c1",
		HabitID:   "h1",
		UserID:    "u1",
		LocalDate: "2026-07-01",
		Value:     1,
		Status:    domain.StatusDone,
		ClientID:  "cl1",
		CreatedAt: time.Now().UTC(),
	}
	if err := repo.Upsert(ctx, c); err != nil {
		t.Fatalf("upsert 1: %v", err)
	}
	c.ID, c.Value = "c2", 5 // повтор за ТОТ ЖЕ день → должно обновить, не задублировать
	if err := repo.Upsert(ctx, c); err != nil {
		t.Fatalf("upsert 2: %v", err)
	}

	dates, err := repo.RecentDates(ctx, "h1", 10)
	if err != nil {
		t.Fatalf("recent: %v", err)
	}
	if len(dates) != 1 {
		t.Fatalf("идемпотентность нарушена: ожидали 1 запись, получили %d", len(dates))
	}
}

func TestCompletionRepo_DeleteNotFound(t *testing.T) {
	ctx := context.Background()
	repo := newStore(t).Completions()

	err := repo.Delete(ctx, "u1", "h-missing", "2026-07-01")
	if err != domain.ErrNotFound {
		t.Fatalf("Delete несуществующей = %v, want ErrNotFound", err)
	}
}
