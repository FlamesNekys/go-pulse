package http

import (
	"encoding/json"
	"net/http"
	"time"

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
	for i, h := range habits {
		ids[i] = h.ID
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
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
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
