// Package http — транспортный слой REST API.
//
// API-struct зависит от интерфейсов-портов (ports.go), а не от конкретных
// адаптеров. Конструктор NewAPI принимает их явно — Dependency Injection.
package http

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// API держит зависимости обработчиков (через интерфейсы-порты).
type API struct {
	log     *slog.Logger
	auth    *AuthAPI
	habits  HabitStore
	comps   CompletionStore
	cache   Cache
	idem    Idempotency
	pub     Publisher
	pg      Pinger // для readiness-пробы /readyz
	rds     Pinger // для readiness-пробы /readyz
	streaks StreakReader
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
	streaks StreakReader,
	auth *AuthAPI,
) *API {
	return &API{log: log, habits: habits, comps: comps, cache: cache, idem: idem, pub: pub, pg: pg, rds: rds, streaks: streaks, auth: auth}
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
	r.Get("/.well-known/jwks.json", a.auth.jwks) // публичный JWKS

	// сервис↔сервис: не под withAuth, защищён X-Service-Key внутри хендлера
	r.Post("/internal/auth/exchange", a.auth.exchange)

	// публичные auth-роуты (refresh/logout/telegram — сами себя аутентифицируют)
	r.Route("/v1/auth", func(r chi.Router) {
		r.Post("/refresh", a.auth.refresh)
		r.Post("/logout", a.auth.logout)
		r.Post("/telegram", a.auth.telegram)
	})

	// бизнес-API — за X-User-Id от гейтвея
	r.Route("/v1", func(r chi.Router) {
		r.Use(withAuth)
		r.Get("/habits", a.listHabits)
		r.Post("/habits", a.createHabit)
		r.Post("/completions", a.checkIn)
		r.Delete("/completions", a.uncheck)
	})
	return r
}

const maxBodyBytes = 1 << 20 // 1 MiB — с большим запасом для наших DTO

// decodeJSON читает тело с лимитом размера и строгой схемой.
// Возвращаемую ошибку транслирует writeDecodeError.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() { // в теле должен быть ровно один JSON-документ
		return errors.New("unexpected data after JSON body")
	}
	return nil
}

// writeDecodeError маппит ошибки декодирования в HTTP-статусы.
func writeDecodeError(w http.ResponseWriter, err error) {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		writeError(w, http.StatusRequestEntityTooLarge, "body too large")
		return
	}
	writeError(w, http.StatusBadRequest, "invalid json")
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
