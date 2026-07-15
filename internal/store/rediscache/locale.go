package rediscache

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/redis/go-redis/v9"
)

// LocaleStore хранит выбранную пользователем локаль бота по его Telegram id.
// Ключ по tg-id, а не по userID: локаль — UX-предпочтение самого Telegram-чата,
// доступное ещё до привязки аккаунта. Без TTL — предпочтение живёт постоянно.
type LocaleStore struct {
	rdb *redis.Client
}

func (c *Client) Locales() *LocaleStore { return &LocaleStore{rdb: c.rdb} }

func localeKey(tgID int64) string { return "tg:locale:" + strconv.FormatInt(tgID, 10) }

// Get возвращает сохранённую локаль; ok=false при промахе (тогда решает авто-детект).
func (s *LocaleStore) Get(ctx context.Context, tgID int64) (locale string, ok bool, err error) {
	v, err := s.rdb.Get(ctx, localeKey(tgID)).Result()
	if errors.Is(err, redis.Nil) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("locale: get: %w", err)
	}
	return v, true, nil
}

// Set сохраняет предпочтение (перезаписывает предыдущее).
func (s *LocaleStore) Set(ctx context.Context, tgID int64, locale string) error {
	if err := s.rdb.Set(ctx, localeKey(tgID), locale, 0).Err(); err != nil {
		return fmt.Errorf("locale: set: %w", err)
	}
	return nil
}
