package http

import (
	"errors"
	"net/http"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// Слияние аккаунтов при link-конфликте: (provider, subject) уже принадлежит
// ДРУГОМУ аккаунту (ErrIdentityTaken на /internal/auth/link). Оба роута —
// сервис↔сервис под X-Service-Key (гейтвей их лишь проксирует, audience public).

const (
	directionIntoCurrent = "into_current" // survivor = текущий, source = другой
	directionIntoOther   = "into_other"   // survivor = другой, source = текущий
)

type mergePreviewReq struct {
	UserID   string `json:"userId"`
	Provider string `json:"provider"`
	Subject  string `json:"subject"`
}

type mergeReq struct {
	UserID    string `json:"userId"`
	Provider  string `json:"provider"`
	Subject   string `json:"subject"`
	Direction string `json:"direction"`
}

type accountSummaryDTO struct {
	ID              string    `json:"id"`
	Email           string    `json:"email,omitempty"`
	DisplayName     string    `json:"displayName,omitempty"`
	Providers       []string  `json:"providers"`
	HabitCount      int       `json:"habitCount"`
	CompletionCount int       `json:"completionCount"`
	CreatedAt       time.Time `json:"createdAt"`
}

func toAccountSummaryDTO(s domain.AccountSummary) accountSummaryDTO {
	providers := s.Providers
	if providers == nil {
		providers = []string{}
	}
	return accountSummaryDTO{
		ID: s.ID, Email: s.Email, DisplayName: s.DisplayName, Providers: providers,
		HabitCount: s.HabitCount, CompletionCount: s.CompletionCount, CreatedAt: s.CreatedAt,
	}
}

type mergePreviewDTO struct {
	Current accountSummaryDTO `json:"current"`
	Other   accountSummaryDTO `json:"other"`
}

type mergeSurvivorDTO struct {
	ID          string        `json:"id"`
	Email       string        `json:"email,omitempty"`
	DisplayName string        `json:"displayName,omitempty"`
	Identities  []identityDTO `json:"identities"`
}

type mergeResultDTO struct {
	SurvivorUserID string           `json:"survivorUserId"`
	Survivor       mergeSurvivorDTO `json:"survivor"`
}

func toIdentityDTOs(idents []domain.Identity) []identityDTO {
	out := make([]identityDTO, 0, len(idents))
	for _, i := range idents {
		out = append(out, toIdentityDTO(i))
	}
	return out
}

// mergePreview — POST /internal/auth/merge-preview: резолвит владельца
// (provider, subject) = «другой» аккаунт и отдаёт сводки обоих для модалки.
func (a *API) mergePreview(w http.ResponseWriter, r *http.Request) {
	if !validServiceKey(r.Header.Get("X-Service-Key"), a.auth.serviceKey) {
		writeError(w, http.StatusUnauthorized, "bad service key")
		return
	}
	var req mergePreviewReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.UserID == "" || req.Provider == "" || req.Subject == "" {
		writeError(w, http.StatusUnprocessableEntity, "userId, provider and subject required")
		return
	}

	// Резолвим по тем же нормализованным (provider, subject), что записал
	// LinkIdentity, — иначе email/пробельные субъекты дают ложный identity_not_found.
	claim := domain.IdentityClaim{Provider: req.Provider, Subject: req.Subject}.Normalize()
	otherID, err := a.users.FindUserIDByIdentity(r.Context(), claim.Provider, claim.Subject)
	if errors.Is(err, domain.ErrNotFound) {
		writeCode(w, http.StatusNotFound, "identity_not_found")
		return
	}
	if err != nil {
		a.log.ErrorContext(r.Context(), "mergePreview resolve", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if otherID == req.UserID {
		writeCode(w, http.StatusConflict, "same_account")
		return
	}

	current, err := a.users.AccountSummary(r.Context(), req.UserID)
	if errors.Is(err, domain.ErrNotFound) {
		writeCode(w, http.StatusNotFound, "current_not_found")
		return
	}
	if err != nil {
		a.log.ErrorContext(r.Context(), "mergePreview current", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	other, err := a.users.AccountSummary(r.Context(), otherID)
	if errors.Is(err, domain.ErrNotFound) {
		writeCode(w, http.StatusNotFound, "identity_not_found")
		return
	}
	if err != nil {
		a.log.ErrorContext(r.Context(), "mergePreview other", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	writeJSON(w, http.StatusOK, mergePreviewDTO{
		Current: toAccountSummaryDTO(current),
		Other:   toAccountSummaryDTO(other),
	})
}

// merge — POST /internal/auth/merge: сливает аккаунты по выбранному направлению.
// (provider, subject) резолвит «другой»; direction задаёт survivor/source.
func (a *API) merge(w http.ResponseWriter, r *http.Request) {
	if !validServiceKey(r.Header.Get("X-Service-Key"), a.auth.serviceKey) {
		writeError(w, http.StatusUnauthorized, "bad service key")
		return
	}
	var req mergeReq
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.UserID == "" || req.Provider == "" || req.Subject == "" {
		writeError(w, http.StatusUnprocessableEntity, "userId, provider and subject required")
		return
	}
	if req.Direction != directionIntoCurrent && req.Direction != directionIntoOther {
		writeError(w, http.StatusUnprocessableEntity, "direction must be into_current or into_other")
		return
	}

	// Та же нормализация, что в LinkIdentity/mergePreview (см. коммент выше).
	claim := domain.IdentityClaim{Provider: req.Provider, Subject: req.Subject}.Normalize()
	otherID, err := a.users.FindUserIDByIdentity(r.Context(), claim.Provider, claim.Subject)
	if errors.Is(err, domain.ErrNotFound) {
		writeCode(w, http.StatusNotFound, "identity_not_found")
		return
	}
	if err != nil {
		a.log.ErrorContext(r.Context(), "merge resolve", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if otherID == req.UserID {
		writeCode(w, http.StatusConflict, "same_account")
		return
	}

	survivorID, sourceID := req.UserID, otherID
	if req.Direction == directionIntoOther {
		survivorID, sourceID = otherID, req.UserID
	}

	res, err := a.users.MergeAccounts(r.Context(), survivorID, sourceID)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		// source (или survivor) уже отсутствует — повтор после успешного слияния.
		writeCode(w, http.StatusNotFound, "source_not_found")
		return
	case errors.Is(err, domain.ErrValidation):
		writeError(w, http.StatusUnprocessableEntity, "invalid merge request")
		return
	case err != nil:
		a.log.ErrorContext(r.Context(), "merge", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}

	// Инвалидация кэшей: фид обоих (survivor увидит слитые привычки, осиротевший
	// фид source очищается) + стрик-кэш перенесённых привычек (лениво пересчитаются).
	_ = a.cache.Del(r.Context(), "feed:habits:"+survivorID, "feed:habits:"+sourceID)
	if err := a.streaks.Invalidate(r.Context(), res.MovedHabitIDs...); err != nil {
		a.log.WarnContext(r.Context(), "merge streak invalidate", "err", err)
	}

	writeJSON(w, http.StatusOK, mergeResultDTO{
		SurvivorUserID: res.Survivor.ID,
		Survivor: mergeSurvivorDTO{
			ID:          res.Survivor.ID,
			Email:       res.Survivor.Email,
			DisplayName: res.Survivor.DisplayName,
			Identities:  toIdentityDTOs(res.Identities),
		},
	})
}
