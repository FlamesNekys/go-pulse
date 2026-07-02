package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"log/slog"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/store/memory"
)

type fakeStreaks struct{}

func (fakeStreaks) GetMany(_ context.Context, ids []string) (map[string]int, error) {
	out := make(map[string]int, len(ids))
	for _, id := range ids {
		out[id] = 3
	}
	return out, nil
}

type nopPinger struct{}

func (nopPinger) Ping(context.Context) error { return nil }

func TestListHabits_NonEmptyFeed(t *testing.T) {
	store := memory.New()
	_ = store.Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "Бег"})

	api := NewAPI(slog.Default(), store, store, store, store, memory.NopPublisher{}, nopPinger{}, nopPinger{}, fakeStreaks{})

	req := httptest.NewRequest(http.MethodGet, "/v1/habits", nil)
	req.Header.Set("X-User-Id", "u1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/habits = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
}
