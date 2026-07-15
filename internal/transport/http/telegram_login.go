package http

import (
	"errors"
	"net/http"

	"github.com/FlamesNekys/pulse-backend/internal/auth"
)

// Deep-link login (фоллбэк Login Widget, когда домен виджета не настроен):
// веб создаёт pending login-код → открывает t.me/<bot>?start=login_<code> →
// бот аутентифицирует отправителя и проставляет userID → веб опрашивает и
// получает пару токенов. Токены выпускает Service ТОЛЬКО после обмена кода.

// telegramLoginStart — POST /v1/auth/telegram/login/start. Публичный (без X-User-Id).
func (a *API) telegramLoginStart(w http.ResponseWriter, r *http.Request) {
	if a.logins == nil {
		writeError(w, http.StatusServiceUnavailable, "telegram login disabled")
		return
	}
	code, err := a.logins.Create(r.Context())
	if err != nil {
		a.log.ErrorContext(r.Context(), "tg login start", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"code":         code,
		"expiresInSec": int(a.logins.TTL().Seconds()),
	})
}

type telegramLoginPollReq struct {
	Code string `json:"code"`
}

// telegramLoginPoll — POST /v1/auth/telegram/login/poll. pending → {status:"pending"};
// готово → пара токенов (+ user); истёк/неизвестен код → 410.
func (a *API) telegramLoginPoll(w http.ResponseWriter, r *http.Request) {
	if a.logins == nil {
		writeError(w, http.StatusServiceUnavailable, "telegram login disabled")
		return
	}
	var req telegramLoginPollReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.Code == "" {
		writeError(w, http.StatusBadRequest, "code required")
		return
	}

	userID, name, ready, err := a.logins.Poll(r.Context(), req.Code)
	if errors.Is(err, auth.ErrBadLoginCode) {
		writeError(w, http.StatusGone, "login code expired")
		return
	}
	if err != nil {
		a.log.ErrorContext(r.Context(), "tg login poll", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if !ready {
		writeJSON(w, http.StatusOK, map[string]any{"status": "pending"})
		return
	}

	pair, err := a.auth.svc.IssueForUser(r.Context(), userID)
	if err != nil {
		a.log.ErrorContext(r.Context(), "tg login issue", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ready",
		"accessToken":     pair.AccessToken,
		"refreshToken":    pair.RefreshToken,
		"accessExpiresAt": pair.AccessExpiresAt,
		"user":            map[string]string{"id": userID, "displayName": name},
	})
}
