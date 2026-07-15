// Command gwgen — генерация KrakenD-конфига и per-audience swagger из api/openapi.yaml.
//
// Спека первична: маршруты и аудитории (public|private по x-krakend-audience)
// выводятся из api/openapi.yaml, валидируются на уникальность/заполненность
// operationId и превращаются в KrakenD-эндпоинты + два swagger-документа.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"
)

func main() {
	spec := flag.String("spec", "api/openapi.yaml", "путь к OpenAPI")
	out := flag.String("out", "gateway/krakend.generated.json", "выходной KrakenD-конфиг")
	docs := flag.String("docs", "docs", "каталог для per-audience swagger")
	flag.Parse()

	routes, err := LoadRoutes(*spec)
	if err != nil {
		log.Fatalf("spec: %v", err)
	}
	if vErr := ValidateOperationIDs(routes); vErr != nil {
		log.Fatalf("%v", vErr) // падаем — рассинхрон роутов и спеки
	}

	cfg := BuildKrakend(routes, GenConfig{
		Port:               8090,
		APIHost:            envOr("GW_API_HOST", "http://pulse-api:8080"),
		JWKURL:             envOr("GW_JWK_URL", "http://pulse-api:8080/.well-known/jwks.json"),
		Issuer:             envOr("GW_ISSUER", "pulse-auth"),
		Audience:           envOr("GW_AUDIENCE", "pulse-api"),
		DisableJWKSecurity: envOr("GW_DISABLE_JWK", "true") == "true",
		CORSOrigins:        []string{envOr("GW_CORS", "http://localhost:3000")},
		PluginsFolder:      envOr("GW_PLUGINS_FOLDER", ""),
	})
	if er := WriteJSON(*out, cfg); er != nil {
		log.Fatalf("write config: %v", er)
	}

	pub, priv, err := SplitByAudience(*spec)
	if err != nil {
		log.Fatalf("split: %v", err)
	}
	if err := os.MkdirAll(*docs+"/public", 0o750); err != nil {
		log.Fatalf("mkdir public: %v", err)
	}
	if err := os.MkdirAll(*docs+"/private", 0o750); err != nil {
		log.Fatalf("mkdir private: %v", err)
	}
	writeSpec(*docs+"/public/swagger.json", pub)
	writeSpec(*docs+"/private/swagger.json", priv)

	log.Printf("gwgen: %d routes → %s (+ per-audience docs)", len(routes), *out)
}

func writeSpec(path string, v any) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		log.Fatalf("marshal %s: %v", path, err)
	}
	if err := os.WriteFile(path, append(b, '\n'), 0o600); err != nil {
		log.Fatalf("write %s: %v", path, err)
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
