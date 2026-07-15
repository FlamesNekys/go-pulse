package http

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/go-chi/chi/v5"
)

// newShareID — 256-битный неугадываемый токен, url-safe без паддинга.
func newShareID() string {
	var b [32]byte
	_, _ = rand.Read(b[:]) // crypto/rand не возвращает частичное чтение при nil err
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// createShare — POST /v1/habits/{id}/share (под withAuth).
// Owner-only: привычка должна принадлежать X-User-Id. Идемпотентно.
func (a *API) createShare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	habitID := chi.URLParam(r, "id")

	if _, err := a.habits.Get(ctx, uid, habitID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeError(w, http.StatusNotFound, "habit not found")
			return
		}
		a.log.ErrorContext(ctx, "createShare lookup", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	s, err := a.shares.Create(ctx, domain.HabitShare{
		ID: newShareID(), HabitID: habitID, UserID: uid, CreatedAt: time.Now().UTC(),
	})
	if err != nil {
		a.log.ErrorContext(ctx, "createShare", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid) // фид владельца отражает share-состояние
	writeJSON(w, http.StatusOK, shareCreatedDTO{ShareID: s.ID})
}

// deleteShare — DELETE /v1/habits/{id}/share (под withAuth). Идемпотентно.
func (a *API) deleteShare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	if err := a.shares.DeleteByHabit(ctx, uid, chi.URLParam(r, "id")); err != nil {
		a.log.ErrorContext(ctx, "deleteShare", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid) // фид владельца отражает отзыв ссылки
	w.WriteHeader(http.StatusNoContent)
}

// publicShare — GET /public/share/{shareId}. ПУБЛИЧНЫЙ (вне withAuth).
// Отдаёт ТОЛЬКО whitelist {title, streak}. userID берём из доверенной
// share-записи, НЕ из запроса — аноним не может подставить чужой контекст.
func (a *API) publicShare(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, err := a.shares.GetByID(ctx, chi.URLParam(r, "shareId"))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not found")
			return
		}
		a.log.ErrorContext(ctx, "publicShare get", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h, err := a.habits.Get(ctx, s.UserID, s.HabitID)
	if err != nil {
		// привычка удалена → считаем ссылку недействительной
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	streaks, err := a.streaks.GetMany(ctx, []string{s.HabitID})
	if err != nil {
		a.log.WarnContext(ctx, "publicShare streaks", "err", err) // деградация: streak 0
	}
	writeJSON(w, http.StatusOK, publicShareDTO{
		Title:  h.Title,
		Streak: streaks[s.HabitID],
	})
}
