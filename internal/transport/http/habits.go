package http

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// listHabits — GET /v1/habits. Демонстрирует cache-aside:
// сначала пробуем Redis, при промахе идём в Postgres и заполняем кэш.
func (a *API) listHabits(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	cacheKey := "feed:habits:" + uid

	var cached []habitDTO
	if ok, err := a.cache.GetJSON(ctx, cacheKey, &cached); err == nil && ok {
		writeJSON(w, http.StatusOK, cached)
		return
	}

	habits, err := a.habits.ListActive(ctx, uid)
	if err != nil {
		a.log.ErrorContext(ctx, "listHabits", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	ids := make([]string, 0, len(habits))
	for _, h := range habits {
		ids = append(ids, h.ID)
	}
	streaks, err := a.streaks.GetMany(ctx, ids)
	if err != nil {
		a.log.WarnContext(ctx, "streaks cache", "err", err)
		streaks = map[string]int{} // деградация: фид без стриков лучше, чем 500
	}

	out := make([]habitDTO, 0, len(habits))
	for _, h := range habits {
		out = append(out, toHabitDTO(h, streaks[h.ID]))
	}
	_ = a.cache.SetJSON(ctx, cacheKey, out, 60*time.Second)
	writeJSON(w, http.StatusOK, out)
}

// createHabit — POST /v1/habits.
func (a *API) createHabit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)

	var req createHabitReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.Title == "" {
		writeError(w, http.StatusUnprocessableEntity, "title is required")
		return
	}
	if req.TargetCount <= 0 {
		req.TargetCount = 1
	}

	now := time.Now().UTC()
	h := domain.Habit{
		ID:          uuid.NewString(),
		UserID:      uid,
		Title:       req.Title,
		Emoji:       req.Emoji,
		Color:       req.Color,
		Frequency:   req.Frequency,
		TargetCount: req.TargetCount,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := a.habits.Create(ctx, h); err != nil {
		a.log.ErrorContext(ctx, "createHabit", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid) // инвалидация кэша
	writeJSON(w, http.StatusCreated, toHabitDTO(h, 0))
}

// patchHabit — PATCH /v1/habits/{id}.
func (a *API) patchHabit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	id := chi.URLParam(r, "id")

	var req updateHabitReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	h, err := a.habits.Update(ctx, uid, id, domain.HabitPatch{
		Title:       req.Title,
		Emoji:       req.Emoji,
		Color:       req.Color,
		CategoryID:  req.CategoryID,
		Frequency:   req.Frequency,
		TargetCount: req.TargetCount,
	})
	if errors.Is(err, domain.ErrNotFound) {
		writeError(w, http.StatusNotFound, "habit not found")
		return
	}
	if err != nil {
		a.log.ErrorContext(ctx, "patchHabit", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid)
	writeJSON(w, http.StatusOK, toHabitDTO(h, 0))
}

// archiveHabit — POST /v1/habits/{id}/archive.
func (a *API) archiveHabit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	id := chi.URLParam(r, "id")
	if err := a.habits.Archive(ctx, uid, id); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeError(w, http.StatusNotFound, "habit not found")
			return
		}
		a.log.ErrorContext(ctx, "archiveHabit", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid)
	w.WriteHeader(http.StatusNoContent)
}

// deleteHabit — DELETE /v1/habits/{id}.
func (a *API) deleteHabit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	id := chi.URLParam(r, "id")
	if err := a.habits.Delete(ctx, uid, id); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeError(w, http.StatusNotFound, "habit not found")
			return
		}
		a.log.ErrorContext(ctx, "deleteHabit", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid)
	w.WriteHeader(http.StatusNoContent)
}

// reorderHabits — PUT /v1/habits/reorder.
func (a *API) reorderHabits(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	var req reorderReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if len(req.Order) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "order required")
		return
	}
	if err := a.habits.Reorder(ctx, uid, req.Order); err != nil {
		a.log.ErrorContext(ctx, "reorderHabits", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid)
	w.WriteHeader(http.StatusNoContent)
}

// habitStreak — GET /v1/habits/{id}/streak.
func (a *API) habitStreak(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	id := chi.URLParam(r, "id")
	if _, err := a.habits.Get(ctx, uid, id); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeError(w, http.StatusNotFound, "habit not found")
			return
		}
		a.log.ErrorContext(ctx, "habitStreak lookup", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	streaks, err := a.streaks.GetMany(ctx, []string{id})
	if err != nil {
		a.log.WarnContext(ctx, "habitStreak cache", "err", err)
	}
	writeJSON(w, http.StatusOK, map[string]int{"streak": streaks[id]})
}
