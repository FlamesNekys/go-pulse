package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"time"
)

// ErrBadLinkCode — код привязки не найден или истёк.
var ErrBadLinkCode = errors.New("auth: invalid or expired link code")

// CodeCache — минимальный порт кэша для одноразовых кодов (реализует rediscache.Cache).
type CodeCache interface {
	SetJSON(ctx context.Context, key string, val any, ttl time.Duration) error
	GetJSON(ctx context.Context, key string, dst any) (bool, error)
	Del(ctx context.Context, keys ...string) error
}

// LinkCodes — одноразовые коды привязки Telegram-бота к аккаунту.
// Пользователь получает код в настройках и отправляет боту `/start <code>`;
// бот резолвит код в userID и создаёт identity (telegram, tg_id).
// Ключевого материала здесь нет — компонент безопасен для процесса бота.
type LinkCodes struct {
	cache CodeCache
	ttl   time.Duration
}

func NewLinkCodes(cache CodeCache) *LinkCodes {
	return &LinkCodes{cache: cache, ttl: 10 * time.Minute}
}

// TTL — срок жизни кода (для ответа клиенту).
func (l *LinkCodes) TTL() time.Duration { return l.ttl }

// Create выпускает код для userID. Алфавит без 0/O/1/I — код вводится руками.
func (l *LinkCodes) Create(ctx context.Context, userID string) (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	raw := make([]byte, 8)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("auth: link code rand: %w", err)
	}
	code := make([]byte, len(raw))
	for i, b := range raw {
		code[i] = alphabet[int(b)%len(alphabet)]
	}
	if err := l.cache.SetJSON(ctx, linkCodeKey(string(code)), userID, l.ttl); err != nil {
		return "", fmt.Errorf("auth: link code save: %w", err)
	}
	return string(code), nil
}

// Consume обменивает код на userID и удаляет его (одноразовость).
// Get+Del неатомарны, но гонка двух предъявлений одного кода безвредна:
// оба привяжут ту же identity к тому же аккаунту (LinkIdentity идемпотентна).
func (l *LinkCodes) Consume(ctx context.Context, code string) (string, error) {
	var userID string
	ok, err := l.cache.GetJSON(ctx, linkCodeKey(code), &userID)
	if err != nil {
		return "", fmt.Errorf("auth: link code read: %w", err)
	}
	if !ok || userID == "" {
		return "", ErrBadLinkCode
	}
	if err := l.cache.Del(ctx, linkCodeKey(code)); err != nil {
		return "", fmt.Errorf("auth: link code consume: %w", err)
	}
	return userID, nil
}

func linkCodeKey(code string) string { return "tglink:" + code }
