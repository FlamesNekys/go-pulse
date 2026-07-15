package memory

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// UserStore реализует auth.Store и http.UserStore — тест-дублёр postgres.AuthRepo
// с той же семантикой линковки (identity-ключ, авто-линковка по verified email).
type UserStore struct{ s *Store }

func (s *Store) Users() *UserStore { return &UserStore{s} }

func identKey(provider, subject string) string { return provider + "|" + subject }

// ResolveIdentity зеркалит postgres.AuthRepo.ResolveIdentity (под глобальным
// мьютексом гонки исключены — компенсаций не требуется).
func (u *UserStore) ResolveIdentity(_ context.Context, c domain.IdentityClaim) (domain.User, error) {
	c = c.Normalize()
	if c.Provider == "" || c.Subject == "" {
		return domain.User{}, domain.ErrValidation
	}
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	now := time.Now().UTC()

	if ident, ok := u.s.idents[identKey(c.Provider, c.Subject)]; ok {
		if c.Email != "" && c.Email != ident.Email {
			ident.Email = c.Email
			ident.UpdatedAt = now
			u.s.idents[identKey(c.Provider, c.Subject)] = ident
		}
		return u.refreshProfileLocked(ident.UserID, c, now), nil
	}

	ownerID := ""
	if c.EmailVerified {
		for id, usr := range u.s.users {
			if usr.Email == c.Email {
				ownerID = id
				break
			}
		}
	}
	if ownerID == "" {
		email := ""
		if c.EmailVerified {
			email = c.Email
		}
		usr := domain.User{ID: uuid.NewString(), Email: email, DisplayName: c.DisplayName,
			CreatedAt: now, UpdatedAt: now}
		u.s.users[usr.ID] = usr
		ownerID = usr.ID
	}
	u.s.idents[identKey(c.Provider, c.Subject)] = domain.Identity{
		ID: uuid.NewString(), UserID: ownerID, Provider: c.Provider, Subject: c.Subject,
		Email: c.Email, CreatedAt: now, UpdatedAt: now,
	}
	return u.refreshProfileLocked(ownerID, c, now), nil
}

func (u *UserStore) refreshProfileLocked(userID string, c domain.IdentityClaim, now time.Time) domain.User {
	usr := u.s.users[userID]
	if usr.DisplayName == "" && c.DisplayName != "" {
		usr.DisplayName = c.DisplayName
		usr.UpdatedAt = now
	}
	if usr.Email == "" && c.EmailVerified {
		taken := false
		for id, other := range u.s.users {
			if id != userID && other.Email == c.Email {
				taken = true
				break
			}
		}
		if !taken {
			usr.Email = c.Email
			usr.UpdatedAt = now
		}
	}
	u.s.users[userID] = usr
	return usr
}

func (u *UserStore) LinkIdentity(_ context.Context, userID string, c domain.IdentityClaim) (domain.Identity, error) {
	c = c.Normalize()
	if c.Provider == "" || c.Subject == "" {
		return domain.Identity{}, domain.ErrValidation
	}
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	if _, ok := u.s.users[userID]; !ok {
		return domain.Identity{}, domain.ErrNotFound
	}
	now := time.Now().UTC()

	for _, ident := range u.s.idents {
		if ident.UserID == userID && ident.Provider == c.Provider {
			if ident.Subject == c.Subject {
				return ident, nil // идемпотентно
			}
			return domain.Identity{}, domain.ErrConflict
		}
	}
	if won, ok := u.s.idents[identKey(c.Provider, c.Subject)]; ok {
		if won.UserID == userID {
			return won, nil
		}
		return domain.Identity{}, domain.ErrIdentityTaken
	}
	ident := domain.Identity{ID: uuid.NewString(), UserID: userID, Provider: c.Provider,
		Subject: c.Subject, Email: c.Email, CreatedAt: now, UpdatedAt: now}
	u.s.idents[identKey(c.Provider, c.Subject)] = ident
	u.refreshProfileLocked(userID, c, now)
	return ident, nil
}

func (u *UserStore) ListIdentities(_ context.Context, userID string) ([]domain.Identity, error) {
	u.s.mu.RLock()
	defer u.s.mu.RUnlock()
	out := make([]domain.Identity, 0)
	for _, ident := range u.s.idents {
		if ident.UserID == userID {
			out = append(out, ident)
		}
	}
	return out, nil
}

func (u *UserStore) UnlinkIdentity(_ context.Context, userID, provider string) error {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	if _, ok := u.s.users[userID]; !ok {
		return domain.ErrNotFound
	}
	total, target := 0, 0
	for _, ident := range u.s.idents {
		if ident.UserID != userID {
			continue
		}
		total++
		if ident.Provider == provider {
			target++
		}
	}
	if target == 0 {
		return domain.ErrNotFound
	}
	if total-target < 1 {
		return domain.ErrLastIdentity
	}
	for key, ident := range u.s.idents {
		if ident.UserID == userID && ident.Provider == provider {
			delete(u.s.idents, key)
		}
	}
	return nil
}

func (u *UserStore) GetUser(_ context.Context, id string) (domain.User, error) {
	u.s.mu.RLock()
	defer u.s.mu.RUnlock()
	if usr, ok := u.s.users[id]; ok {
		return usr, nil
	}
	return domain.User{}, domain.ErrNotFound
}

func (u *UserStore) FindUserIDByIdentity(_ context.Context, provider, subject string) (string, error) {
	u.s.mu.RLock()
	defer u.s.mu.RUnlock()
	if ident, ok := u.s.idents[identKey(provider, subject)]; ok {
		return ident.UserID, nil
	}
	return "", domain.ErrNotFound
}

func (u *UserStore) FindIdentitySubject(_ context.Context, userID, provider string) (string, error) {
	u.s.mu.RLock()
	defer u.s.mu.RUnlock()
	for _, ident := range u.s.idents {
		if ident.UserID == userID && ident.Provider == provider {
			return ident.Subject, nil
		}
	}
	return "", domain.ErrNotFound
}

func (u *UserStore) DeleteUser(_ context.Context, userID string) error {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	if _, ok := u.s.users[userID]; !ok {
		return domain.ErrNotFound
	}
	delete(u.s.users, userID)
	delete(u.s.habits, userID)
	delete(u.s.cats, userID)
	for key, c := range u.s.comps {
		if c.UserID == userID {
			delete(u.s.comps, key)
		}
	}
	for id, sh := range u.s.shares {
		if sh.UserID == userID {
			delete(u.s.shares, id)
		}
	}
	for key, ident := range u.s.idents {
		if ident.UserID == userID {
			delete(u.s.idents, key)
		}
	}
	for id, rt := range u.s.rtByID {
		if rt.UserID == userID {
			delete(u.s.rtByKey, rt.TokenHash)
			delete(u.s.rtByID, id)
		}
	}
	return nil
}

func (u *UserStore) AccountSummary(_ context.Context, userID string) (domain.AccountSummary, error) {
	u.s.mu.RLock()
	defer u.s.mu.RUnlock()
	usr, ok := u.s.users[userID]
	if !ok {
		return domain.AccountSummary{}, domain.ErrNotFound
	}
	providers := make([]string, 0)
	for _, ident := range u.s.idents {
		if ident.UserID == userID {
			providers = append(providers, ident.Provider)
		}
	}
	completionCount := 0
	for _, c := range u.s.comps {
		if c.UserID == userID {
			completionCount++
		}
	}
	return domain.AccountSummary{
		ID: usr.ID, Email: usr.Email, DisplayName: usr.DisplayName, Providers: providers,
		HabitCount: len(u.s.habits[userID]), CompletionCount: completionCount, CreatedAt: usr.CreatedAt,
	}, nil
}

// MergeAccounts зеркалит postgres.AuthRepo.MergeAccounts под глобальным мьютексом
// (гонки исключены — блокировка на всю операцию).
func (u *UserStore) MergeAccounts(_ context.Context, survivorID, sourceID string) (domain.MergeResult, error) {
	if survivorID == "" || sourceID == "" || survivorID == sourceID {
		return domain.MergeResult{}, domain.ErrValidation
	}
	u.s.mu.Lock()
	defer u.s.mu.Unlock()

	survivor, ok := u.s.users[survivorID]
	if !ok {
		return domain.MergeResult{}, domain.ErrNotFound
	}
	source, ok := u.s.users[sourceID]
	if !ok {
		return domain.MergeResult{}, domain.ErrNotFound
	}
	now := time.Now().UTC()

	survivorProviders := map[string]bool{}
	for _, ident := range u.s.idents {
		if ident.UserID == survivorID {
			survivorProviders[ident.Provider] = true
		}
	}
	for key, ident := range u.s.idents {
		if ident.UserID != sourceID {
			continue
		}
		if survivorProviders[ident.Provider] {
			delete(u.s.idents, key) // коллизия провайдера — survivor канон
			continue
		}
		ident.UserID = survivorID
		ident.UpdatedAt = now
		u.s.idents[key] = ident
	}

	movedHabitIDs := make([]string, 0, len(u.s.habits[sourceID]))
	for _, h := range u.s.habits[sourceID] {
		movedHabitIDs = append(movedHabitIDs, h.ID)
		h.UserID = survivorID
		u.s.habits[survivorID] = append(u.s.habits[survivorID], h)
	}
	delete(u.s.habits, sourceID)

	for _, c := range u.s.cats[sourceID] {
		c.UserID = survivorID
		u.s.cats[survivorID] = append(u.s.cats[survivorID], c)
	}
	delete(u.s.cats, sourceID)

	for key, c := range u.s.comps {
		if c.UserID == sourceID {
			c.UserID = survivorID
			u.s.comps[key] = c
		}
	}
	for key, sh := range u.s.shares {
		if sh.UserID == sourceID {
			sh.UserID = survivorID
			u.s.shares[key] = sh
		}
	}
	for id, rt := range u.s.rtByID {
		if rt.UserID == sourceID {
			delete(u.s.rtByKey, rt.TokenHash)
			delete(u.s.rtByID, id)
		}
	}

	if survivor.Email == "" && source.Email != "" {
		survivor.Email = source.Email
	}
	survivor.UpdatedAt = now
	delete(u.s.users, sourceID)
	u.s.users[survivorID] = survivor

	idents := make([]domain.Identity, 0)
	for _, ident := range u.s.idents {
		if ident.UserID == survivorID {
			idents = append(idents, ident)
		}
	}
	return domain.MergeResult{Survivor: survivor, Identities: idents, MovedHabitIDs: movedHabitIDs}, nil
}

func (u *UserStore) ExportUser(ctx context.Context, userID string) (domain.UserExport, error) {
	usr, err := u.GetUser(ctx, userID)
	if err != nil {
		return domain.UserExport{}, err
	}
	idents, _ := u.ListIdentities(ctx, userID)
	u.s.mu.RLock()
	defer u.s.mu.RUnlock()
	out := domain.UserExport{User: usr, Identities: idents}
	out.Habits = append(out.Habits, u.s.habits[userID]...)
	out.Categories = append(out.Categories, u.s.cats[userID]...)
	for _, c := range u.s.comps {
		if c.UserID == userID {
			out.Completions = append(out.Completions, c)
		}
	}
	for _, sh := range u.s.shares {
		if sh.UserID == userID {
			out.Shares = append(out.Shares, sh)
		}
	}
	return out, nil
}

// --- auth.Store: refresh-звенья ---

func (u *UserStore) SaveRefresh(_ context.Context, t domain.RefreshToken) error {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	cp := t // rtByKey и rtByID указывают на один экземпляр — mutate виден отовсюду
	u.s.rtByKey[t.TokenHash] = &cp
	u.s.rtByID[t.ID] = &cp
	return nil
}

func (u *UserStore) FindRefresh(_ context.Context, tokenHash string) (domain.RefreshToken, error) {
	u.s.mu.RLock()
	defer u.s.mu.RUnlock()
	if rt, ok := u.s.rtByKey[tokenHash]; ok {
		return *rt, nil
	}
	return domain.RefreshToken{}, domain.ErrNotFound
}

func (u *UserStore) MarkUsed(_ context.Context, id string, at time.Time) error {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	if rt, ok := u.s.rtByID[id]; ok {
		rt.UsedAt = &at
	}
	return nil
}

func (u *UserStore) RevokeFamily(_ context.Context, familyID string, at time.Time) error {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	for _, rt := range u.s.rtByID {
		if rt.FamilyID == familyID && rt.RevokedAt == nil {
			rt.RevokedAt = &at
		}
	}
	return nil
}

func (u *UserStore) RevokeUser(_ context.Context, userID string, at time.Time) error {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	for _, rt := range u.s.rtByID {
		if rt.UserID == userID && rt.RevokedAt == nil {
			rt.RevokedAt = &at
		}
	}
	return nil
}

func (u *UserStore) RevokeByID(_ context.Context, id string, at time.Time) error {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()
	if rt, ok := u.s.rtByID[id]; ok {
		rt.RevokedAt = &at
	}
	return nil
}
