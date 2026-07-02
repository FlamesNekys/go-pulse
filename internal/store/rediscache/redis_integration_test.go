//go:build integration

package rediscache

import (
	"context"
	"strings"
	"testing"
	"time"

	tcredis "github.com/testcontainers/testcontainers-go/modules/redis"
)

// newClient поднимает временный Redis и открывает боевой rediscache.Client.
func newClient(t *testing.T) *Client {
	t.Helper()
	ctx := context.Background()

	c, err := tcredis.Run(ctx, "redis:7-alpine")
	if err != nil {
		t.Fatalf("start redis: %v", err)
	}
	t.Cleanup(func() { _ = c.Terminate(ctx) })

	uri, err := c.ConnectionString(ctx) // формат "redis://host:port"
	if err != nil {
		t.Fatalf("uri: %v", err)
	}
	client, err := New(ctx, strings.TrimPrefix(uri, "redis://"), "", 0)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestIdempotency_AcquireOnce(t *testing.T) {
	ctx := context.Background()
	idem := newClient(t).Idempotency()

	fresh, err := idem.Acquire(ctx, "cl1", time.Minute)
	if err != nil || !fresh {
		t.Fatalf("первый Acquire = (%v, %v), want (true, nil)", fresh, err)
	}
	fresh, err = idem.Acquire(ctx, "cl1", time.Minute)
	if err != nil || fresh {
		t.Fatalf("повторный Acquire = (%v, %v), want (false, nil)", fresh, err)
	}
}

func TestStreakCounter_SetGet(t *testing.T) {
	ctx := context.Background()
	streaks := newClient(t).Streaks()

	if _, ok, err := streaks.Get(ctx, "h1"); err != nil || ok {
		t.Fatalf("Get до Set: ok=%v err=%v, want промах без ошибки", ok, err)
	}
	if err := streaks.Set(ctx, "h1", 7); err != nil {
		t.Fatalf("set: %v", err)
	}
	v, ok, err := streaks.Get(ctx, "h1")
	if err != nil || !ok || v != 7 {
		t.Fatalf("Get = (%d, %v, %v), want (7, true, nil)", v, ok, err)
	}
}
