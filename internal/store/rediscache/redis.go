// Package rediscache — адаптеры поверх go-redis/v9.
//
// go-redis — стандарт де-факто. Клиент потокобезопасен и держит свой пул,
// поэтому создаётся один на приложение. Здесь живут три типовых паттерна:
//   - cache-aside (кэш фида)         -> Cache
//   - идемпотентность запросов       -> Idempotency
//   - счётчики/стрики и rate-limit   -> StreakCounter
package rediscache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Client оборачивает *redis.Client.
type Client struct {
	rdb *redis.Client
}

func New(ctx context.Context, addr, password string, db int) (*Client, error) {
	rdb := redis.NewClient(&redis.Options{Addr: addr, Password: password, DB: db})
	if err := rdb.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("redis: ping: %w", err)
	}
	return &Client{rdb: rdb}, nil
}

func (c *Client) Close() error {
	return c.rdb.Close()
}

// Ping проверяет доступность Redis — для readiness-пробы (/readyz).
func (c *Client) Ping(ctx context.Context) error {
	return c.rdb.Ping(ctx).Err()
}

// Cache реализует cache-aside для произвольного JSON-значения.
type Cache struct {
	rdb *redis.Client
}

func (c *Client) Cache() *Cache { return &Cache{rdb: c.rdb} }

// GetJSON читает и десериализует значение. ok=false при промахе кэша.
func (c *Cache) GetJSON(ctx context.Context, key string, dst any) (ok bool, err error) {
	b, err := c.rdb.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cache: get: %w", err)
	}
	if err := json.Unmarshal(b, dst); err != nil {
		return false, fmt.Errorf("cache: unmarshal: %w", err)
	}
	return true, nil
}

// SetJSON сериализует и кладёт значение с TTL.
func (c *Cache) SetJSON(ctx context.Context, key string, val any, ttl time.Duration) error {
	b, err := json.Marshal(val)
	if err != nil {
		return fmt.Errorf("cache: marshal: %w", err)
	}
	if err := c.rdb.Set(ctx, key, b, ttl).Err(); err != nil {
		return fmt.Errorf("cache: set: %w", err)
	}
	return nil
}

// Del инвалидирует ключи (например, после записи completion).
func (c *Cache) Del(ctx context.Context, keys ...string) error {
	return c.rdb.Del(ctx, keys...).Err()
}

// Once — атомарный «первый раз за период» (SET NX + TTL). Возвращает true, если
// ключ установил именно этот вызов. Планировщик так дедуплицирует доставку
// пинка/дайджеста (одна отправка на пользователя в сутки/неделю даже при
// нескольких тиках, рестарте или гонке инстансов).
func (c *Cache) Once(ctx context.Context, key string, ttl time.Duration) (bool, error) {
	ok, err := c.rdb.SetNX(ctx, key, "1", ttl).Result()
	if err != nil {
		return false, fmt.Errorf("cache: setnx: %w", err)
	}
	return ok, nil
}
