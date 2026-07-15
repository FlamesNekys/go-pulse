package http

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/streak"
)

// listHabits — GET /v1/habits[?includeArchived=1]. Демонстрирует cache-aside:
// сначала пробуем Redis, при промахе идём в Postgres и заполняем кэш.
// Кэшируется только активный фид: выборка с архивом — редкий manage-экран.
func (a *API) listHabits(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	includeArchived := r.URL.Query().Get("includeArchived") == "1" ||
		r.URL.Query().Get("includeArchived") == "true"
	cacheKey := "feed:habits:" + uid

	if !includeArchived {
		var cached []habitDTO
		if ok, err := a.cache.GetJSON(ctx, cacheKey, &cached); err == nil && ok {
			writeJSON(w, http.StatusOK, cached)
			return
		}
	}

	habits, err := a.habits.List(ctx, uid, includeArchived)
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
	// Ленивый пересчёт промахов кэша (cache-aside): при неработающем notifier
	// стрики иначе никогда не заполнятся и фид показывает 0. Считаем от последней
	// отметки привычки (TZ юзера в этом эндпоинте нет; кэш и так обновляется лишь
	// на отметку/снятие, а не ежедневно — семантика совпадает). Только промахи —
	// на тёплом кэше 0 доборов, self-healing.
	for _, id := range ids {
		if _, ok := streaks[id]; ok {
			continue
		}
		dates, derr := a.comps.RecentDates(ctx, id, 400)
		if derr != nil || len(dates) == 0 {
			continue
		}
		latest := dates[0]
		for _, d := range dates {
			if d > latest {
				latest = d
			}
		}
		s := streak.Current(latest, dates)
		streaks[id] = s
		if serr := a.streaks.Set(ctx, id, s); serr != nil {
			a.log.WarnContext(ctx, "streak lazy set", "err", serr)
		}
	}

	shareByHabit, err := a.shares.ListByUser(ctx, uid)
	if err != nil {
		a.log.WarnContext(ctx, "shares lookup", "err", err)
		shareByHabit = map[string]string{} // деградация: фид без share-состояния
	}

	catName := map[string]string{}
	if cats, err := a.cats.List(ctx, uid); err != nil {
		a.log.WarnContext(ctx, "categories lookup", "err", err) // деградация: фид без имён категорий
	} else {
		for _, c := range cats {
			catName[c.ID] = c.Name
		}
	}

	out := make([]habitDTO, 0, len(habits))
	for _, h := range habits {
		var categoryName *string
		if h.CategoryID != nil {
			if name, ok := catName[*h.CategoryID]; ok {
				categoryName = &name
			}
		}
		out = append(out, toHabitDTO(h, streaks[h.ID], shareByHabit[h.ID], categoryName))
	}
	if !includeArchived {
		_ = a.cache.SetJSON(ctx, cacheKey, out, 60*time.Second)
	}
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

	// Идемпотентность создания по clientId: повторная досылка из offline-outbox
	// (at-least-once при потере ответа) возвращает уже созданную привычку,
	// а не плодит дубль. Ключ скоупится userId — чужой clientId не подставить.
	var cacheKey string
	if req.ClientID != "" {
		cacheKey = "habitcreate:" + uid + ":" + req.ClientID
		var existingID string
		if ok, _ := a.cache.GetJSON(ctx, cacheKey, &existingID); ok && existingID != "" {
			if h, err := a.habits.Get(ctx, uid, existingID); err == nil {
				writeJSON(w, http.StatusCreated, toHabitDTO(h, 0, "", nil))
				return
			}
		}
	}

	now := time.Now().UTC()
	h := domain.Habit{
		ID:          uuid.NewString(),
		UserID:      uid,
		Title:       req.Title,
		Emoji:       req.Emoji,
		Color:       req.Color,
		CategoryID:  req.CategoryID,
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
	if cacheKey != "" {
		_ = a.cache.SetJSON(ctx, cacheKey, h.ID, 24*time.Hour)
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid) // инвалидация кэша
	writeJSON(w, http.StatusCreated, toHabitDTO(h, 0, "", nil))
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
	writeJSON(w, http.StatusOK, toHabitDTO(h, 0, "", nil))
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

// restoreHabit — POST /v1/habits/{id}/restore (обратная операция archive).
func (a *API) restoreHabit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	id := chi.URLParam(r, "id")
	if err := a.habits.Restore(ctx, uid, id); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeError(w, http.StatusNotFound, "habit not found")
			return
		}
		a.log.ErrorContext(ctx, "restoreHabit", "err", err)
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
