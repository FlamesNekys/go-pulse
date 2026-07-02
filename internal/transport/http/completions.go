package http

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// checkIn — POST /v1/completions. Идемпотентность по clientId через Redis +
// ON CONFLICT в БД, после успеха публикуем событие в шину.
func (a *API) checkIn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)

	var req checkInReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.HabitID == "" || req.LocalDate == "" || req.ClientID == "" {
		writeError(w, http.StatusUnprocessableEntity, "habitId, localDate, clientId required")
		return
	}
	if req.Status == "" {
		req.Status = string(domain.StatusDone)
	}
	if req.Value <= 0 {
		req.Value = 1
	}
	if _, err := a.habits.Get(ctx, uid, req.HabitID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeError(w, http.StatusNotFound, "habit not found")
			return
		}
		a.log.ErrorContext(ctx, "checkIn habit lookup", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	// 1) Идемпотентность: короткий замок на время обработки.
	fresh, err := a.idem.Acquire(ctx, req.ClientID, 30*time.Second)
	if err != nil {
		a.log.ErrorContext(ctx, "idempotency", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !fresh {
		w.WriteHeader(http.StatusNoContent) // повтор — тихо подтверждаем
		return
	}

	// 2) Пишем в БД (upsert идемпотентен и на уровне ключа habit+date).
	c := domain.Completion{
		ID:        uuid.NewString(),
		HabitID:   req.HabitID,
		UserID:    uid,
		LocalDate: req.LocalDate,
		Value:     req.Value,
		Status:    domain.CompletionStatus(req.Status),
		Note:      req.Note,
		ClientID:  req.ClientID,
		CreatedAt: time.Now().UTC(),
	}
	if err := a.comps.Upsert(ctx, c); err != nil {
		// Инвариант: замок не должен пережить неуспешную запись.
		if relErr := a.idem.Release(ctx, req.ClientID); relErr != nil {
			a.log.ErrorContext(ctx, "idempotency release", "err", relErr)
		}
		a.log.ErrorContext(ctx, "checkIn upsert", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	// Запись удалась — фиксируем идемпотентность на полное окно.
	if err := a.idem.Confirm(ctx, req.ClientID, 24*time.Hour); err != nil {
		a.log.WarnContext(ctx, "idempotency confirm", "err", err) // не критично: страхует upsert по (habit_id, local_date)
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid)

	// 3) Публикуем доменное событие (fire-and-forget относительно ответа).
	evt := domain.CompletionCreated{
		HabitID:   c.HabitID,
		UserID:    c.UserID,
		LocalDate: c.LocalDate,
		Status:    string(c.Status),
		Value:     c.Value,
		Note:      c.Note,
		At:        c.CreatedAt,
	}
	pubCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := a.pub.Publish(pubCtx, c.HabitID, evt); err != nil {
		a.log.WarnContext(ctx, "publish completion", "err", err) // не валим ответ из-за шины
	}

	writeJSON(w, http.StatusCreated, map[string]string{"id": c.ID})
}

// uncheck — DELETE /v1/completions?habitId=..&localDate=..
func (a *API) uncheck(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	habitID := r.URL.Query().Get("habitId")
	localDate := r.URL.Query().Get("localDate")
	if habitID == "" || localDate == "" {
		writeError(w, http.StatusUnprocessableEntity, "habitId and localDate required")
		return
	}
	err := a.comps.Delete(ctx, uid, habitID, localDate)
	if errors.Is(err, domain.ErrNotFound) {
		writeError(w, http.StatusNotFound, "completion not found")
		return
	}
	if err != nil {
		a.log.ErrorContext(ctx, "uncheck", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid)
	_ = a.cache.Del(ctx, "streak:"+habitID)
	w.WriteHeader(http.StatusNoContent)
}
