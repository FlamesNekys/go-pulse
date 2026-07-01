.DEFAULT_GOAL := help
help: ## Показать список команд
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-14s\033[0m %s\n",$$1,$$2}'
up:           ## Поднять инфраструктуру
	docker compose up --build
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