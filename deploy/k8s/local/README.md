# Локальный запуск контура Pulse (docker-compose и Kubernetes)

Два пути проверить, что весь контур поднимается и работает:

- **Path A — docker-compose** — быстрый sanity-прогон в одну команду.
- **Path B — локальный Kubernetes (kind)** — прогнать реальные k8s-манифесты.

Оба собирают образы из текущего рабочего дерева, поэтому включают все свежие
правки Go (identities/линковка, идемпотентность create). Миграция identities
применяется автоматически.

---

## 0. Если `docker`-сборка виснет на `TLS handshake timeout`

Это не код, а сеть до Docker Hub (`registry-1.docker.io`). Проверь:

```bash
docker pull hello-world          # если и это виснет — сеть/VPN/DNS/прокси
```

Что помогает: перезапуск Docker Desktop; VPN off; DNS `["8.8.8.8","1.1.1.1"]`
в Docker Desktop → Settings → Docker Engine (Apply & Restart); прокси в
Settings → Resources → Proxies; часто это транзиентный таймаут — повтори.

---

## Path A — docker-compose (быстрая проверка)

`.env` трогать НЕ нужно — он остаётся твоим конфигом (Makefile его `include`-ит).
Приватный ключ compose монтирует файлом `./private.pem`, поэтому многострочный
PEM в `.env` не нужен и туда его класть нельзя (Make на PEM падает
`missing separator`).

```bash
cd pulse-go

# 1) RS256-ключ эмитента (pulse-api читает ./private.pem; без него не стартует)
make genjwks                     # создаёт ./private.pem + gateway/jwk.json

# 2) поднять весь контур
make up                          # docker compose up --build
```

Проверка (в другом терминале):

```bash
TOKEN=$(go run ./cmd/gentoken)                                          # тестовый RS256-JWT
curl -s  localhost:8090/api/v1/habits -H "Authorization: Bearer $TOKEN" # → [] (авторизован)
curl -si localhost:8090/api/v1/habits | head -1                        # без токена → 401
```

Гейтвей использует сгенерированный из OpenAPI `gateway/krakend.json` (тот же, что
в k8s) — без блока плагинов, поэтому работает на ванильном `krakend:2.13.7`.
Остановить и удалить тома: `make down`.

---

## Path B — локальный Kubernetes (kind)

### Предпосылки

```bash
brew install kind kubectl        # + запущенный Docker Desktop
```

### 1. Собрать образы (из текущего дерева)

```bash
cd pulse-go
docker build -t pulse-api:local       --build-arg SERVICE=api .
docker build -t pulse-notifier:local  --build-arg SERVICE=notifier .
docker build -t pulse-bot:local       --build-arg SERVICE=bot .
docker build -t pulse-migrate:local   -f deploy/Dockerfile.migrate .
```

### 2. Кластер + загрузка образов

Грузим в kind и наши образы, И образы зависимостей (postgres/redis/kafka) — иначе
kind сам тянет их с Docker Hub, а большой `apache/kafka` качается долго/ненадёжно.
Образы зависимостей уже есть на хосте после `make up`; если нет — сперва
`docker pull postgres:16-alpine redis:7-alpine apache/kafka:4.0.2`.

```bash
kind create cluster --name pulse
kind load docker-image \
     pulse-api:local pulse-notifier:local pulse-bot:local pulse-migrate:local \
     postgres:16-alpine redis:7-alpine apache/kafka:4.0.2 \
     --name pulse
```

### 3. Ключ эмитента + namespace + secret

Секрет создаётся руками (в манифестах его нет — содержит приватный ключ).
`--from-file` кладёт МНОГОСТРОЧНЫЙ PEM в secret корректно (в отличие от `.env`);
в поде он придёт в `PULSE_AUTH_PRIVATE_KEY` через `envFrom`.

```bash
make genjwks                     # ./private.pem (не коммить)

kubectl apply -f deploy/k8s/namespace.yaml

kubectl -n pulse create secret generic pulse-secrets \
  --from-file=PULSE_AUTH_PRIVATE_KEY=private.pem \
  --from-literal=PULSE_PG_DSN='postgres://pulse:pulse@postgres:5432/pulse?sslmode=disable' \
  --from-literal=PULSE_AUTH_SERVICE_KEY='dev-only-insecure-service-key' \
  --from-literal=PULSE_JWT_SECRET='dev-not-used-in-rs256' \
  --from-literal=PULSE_TG_BOT_TOKEN='dev' \
  --from-literal=PULSE_REDIS_PASSWORD=''
```

### 4. Применить весь контур

Оверлей ссылается на базовые манифесты выше своей папки (`../api-deployment.yaml`
и т.п.). Дефолтный load-restrictor kustomize это запрещает, поэтому собираем
через `kubectl kustomize` с `--load-restrictor LoadRestrictionsNone` и пайпим в
apply (обычный `kubectl apply -k` флаг не принимает):

```bash
kubectl kustomize deploy/k8s/local --load-restrictor LoadRestrictionsNone \
  | kubectl apply -f -                    # deps (PG/Redis/Kafka) + сервисы + миграция
```

### 5. Дождаться готовности

Порядок: сначала зависимости, потом миграция, потом сервисы.

```bash
kubectl -n pulse rollout status deploy/postgres --timeout=120s
kubectl -n pulse rollout status deploy/redis    --timeout=60s
kubectl -n pulse rollout status deploy/kafka     --timeout=120s
kubectl -n pulse wait --for=condition=complete job/pulse-migrate-v1-0-0 --timeout=180s
kubectl -n pulse rollout status deploy/pulse-api  --timeout=120s
kubectl -n pulse rollout status deploy/krakend    --timeout=120s
```

### 6. Проверка

```bash
kubectl -n pulse port-forward svc/krakend 8090:8090 &     # единственная публичная дверь

TOKEN=$(go run ./cmd/gentoken)
curl -s  localhost:8090/api/v1/habits -H "Authorization: Bearer $TOKEN"   # → []
curl -si localhost:8090/api/v1/habits | head -1                          # без токена → 401

kubectl -n pulse get pods
kubectl -n pulse logs deploy/pulse-api --tail=50
```

### Подключить фронт (опционально, полный e2e)

В `pulse/.env`:

```
NUXT_PULSE_API_SOURCE=go
NUXT_PULSE_GATEWAY_URL=http://localhost:8090
NUXT_PULSE_SERVICE_KEY=dev-only-insecure-service-key
```

затем `pnpm dev` — фронт пойдёт в локальный кластер через гейтвей.

### Убрать всё

```bash
kind delete cluster --name pulse
```

---

## Чем оверлей отличается от прод-манифестов

| Прод (`deploy/k8s/*`) | Локально (`deploy/k8s/local/`) |
|---|---|
| образы `registry.example.com/...@sha256:CHANGE_ME` | `pulse-*:local` (kind load) |
| PG/Redis/Kafka — managed, вне манифестов | in-cluster `deps.yaml` (ephemeral emptyDir) |
| `PULSE_ENV=prod` (строгая `validateProd`) | `PULSE_ENV=dev` (patch-config) |
| Ingress + TLS (cert-manager) | port-forward |
| HPA (нужен metrics-server) | не включён |
| secret из vault/ExternalSecrets | `kubectl create secret` вручную |

---

## Возможные затыки

- **`job/pulse-migrate` падает с atlas checksum** → пересчитать `atlas.sum`
  (`atlas migrate hash`), пересобрать `pulse-migrate:local`, `kind load`, удалить
  старый Job (`kubectl -n pulse delete job pulse-migrate-v1-0-0`) и снова
  `kubectl kustomize deploy/k8s/local --load-restrictor LoadRestrictionsNone | kubectl apply -f -`.
- **`pulse-api` CrashLoop** → `kubectl -n pulse logs deploy/pulse-api`; чаще всего
  пустой/битый `PULSE_AUTH_PRIVATE_KEY` в секрете — пересоздай секрет из свежего
  `private.pem` (`kubectl -n pulse delete secret pulse-secrets` → создать заново).
- **`ImagePullBackOff`** → не сделал `kind load docker-image ... --name pulse`
  после сборки/пересборки образа.
- **kafka не поднимается сразу** → дай ~20–30с (KRaft-инициализация),
  `kubectl -n pulse logs deploy/kafka`.
- **`pulse-api`/`notifier` не видят зависимости** → проверь, что поды
  `postgres`/`redis`/`kafka` в `Running` (`kubectl -n pulse get pods`); при
  ephemeral-хранилище после рестарта пода данные PG сбрасываются (это ок для проверки).
```
