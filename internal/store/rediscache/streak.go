package rediscache

import (
	"context"
	"errors"
	"fmt"
	"strconv"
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

// Invalidate удаляет стрик-кэш перечисленных привычек одним DEL. Значения
// лениво пересчитает notifier при следующей отметке. Пустой список — no-op.
func (s *StreakCounter) Invalidate(ctx context.Context, habitIDs ...string) error {
	if len(habitIDs) == 0 {
		return nil
	}
	keys := make([]string, 0, len(habitIDs))
	for _, id := range habitIDs {
		keys = append(keys, key(id))
	}
	if err := s.rdb.Del(ctx, keys...).Err(); err != nil {
		return fmt.Errorf("streak: invalidate: %w", err)
	}
	return nil
}

// GetMany читает стрики пачкой (MGET): один сетевой вызов на весь фид.
func (s *StreakCounter) GetMany(ctx context.Context, habitIDs []string) (map[string]int, error) {
	if len(habitIDs) == 0 {
		return map[string]int{}, nil
	}
	keys := make([]string, 0, len(habitIDs))
	for _, id := range habitIDs {
		keys = append(keys, key(id))
	}
	vals, err := s.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("streak: mget: %w", err)
	}
	out := make(map[string]int, len(habitIDs))
	for i, v := range vals {
		raw, ok := v.(string) // MGET отдаёт nil для промахов
		if !ok {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			continue
		}
		out[habitIDs[i]] = n
	}
	return out, nil
}
