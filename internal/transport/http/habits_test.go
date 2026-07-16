package http

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/auth"
	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/store/memory"
)

// --- общие тест-хелперы пакета (используются и в auth_test.go) ---

// fakeStreaks — StreakReader-заглушка: у любой привычки стрик 3.
type fakeStreaks struct{}

func (fakeStreaks) GetMany(_ context.Context, ids []string) (map[string]int, error) {
	out := make(map[string]int, len(ids))
	for _, id := range ids {
		out[id] = 3
	}
	return out, nil
}

func (fakeStreaks) Invalidate(_ context.Context, _ ...string) error { return nil }

func (fakeStreaks) Set(_ context.Context, _ string, _ int) error { return nil }

// nopPinger — Pinger-заглушка (для /readyz).
type nopPinger struct{}

func (nopPinger) Ping(context.Context) error { return nil }

// newTestAPI собирает API на in-memory сторе (суб-сторы) + реальном auth-эмитенте.
func newTestAPI(t *testing.T) (*API, *memory.Store) {
	return newTestAPIGrace(t, 0)
}

// newTestAPIGrace — то же с настраиваемым grace-окном refresh.
func newTestAPIGrace(t *testing.T, grace time.Duration) (*API, *memory.Store) {
	t.Helper()
	store := memory.New()
	api := NewAPI(
		slog.New(slog.DiscardHandler),
		store.Habits(),      // HabitStore
		store.Completions(), // CompletionStore
		store,               // Cache
		store,               // Idempotency
		memory.NopPublisher{},
		nopPinger{}, nopPinger{},
		fakeStreaks{},
		newAuthAPIForTest(t, store, grace),
		store.Categories(), // CategoryStore
		store.Shares(),     // ShareStore
		store.Users(),      // UserStore
		auth.NewLinkCodes(store),
		auth.NewLoginCodes(store),
	)
	return api, store
}

// do прогоняет запрос через полный роутер и возвращает recorder.
func do(t *testing.T, api *API, method, target, uid, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequestWithContext(t.Context(), method, target, nil)
	} else {
		r = httptest.NewRequestWithContext(t.Context(), method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	if uid != "" {
		r.Header.Set("X-User-Id", uid)
	}
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, r)
	return rec
}

// --- listHabits ---

func TestListHabits_MissingUser(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := do(t, api, http.MethodGet, "/v1/habits", "", "")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("без X-User-Id: got %d, want 401", rec.Code)
	}
}

func TestListHabits_Empty(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := do(t, api, http.MethodGet, "/v1/habits", "u1", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("пустой фид: got %d %q, want 200 []", rec.Code, rec.Body.String())
	}
}

func TestListHabits_NonEmpty(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "Бег"})

	rec := do(t, api, http.MethodGet, "/v1/habits", "u1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("фид: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var feed []habitDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
		t.Fatalf("decode фид: %v", err)
	}
	if len(feed) != 1 || feed[0].ID != "h1" || feed[0].Streak != 3 {
		t.Fatalf("фид = %+v, want 1 привычка h1 со стриком 3", feed)
	}
}

// Чужая привычка не должна попадать в фид (скоуп по userID).
func TestListHabits_ScopedByUser(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "Бег"})

	rec := do(t, api, http.MethodGet, "/v1/habits", "u2", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("чужой фид: got %d %q, want 200 [] (не видим привычки u1)", rec.Code, rec.Body.String())
	}
}

// Фид владельца обогащается share-состоянием и именем категории.
func TestListHabits_SharedAndCategory(t *testing.T) {
	api, store := newTestAPI(t)
	ctx := context.Background()
	cid := "c1"
	_ = store.Categories().Create(ctx, domain.Category{ID: cid, UserID: "u1", Name: "Спорт"})
	_ = store.Habits().Create(ctx, domain.Habit{ID: "h1", UserID: "u1", Title: "Бег", CategoryID: &cid})
	_ = store.Habits().Create(ctx, domain.Habit{ID: "h2", UserID: "u1", Title: "Чтение"})
	if _, err := store.Shares().Create(ctx, domain.HabitShare{ID: "share-token-1", UserID: "u1", HabitID: "h1"}); err != nil {
		t.Fatalf("seed share: %v", err)
	}

	rec := do(t, api, http.MethodGet, "/v1/habits", "u1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("фид: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var feed []habitDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &feed); err != nil {
		t.Fatalf("decode фид: %v", err)
	}
	byID := map[string]habitDTO{}
	for _, h := range feed {
		byID[h.ID] = h
	}
	h1 := byID["h1"]
	if !h1.Shared || h1.ShareID == nil || *h1.ShareID != "share-token-1" {
		t.Fatalf("h1 share = (%v, %v), want (true, share-token-1)", h1.Shared, h1.ShareID)
	}
	if h1.CategoryName == nil || *h1.CategoryName != "Спорт" {
		t.Fatalf("h1 categoryName = %v, want Спорт", h1.CategoryName)
	}
	h2 := byID["h2"]
	if h2.Shared || h2.ShareID != nil || h2.CategoryName != nil {
		t.Fatalf("h2 без share/категории = %+v", h2)
	}
}

// --- createHabit ---

func TestCreateHabit_OK(t *testing.T) {
	api, _ := newTestAPI(t)
	body := `{"title":"Читать","frequency":{"kind":"daily"},"targetCount":1}`
	rec := do(t, api, http.MethodPost, "/v1/habits", "u1", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: got %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	var h habitDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &h); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if h.Title != "Читать" || h.ID == "" {
		t.Fatalf("создана привычка = %+v", h)
	}
}

func TestCreateHabit_MissingTitle(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := do(t, api, http.MethodPost, "/v1/habits", "u1", `{"frequency":{"kind":"daily"}}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("без title: got %d, want 422", rec.Code)
	}
}

func TestCreateHabit_BadJSON(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := do(t, api, http.MethodPost, "/v1/habits", "u1", `{not json`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("битый json: got %d, want 400", rec.Code)
	}
}

// Неизвестное поле отвергается (DisallowUnknownFields).
func TestCreateHabit_UnknownField(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := do(t, api, http.MethodPost, "/v1/habits", "u1", `{"title":"X","frequency":{"kind":"daily"},"evil":1}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("неизвестное поле: got %d, want 400", rec.Code)
	}
}

// --- checkIn / uncheck ---

// Чек-ин по чужой/несуществующей привычке → 404 (инвариант владения).
func TestCheckIn_HabitNotOwned(t *testing.T) {
	api, _ := newTestAPI(t)
	body := `{"habitId":"ghost","localDate":"2026-07-03","clientId":"c-1"}`
	rec := do(t, api, http.MethodPost, "/v1/completions", "u1", body)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("чужой habitId: got %d, want 404", rec.Code)
	}
}

func TestCheckIn_OK_AndDuplicate(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "Бег"})
	body := `{"habitId":"h1","localDate":"2026-07-03","clientId":"c-1"}`

	rec := do(t, api, http.MethodPost, "/v1/completions", "u1", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("первый чек-ин: got %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	// повтор с тем же clientId — идемпотентность → 204
	rec = do(t, api, http.MethodPost, "/v1/completions", "u1", body)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("повторный чек-ин: got %d, want 204", rec.Code)
	}
}

func TestCheckIn_MissingFields(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := do(t, api, http.MethodPost, "/v1/completions", "u1", `{"habitId":"h1"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("нет localDate/clientId: got %d, want 422", rec.Code)
	}
}

func TestUncheck_NotFound(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := do(t, api, http.MethodDelete, "/v1/completions?habitId=h1&localDate=2026-07-03", "u1", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("снятие несуществующей отметки: got %d, want 404", rec.Code)
	}
}
