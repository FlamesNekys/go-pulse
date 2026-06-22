package rediscache

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// Idempotency — защита от повторной обработки запроса по client_id.
type Idempotency struct {
	rdb *redis.Client
}

func (c *Client) Idempotency() *Idempotency { return &Idempotency{rdb: c.rdb} }

// Acquire атомарно ставит «замок» на ключ. Возвращает fresh=true только
// при первом вызове в окне ttl. Под капотом — SET key val NX EX ttl,
// атомарная команда Redis, безопасная при гонке нескольких инстансов.
func (i *Idempotency) Acquire(ctx context.Context, clientID string, ttl time.Duration) (fresh bool, err error) {
	key := "idem:" + clientID
	ok, err := i.rdb.SetNX(ctx, key, "1", ttl).Result()
	if err != nil {
		return false, fmt.Errorf("idempotency: setnx: %w", err)
	}
	return ok, nil
}
