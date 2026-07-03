package http

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

func TestPatchHabit_OwnershipAndUpdate(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "Old"})

	// чужой пользователь → 404
	if rec := do(t, api, http.MethodPatch, "/v1/habits/h1", "u2", `{"title":"Hack"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("чужой patch: got %d, want 404", rec.Code)
	}
	// владелец → 200 и новое значение
	rec := do(t, api, http.MethodPatch, "/v1/habits/h1", "u1", `{"title":"New"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var h habitDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &h)
	if h.Title != "New" {
		t.Fatalf("title = %q, want New", h.Title)
	}
}

func TestArchiveAndDeleteHabit(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "X"})

	if rec := do(t, api, http.MethodPost, "/v1/habits/h1/archive", "u1", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("archive: got %d, want 204", rec.Code)
	}
	// архивная не в фиде
	if rec := do(t, api, http.MethodGet, "/v1/habits", "u1", ""); rec.Body.String() != "[]\n" {
		t.Fatalf("после архива фид = %q, want []", rec.Body.String())
	}
	if rec := do(t, api, http.MethodDelete, "/v1/habits/h1", "u1", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: got %d, want 204", rec.Code)
	}
	if rec := do(t, api, http.MethodDelete, "/v1/habits/h1", "u1", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("повторный delete: got %d, want 404", rec.Code)
	}
}

func TestReorderHabits(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "a", UserID: "u1", Title: "A"})
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "b", UserID: "u1", Title: "B"})

	if rec := do(t, api, http.MethodPut, "/v1/habits/reorder", "u1", `{"order":["b","a"]}`); rec.Code != http.StatusNoContent {
		t.Fatalf("reorder: got %d, want 204", rec.Code)
	}
}

func TestListCompletions_RangeAndValidation(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "X"})
	_ = do(t, api, http.MethodPost, "/v1/completions", "u1", `{"habitId":"h1","localDate":"2026-06-15","clientId":"c1"}`)

	// без from/to → 422
	if rec := do(t, api, http.MethodGet, "/v1/completions", "u1", ""); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("без диапазона: got %d, want 422", rec.Code)
	}
	// в диапазоне → 1 отметка
	rec := do(t, api, http.MethodGet, "/v1/completions?from=2026-06-01&to=2026-06-30", "u1", "")
	var got []completionDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != http.StatusOK || len(got) != 1 || got[0].HabitID != "h1" {
		t.Fatalf("range = %d %+v, want 200 1 отметка", rec.Code, got)
	}
}

func TestBatchCheckIn_Coalesce(t *testing.T) {
	api, store := newTestAPI(t)
	_ = store.Habits().Create(context.Background(), domain.Habit{ID: "h1", UserID: "u1", Title: "X"})

	body := `{"items":[
		{"habitId":"h1","localDate":"2026-07-03","clientId":"c1"},
		{"habitId":"h1","localDate":"2026-07-03","clientId":"c1"},
		{"habitId":"ghost","localDate":"2026-07-03","clientId":"c2"}
	]}`
	rec := do(t, api, http.MethodPost, "/v1/completions/batch", "u1", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("batch: got %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	var resp struct {
		Results []struct {
			ClientID string `json:"clientId"`
			Status   string `json:"status"`
		} `json:"results"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if len(resp.Results) != 3 {
		t.Fatalf("results = %+v, want 3", resp.Results)
	}
	// c1 первый — created, c1 второй — duplicate, c2 — notfound
	if resp.Results[0].Status != "created" || resp.Results[1].Status != "duplicate" || resp.Results[2].Status != "notfound" {
		t.Fatalf("статусы = %+v", resp.Results)
	}
}

func TestCategoriesCRUD(t *testing.T) {
	api, _ := newTestAPI(t)

	rec := do(t, api, http.MethodPost, "/v1/categories", "u1", `{"name":"Спорт","color":"#ff0000"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create category: got %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	var c categoryDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &c)

	if rec := do(t, api, http.MethodGet, "/v1/categories", "u1", ""); rec.Code != http.StatusOK {
		t.Fatalf("list: got %d, want 200", rec.Code)
	}
	if rec := do(t, api, http.MethodPatch, "/v1/categories/"+c.ID, "u1", `{"name":"Фитнес","color":"#00ff00"}`); rec.Code != http.StatusOK {
		t.Fatalf("patch: got %d, want 200", rec.Code)
	}
	// чужой не может удалить → 404
	if rec := do(t, api, http.MethodDelete, "/v1/categories/"+c.ID, "u2", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("чужое удаление: got %d, want 404", rec.Code)
	}
	if rec := do(t, api, http.MethodDelete, "/v1/categories/"+c.ID, "u1", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: got %d, want 204", rec.Code)
	}
}
