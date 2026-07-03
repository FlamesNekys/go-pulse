package auth

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/google/uuid"
)

// Store — порт хранилища, нужный эмитенту (accept interfaces).
type Store interface {
	UpsertUser(ctx context.Context, u domain.User) (string, error)
	SaveRefresh(ctx context.Context, t domain.RefreshToken) error
	FindRefresh(ctx context.Context, tokenHash string) (domain.RefreshToken, error)
	MarkUsed(ctx context.Context, id string, at time.Time) error
	RevokeFamily(ctx context.Context, familyID string, at time.Time) error
	RevokeUser(ctx context.Context, userId string, at time.Time) error
	RevokeByID(ctx context.Context, id string, at time.Time) error
}

// Service — единственный эмитент токенов Pulse.
type Service struct {
	store    Store
	keys     *KeySet
	params   TokenParams
	botToken string
	tgMaxAge time.Duration
	now      func() time.Time
}

func New(store Store, keys *KeySet, params TokenParams, botToken string) *Service {
	return &Service{
		store:    store,
		keys:     keys,
		params:   params,
		botToken: botToken,
		tgMaxAge: 24 * time.Hour, // окно свежести initData (защита от переигрывания)
		now:      time.Now,
	}
}

// TokenPair — то, что уходит наружу (в BFF).
type TokenPair struct {
	AccessToken     string    `json:"accessToken"`
	RefreshToken    string    `json:"refreshToken"`
	AccessExpiresAt time.Time `json:"accessExpiresAt"`
}

var ErrInvalidRefresh = errors.New("auth: invalid or expired refresh token")

// Exchange: BFF проверил identity → создаём/находим user и выдаём пару.
func (s *Service) Exchange(ctx context.Context, in domain.User) (TokenPair, domain.User, error) {
	now := s.now().UTC()
	if in.ID == "" {
		in.ID = uuid.NewString()
	}
	in.CreatedAt, in.UpdatedAt = now, now
	uid, err := s.store.UpsertUser(ctx, in)
	if err != nil {
		return TokenPair{}, domain.User{}, err
	}
	pair, err := s.issue(ctx, uid, uuid.NewString(), nil, now)
	if err != nil {
		return TokenPair{}, domain.User{}, err
	}
	in.ID = uid
	return pair, in, nil
}

// TelegramExchange: проверяем initData и выдаём пару.
func (s *Service) TelegramExchange(ctx context.Context, initData string) (TokenPair, error) {
	tu, err := VerifyInitData(initData, s.botToken, s.tgMaxAge)
	if err != nil {
		return TokenPair{}, err
	}
	now := s.now().UTC()
	uid, err := s.store.UpsertUser(ctx, domain.User{
		ID: uuid.NewString(), Provider: "telegram",
		Subject: itoa(tu.ID), DisplayName: tu.FirstName,
		CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return TokenPair{}, err
	}
	return s.issue(ctx, uid, uuid.NewString(), nil, now)
}

// Refresh: ротация. Reuse-detection отзывает всю семью.
func (s *Service) Refresh(ctx context.Context, presented string) (TokenPair, error) {
	now := s.now().UTC()
	cur, err := s.store.FindRefresh(ctx, hashOpaque(presented))
	if err != nil {
		return TokenPair{}, ErrInvalidRefresh
	}
	// Звено уже потрачено или отозвано → предъявление = компрометация семьи.
	if cur.UsedAt != nil || cur.RevokedAt != nil {
		_ = s.store.RevokeFamily(ctx, cur.FamilyID, now)
		return TokenPair{}, ErrInvalidRefresh
	}
	if now.After(cur.ExpiresAt) {
		return TokenPair{}, ErrInvalidRefresh
	}
	if err := s.store.MarkUsed(ctx, cur.ID, now); err != nil {
		return TokenPair{}, err
	}
	return s.issue(ctx, cur.UserID, cur.FamilyID, &cur.ID, now)
}

// Logout: отзыв одного звена или всех сессий пользователя.
func (s *Service) Logout(ctx context.Context, presented string, all bool) error {
	now := s.now().UTC()
	cur, err := s.store.FindRefresh(ctx, hashOpaque(presented))
	if err != nil {
		return nil // идемпотентный logout: нет токена — уже разлогинен
	}
	if all {
		return s.store.RevokeUser(ctx, cur.UserID, now)
	}
	return s.store.RevokeByID(ctx, cur.ID, now)
}

// issue выпускает access + новое звено refresh (общая часть всех потоков).
func (s *Service) issue(ctx context.Context, userID, familyID string, parentID *string, now time.Time) (TokenPair, error) {
	access, exp, err := s.signAccess(userID, now)
	if err != nil {
		return TokenPair{}, err
	}
	opaque, hash, err := newOpaque()
	if err != nil {
		return TokenPair{}, err
	}
	err = s.store.SaveRefresh(ctx, domain.RefreshToken{
		ID:        uuid.New().String(),
		UserID:    userID,
		TokenHash: hash,
		FamilyID:  familyID,
		ParentID:  parentID,
		ExpiresAt: now.Add(s.params.RefreshTTL),
		CreatedAt: now,
	})
	if err != nil {
		return TokenPair{}, err
	}
	return TokenPair{AccessToken: access, RefreshToken: opaque, AccessExpiresAt: exp}, nil
}

// JWKS проксирует набор публичных ключей для HTTP-хендлера.
func (s *Service) JWKS() map[string]any { return s.keys.JWKS() }

func itoa(i int64) string {
	return strconv.FormatInt(i, 10)
}
