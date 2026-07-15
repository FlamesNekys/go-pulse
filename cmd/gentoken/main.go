// Command gentoken печатает тестовый RS256 JWT (sub=u1), подписанный private.pem.
package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"time"
)

func seg(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func main() {
	pemBytes, err := os.ReadFile("private.pem")
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "нет private.pem — сначала запусти go run ./cmd/genjwks")
		os.Exit(1)
	}
	block, _ := pem.Decode(pemBytes)
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	key := k.(*rsa.PrivateKey)

	header := map[string]string{"alg": "RS256", "typ": "JWT", "kid": "pulse-rs256-1"}
	// iss/aud обязаны совпадать с auth/validator гейтвея (issuer=pulse-auth,
	// audience=pulse-api), иначе KrakenD отклонит токен 401 даже при валидной
	// подписи. Значения — дефолты dev/prod-конфига (settings/*/env.json, configmap).
	claims := map[string]any{
		"sub": "u1",
		"iss": "pulse-auth",
		"aud": "pulse-api",
		"iat": time.Now().Unix(),
		"exp": time.Now().Add(time.Hour).Unix(),
	}
	input := seg(header) + "." + seg(claims)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println(input + "." + base64.RawURLEncoding.EncodeToString(sig))
}
