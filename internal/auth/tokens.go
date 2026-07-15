package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

// TokenParams — неизменяемые параметры выпуска.
type TokenParams struct {
	Issuer     string
	Audience   string
	AccessTTL  time.Duration
	RefreshTTL time.Duration
	// RefreshGrace — окно, в котором повторное предъявление потраченного
	// refresh-звена трактуется как гонка легитимных клиентов, а не компрометация.
	RefreshGrace time.Duration
}

// signAccess подписывает короткоживущий RS256 access-JWT.
// В header кладём kid — по нему KrakenD выбирает публичный ключ из JWKS.
func (s *Service) signAccess(userID string, now time.Time) (string, time.Time, error) {
	exp := now.Add(s.params.AccessTTL)
	claims := jwt.RegisteredClaims{
		Subject:   userID,
		Issuer:    s.params.Issuer,
		Audience:  jwt.ClaimStrings{s.params.Audience},
		ID:        uuid.NewString(), // jti — уникальность токена
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(exp),
	}
	kid, priv := s.keys.Active()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = kid
	signed, err := tok.SignedString(priv)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("auth: sign access: %w", err)
	}
	return signed, exp, nil
}

// newOpaque генерирует 256-битный refresh-токен и его хэш для хранения.
// Клиенту отдаём opaque, в БД кладём hex(sha256) — утечка дампа не раскроет токены.
func newOpaque() (token, hash string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("auth: rand: %w", err)
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}

// hashOpaque считает хэш для поиска предъявленного refresh-токена.
func hashOpaque(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
