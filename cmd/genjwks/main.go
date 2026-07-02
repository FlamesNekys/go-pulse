// Command genjwks генерирует RSA-пару: private.pem (для auth-сервиса, НЕ в git)
// и gateway/jwk.json (публичный JWKS для KrakenD).
package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
)

const kid = "pulse-rs256-1"

func b64(b []byte) string {
	return base64.RawURLEncoding.EncodeToString(b)
}

func main() {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// приватный ключ (PKCS#8 PEM) — для подписи токенов auth-сервисом
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	priv := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.WriteFile("private.pem", priv, 0o600); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	// экспонента E в минимальном big-endian представлении
	eb := make([]byte, 4)
	binary.BigEndian.PutUint32(eb, uint32(key.E))
	i := 0
	for i < len(eb)-1 && eb[i] == 0 {
		i++
	}

	jwks := map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": kid,
		"n": b64(key.N.Bytes()), // модуль
		"e": b64(eb[i:]),        // экспонента (обычно AQAB = 65537)
	}}}
	out, _ := json.MarshalIndent(jwks, "", " ")
	if err := os.WriteFile("gateway/jwk.json", out, 0o644); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("готово: private.pem (секрет) + gateway/jwk.json (публичный)")
}
