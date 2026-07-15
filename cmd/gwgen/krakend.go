package main

import (
	"encoding/json"
	"os"
	"strings"
)

// GenConfig — параметры генерации (обычно из ENV/флагов).
type GenConfig struct {
	Port               int
	APIHost            string
	JWKURL             string
	Issuer             string
	Audience           string
	DisableJWKSecurity bool
	CORSOrigins        []string
	// PluginsFolder — путь к .so-плагинам в образе гейтвея (см. Dockerfile.plugins);
	// пустая строка = конфиг без plugin-блока (ванильный образ).
	PluginsFolder string
}

type krakendConfig struct {
	Schema    string            `json:"$schema"`
	Version   int               `json:"version"`
	Name      string            `json:"name"`
	Port      int               `json:"port"`
	Timeout   string            `json:"timeout"`
	Plugin    *krakendPlugin    `json:"plugin,omitempty"`
	Extra     map[string]any    `json:"extra_config"`
	Endpoints []krakendEndpoint `json:"endpoints"`
}

type krakendPlugin struct {
	Pattern string `json:"pattern"`
	Folder  string `json:"folder"`
}

type krakendEndpoint struct {
	Endpoint     string           `json:"endpoint"`
	Method       string           `json:"method"`
	OutputEnc    string           `json:"output_encoding"`
	InputHeaders []string         `json:"input_headers,omitempty"`
	InputQuery   []string         `json:"input_query_strings,omitempty"`
	Extra        map[string]any   `json:"extra_config,omitempty"`
	Backend      []krakendBackend `json:"backend"`
}

type krakendBackend struct {
	URLPattern string   `json:"url_pattern"`
	Encoding   string   `json:"encoding"`
	Host       []string `json:"host"`
}

// BuildKrakend превращает маршруты в KrakenD-конфиг.
// private → с auth/validator (RS256) и propagate_claims; public → без.
func BuildKrakend(routes []RouteSpec, c GenConfig) krakendConfig {
	validator := map[string]any{
		"auth/validator": map[string]any{
			"alg":                  "RS256",
			"jwk_url":              c.JWKURL,
			"cache":                true,
			"disable_jwk_security": c.DisableJWKSecurity,
			"audience":             []string{c.Audience},
			"issuer":               c.Issuer,
			"propagate_claims":     [][]string{{"sub", "X-User-Id"}},
		},
	}

	eps := make([]krakendEndpoint, 0, len(routes))
	for _, r := range routes {
		ep := krakendEndpoint{
			Endpoint:  "/api" + r.Path,
			Method:    r.Method,
			OutputEnc: "no-op",
			Backend: []krakendBackend{{
				URLPattern: r.Path,
				Encoding:   "no-op",
				Host:       []string{c.APIHost},
			}},
		}
		switch r.Audience {
		case AudiencePrivate:
			ep.InputHeaders = []string{"Authorization", "X-User-Id"}
			if hasBody(r.Method) {
				ep.InputHeaders = append(ep.InputHeaders, "Content-Type")
			}
			ep.Extra = map[string]any{}
			for k, v := range validator {
				ep.Extra[k] = v
			}
		case AudiencePublic:
			// без validator; заголовки минимальны
			if hasBody(r.Method) {
				ep.InputHeaders = []string{"Content-Type"}
			}
		}
		ep.InputHeaders = append(ep.InputHeaders, r.ExtraHeaders...)
		ep.InputQuery = r.QueryParams
		if r.RateLimitUser > 0 || r.RateLimitIP > 0 {
			if ep.Extra == nil {
				ep.Extra = map[string]any{}
			}
			// один qos/ratelimit/router на эндпоинт: per-user (header X-User-Id)
			// приоритетнее IP там, где задан (точнее за общим NAT).
			if r.RateLimitUser > 0 {
				ep.Extra["qos/ratelimit/router"] = map[string]any{
					"client_max_rate": r.RateLimitUser,
					"strategy":        "header",
					"key":             "X-User-Id",
				}
			} else {
				ep.Extra["qos/ratelimit/router"] = map[string]any{
					"client_max_rate": r.RateLimitIP,
					"strategy":        "ip",
				}
			}
		}
		eps = append(eps, ep)
	}

	extra := map[string]any{
		"router": map[string]any{"logger_skip_paths": []string{"/__health"}},
		"security/cors": map[string]any{
			"allow_origins":  c.CORSOrigins,
			"allow_methods":  []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
			"allow_headers":  []string{"Origin", "Authorization", "Content-Type"},
			"expose_headers": []string{"Content-Length"},
			"max_age":        "12h",
		},
	}
	cfg := krakendConfig{
		Schema:    "https://www.krakend.io/schema/krakend.json",
		Version:   3,
		Name:      "pulse-gateway",
		Port:      c.Port,
		Timeout:   "5s",
		Extra:     extra,
		Endpoints: eps,
	}
	if c.PluginsFolder != "" {
		cfg.Plugin = &krakendPlugin{Pattern: ".so", Folder: c.PluginsFolder}
		extra["plugin/http-server"] = map[string]any{
			"name": []string{"pulse-request-id", "pulse-auth-context"},
		}
	}
	return cfg
}

func hasBody(method string) bool {
	switch strings.ToUpper(method) {
	case "POST", "PUT", "PATCH":
		return true
	}
	return false
}

// WriteJSON пишет любой конфиг с отступами.
func WriteJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}
