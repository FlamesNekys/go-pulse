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
	// ResolveIdentity — вход: находит владельца identity, линкует по
	// верифицированному email или создаёт новый аккаунт (см. postgres.AuthRepo).
	ResolveIdentity(ctx context.Context, c domain.IdentityClaim) (domain.User, error)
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

// Exchange: BFF проверил identity → резолвим/линкуем/создаём аккаунт и выдаём пару.
func (s *Service) Exchange(ctx context.Context, claim domain.IdentityClaim) (TokenPair, domain.User, error) {
	now := s.now().UTC()
	user, err := s.store.ResolveIdentity(ctx, claim)
	if err != nil {
		return TokenPair{}, domain.User{}, err
	}
	pair, err := s.issue(ctx, user.ID, uuid.NewString(), nil, now)
	if err != nil {
		return TokenPair{}, domain.User{}, err
	}
	return pair, user, nil
}

// TelegramExchange: Mini App — проверяем initData (WebAppData) и выдаём пару.
func (s *Service) TelegramExchange(ctx context.Context, initData string) (TokenPair, domain.User, error) {
	tu, err := VerifyInitData(initData, s.botToken, s.tgMaxAge)
	if err != nil {
		return TokenPair{}, domain.User{}, err
	}
	return s.telegramIssue(ctx, tu)
}

// TelegramWidgetExchange: веб Login Widget — подпись по схеме Login Widget
// (secret = SHA256(botToken)) проверяется здесь, в каноне; BFF её не считает.
func (s *Service) TelegramWidgetExchange(ctx context.Context, d WidgetData) (TokenPair, domain.User, error) {
	tu, err := VerifyWidget(d, s.botToken, s.tgMaxAge)
	if err != nil {
		return TokenPair{}, domain.User{}, err
	}
	return s.telegramIssue(ctx, tu)
}

// telegramIssue — общий хвост обоих tg-путей. Email у Telegram нет: аккаунт либо
// уже привязан (identity telegram есть), либо создаётся новый — авто-линковки по
// email тут не бывает по построению.
func (s *Service) telegramIssue(ctx context.Context, tu TelegramUser) (TokenPair, domain.User, error) {
	now := s.now().UTC()
	user, err := s.store.ResolveIdentity(ctx, domain.IdentityClaim{
		Provider:    "telegram",
		Subject:     itoa(tu.ID),
		DisplayName: tu.FirstName,
	})
	if err != nil {
		return TokenPair{}, domain.User{}, err
	}
	pair, err := s.issue(ctx, user.ID, uuid.NewString(), nil, now)
	if err != nil {
		return TokenPair{}, domain.User{}, err
	}
	return pair, user, nil
}

// IssueForUser — выпуск пары для уже установленного userID (deep-link login: бот
// аутентифицировал отправителя, одноразовый login-код обменен транспортом).
// Вызывать ТОЛЬКО после проверки кода — по сети метод недоступен.
func (s *Service) IssueForUser(ctx context.Context, userID string) (TokenPair, error) {
	return s.issue(ctx, userID, uuid.NewString(), nil, s.now().UTC())
}

// VerifyTelegram проверяет initData параметрами сервиса (для привязки TG
// к существующему аккаунту транспортный слой строит claim сам).
func (s *Service) VerifyTelegram(initData string) (TelegramUser, error) {
	return VerifyInitData(initData, s.botToken, s.tgMaxAge)
}

// Refresh: ротация. Reuse-detection отзывает всю семью; grace-окно прощает
// повторное предъявление ТОЛЬКО ЧТО потраченного звена — гонка легитимных
// клиентов (две вкладки, два isolate BFF), а не кража.
func (s *Service) Refresh(ctx context.Context, presented string) (TokenPair, error) {
	now := s.now().UTC()
	cur, err := s.store.FindRefresh(ctx, hashOpaque(presented))
	if err != nil {
		return TokenPair{}, ErrInvalidRefresh
	}
	if cur.RevokedAt != nil {
		_ = s.store.RevokeFamily(ctx, cur.FamilyID, now)
		return TokenPair{}, ErrInvalidRefresh
	}
	if now.After(cur.ExpiresAt) {
		return TokenPair{}, ErrInvalidRefresh
	}
	if cur.UsedAt != nil {
		// RefreshGrace <= 0 — строгий режим без прощения (тесты/параноидальный прод)
		if s.params.RefreshGrace <= 0 || now.Sub(*cur.UsedAt) > s.params.RefreshGrace {
			// потраченное звено вне grace-окна = компрометация → отзыв семьи
			_ = s.store.RevokeFamily(ctx, cur.FamilyID, now)
			return TokenPair{}, ErrInvalidRefresh
		}
		// grace: выпускаем параллельную ветку той же семьи, звено не трогаем
		return s.issue(ctx, cur.UserID, cur.FamilyID, &cur.ID, now)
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

// RevokeAll отзывает все сессии пользователя по userID (удаление аккаунта).
func (s *Service) RevokeAll(ctx context.Context, userID string) error {
	return s.store.RevokeUser(ctx, userID, s.now().UTC())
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
