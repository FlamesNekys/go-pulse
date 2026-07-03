package http

import (
	"errors"
	"net/http"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
)

func (a *API) listCategories(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cs, err := a.cats.List(ctx, userID(ctx))
	if err != nil {
		a.log.ErrorContext(ctx, "listCategories", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	out := make([]categoryDTO, 0, len(cs))
	for _, c := range cs {
		out = append(out, categoryDTO{ID: c.ID, Name: c.Name, Color: c.Color, Position: c.Position})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) createCategory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	var req struct {
		Name     string `json:"name"`
		Color    string `json:"color"`
		Position int    `json:"position"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.Name == "" {
		writeError(w, http.StatusUnprocessableEntity, "name required")
		return
	}
	now := time.Now().UTC()
	c := domain.Category{ID: uuid.NewString(), UserID: uid, Name: req.Name, Color: req.Color,
		Position: req.Position, CreatedAt: now, UpdatedAt: now}
	if err := a.cats.Create(ctx, c); err != nil {
		a.log.ErrorContext(ctx, "createCategory", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusCreated, categoryDTO{ID: c.ID, Name: c.Name, Color: c.Color, Position: c.Position})
}

func (a *API) updateCategory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	id := chi.URLParam(r, "id")
	var req struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	c, err := a.cats.Update(ctx, uid, id, req.Name, req.Color)
	if errors.Is(err, domain.ErrNotFound) {
		writeError(w, http.StatusNotFound, "category not found")
		return
	}
	if err != nil {
		a.log.ErrorContext(ctx, "updateCategory", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	writeJSON(w, http.StatusOK, categoryDTO{ID: c.ID, Name: c.Name, Color: c.Color, Position: c.Position})
}

func (a *API) deleteCategory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	uid := userID(ctx)
	id := chi.URLParam(r, "id")
	if err := a.cats.Delete(ctx, uid, id); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			writeError(w, http.StatusNotFound, "category not found")
			return
		}
		a.log.ErrorContext(ctx, "deleteCategory", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
