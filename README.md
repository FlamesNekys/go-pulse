# Pulse backend

Go backend of [Pulse](https://app.pulsesolutions.app/), an offline-first habit tracker (web PWA, Telegram Mini App, Telegram bot). It is the source of truth for habits, check-ins, streaks and authentication.

## Architecture

```text
Nuxt PWA / Telegram Mini App
        |
        v
KrakenD gateway  (RS256 validation against JWKS, sub -> X-User-Id, rate limits)
        |
        v
pulse-api  ---->  PostgreSQL, Redis
        |
        v  Kafka (check-in events)
pulse-notifier  ---->  Web Push, Telegram
pulse-bot       ---->  Telegram Bot API
```

Three services are built from one module:

| Service | Role |
|---|---|
| `cmd/api` | REST API on chi, generated from a spec-first OpenAPI 3 contract (`api/openapi.yaml`) |
| `cmd/notifier` | Kafka consumer: streak recalculation and notification fan-out with retries and a dead-letter topic |
| `cmd/bot` | Telegram bot: one-tap check-ins, digests, reminders in the user's time zone |

Supporting tools: `cmd/gwgen` generates the KrakenD config from the OpenAPI spec, `cmd/genjwks` produces the signing key and JWKS, `cmd/atlasloader` feeds GORM models to Atlas for versioned migrations.

## Design

- Hexagonal layout: `internal/domain` holds the model, `internal/store` the PostgreSQL, Redis and in-memory adapters, `internal/transport` the HTTP layer.
- Auth: RS256 access tokens with key rotation (`kid`) and a JWKS endpoint, opaque refresh tokens stored as hashes, OAuth 2.0 (GitHub, Google), Telegram sign-in with constant-time HMAC verification, cross-provider account merge.
- Delivery guarantees: check-ins are deduplicated by client id in Redis, Kafka messages are keyed per user, consumers retry with backoff and park poison messages in a dead-letter topic.
- Observability: Prometheus metrics, OpenTelemetry traces (OTLP), structured logs with `slog`, pprof on an admin port; Grafana, Tempo and Loki configs in `deploy/observability`.
- Deployment: Docker Compose for development and single-host production (Caddy for TLS, scheduled PostgreSQL backups), Kubernetes manifests with HPA, PodDisruptionBudget, Ingress and a Kustomize overlay in `deploy/k8s`.

## Stack

Go, chi, pgx, GORM, Atlas, PostgreSQL, Redis, Apache Kafka, KrakenD, oapi-codegen, golang-jwt, telebot, OpenTelemetry, Prometheus, testcontainers.

## Run locally

Generate a signing key, then start the stack (PostgreSQL, Redis, Kafka, migrations, three services, gateway):

```bash
make genjwks
```

```bash
make up
```

## Checks

The same set runs in CI: gofmt, go vet, govulncheck, golangci-lint, unit tests with the race detector, integration tests on testcontainers, Docker builds per service.

```bash
make ci
```

```bash
make test-int
```
