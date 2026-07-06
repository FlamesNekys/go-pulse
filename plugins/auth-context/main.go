package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
)

var pluginName = "pulse-auth-context"

var HandlerRegisterer = registerer(pluginName)

type registerer string

const (
	authHeader         = "Authorization"
	internalUserHeader = "X-Internal-Uuid"
)

func (registerer) RegisterLogger(v interface{}) {}

func (r registerer) RegisterHandlers(f func(
	name string,
	handler func(context.Context, map[string]interface{}, http.Handler) (http.Handler, error),
)) {
	f(string(r), r.registerHandler)
}

func (r registerer) registerHandler(_ context.Context, _ map[string]interface{},
	h http.Handler) (http.Handler, error) {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if tok := req.Header.Get(authHeader); tok != "" {
			if sub := subFromJWT(tok); sub != "" {
				req.Header.Set(internalUserHeader, sub)
			}
		}
		h.ServeHTTP(w, req)
	}), nil
}

// subFromJWT достаёт claim "sub" без верификации подписи (подпись уже проверил
// auth/validator KrakenD выше по цепочке). Только для внутреннего заголовка.
func subFromJWT(bearer string) string {
	raw := strings.TrimPrefix(bearer, "Bearer ")
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return ""
	}
	return claims.Sub
}

func main() {}
