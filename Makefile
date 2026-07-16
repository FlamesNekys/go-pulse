ifneq (,$(wildcard .env))
include .env
export
endif
.DEFAULT_GOAL := help
help: ## Показать список команд
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-14s\033[0m %s\n",$$1,$$2}'
up:           ## Поднять инфраструктуру
	# Ключ эмитента читаем из private.pem и передаём как env (многострочный PEM):
	# так его подхватывает pulse-api через ${PULSE_AUTH_PRIVATE_KEY} в compose,
	# без монтирования файла (иначе nonroot-контейнер не может прочитать 0600-файл).
	PULSE_AUTH_PRIVATE_KEY="$$(cat private.pem 2>/dev/null)" docker compose up --build
down:         ## Остановить и удалить
	docker compose down -v
run-api:      ## Локально запустить API
	go run ./cmd/api
test:         ## Юнит-тесты
	go test ./... -race -count=1
lint:         ## go vet + golangci-lint
	go vet ./...
	golangci-lint run
ci:           ## Полный набор проверок (как в CI)
	gofmt -l . | (! grep .)      # формат: список изменённых пуст
	go vet ./...
	golangci-lint run
	go test ./... -race -count=1
generate:     ## OpenAPI → Go (через go run — без установки бинаря)
	go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@latest \
	  -generate types,chi-server -package apigen -o internal/transport/http/apigen/api.gen.go api/openapi.yaml
tidy:         ## Привести в порядок go.mod
	go mod tidy
migrate-diff:   ## Сгенерировать миграцию из GORM-моделей (make migrate-diff NAME=init)
	atlas migrate diff $(NAME) --env local
migrate-apply:  ## Применить миграции к БД ($$PULSE_PG_DSN)
	atlas migrate apply --env local --url "$(PULSE_PG_DSN)"
migrate-status: ## Показать статус миграций
	atlas migrate status --env local --url "$(PULSE_PG_DSN)"
migrate-all:        ## Миграции ОБОИХ проектов: apply (back Atlas + front nuxt db)
	bash scripts/migrate-all.sh apply all
migrate-all-status: ## Статус миграций обоих проектов (back + front)
	bash scripts/migrate-all.sh status all
migrate-all-gen:    ## Сгенерировать миграции обоих из схем (NAME=<имя> для back)
	bash scripts/migrate-all.sh generate all
migrate-front:      ## Применить миграции только фронта (../pulse, nuxt db migrate)
	bash scripts/migrate-all.sh apply front
test-int:     ## Интеграционные тесты (нужен запущенный Docker)
	go test -tags=integration ./... -count=1
krakend-check: ## Собрать и проверить flexible-config KrakenD
	docker run --rm \
	  -v $(PWD)/config/krakend:/etc/krakend \
	  -e FC_ENABLE=1 \
	  -e FC_SETTINGS=/etc/krakend/settings/dev \
	  -e FC_PARTIALS=/etc/krakend/partials \
	  -e FC_TEMPLATES=/etc/krakend/templates \
	  -e FC_OUT=/etc/krakend/krakend.compiled.json \
	  krakend:2.13.7 check -t -c krakend.tmpl
gw-gen:       ## Сгенерировать KrakenD-конфиг и per-audience swagger из OpenAPI
	go run ./cmd/gwgen -spec api/openapi.yaml -out gateway/krakend.generated.json -docs docs
	cp gateway/krakend.generated.json gateway/krakend.json
gw-verify: gw-gen ## Проверить, что сгенерированный конфиг не разошёлся с закоммиченным
	git diff --exit-code gateway/krakend.generated.json gateway/krakend.json docs/ deploy/k8s/krakend-configmap.yaml
gw-k8s: gw-gen ## Обновить ConfigMap гейтвея (k8s) из сгенерированного конфига
	@{ \
	  echo '# ConfigMap гейтвея. НЕ редактировать руками: содержимое — gateway/krakend.generated.json,'; \
	  echo '# который генерируется из api/openapi.yaml (`make gw-gen`). Обновление: `make gw-k8s`.'; \
	  echo 'apiVersion: v1'; \
	  echo 'kind: ConfigMap'; \
	  echo 'metadata:'; \
	  echo '  name: krakend-config'; \
	  echo '  namespace: pulse'; \
	  echo 'data:'; \
	  echo '  krakend.json: |'; \
	  sed 's/^/    /' gateway/krakend.generated.json; \
	} > deploy/k8s/krakend-configmap.yaml
genjwks:      ## Сгенерировать RS256-пару (private.pem + gateway/jwk.json)
	go run ./cmd/genjwks