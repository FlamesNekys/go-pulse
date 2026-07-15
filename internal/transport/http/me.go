package http

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// getMe — GET /v1/me: профиль + привязанные способы входа (Connected accounts).
func (a *API) getMe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)

	user, err := a.users.GetUser(ctx, uid)
	if errors.Is(err, domain.ErrNotFound) {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		a.log.ErrorContext(ctx, "getMe", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	idents, err := a.users.ListIdentities(ctx, uid)
	if err != nil {
		a.log.ErrorContext(ctx, "getMe identities", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, toMeDTO(user, idents))
}

// deleteMe — DELETE /v1/me: необратимое удаление аккаунта со всеми данными.
// Refresh-семьи отзываются до удаления, чтобы гонящийся refresh не выпустил
// пару на уже удалённый аккаунт.
func (a *API) deleteMe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)

	if err := a.auth.svc.RevokeAll(ctx, uid); err != nil {
		a.log.ErrorContext(ctx, "deleteMe revoke", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	err := a.users.DeleteUser(ctx, uid)
	if errors.Is(err, domain.ErrNotFound) {
		w.WriteHeader(http.StatusNoContent) // идемпотентно: аккаунта уже нет
		return
	}
	if err != nil {
		a.log.ErrorContext(ctx, "deleteMe", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// exportMe — GET /v1/me/export: полная выгрузка данных аккаунта (переносимость).
func (a *API) exportMe(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)

	exp, err := a.users.ExportUser(ctx, uid)
	if errors.Is(err, domain.ErrNotFound) {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		a.log.ErrorContext(ctx, "exportMe", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="pulse-export.json"`)
	writeJSON(w, http.StatusOK, toExportDTO(exp))
}

// unlinkIdentity — DELETE /v1/me/identities/{provider}.
func (a *API) unlinkIdentity(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	provider := chi.URLParam(r, "provider")

	err := a.users.UnlinkIdentity(ctx, uid, provider)
	switch {
	case errors.Is(err, domain.ErrLastIdentity):
		writeError(w, http.StatusConflict, "cannot unlink the last sign-in method")
		return
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "identity not found")
		return
	case err != nil:
		a.log.ErrorContext(ctx, "unlinkIdentity", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// linkTelegram — POST /v1/me/identities/telegram: привязка Telegram Mini App
// к ТЕКУЩЕМУ аккаунту. Подпись initData доказывает владение tg-аккаунтом,
// X-User-Id от гейтвея — владение аккаунтом Pulse.
func (a *API) linkTelegram(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)

	var req telegramReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	tu, err := a.auth.svc.VerifyTelegram(req.InitData)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid telegram init data")
		return
	}
	ident, err := a.users.LinkIdentity(ctx, uid, domain.IdentityClaim{
		Provider:    "telegram",
		Subject:     strconv.FormatInt(tu.ID, 10),
		DisplayName: tu.FirstName,
	})
	switch {
	case errors.Is(err, domain.ErrIdentityTaken):
		writeError(w, http.StatusConflict, "this telegram account is linked to another user")
		return
	case errors.Is(err, domain.ErrConflict):
		writeError(w, http.StatusConflict, "another telegram account is already linked")
		return
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, "user not found")
		return
	case err != nil:
		a.log.ErrorContext(ctx, "linkTelegram", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusCreated, toIdentityDTO(ident))
}

// telegramLinkCode — POST /v1/me/telegram/link-code: одноразовый код для
// привязки через бота (`/start <code>`).
func (a *API) telegramLinkCode(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)

	if a.links == nil {
		writeError(w, http.StatusServiceUnavailable, "link codes unavailable")
		return
	}
	code, err := a.links.Create(ctx, uid)
	if err != nil {
		a.log.ErrorContext(ctx, "telegramLinkCode", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"code":      code,
		"expiresIn": int(a.links.TTL().Seconds()),
	})
}
