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

func idemKey(clientID string) string {
	return "idem:" + clientID
}

// Acquire атомарно ставит замок (SET key val NX EX ttl). fresh=true —
// только у первого вызова в окне ttl; безопасно при гонке инстансов.
func (i *Idempotency) Acquire(ctx context.Context, clientID string, ttl time.Duration) (fresh bool, err error) {
	ok, err := i.rdb.SetNX(ctx, idemKey(clientID), "1", ttl).Result()
	if err != nil {
		return false, fmt.Errorf("idempotency: setnx: %w", err)
	}
	return ok, nil
}

// Confirm продлевает замок до полного окна идемпотентности —
// вызывается ПОСЛЕ успешной записи в БД.
func (i *Idempotency) Confirm(ctx context.Context, clientID string, ttl time.Duration) error {
	if err := i.rdb.Expire(ctx, idemKey(clientID), ttl).Err(); err != nil {
		return fmt.Errorf("idempotency: expire: %w", err)
	}
	return nil
}

func (i *Idempotency) Release(ctx context.Context, clientID string) error {
	if err := i.rdb.Del(ctx, idemKey(clientID)).Err(); err != nil {
		return fmt.Errorf("idempotency: del: %w", err)
	}
	return nil
}
