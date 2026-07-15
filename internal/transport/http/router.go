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

	"github.com/FlamesNekys/pulse-backend/internal/auth"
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
	cats    CategoryStore
	shares  ShareStore
	users   UserStore
	links   *auth.LinkCodes  // одноразовые коды привязки бота (nil → 503 на роуте)
	logins  *auth.LoginCodes // одноразовые login-коды deep-link-входа (nil → 503)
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
	authAPI *AuthAPI,
	cats CategoryStore,
	shares ShareStore,
	users UserStore,
	links *auth.LinkCodes,
	logins *auth.LoginCodes,
) *API {
	return &API{log: log, habits: habits, comps: comps, cache: cache, idem: idem,
		pub: pub, pg: pg, rds: rds, streaks: streaks, auth: authAPI, cats: cats,
		shares: shares, users: users, links: links, logins: logins}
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
	r.Get("/public/share/{shareId}", a.publicShare)

	// сервис↔сервис: не под withAuth, защищён X-Service-Key внутри хендлеров
	r.Post("/internal/auth/exchange", a.auth.exchange)
	r.Post("/internal/auth/link", a.auth.link)
	r.Post("/internal/auth/merge-preview", a.mergePreview)
	r.Post("/internal/auth/merge", a.merge)

	// публичные auth-роуты (refresh/logout/telegram — сами себя аутентифицируют)
	r.Route("/v1/auth", func(r chi.Router) {
		r.Post("/refresh", a.auth.refresh)
		r.Post("/logout", a.auth.logout)
		r.Post("/telegram", a.auth.telegram)
		r.Post("/telegram/widget", a.auth.telegramWidget)
		r.Post("/telegram/login/start", a.telegramLoginStart)
		r.Post("/telegram/login/poll", a.telegramLoginPoll)
	})

	// бизнес-API — за X-User-Id от гейтвея
	r.Route("/v1", func(r chi.Router) {
		r.Use(withAuth)

		r.Route("/habits", func(r chi.Router) {
			r.Get("/", a.listHabits)
			r.Post("/", a.createHabit)
			r.Put("/reorder", a.reorderHabits)
			r.Route("/{id}", func(r chi.Router) {
				r.Patch("/", a.patchHabit)
				r.Delete("/", a.deleteHabit)
				r.Post("/archive", a.archiveHabit)
				r.Post("/restore", a.restoreHabit)
				r.Get("/streak", a.habitStreak)
				r.Post("/share", a.createShare)
				r.Delete("/share", a.deleteShare)
			})
		})

		r.Route("/me", func(r chi.Router) {
			r.Get("/", a.getMe)
			r.Delete("/", a.deleteMe)
			r.Get("/export", a.exportMe)
			r.Post("/identities/telegram", a.linkTelegram)
			r.Delete("/identities/{provider}", a.unlinkIdentity)
			r.Post("/telegram/link-code", a.telegramLinkCode)
		})

		r.Route("/completions", func(r chi.Router) {
			r.Get("/", a.listCompletions)
			r.Post("/", a.checkIn)
			r.Delete("/", a.uncheck)
			r.Post("/batch", a.batchCheckIn)
		})

		r.Route("/categories", func(r chi.Router) {
			r.Get("/", a.listCategories)
			r.Post("/", a.createCategory)
			r.Patch("/{id}", a.updateCategory)
			r.Delete("/{id}", a.deleteCategory)
		})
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

// writeCode отдаёт машиночитаемый код ошибки ({"code":"..."}) — для флоу,
// где клиент (BFF) ветвится по значению, а не по человекочитаемому тексту
// (link-конфликт → merge-флоу: identity_taken / provider_conflict / same_account).
func writeCode(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"code": code})
}
