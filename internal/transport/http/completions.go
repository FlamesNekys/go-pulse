package http

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/streak"
)

// checkIn — POST /v1/completions. Идемпотентность по clientId через Redis +
// ON CONFLICT в БД, после успеха публикуем событие в шину. Статусы возвращает по результату applyCheckIn.
func (a *API) checkIn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)

	var req checkInReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	switch res := a.applyCheckIn(ctx, uid, req); res.status {
	case "created":
		_ = a.cache.Del(ctx, "feed:habits:"+uid)
		writeJSON(w, http.StatusCreated, map[string]string{"id": res.id})
	case "duplicate":
		w.WriteHeader(http.StatusNoContent) // повтор — тихо подтверждаем
	case "notfound":
		writeError(w, http.StatusNotFound, "habit not found")
	case "invalid":
		writeError(w, http.StatusUnprocessableEntity, "habitId, localDate, clientId required")
	default: // "error"
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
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
	// Пересчитываем стрик синхронно (снятие обрывает серию) — не ждём notifier.
	if dates, derr := a.comps.RecentDates(ctx, habitID, 400); derr != nil {
		a.log.WarnContext(ctx, "streak recompute dates", "err", derr)
	} else if serr := a.streaks.Set(ctx, habitID, streak.Current(localDate, dates)); serr != nil {
		a.log.WarnContext(ctx, "streak recompute set", "err", serr)
	}
	w.WriteHeader(http.StatusNoContent)
}

// listCompletions — GET /v1/completions?from=YYYY-MM-DD&to=YYYY-MM-DD&habitId=...
func (a *API) listCompletions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	from := r.URL.Query().Get("from")
	to := r.URL.Query().Get("to")
	habitID := r.URL.Query().Get("habitId") // опционально
	if from == "" || to == "" {
		writeError(w, http.StatusUnprocessableEntity, "from and to required")
		return
	}
	rows, err := a.comps.Range(ctx, uid, habitID, from, to)
	if err != nil {
		a.log.ErrorContext(ctx, "list completions", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := make([]completionDTO, 0, len(rows))
	for _, c := range rows {
		out = append(out, toCompletionDTO(c))
	}
	writeJSON(w, http.StatusOK, out)
}

// batchCheckIn — POST /v1/completions/batch. Досылка офлайн-очереди.
// Каждый элемент проходит те же инварианты, что и одиночный checkIn.
// Возвращаем список результатов (id/ok/skipped) — клиент чистит outbox по нему.
func (a *API) batchCheckIn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	var req batchCheckInReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	const maxBatch = 100
	if len(req.Items) == 0 || len(req.Items) > maxBatch {
		writeError(w, http.StatusUnprocessableEntity, "items 1..100 required")
		return
	}

	type result struct {
		ClientID string `json:"clientId"`
		Status   string `json:"status"` // "created" | "duplicate" | "notfound" | "invalid" | "error"
		ID       string `json:"id,omitempty"`
	}
	results := make([]result, 0, len(req.Items))

	for _, it := range req.Items {
		res := a.applyCheckIn(ctx, uid, it)
		results = append(results, result{
			ClientID: it.ClientID,
			Status:   res.status,
			ID:       res.id,
		})
	}
	_ = a.cache.Del(ctx, "feed:habits:"+uid)
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

type checkInResult struct {
	status string // "created" | "duplicate" | "notfound" | "invalid" | "error"
	id     string
}

// applyCheckIn — общее ядро: владение → идемпотентность (скоуп userId) → upsert → событие.
func (a *API) applyCheckIn(ctx context.Context, uid string, req checkInReq) checkInResult {
	if req.HabitID == "" || req.LocalDate == "" || req.ClientID == "" {
		return checkInResult{status: "invalid"}
	}
	if req.Status == "" {
		req.Status = string(domain.StatusDone)
	}
	if req.Value <= 0 {
		req.Value = 1
	}
	if _, err := a.habits.Get(ctx, uid, req.HabitID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return checkInResult{status: "notfound"} // чужой/несуществующий habit → 404
		}
		return checkInResult{status: "error"}
	}
	// Идемпотентный ключ со скоупом пользователя: idem:{uid}:{clientId}.
	idemKey := uid + ":" + req.ClientID
	fresh, err := a.idem.Acquire(ctx, idemKey, 30*time.Second)
	if err != nil {
		return checkInResult{status: "error"}
	}
	if !fresh {
		return checkInResult{status: "duplicate"}
	}
	c := domain.Completion{
		ID: uuid.NewString(), HabitID: req.HabitID, UserID: uid, LocalDate: req.LocalDate,
		Value: req.Value, Status: domain.CompletionStatus(req.Status), Note: req.Note,
		ClientID: req.ClientID, CreatedAt: time.Now().UTC(),
	}
	if err := a.comps.Upsert(ctx, c); err != nil {
		if relErr := a.idem.Release(ctx, idemKey); relErr != nil {
			a.log.ErrorContext(ctx, "idempotency release", "err", relErr)
		}
		return checkInResult{status: "error"}
	}
	if err := a.idem.Confirm(ctx, idemKey, 24*time.Hour); err != nil {
		a.log.WarnContext(ctx, "idempotency confirm", "err", err)
	}
	// Синхронный пересчёт стрика тронутой привычки (как в боте): при неработающем
	// notifier кэш стриков иначе остаётся пустым и фид показывает 0. Идемпотентно
	// (консьюмер посчитает то же из того же committed-состояния). Best-effort.
	if dates, derr := a.comps.RecentDates(ctx, c.HabitID, 400); derr != nil {
		a.log.WarnContext(ctx, "streak recompute dates", "err", derr)
	} else if serr := a.streaks.Set(ctx, c.HabitID, streak.Current(c.LocalDate, dates)); serr != nil {
		a.log.WarnContext(ctx, "streak recompute set", "err", serr)
	}
	evt := domain.CompletionCreated{
		HabitID: c.HabitID, UserID: c.UserID, LocalDate: c.LocalDate,
		Status: string(c.Status), Value: c.Value, Note: c.Note, At: c.CreatedAt,
	}
	pubCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := a.pub.Publish(pubCtx, c.HabitID, evt); err != nil {
		a.log.WarnContext(ctx, "publish completion", "err", err)
	}
	return checkInResult{status: "created", id: c.ID}
}
