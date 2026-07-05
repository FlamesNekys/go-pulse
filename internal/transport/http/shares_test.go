package http

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// createShareID прогоняет POST /share и возвращает выданный shareId.
func createShareID(t *testing.T, api *API, uid, habitID string) string {
	t.Helper()
	rec := do(t, api, http.MethodPost, "/v1/habits/"+habitID+"/share", uid, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("createShare: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var out shareCreatedDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode shareCreated: %v", err)
	}
	if out.ShareID == "" {
		t.Fatalf("shareID is empty")
	}
	return out.ShareID
}

// Поделиться можно только своей существующей привычкой.
func TestCreateShare_OwnerOnly(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "Бег"})

	rec := do(t, api, http.MethodPost, "/v1/habits/h1/share", "u2", "") // чужой владелец
	if rec.Code != http.StatusNotFound {
		t.Fatalf("forbidden habit: got %d, want 404", rec.Code)
	}
	rec = do(t, api, http.MethodPost, "/v1/habits/ghost/share", "u1", "") // нет такой
	if rec.Code != http.StatusNotFound {
		t.Fatalf("not existing habit: got %d, want 404", rec.Code)
	}
}

// createShare идемпотентен: повтор возвращает тот же shareId (стабильная ссылка).
func TestCreateShare_Idempotent(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "Бег"})

	first := createShareID(t, api, "u1", "h1")
	second := createShareID(t, api, "u1", "h1")
	if first != second {
		t.Fatalf("shareId not stable: %q != %q", first, second)
	}
}

// Публичный ответ = РОВНО {title, streak}: ни userId, ни habitId, ни прочей приватки.
func TestPublicShare_WhitelistOnly(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "Бег"})
	shareID := createShareID(t, api, "u1", "h1")

	rec := do(t, api, http.MethodGet, "/public/share/"+shareID, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("public: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode public: %v", err)
	}
	if len(raw) != 2 {
		t.Fatalf("public share sends unwanted fields: %v", raw)
	}
	if raw["title"] != "Бег" {
		t.Fatalf("title = %v, want Бег", raw["title"])
	}
	if raw["streak"] != float64(3) { // JSON-числа декодируются как float64
		t.Fatalf("streak = %v, want 3", raw["streak"])
	}
}

// Мусорный/несуществующий токен → 404 (opt-in: без записи ссылки нет).
func TestPublicShare_UnknownToken(t *testing.T) {
	api, _ := newTestAPI(t)
	rec := do(t, api, http.MethodGet, "/public/share/deadbeef", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("invalid share token: got %d, want 404", rec.Code)
	}
}

// После отзыва публичная ссылка сразу недействительна (strong consistency).
func TestShare_DeleteThenPublic404(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "Бег"})
	shareID := createShareID(t, api, "u1", "h1")

	if rec := do(t, api, http.MethodDelete, "/v1/habits/h1/share", "u1", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: got %d, want 204", rec.Code)
	}
	if rec := do(t, api, http.MethodGet, "/public/share/"+shareID, "", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("after delete: got %d, want 404", rec.Code)
	}
}

// DELETE идемпотентен: повтор не 500-ит.
func TestDeleteShare_Idempotent(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "Бег"})
	_ = createShareID(t, api, "u1", "h1")

	for i := 1; i <= 2; i++ {
		if rec := do(t, api, http.MethodDelete, "/v1/habits/h1/share", "u1", ""); rec.Code != http.StatusNoContent {
			t.Fatalf("delete #%d: got %d, want 204", i, rec.Code)
		}
	}
}
