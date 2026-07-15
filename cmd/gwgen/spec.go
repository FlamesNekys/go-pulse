package main

import (
	"fmt"
	"sort"

	"github.com/getkin/kin-openapi/openapi3"
)

// Audience — целевая аудитория маршрута гейтвея.
type Audience string

const (
	AudiencePublic  Audience = "public"
	AudiencePrivate Audience = "private"
)

// RouteSpec — извлечённый из OpenAPI маршрут для генерации KrakenD-эндпоинта.
type RouteSpec struct {
	Method      string   // GET, POST, ...
	Path        string   // /v1/habits/{id}
	OperationID string   // listHabits
	Audience    Audience // public | private
	// ExtraHeaders — дополнительные input_headers (x-krakend-input-headers),
	// напр. X-Service-Key для /internal/auth/*.
	ExtraHeaders []string
	// RateLimitIP — client_max_rate по IP (x-krakend-ratelimit-ip), 0 = без лимита.
	RateLimitIP int
	// RateLimitUser — client_max_rate на пользователя (x-krakend-ratelimit-user):
	// strategy=header по X-User-Id. Для приватных роутов честнее IP (за NAT общий
	// IP не делит лимит между юзерами). 0 = без per-user-лимита.
	RateLimitUser int
	// QueryParams — query-параметры операции: KrakenD режет query string,
	// если параметр не объявлен в input_query_strings.
	QueryParams []string
}

// LoadRoutes парсит OpenAPI и возвращает маршруты в стабильном порядке.
func LoadRoutes(path string) ([]RouteSpec, error) {
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromFile(path)
	if err != nil {
		return nil, fmt.Errorf("load openapi: %q: %w", path, err)
	}
	if err := doc.Validate(loader.Context); err != nil {
		return nil, fmt.Errorf("openapi invalid: %w", err)
	}

	var routes []RouteSpec
	for p, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			routes = append(routes, RouteSpec{
				Method:        method,
				Path:          p,
				OperationID:   op.OperationID,
				Audience:      audienceOf(op),
				ExtraHeaders:  extraHeadersOf(op),
				RateLimitIP:   rateLimitOf(op),
				RateLimitUser: rateLimitUserOf(op),
				QueryParams:   queryParamsOf(op),
			})
		}
	}
	// детерминированный порядок → стабильный diff сгенерированного конфига
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].Path != routes[j].Path {
			return routes[i].Path < routes[j].Path
		}
		return routes[i].Method < routes[j].Method
	})
	return routes, nil
}

func audienceOf(op *openapi3.Operation) Audience {
	if op.Extensions != nil {
		if v, ok := op.Extensions["x-krakend-audience"]; ok {
			if s, ok := v.(string); ok && s == string(AudiencePublic) {
				return AudiencePublic
			}
		}
	}
	return AudiencePrivate // безопасный дефолт
}

// extraHeadersOf — x-krakend-input-headers: заголовки, которые гейтвей должен
// пробросить на бэкенд сверх стандартного набора (KrakenD режет остальные).
func extraHeadersOf(op *openapi3.Operation) []string {
	v, ok := op.Extensions["x-krakend-input-headers"]
	if !ok {
		return nil
	}
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// queryParamsOf собирает in:query параметры операции (для input_query_strings).
func queryParamsOf(op *openapi3.Operation) []string {
	var out []string
	for _, p := range op.Parameters {
		if p.Value != nil && p.Value.In == openapi3.ParameterInQuery {
			out = append(out, p.Value.Name)
		}
	}
	return out
}

// rateLimitOf — x-krakend-ratelimit-ip: client_max_rate (req/s) по IP.
func rateLimitOf(op *openapi3.Operation) int { return intExt(op, "x-krakend-ratelimit-ip") }

// rateLimitUserOf — x-krakend-ratelimit-user: client_max_rate (req/s) на юзера
// (strategy=header по X-User-Id).
func rateLimitUserOf(op *openapi3.Operation) int { return intExt(op, "x-krakend-ratelimit-user") }

// intExt читает целочисленное расширение (YAML-числа приходят как float64/int/int64).
func intExt(op *openapi3.Operation, key string) int {
	v, ok := op.Extensions[key]
	if !ok {
		return 0
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	}
	return 0
}
