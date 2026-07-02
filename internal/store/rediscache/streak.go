package rediscache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// StreakCounter кэширует посчитанный стрик привычки, чтобы не пересчитывать
// его из БД на каждый запрос фида. INCR/SET — атомарные операции Redis.
type StreakCounter struct {
	rdb *redis.Client
}

func (c *Client) Streaks() *StreakCounter {
	return &StreakCounter{rdb: c.rdb}
}

func key(habitID string) string { return "streak:" + habitID }

// Set кладёт значение стрика с суточным TTL (на случай рассинхрона).
func (s *StreakCounter) Set(ctx context.Context, habitID string, value int) error {
	if err := s.rdb.Set(ctx, key(habitID), value, 24*time.Hour).Err(); err != nil {
		return fmt.Errorf("streak: set: %w", err)
	}
	return nil
}

// Get возвращает кэшированный стрик; ok=false при промахе.
func (s *StreakCounter) Get(ctx context.Context, habitID string) (value int, ok bool, err error) {
	v, err := s.rdb.Get(ctx, key(habitID)).Int()
	if errors.Is(err, redis.Nil) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("streak: get: %w", err)
	}
	return v, true, nil
}
