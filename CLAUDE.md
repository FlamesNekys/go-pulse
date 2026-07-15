# CLAUDE.md — Pulse Go Backend (канон habits/completions/streak)

> Файл-резидент для быстрой ориентации в проекте. Всё, что нужно для повседневной работы — здесь.
> Глубокие разборы и рецепты — в Obsidian-vault `Pulse Go Backend/` (заметки `G00–Gxx`).
> Версии и API — **по докам/`go.mod`/websearch, не по памяти**.

---

## TL;DR

**pulse-go** (`github.com/FlamesNekys/pulse-backend`) — **канонический** Go-бэкенд Pulse: единственный источник истины по `habits` / `completions` / `streak` / `categories` / `share` и **единственный эмитент JWT** (RS256, приватный ключ живёт только здесь). Nuxt-фронт (`/Users/flamesnekkys/WebstormProjects/pulse`) — тонкий BFF-сателлит; D1/KV — сателлит-хранилище.

**Три сервиса из одного модуля** (`cmd/*`): `pulse-api` (REST на chi + OpenAPI), `pulse-notifier` (Kafka-консьюмер, fan-out уведомлений), `pulse-bot` (telebot.v3). Данные: PostgreSQL (pgx/GORM-теги → миграции Atlas), Redis (cache-aside, идемпотентность, стрики), Kafka (`pulse.completions.v1`). Наблюдаемость: `log/slog` + Prometheus + OpenTelemetry.

**Граница доступа:** снаружи открыт только **KrakenD-гейтвей на `:8090`** (`gateway/krakend.json`). Он валидирует RS256-JWT против `/.well-known/jwks.json`, прокидывает `sub → X-User-Id` и проксирует на `pulse-api:8080` (у которого в проде **нет** публичного порта — только `expose`). Бизнес-хендлеры доверяют `X-User-Id` от гейтвея; сами токены не разбирают.

```
Nuxt PWA / Telegram Mini ──▶ KrakenD :8090 (RS256 validate, sub→X-User-Id) ──▶ pulse-api :8080 ──▶ PG / Redis / Kafka
                                     ▲ jwk_url                                         │
                                     └───── /.well-known/jwks.json ────────────────────┘
```

---

## Стек и версии (из `go.mod` — проверять там, не по памяти)

- **Go `1.26.4`** (toolchain), модуль `github.com/FlamesNekys/pulse-backend`.
- HTTP-роутинг: **chi `v5.3.0`** (`github.com/go-chi/chi/v5`) — ручное дерево маршрутов (`internal/transport/http/router.go`).
- JWT-эмиссия: **`github.com/golang-jwt/jwt/v5 v5.3.0`** (RS256). JOSE — `go-jose/go-jose/v4 v4.1.4` (транзитивно).
- PostgreSQL: **pgx `v5.10.0`** (пул, параметризованные запросы) + **GORM `v1.31.1`** (`gorm.io/driver/postgres v1.6.0`) — GORM-теги в `internal/store/postgres/atlas_models.go` служат источником для `atlas migrate diff`. Миграции — **Atlas** (`ariga.io/atlas-provider-gorm v0.6.1`).
- Redis: **`github.com/redis/go-redis/v9 v9.20.1`**.
- Kafka: **`github.com/segmentio/kafka-go v0.4.51`**.
- OpenAPI-кодоген: **`github.com/oapi-codegen/runtime v1.4.2`** (типы + chi-server → `internal/transport/http/apigen/api.gen.go`).
- Telegram: **`gopkg.in/telebot.v3 v3.3.8`**.
- Observability: **OpenTelemetry `v1.44.0`** (`otel`, `sdk`, `otlptracehttp`, `otelhttp v0.69.0`) + **Prometheus `client_golang v1.23.2`**.
- Тесты: **testify `v1.11.1`**, **testcontainers-go `v0.43.0`** (postgres/redis модули) — интеграционные тесты под build-tag `integration`.
- UUID: `github.com/google/uuid v1.6.0`.
- Гейтвей: **KrakenD CE `2.13.7`** (docker-образ `krakend:2.13.7`, `docker-compose.yml`). Проверено по докам KrakenD (latest CE = 2.13.7).

> При добавлении/обновлении зависимости — версию бери из актуального `go.mod`/`pkg.go.dev`/официальных доков, **не из головы**. Любая цифра версии в этом файле должна совпадать с `go.mod`.

---

## Архитектура (инварианты — не нарушать)

- **Гексагон + DI.** Транспорт (`internal/transport/http`) зависит от **интерфейсов-портов** (`ports.go`: `HabitStore`, `CompletionStore`, `Cache`, `Idempotency`, `Publisher`, `StreakReader`, `CategoryStore`, `ShareStore`, `Pinger`), а не от конкретных адаптеров. `NewAPI(...)` в `cmd/api/main.go` получает реализации явно — никаких глобальных синглтонов. Реализации портов: `internal/store/postgres`, `internal/store/rediscache`, `internal/store/memory`, `internal/events`.
- **Go — канон.** Habits/completions/streak/categories/share и их бизнес-правила определяются здесь (`internal/domain`, `internal/streak`). Фронт/BFF не пересчитывает стрик и не «знает» правила — читает из Go.
- **RS256-эмиссия только в Go.** Приватный ключ (`private.pem` / `PULSE_AUTH_PRIVATE_KEY`, PKCS#8 PEM) существует **только** в `pulse-api`. `internal/auth` (`keys.go`, `tokens.go`, `service.go`) — единственное место выпуска/ротации JWT и refresh. Публичный JWKS отдаётся на `/.well-known/jwks.json` (`KeySet.JWKS()` → RFC 7517), его читает KrakenD. `kid` по умолчанию `pulse-rs256-1` — должен совпадать в токене, JWKS и `PULSE_AUTH_KID`.
- **BFF тонкий, D1 — сателлит.** Nitro хранит токены в sealed httpOnly-cookie и добавляет `Bearer` на сервере; канон данных — Go. Флаг-strangler источника данных на стороне фронта: **`NUXT_PULSE_API_SOURCE=local|dual|go`**.
- **Offline-first контракт.** Чек-ин идемпотентен по `clientId` (заголовок/поле + Redis-дедуп `internal/store/rediscache/idempotency.go`); дата — `localDate` в TZ устройства (сервер её не переинтерпретирует). Стрик считается в Go и кешируется в Redis (`rediscache/streak.go`).
- **Публичная/приватная граница.** Приватные бизнес-роуты — под `withAuth` (за `X-User-Id`) и за `auth/validator` на гейтвее. Публичное чтение шаринга (`ShareStore.GetByID` по неугадываемому 256-битному `shareID`) — **без** `auth/validator` и **без** утечки `userID`/приватных полей. `share.go` домен уже есть; публичный роут добавляется отдельно (см. G31/G34).
- **Chi-роутинг — вручную.** Дерево маршрутов пишется руками в `router.go` под спеку `api/openapi.yaml`. Middleware-порядок: `withRequestID → Recoverer → withMetrics → withRequestLog`, бизнес-группа `/v1` дополнительно под `withAuth`.
- **`internal/transport/http/apigen/api.gen.go` — кодоген, руками не трогать.** Генерится из `api/openapi.yaml` (`make generate`). Правки — в спеке, затем регенерация.
- **Порты:** `pulse-api` HTTP `:8080` (внутренний), admin/pprof/metrics `:6060` (внутренний), KrakenD `:8090` (единственный внешний). В проде у `pulse-api` только `expose: ["8080"]`, публичного `ports:` нет.

---

## Главные правила (senior; читать перед каждой задачей)

**Любой изменяемый/новый код проходишь этим чек-листом сам — до того, как отдать. Это не опция.**

1. **Самопроверка корректности.** Прогони глазами ВСЕ ИЗМЕНЕНИЯ на: логические несоответствия и необработанные ветки; **уязвимости** (инъекции, обход авторизации, утечка приватных данных за public-границу); **утечки** (goroutine без завершения, незакрытые соединения/`rows`/тела ответов, «висящие» контексты); **производительность** (N+1 в pgx, неверные размеры пула, лишние аллокации в горячем пути); **гонки** — новый конкурентный код обязан пройти `go test ./... -race`.
2. **Эдж-кейсы и фоллбэки.** Пустые/nil-входы, дубли (идемпотентность), просроченные/битые токены, недоступные Redis/Kafka/PG, отменённый `context`. Для каждого — осознанное поведение (ошибка, ретрай, деградация), а не паника.
3. **Версии и API — по докам/websearch/`go.mod`, не по памяти.** Сигнатуры библиотек (chi, pgx, go-redis, kafka-go, jwt/v5, otel, KrakenD-конфиг/плагины) сверяй с актуальной версией. Плагинный контракт KrakenD (`HandlerRegisterer`/`ClientRegisterer`/`ModifierRegisterer`) — **копируй реальные сигнатуры**, не выдумывай.
4. **Идиоматичный Go.** Контекст пробрасывается первым аргументом и реально отменяется; ошибки — `errors.Is/As` + обёртки `%w` (`fmt.Errorf("...: %w", err)`), доменные ошибки в `internal/domain/errors.go`; без naked-return в нетривиальных функциях; `defer` для освобождения ресурсов (`rows.Close`, `pub.Close`, `Shutdown`); таблично-параметризованные тесты (`t.Run`); fail-fast конфигурации (`config.validateProd`).
5. **Security.** Приватный RS256-ключ — только через секрет/файл, никогда в логах/репозитории (`private.pem` в `.gitignore`). Секреты (`PULSE_JWT_SECRET`, `PULSE_AUTH_SERVICE_KEY`, DSN с паролем, bot-token) не логировать. Все SQL — параметризованные (pgx `$1`), никакой конкатенации. Валидируй вход (`decodeJSON` c `DisallowUnknownFields` + `MaxBytesReader`). Держи public/private-границу: публичные роуты не отдают приватные поля и не принимают `X-User-Id` как доверенный без гейтвея.
6. **Observability.** Новый путь — под метрики/трейс (`withMetrics`, `otelhttp`), значимые события — через `slog` со структурными полями (ошибка под ключом `err`), без «голого» `fmt.Println`.
7. **Без god-пакетов.** Пакет = одна ответственность. Транспорт не лезет в SQL, домен не знает про HTTP/JSON-теги на wire, стор не формирует HTTP-статусы. Файл раздулся — декомпозируй, а не расширяй.
8. **Комментарии — только про логику кода («почему так»), на русском, кратко.** Запрещены рабочие пометки: маркеры аудита/итераций (`v6`, `R2-015`, `F-2`), ссылки на план/спеку/тикеты (`§4.3`, `A24P-...`), история изменений («раньше было»). Детектор: цифра/код в комментарии, не описывающие текущее поведение, — повод переписать. Образец плотности — существующие файлы (`internal/config/config.go`, `internal/auth/keys.go`).
9. **Без emoji** в коде и сообщениях, если пользователь не попросил явно.

---

## Структура проекта (high-level)

```text
cmd/
├── api/         # pulse-api: HTTP REST за гейтвеем (DI-wiring в main.go)
├── notifier/    # pulse-notifier: Kafka-консьюмер, уведомления
├── bot/         # pulse-bot: telebot.v3
├── genjwks/     # генерация RS256 private.pem + gateway/jwk.json (JWKS)
├── gentoken/    # dev-генератор тестового access-JWT
└── atlasloader/ # loader GORM-моделей для Atlas
internal/
├── domain/      # сущности и инварианты: habit, completion, user, category, share, events, errors
├── transport/http/  # chi-роутер, хендлеры, DTO, middleware, ports.go (интерфейсы), apigen/ (кодоген!)
├── store/postgres/  # pgx-репозитории + GORM-модели (atlas_models.go)
├── store/rediscache/# cache-aside, идемпотентность, стрики
├── store/memory/    # in-memory реализации портов (тесты/локально)
├── auth/        # RS256-эмитент: keys, tokens, service, telegram initData
├── streak/      # доменный расчёт стрика
├── events/      # Kafka producer + доменные события
├── notifier/    # логика fan-out
├── telegram/    # bot-логика
├── config/      # загрузка ENV в struct (fail-fast в проде)
├── logger/      # slog
└── observability/   # OpenTelemetry tracer
api/openapi.yaml # spec-first источник для apigen
gateway/         # krakend.json (единый конфиг) + jwk.json (публичный JWKS)
migrations/      # версионные SQL-миграции Atlas + atlas.sum
atlas.hcl        # env local для Atlas
```

---

## Команды (Makefile)

| Команда | Что делает |
| --- | --- |
| `make ci` | Полный набор как в CI: `gofmt -l` (пусто) → `go vet` → `golangci-lint run` → `go test ./... -race -count=1` |
| `make test` | Юнит-тесты с `-race` |
| `make test-int` | Интеграционные тесты (`-tags=integration`, нужен запущенный Docker/testcontainers) |
| `make lint` | `go vet` + `golangci-lint run` |
| `make run-api` | Локальный запуск `pulse-api` (`go run ./cmd/api`) |
| `make generate` | OpenAPI → Go (`oapi-codegen`, типы + chi-server → `apigen/api.gen.go`) |
| `make migrate-diff NAME=<name>` | Сгенерировать миграцию из GORM-моделей (Atlas) |
| `make migrate-apply` | Применить миграции к `$PULSE_PG_DSN` |
| `make migrate-status` | Статус миграций |
| `make up` / `make down` | `docker compose up --build` / `down -v` |
| `docker compose up -d --build` | Поднять инфраструктуру в фоне |
| `make gw-gen` | Регенерация гейтвей-конфига из `api/openapi.yaml` (gwgen → `krakend.generated.json` → `cp krakend.json` → configmap). Единственный способ менять роуты гейтвея. |
| `docker compose up -d --build --force-recreate krakend` | **После `make gw-gen`** — KrakenD читает конфиг один раз при старте |

> Песочница ассистента **без go/docker** — сборку, `make ci`, миграции и интеграционные тесты прогоняет пользователь. Ассистент проверяет статически (чтение кода, сверка версий, компиляционная правдоподобность Go).

CI (`.github/workflows/ci.yml`): три джобы — `lint` (gofmt/vet/**govulncheck**/golangci-lint `v2.12.2` через action `@v7`), `test` (unit `-race` + integration), `build` (docker build матрицей `api|notifier|bot`). Go `1.26.x`.

---

## Что НЕ ломать

- **`internal/transport/http/apigen/api.gen.go`** — автоген из `api/openapi.yaml`. Правки только в спеке + `make generate`.
- **RS256-эмиссия — исключительно в `pulse-api`** (`internal/auth`). Ни BFF, ни бот, ни другой сервис не выпускают JWT. `kid` синхронизирован: токен ↔ `gateway/jwk.json` ↔ `PULSE_AUTH_KID`.
- **Публичный share-роут — БЕЗ `auth/validator`** на гейтвее и без утечки приватных полей/`userID`. Остальные `/api/v1/*` — всегда с `auth/validator` (RS256) и `propagate_claims: [["sub","X-User-Id"]]`.
- **Гейтвей-конфиг генерится из `api/openapi.yaml` — руками НЕ править.** `gateway/krakend.generated.json`, `gateway/krakend.json` (его `cp`-копия) и `deploy/k8s/krakend-configmap.yaml` — АРТЕФАКТЫ `cmd/gwgen`: спека первична (`make gw-gen` → gwgen читает `api/openapi.yaml` → пишет конфиг → копирует в `krakend.json` → генерит configmap; в CI/`gw-gen` стоит `git diff --exit-code`-гард). Новый роут гейтвея = новая операция в спеке + расширения: `x-krakend-audience` (`public` — без validator / `private` — под RS256), `x-krakend-ratelimit-ip` (лимит по IP) / `x-krakend-ratelimit-user` (лимит на юзера, strategy=header по `X-User-Id` — точнее за общим NAT; на эндпоинт действует что-то одно, user приоритетнее), `x-krakend-input-headers` (доп. заголовки). `Content-Type` для POST public-роутов gwgen добавляет сам — вручную не дублировать. После правки спеки: `make gw-gen` (для k8s — `make gw-k8s`, он ещё регенерит `deploy/k8s/krakend-configmap.yaml`), затем — т.к. **KrakenD читает конфиг один раз при старте** и reloader-а в манифесте нет — перечитать конфиг. Compose: `docker compose up -d --build --force-recreate krakend`. K8s (kind, кластер и ns `pulse`): применять оверлей через `kubectl kustomize deploy/k8s/local --load-restrictor LoadRestrictionsNone | kubectl apply -f -` (оверлей ссылается на `../namespace.yaml` вне своей папки; `kubectl apply -k` флаг `--load-restrictor` НЕ принимает), затем `kubectl -n pulse rollout restart deployment/krakend`. Смена кода сервисов (api/bot): пересобрать образ, **загрузить в ноду** (`kind load docker-image pulse-api:local pulse-bot:local --name pulse` — имя кластера обязательно, иначе `no nodes found for cluster "kind"`) и только потом rollout restart — `docker build` сам в кластер kind не попадает, иначе под поднимется на старом образе. Ручная правка `krakend.json`/`krakend.generated.json`/configmap — ошибка ревью (её затрёт регенерация и уронит `git diff`-гард). FC-шаблоны `config/krakend/*` — отдельный dev-`check` (`make krakend-check`), НЕ источник деплоя; новые роуты туда руками тоже не вносим.
- `disable_jwk_security: true` для локального `jwk_url` по HTTP — обязателен, иначе 401 на каждый запрос (KrakenD требует HTTPS для JWK без этого флага).
- **`private.pem`** — секрет, в `.gitignore`, не коммитить, не логировать. `gateway/jwk.json` (публичный) — коммитить можно.
- **Миграции — версионные (Atlas), не `AutoMigrate`.** GORM-теги — только источник для `migrate diff`; схему меняет применённая миграция.
- **`X-User-Id` доверяется только от гейтвея.** Прямой доступ к `pulse-api` в проде закрыт (нет публичного порта). Не добавляй публичный `ports:` к `pulse-api`.
- **Telegram-бот (`cmd/bot`, `internal/telegram`).** «Сегодня» бот считает в TZ юзера (`domain.UserPrefs`, канон — Postgres `users.timezone/nudge_hour/quiet_from/quiet_to`, форматы 1:1 с веб-D1: IANA-зона, тихие часы `"HH:MM"`); фоллбэк `Etc/UTC`. Пинок/дайджест — тик-планировщик (`scheduler.go`) с per-user локальным временем, тихими часами и Redis-дедупом (`Cache.Once` SETNX) — **не** через Kafka-notifier (тот для server-emitted `NotificationRequested`), не дублировать доставку. Webhook Telegram бьёт **напрямую в бот через Ingress `/tg/webhook`, НЕ через KrakenD/`/api`** (значит НЕ трогать `openapi.yaml`/gwgen ради него); аутентичность — `secret_token` (constant-time, 403), TLS терминирует ingress. ENV-гейт: `PULSE_TG_WEBHOOK_URL` пуст => long polling (dev). Схему меняет Atlas-миграция из GORM-тегов `userModel` (не AutoMigrate); при невозможности `migrate diff` (нет docker) — ручная миграция + `atlas migrate hash`. `time/tzdata` встроен в бинарь бота (LoadLocation в distroless).

---

## Как подходить к задачам

1. **Сначала открыть релевантный G-doc** в vault `Pulse Go Backend/` (индекс — `G00 — Master MOC`). Гейтвей: `G10` (базовый KrakenD) → `G32` (flexible-config: templates/partials/settings) → `G33` (Go-плагины) → `G34` (OpenAPI-пайплайн генерации). Безопасность/RS256: `G21`. Auth-эмитент: `G28`. Wire-контракт/эндпоинты: `G29`/`G30`. Шаринг: `G31`.
2. **Версии/сигнатуры — по докам**, не по памяти. Для KrakenD-конфига и плагинов — сверяй с реальными версиями и (для плагинов) с реальным контрактом.
3. **Границы слоёв.** Меняешь стор — не тащи туда HTTP. Меняешь транспорт — не пиши SQL. Порт добавил в `ports.go` — реализуй во всех нужных адаптерах (включая `memory` для тестов).
4. **Перед сдачей** — прогони чек-лист «Главные правила». Ассистент не запускает `make ci` (нет тулчейна) — пользователь запускает; поэтому код должен быть компиляционно-правдоподобным и идиоматичным сразу.
5. **Не уверен — не выдумывай.** Спроси/сверься с докой. Выдумывание сигнатур/версий/поведения — запрещено.

---

> Личные преференции конкретного разработчика (тон обращения, имя, привычки) — в `~/.claude/CLAUDE.md`. Этот файл проектный, общий, философски согласован с фронтовым `pulse/CLAUDE.md`.
