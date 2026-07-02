// Package http — транспортный слой REST API.
//
// API-struct зависит от интерфейсов-портов (ports.go), а не от конкретных
// адаптеров. Конструктор NewAPI принимает их явно — Dependency Injection.
package http

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// API держит зависимости обработчиков (через интерфейсы-порты).
type API struct {
	log    *slog.Logger
	habits HabitStore
	comps  CompletionStore
	cache  Cache
	idem   Idempotency
	pub    Publisher
	pg     Pinger // для readiness-пробы /readyz
	rds    Pinger // для readiness-пробы /readyz
}

// NewAPI — конструктор с явными зависимостями (любые реализации портов).
func NewAPI(
	log *slog.Logger,
	habits HabitStore,
	comps CompletionStore,
	cache Cache,
	idem Idempotency,
	pub Publisher,
	pg Pinger,
	rds Pinger,
) *API {
	return &API{log: log, habits: habits, comps: comps, cache: cache, idem: idem, pub: pub, pg: pg, rds: rds}
}

// Router собирает дерево маршрутов под OpenAPI-спеку api/openapi.yaml.
func (a *API) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(withRequestID)
	r.Use(middleware.Recoverer) // паника -> 500, а не падение процесса
	r.Use(withMetrics)
	r.Use(withRequestLog(a.log))

	r.Get("/healthz", a.health) // liveness (без авторизации)
	r.Get("/readyz", a.ready)

	r.Route("/v1", func(r chi.Router) {
		r.Use(withAuth)
		r.Get("/habits", a.listHabits)
		r.Post("/habits", a.createHabit)
		r.Post("/completions", a.checkIn)
		r.Delete("/completions", a.uncheck)
	})
	return r
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
