package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// ErrBadLoginCode — login-код не найден или истёк.
var ErrBadLoginCode = errors.New("auth: invalid or expired login code")

// LoginCodes — одноразовые коды входа через deep-link бота (фоллбэк Login Widget,
// когда домен виджета не настроен/недоступен). Веб создаёт ПУСТУЮ сессию и
// открывает t.me/<bot>?start=login_<code>; бот, аутентифицировав отправителя
// Telegram'ом, проставляет userID; веб опрашивает и обменивает готовую сессию на
// токены. Ключевого материала здесь нет — компонент безопасен для процесса бота.
type LoginCodes struct {
	cache CodeCache
	ttl   time.Duration
}

func NewLoginCodes(cache CodeCache) *LoginCodes {
	return &LoginCodes{cache: cache, ttl: 5 * time.Minute}
}

// TTL — срок жизни кода (для ответа клиенту).
func (l *LoginCodes) TTL() time.Duration { return l.ttl }

type loginState struct {
	UserID string `json:"userId"`
	Name   string `json:"name"`
}

// Create — пустая pending-сессия. Код длинный и случайный (живёт в URL/deep-link,
// руками не вводится) → неугадываем.
func (l *LoginCodes) Create(ctx context.Context) (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("auth: login code rand: %w", err)
	}
	code := hex.EncodeToString(raw)
	if err := l.cache.SetJSON(ctx, loginCodeKey(code), loginState{}, l.ttl); err != nil {
		return "", fmt.Errorf("auth: login code save: %w", err)
	}
	return code, nil
}

// Attach — бот проставляет userID/имя после аутентификации отправителя. Требует
// СУЩЕСТВУЮЩЕЙ pending-сессии (ключ создан вебом): бот не заводит сессии сам,
// иначе deep-link стал бы каналом создания сессий на пустом месте.
func (l *LoginCodes) Attach(ctx context.Context, code, userID, name string) error {
	var st loginState
	ok, err := l.cache.GetJSON(ctx, loginCodeKey(code), &st)
	if err != nil {
		return fmt.Errorf("auth: login code read: %w", err)
	}
	if !ok {
		return ErrBadLoginCode
	}
	if err := l.cache.SetJSON(ctx, loginCodeKey(code), loginState{UserID: userID, Name: name}, l.ttl); err != nil {
		return fmt.Errorf("auth: login code attach: %w", err)
	}
	return nil
}

// Poll — веб опрашивает: (userID, name, true) когда бот подтвердил (код гасится);
// ("", "", false) пока pending; ErrBadLoginCode если код неизвестен/истёк.
func (l *LoginCodes) Poll(ctx context.Context, code string) (string, string, bool, error) {
	var st loginState
	ok, err := l.cache.GetJSON(ctx, loginCodeKey(code), &st)
	if err != nil {
		return "", "", false, fmt.Errorf("auth: login code poll: %w", err)
	}
	if !ok {
		return "", "", false, ErrBadLoginCode
	}
	if st.UserID == "" {
		return "", "", false, nil // pending
	}
	if err := l.cache.Del(ctx, loginCodeKey(code)); err != nil {
		return "", "", false, fmt.Errorf("auth: login code consume: %w", err)
	}
	return st.UserID, st.Name, true, nil
}

func loginCodeKey(code string) string { return "tglogin:" + code }
