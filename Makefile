run-api: ; go run ./cmd/api
test:    ; go test ./... -race
fmt:     ; gofmt -w .
tidy:    ; go mod tidy
generate: ## OpenAPI → Go
	mkdir -p internal/transport/http/apigen
	go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@latest \
	  -generate types,chi-server -package apigen \
	  -o internal/transport/http/apigen/api.gen.go api/openapi.yaml
