package http

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/FlamesNekys/pulse-backend/internal/auth"
	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// AuthAPI — хендлеры эмитента. Отдельный struct, чтобы не раздувать API.
type AuthAPI struct {
	log        *slog.Logger
	svc        *auth.Service
	serviceKey string
}

func NewAuthAPI(log *slog.Logger, svc *auth.Service, serviceKey string) *AuthAPI {
	return &AuthAPI{log: log, svc: svc, serviceKey: serviceKey}
}

// --- DTO ---

type exchangeReq struct {
	Provider    string `json:"provider"`
	Subject     string `json:"subject"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
}
type refreshReq struct {
	RefreshToken string `json:"refreshToken"`
}
type logoutReq struct {
	RefreshToken string `json:"refreshToken"`
	All          bool   `json:"all"`
}
type telegramReq struct {
	InitData string `json:"initData"`
}

// exchange — сервис↔сервис (X-Service-Key). НЕ публикуется на гейтвее.
func (a *AuthAPI) exchange(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Service-Key") != a.serviceKey {
		writeError(w, http.StatusUnauthorized, "bad service key")
		return
	}
	var req exchangeReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.Provider == "" || req.Subject == "" {
		writeError(w, http.StatusUnprocessableEntity, "provider and subject required")
		return
	}
	pair, user, err := a.svc.Exchange(r.Context(), domain.User{
		Provider:    req.Provider,
		Subject:     req.Subject,
		Email:       req.Email,
		DisplayName: req.DisplayName,
	})
	if err != nil {
		a.log.ErrorContext(r.Context(), "auth exchange", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accessToken":     pair.AccessToken,
		"refreshToken":    pair.RefreshToken,
		"accessExpiresAt": pair.AccessExpiresAt,
		"user":            map[string]string{"id": user.ID, "email": user.Email, "displayName": user.DisplayName},
	})
}

func (a *AuthAPI) refresh(w http.ResponseWriter, r *http.Request) {
	var req refreshReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	pair, err := a.svc.Refresh(r.Context(), req.RefreshToken)
	if errors.Is(err, auth.ErrInvalidRefresh) {
		writeError(w, http.StatusUnauthorized, "invalid refresh token")
		return
	}
	if err != nil {
		a.log.ErrorContext(r.Context(), "auth refresh", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, pair)
}

func (a *AuthAPI) logout(w http.ResponseWriter, r *http.Request) {
	var req logoutReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if err := a.svc.Logout(r.Context(), req.RefreshToken, req.All); err != nil {
		a.log.ErrorContext(r.Context(), "auth logout", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *AuthAPI) telegram(w http.ResponseWriter, r *http.Request) {
	var req telegramReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	pair, err := a.svc.TelegramExchange(r.Context(), req.InitData)
	if errors.Is(err, auth.ErrBadInitData) {
		writeError(w, http.StatusUnauthorized, "invalid telegram init data")
		return
	}
	if err != nil {
		a.log.ErrorContext(r.Context(), "auth telegram", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, pair)
}

// jwks отдаёт публичные ключи (KrakenD читает их через jwk_url).
func (a *AuthAPI) jwks(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, a.svc.JWKS())
}
