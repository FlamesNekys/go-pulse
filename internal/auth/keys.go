// Package auth — эмитент токенов Pulse. Единственное место, где выпускаются
// и ротируются JWT/refresh. Приватный ключ существует только здесь.

package auth

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
)

// KeySet держит активный приватный ключ и публичные ключи для JWKS.
// map[kid]*rsa.PublicKey заложен под ротацию (старый ключ ещё в JWKS,
// пока не истекут выданные им токены).
type KeySet struct {
	activeKID string
	priv      *rsa.PrivateKey
	pubs      map[string]*rsa.PublicKey
}

// NewKeySet парсит PKCS#8 PEM приватного ключа и готовит JWKS.
func NewKeySet(kid, privatePEM string) (*KeySet, error) {
	block, _ := pem.Decode([]byte(privatePEM))
	if block == nil {
		return nil, fmt.Errorf("auth: no PEM block in private key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	priv, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("auth: private key is not RSA")
	}
	return &KeySet{
		activeKID: kid,
		priv:      priv,
		pubs:      map[string]*rsa.PublicKey{kid: &priv.PublicKey},
	}, nil
}

// AddPublic регистрирует дополнительный публичный ключ (ротация ключей).
func (k *KeySet) AddPublic(kid string, pub *rsa.PublicKey) {
	k.pubs[kid] = pub
}

// Active возвращает активный ключ для подписи.
func (k *KeySet) Active() (kid string, priv *rsa.PrivateKey) {
	return k.activeKID, k.priv
}

// JWKS сериализует все публичные ключи в JWK Set (RFC 7517) — то, что читает KrakenD.
func (k *KeySet) JWKS() map[string]any {
	keys := make([]map[string]string, 0, len(k.pubs))
	for kid, pub := range k.pubs {
		keys = append(keys, map[string]string{
			"kty": "RSA",
			"use": "sig",
			"alg": "RS256",
			"kid": kid,
			"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()), // 65537 → "AQAB"
		})
	}
	return map[string]any{"keys": keys}
}
