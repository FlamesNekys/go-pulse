//go:build integration

package postgres

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// Линковка по верифицированному email: google → magic link с той же почтой
// попадает в тот же аккаунт (ключевой сценарий аудита 52).
func TestAuthRepo_ResolveIdentity_LinksByEmail(t *testing.T) {
	ctx := context.Background()
	repo := newStore(t).Auth()

	u1, err := repo.ResolveIdentity(ctx, domain.IdentityClaim{
		Provider: "google", Subject: "g-1", Email: "Nik@X.com", EmailVerified: true,
	})
	if err != nil {
		t.Fatalf("resolve google: %v", err)
	}
	u2, err := repo.ResolveIdentity(ctx, domain.IdentityClaim{
		Provider: "email", Subject: " NIK@x.com ", Email: " NIK@x.com ", EmailVerified: true,
	})
	if err != nil {
		t.Fatalf("resolve email: %v", err)
	}
	if u1.ID != u2.ID {
		t.Fatalf("аккаунты не слинкованы: %s != %s", u1.ID, u2.ID)
	}
	if u1.Email != "nik@x.com" {
		t.Fatalf("канонический email = %q, want nik@x.com", u1.Email)
	}
	idents, err := repo.ListIdentities(ctx, u1.ID)
	if err != nil || len(idents) != 2 {
		t.Fatalf("identities = %v (err %v), want 2", idents, err)
	}

	// telegram без email — отдельный аккаунт
	u3, err := repo.ResolveIdentity(ctx, domain.IdentityClaim{Provider: "telegram", Subject: "42"})
	if err != nil {
		t.Fatalf("resolve telegram: %v", err)
	}
	if u3.ID == u1.ID {
		t.Fatal("telegram без email не должен линковаться по умолчанию")
	}
}

// Гонка первых логинов одним провайдером: ровно один аккаунт (арбитр —
// uniq_identities_provider_subject + компенсация осиротевшего user).
func TestAuthRepo_ResolveIdentity_RaceSameProvider(t *testing.T) {
	ctx := context.Background()
	repo := newStore(t).Auth()

	const n = 8
	ids := make([]string, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			u, err := repo.ResolveIdentity(ctx, domain.IdentityClaim{
				Provider: "google", Subject: "g-race", Email: "race@x.com", EmailVerified: true,
			})
			if err != nil {
				t.Errorf("resolve #%d: %v", i, err)
				return
			}
			ids[i] = u.ID
		}(i)
	}
	wg.Wait()
	for i := 1; i < n; i++ {
		if ids[i] != ids[0] {
			t.Fatalf("гонка породила разные аккаунты: %v", ids)
		}
	}
}

// UnlinkIdentity: последний способ входа не отвязывается.
func TestAuthRepo_UnlinkLastIdentity(t *testing.T) {
	ctx := context.Background()
	repo := newStore(t).Auth()

	u, err := repo.ResolveIdentity(ctx, domain.IdentityClaim{
		Provider: "github", Subject: "gh-1", Email: "solo@x.com", EmailVerified: true,
	})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if err := repo.UnlinkIdentity(ctx, u.ID, "github"); !errors.Is(err, domain.ErrLastIdentity) {
		t.Fatalf("unlink последней identity: err = %v, want ErrLastIdentity", err)
	}
}

// Регрессия: FindRefresh обязан возвращать used_at/revoked_at, иначе
// reuse-detection и logout не работают против Postgres.
func TestAuthRepo_FindRefresh_MapsUsedAndRevoked(t *testing.T) {
	ctx := context.Background()
	repo := newStore(t).Auth()
	now := time.Now().UTC()

	rt := domain.RefreshToken{
		ID: "rt-1", UserID: "u-1", TokenHash: "hash-1", FamilyID: "fam-1",
		ExpiresAt: now.Add(time.Hour), CreatedAt: now,
	}
	if err := repo.SaveRefresh(ctx, rt); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := repo.MarkUsed(ctx, "rt-1", now); err != nil {
		t.Fatalf("mark used: %v", err)
	}
	got, err := repo.FindRefresh(ctx, "hash-1")
	if err != nil {
		t.Fatalf("find: %v", err)
	}
	if got.UsedAt == nil {
		t.Fatal("FindRefresh потерял used_at — reuse-detection мёртв")
	}
	if err := repo.RevokeByID(ctx, "rt-1", now); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	got, err = repo.FindRefresh(ctx, "hash-1")
	if err != nil {
		t.Fatalf("find #2: %v", err)
	}
	if got.RevokedAt == nil {
		t.Fatal("FindRefresh потерял revoked_at — logout мёртв")
	}
}
