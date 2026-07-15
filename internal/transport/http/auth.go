package http

import (
	"crypto/subtle"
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
	users      UserStore
	serviceKey string
}

func NewAuthAPI(log *slog.Logger, svc *auth.Service, users UserStore, serviceKey string) *AuthAPI {
	return &AuthAPI{log: log, svc: svc, users: users, serviceKey: serviceKey}
}

// --- DTO ---

type exchangeReq struct {
	Provider string `json:"provider"`
	Subject  string `json:"subject"`
	Email    string `json:"email"`
	// EmailVerified — BFF подтверждает владение email (клик по magic-link,
	// email_verified от Google). Только верифицированный email линкует
	// identity к существующему аккаунту.
	EmailVerified bool   `json:"emailVerified"`
	DisplayName   string `json:"displayName"`
}

// linkReq — сервис↔сервис: привязка identity к уже залогиненному аккаунту.
type linkReq struct {
	UserID        string `json:"userId"`
	Provider      string `json:"provider"`
	Subject       string `json:"subject"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"emailVerified"`
	DisplayName   string `json:"displayName"`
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

// telegramWidgetReq — поля Telegram Login Widget (веб-флоу). Подпись проверяет
// сервис (VerifyWidget), BFF ничего не считает — только форвардит.
type telegramWidgetReq struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
	PhotoURL  string `json:"photo_url"`
	AuthDate  int64  `json:"auth_date"`
	Hash      string `json:"hash"`
}

// validServiceKey сравнивает service-key в постоянное время (защита от timing-атак).
// Пустой сконфигурированный ключ отвергает любой запрос — страховка от мисконфига,
// иначе пустой заголовок совпал бы с пустым ключом и открыл выпуск токенов.
func validServiceKey(got, want string) bool {
	if want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// exchange — сервис↔сервис (X-Service-Key). Публикуется на гейтвее под строгим
// rate-limit, но сам ключ проверяется здесь (гейтвей лишь проксирует заголовок).
func (a *AuthAPI) exchange(w http.ResponseWriter, r *http.Request) {
	if !validServiceKey(r.Header.Get("X-Service-Key"), a.serviceKey) {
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
	pair, user, err := a.svc.Exchange(r.Context(), domain.IdentityClaim{
		Provider:      req.Provider,
		Subject:       req.Subject,
		Email:         req.Email,
		EmailVerified: req.EmailVerified,
		DisplayName:   req.DisplayName,
	})
	if errors.Is(err, domain.ErrValidation) {
		writeError(w, http.StatusUnprocessableEntity, "invalid identity claim")
		return
	}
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

// link — сервис↔сервис (X-Service-Key): BFF проверил identity у провайдера
// и привязывает её к ТЕКУЩЕМУ (уже аутентифицированному) аккаунту.
func (a *AuthAPI) link(w http.ResponseWriter, r *http.Request) {
	if !validServiceKey(r.Header.Get("X-Service-Key"), a.serviceKey) {
		writeError(w, http.StatusUnauthorized, "bad service key")
		return
	}
	var req linkReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.UserID == "" || req.Provider == "" || req.Subject == "" {
		writeError(w, http.StatusUnprocessableEntity, "userId, provider and subject required")
		return
	}
	ident, err := a.users.LinkIdentity(r.Context(), req.UserID, domain.IdentityClaim{
		Provider:      req.Provider,
		Subject:       req.Subject,
		Email:         req.Email,
		EmailVerified: req.EmailVerified,
		DisplayName:   req.DisplayName,
	})
	switch {
	case errors.Is(err, domain.ErrIdentityTaken):
		// (provider,subject) принадлежит ДРУГОМУ аккаунту → BFF уводит в merge-флоу.
		writeCode(w, http.StatusConflict, "identity_taken")
		return
	case errors.Is(err, domain.ErrConflict):
		// у текущего аккаунта уже есть другая привязка этого провайдера → не merge.
		writeCode(w, http.StatusConflict, "provider_conflict")
		return
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "user not found")
		return
	case errors.Is(err, domain.ErrValidation):
		writeError(w, http.StatusUnprocessableEntity, "invalid identity claim")
		return
	case err != nil:
		a.log.ErrorContext(r.Context(), "auth link", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusCreated, toIdentityDTO(ident))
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
	pair, user, err := a.svc.TelegramExchange(r.Context(), req.InitData)
	if errors.Is(err, auth.ErrBadInitData) {
		writeError(w, http.StatusUnauthorized, "invalid telegram init data")
		return
	}
	if err != nil {
		a.log.ErrorContext(r.Context(), "auth telegram", "err", err)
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

func (a *AuthAPI) telegramWidget(w http.ResponseWriter, r *http.Request) {
	var req telegramWidgetReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	pair, user, err := a.svc.TelegramWidgetExchange(r.Context(), auth.WidgetData{
		ID:        req.ID,
		FirstName: req.FirstName,
		LastName:  req.LastName,
		Username:  req.Username,
		PhotoURL:  req.PhotoURL,
		AuthDate:  req.AuthDate,
		Hash:      req.Hash,
	})
	if errors.Is(err, auth.ErrBadInitData) {
		writeError(w, http.StatusUnauthorized, "invalid telegram widget data")
		return
	}
	if err != nil {
		a.log.ErrorContext(r.Context(), "auth telegram widget", "err", err)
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

// jwks отдаёт публичные ключи (KrakenD читает их через jwk_url).
func (a *AuthAPI) jwks(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, a.svc.JWKS())
}
