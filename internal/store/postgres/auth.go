package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// AuthRepo — доступ к users / identities / refresh_tokens.
type AuthRepo struct {
	db *gorm.DB
}

func (s *Store) Auth() *AuthRepo {
	return &AuthRepo{db: s.db}
}

// isUniqueViolation — конфликт уникального индекса. Уникальные индексы —
// арбитр гонок (двойной первый логин), поэтому конфликт здесь не всегда ошибка.
func isUniqueViolation(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func (m userModel) toDomain() domain.User {
	return domain.User{ID: m.ID, Email: m.Email, DisplayName: m.DisplayName,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

func (m identityModel) toDomain() domain.Identity {
	return domain.Identity{ID: m.ID, UserID: m.UserID, Provider: m.Provider,
		Subject: m.Subject, Email: m.Email, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}
}

// errResolveRace — транзиентная гонка первых логинов одним провайдером/почтой:
// перечитывание победителя ещё не видит только что закоммиченную строку
// (read-committed). ResolveIdentity ловит её и повторяет попытку, наружу не отдаёт.
var errResolveRace = errors.New("auth: resolve identity race")

// ResolveIdentity — точка входа всех логинов. Порядок:
//  1. identity уже известна → её владелец;
//  2. верифицированный email совпал с каноническим email аккаунта → авто-линковка;
//  3. иначе — новый аккаунт + identity.
//
// Гонки решаются уникальными индексами + перечитыванием победителя (не одной
// транзакцией: unique violation внутри tx оставил бы её aborted). Транзиентный
// промах перечитывания → errResolveRace → ретрай с коротким бэкоффом. Осиротевшего
// user'а (проигрыш на шаге identity при email='') НЕ удаляем: гонка удаления
// сносила общего владельца победившей identity. Пустые аккаунты без identity
// безвредны (в них нельзя войти) и подчищаются отдельным sweeper'ом при нужде.
func (r *AuthRepo) ResolveIdentity(ctx context.Context, c domain.IdentityClaim) (domain.User, error) {
	const maxAttempts = 6
	for attempt := 0; ; attempt++ {
		u, err := r.resolveIdentityOnce(ctx, c)
		if !errors.Is(err, errResolveRace) {
			return u, err
		}
		if attempt >= maxAttempts {
			return domain.User{}, fmt.Errorf("auth: resolve identity: гонка не сошлась за %d попыток", maxAttempts)
		}
		select {
		case <-ctx.Done():
			return domain.User{}, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * 3 * time.Millisecond):
		}
	}
}

func (r *AuthRepo) resolveIdentityOnce(ctx context.Context, c domain.IdentityClaim) (domain.User, error) {
	c = c.Normalize()
	if c.Provider == "" || c.Subject == "" {
		return domain.User{}, domain.ErrValidation
	}
	now := time.Now().UTC()
	db := r.db.WithContext(ctx)

	if u, ok, err := r.userByIdentity(ctx, c, now); err != nil || ok {
		return u, err
	}

	var owner userModel
	haveOwner := false
	if c.EmailVerified {
		err := db.Where("email = ?", c.Email).First(&owner).Error
		switch {
		case err == nil:
			haveOwner = true
		case !errors.Is(err, gorm.ErrRecordNotFound):
			return domain.User{}, fmt.Errorf("auth: find user by email: %w", err)
		}
	}

	if !haveOwner {
		email := ""
		if c.EmailVerified {
			email = c.Email
		}
		owner = userModel{ID: uuid.NewString(), Email: email, DisplayName: c.DisplayName,
			CreatedAt: now, UpdatedAt: now}
		res := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&owner)
		if res.Error != nil {
			return domain.User{}, fmt.Errorf("auth: create user: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			// гонка первых логинов с одним верифицированным email — берём победителя;
			// он мог ещё не стать видимым (read-committed) → сигналим ретрай.
			if err := db.Where("email = ?", owner.Email).First(&owner).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return domain.User{}, errResolveRace
				}
				return domain.User{}, fmt.Errorf("auth: reread user after conflict: %w", err)
			}
		}
	}

	ident := identityModel{ID: uuid.NewString(), UserID: owner.ID, Provider: c.Provider,
		Subject: c.Subject, Email: c.Email, CreatedAt: now, UpdatedAt: now}
	res := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&ident)
	if res.Error != nil {
		return domain.User{}, fmt.Errorf("auth: create identity: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		// identity уже занята победителем гонки — присоединяемся к его аккаунту.
		// Своего осиротевшего owner'а НЕ удаляем (см. коммент к ResolveIdentity).
		u, ok, err := r.userByIdentity(ctx, c, now)
		if err != nil {
			return domain.User{}, err
		}
		if !ok {
			// победившая identity ещё не видна (read-committed) → ретрай
			return domain.User{}, errResolveRace
		}
		return u, nil
	}
	return r.refreshProfile(ctx, owner, c, now)
}

// userByIdentity ищет владельца существующей identity и освежает её email.
func (r *AuthRepo) userByIdentity(ctx context.Context, c domain.IdentityClaim, now time.Time) (domain.User, bool, error) {
	db := r.db.WithContext(ctx)
	var ident identityModel
	err := db.Where("provider = ? AND subject = ?", c.Provider, c.Subject).First(&ident).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.User{}, false, nil
	}
	if err != nil {
		return domain.User{}, false, fmt.Errorf("auth: find identity: %w", err)
	}
	if c.Email != "" && c.Email != ident.Email {
		if err = db.Model(&identityModel{}).Where("id = ?", ident.ID).
			Updates(map[string]any{"email": c.Email, "updated_at": now}).Error; err != nil {
			return domain.User{}, false, fmt.Errorf("auth: refresh identity email: %w", err)
		}
	}
	var u userModel
	if err = db.Where("id = ?", ident.UserID).First(&u).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// владелец identity ещё не виден (гонка первых логинов) → ретрай
			return domain.User{}, false, errResolveRace
		}
		return domain.User{}, false, fmt.Errorf("auth: read identity owner: %w", err)
	}
	du, err := r.refreshProfile(ctx, u, c, now)
	return du, true, err
}

// refreshProfile дозаполняет пустые поля профиля из claim. Канонический email
// появляется у аккаунта один раз (только верифицированный); конфликт по
// уникальности означает, что email уже канон другого аккаунта — не фатально,
// аккаунт остаётся без канонического email (identity при этом привязана).
func (r *AuthRepo) refreshProfile(ctx context.Context, u userModel, c domain.IdentityClaim, now time.Time) (domain.User, error) {
	db := r.db.WithContext(ctx)
	if u.DisplayName == "" && c.DisplayName != "" {
		if err := db.Model(&userModel{}).Where("id = ?", u.ID).
			Updates(map[string]any{"display_name": c.DisplayName, "updated_at": now}).Error; err != nil {
			return domain.User{}, fmt.Errorf("auth: refresh display name: %w", err)
		}
		u.DisplayName = c.DisplayName
	}
	if u.Email == "" && c.EmailVerified {
		err := db.Model(&userModel{}).Where("id = ? AND email = ''", u.ID).
			Updates(map[string]any{"email": c.Email, "updated_at": now}).Error
		switch {
		case err == nil:
			u.Email = c.Email
		case isUniqueViolation(err):
			// email занят другим аккаунтом — оставляем канон пустым
		default:
			return domain.User{}, fmt.Errorf("auth: refresh email: %w", err)
		}
	}
	return u.toDomain(), nil
}

// LinkIdentity — явная привязка к СУЩЕСТВУЮЩЕМУ аккаунту (settings / бот).
// Инвариант: один провайдер — одна привязка на аккаунт (иначе отвязка
// по провайдеру неоднозначна). Идемпотентна для той же пары (provider, subject).
func (r *AuthRepo) LinkIdentity(ctx context.Context, userID string, c domain.IdentityClaim) (domain.Identity, error) {
	c = c.Normalize()
	if c.Provider == "" || c.Subject == "" {
		return domain.Identity{}, domain.ErrValidation
	}
	now := time.Now().UTC()
	db := r.db.WithContext(ctx)

	var u userModel
	if err := db.Where("id = ?", userID).First(&u).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.Identity{}, domain.ErrNotFound
		}
		return domain.Identity{}, fmt.Errorf("auth: link read user: %w", err)
	}

	var existing identityModel
	err := db.Where("user_id = ? AND provider = ?", userID, c.Provider).First(&existing).Error
	switch {
	case err == nil:
		if existing.Subject == c.Subject {
			return existing.toDomain(), nil // уже привязана — идемпотентно
		}
		return domain.Identity{}, domain.ErrConflict // другой аккаунт этого провайдера уже привязан
	case !errors.Is(err, gorm.ErrRecordNotFound):
		return domain.Identity{}, fmt.Errorf("auth: link find existing: %w", err)
	}

	ident := identityModel{ID: uuid.NewString(), UserID: userID, Provider: c.Provider,
		Subject: c.Subject, Email: c.Email, CreatedAt: now, UpdatedAt: now}
	res := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&ident)
	if res.Error != nil {
		return domain.Identity{}, fmt.Errorf("auth: link create identity: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		var won identityModel
		if err := db.Where("provider = ? AND subject = ?", c.Provider, c.Subject).First(&won).Error; err != nil {
			return domain.Identity{}, fmt.Errorf("auth: link reread identity: %w", err)
		}
		if won.UserID == userID {
			return won.toDomain(), nil
		}
		return domain.Identity{}, domain.ErrIdentityTaken
	}
	if _, err := r.refreshProfile(ctx, u, c, now); err != nil {
		return domain.Identity{}, err
	}
	return ident.toDomain(), nil
}

// ListIdentities возвращает привязки аккаунта (для экрана Connected accounts).
func (r *AuthRepo) ListIdentities(ctx context.Context, userID string) ([]domain.Identity, error) {
	var models []identityModel
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).
		Order("created_at asc").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("auth: list identities: %w", err)
	}
	out := make([]domain.Identity, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain())
	}
	return out, nil
}

// UnlinkIdentity отвязывает провайдера. FOR UPDATE на строке user сериализует
// параллельные отвязки одного аккаунта — иначе две гонящиеся отвязки оставили
// бы аккаунт без единого способа входа.
func (r *AuthRepo) UnlinkIdentity(ctx context.Context, userID, provider string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var u userModel
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", userID).First(&u).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("auth: unlink lock user: %w", err)
		}
		var total, target int64
		if err := tx.Model(&identityModel{}).Where("user_id = ?", userID).Count(&total).Error; err != nil {
			return fmt.Errorf("auth: unlink count: %w", err)
		}
		if err := tx.Model(&identityModel{}).Where("user_id = ? AND provider = ?", userID, provider).
			Count(&target).Error; err != nil {
			return fmt.Errorf("auth: unlink count target: %w", err)
		}
		if target == 0 {
			return domain.ErrNotFound
		}
		if total-target < 1 {
			return domain.ErrLastIdentity
		}
		if err := tx.Where("user_id = ? AND provider = ?", userID, provider).
			Delete(&identityModel{}).Error; err != nil {
			return fmt.Errorf("auth: unlink delete: %w", err)
		}
		return nil
	})
}

// GetUser возвращает профиль аккаунта.
func (r *AuthRepo) GetUser(ctx context.Context, id string) (domain.User, error) {
	var m userModel
	err := r.db.WithContext(ctx).Where("id = ?", id).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.User{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.User{}, fmt.Errorf("auth: get user: %w", err)
	}
	return m.toDomain(), nil
}

// FindUserIDByIdentity резолвит владельца по (provider, subject) — бот
// превращает telegram id отправителя в userID.
func (r *AuthRepo) FindUserIDByIdentity(ctx context.Context, provider, subject string) (string, error) {
	var m identityModel
	err := r.db.WithContext(ctx).Where("provider = ? AND subject = ?", provider, subject).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", domain.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("auth: find identity owner: %w", err)
	}
	return m.UserID, nil
}

// AccountSummary — сводка аккаунта для превью слияния: профиль, провайдеры
// привязок и счётчики. Habits/completions считаются ПОЛНОСТЬЮ (архивные не
// исключаются) — показываем пользователю весь объём переносимых данных.
func (r *AuthRepo) AccountSummary(ctx context.Context, userID string) (domain.AccountSummary, error) {
	db := r.db.WithContext(ctx)

	var u userModel
	err := db.Where("id = ?", userID).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.AccountSummary{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.AccountSummary{}, fmt.Errorf("auth: summary user: %w", err)
	}

	var providers []string
	if err := db.Model(&identityModel{}).Where("user_id = ?", userID).
		Order("created_at asc").Pluck("provider", &providers).Error; err != nil {
		return domain.AccountSummary{}, fmt.Errorf("auth: summary providers: %w", err)
	}

	var habitCount, completionCount int64
	if err := db.Model(&habitModel{}).Where("user_id = ?", userID).Count(&habitCount).Error; err != nil {
		return domain.AccountSummary{}, fmt.Errorf("auth: summary habits: %w", err)
	}
	if err := db.Model(&completionModel{}).Where("user_id = ?", userID).Count(&completionCount).Error; err != nil {
		return domain.AccountSummary{}, fmt.Errorf("auth: summary completions: %w", err)
	}

	return domain.AccountSummary{
		ID: u.ID, Email: u.Email, DisplayName: u.DisplayName, Providers: providers,
		HabitCount: int(habitCount), CompletionCount: int(completionCount), CreatedAt: u.CreatedAt,
	}, nil
}

// MergeAccounts сливает source в survivor одной транзакцией. Обе user-строки
// блокируются FOR UPDATE в детерминированном порядке (по возрастанию id) —
// против дедлока встречных слияний A->B и B->A. Переносит user_id-ключевые
// данные (identities/habits/completions/categories/habit_shares), удаляет source
// (refresh_tokens + users). Инвариант «один провайдер — одна привязка»: если у
// survivor уже есть провайдер source-identity, эта source-identity удаляется
// (survivor — канон). Email перенимается на survivor, только если у него пусто.
// Повтор (source уже удалён) → ErrNotFound без паники; отменённый ctx → rollback.
func (r *AuthRepo) MergeAccounts(ctx context.Context, survivorID, sourceID string) (domain.MergeResult, error) {
	if survivorID == "" || sourceID == "" || survivorID == sourceID {
		return domain.MergeResult{}, domain.ErrValidation
	}

	var out domain.MergeResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		first, second := survivorID, sourceID
		if second < first {
			first, second = second, first
		}
		var lockedFirst, lockedSecond userModel
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", first).First(&lockedFirst).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return domain.ErrNotFound
			}
			return fmt.Errorf("auth: merge lock first: %w", err)
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", second).First(&lockedSecond).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return domain.ErrNotFound
			}
			return fmt.Errorf("auth: merge lock second: %w", err)
		}
		survivor, source := lockedFirst, lockedSecond
		if survivor.ID != survivorID {
			survivor, source = lockedSecond, lockedFirst
		}

		now := time.Now().UTC()

		// Дедуп провайдеров: identity source по провайдеру, который уже есть у
		// survivor, удаляется. (provider,subject) глобально-уникальны, поэтому
		// последующий UPDATE user_id остальных identity не конфликтует по индексу.
		if err := tx.Exec(
			`DELETE FROM identities WHERE user_id = ? AND provider IN (SELECT provider FROM identities WHERE user_id = ?)`,
			source.ID, survivor.ID).Error; err != nil {
			return fmt.Errorf("auth: merge dedup identities: %w", err)
		}
		if err := tx.Model(&identityModel{}).Where("user_id = ?", source.ID).
			Updates(map[string]any{"user_id": survivor.ID, "updated_at": now}).Error; err != nil {
			return fmt.Errorf("auth: merge move identities: %w", err)
		}

		var movedHabitIDs []string
		if err := tx.Model(&habitModel{}).Where("user_id = ?", source.ID).
			Pluck("id", &movedHabitIDs).Error; err != nil {
			return fmt.Errorf("auth: merge collect habits: %w", err)
		}

		for _, mv := range []struct {
			model any
			upd   map[string]any
		}{
			{&habitModel{}, map[string]any{"user_id": survivor.ID, "updated_at": now}},
			{&completionModel{}, map[string]any{"user_id": survivor.ID}},
			{&categoryModel{}, map[string]any{"user_id": survivor.ID, "updated_at": now}},
			{&shareModel{}, map[string]any{"user_id": survivor.ID}},
		} {
			if err := tx.Model(mv.model).Where("user_id = ?", source.ID).
				Updates(mv.upd).Error; err != nil {
				return fmt.Errorf("auth: merge move rows: %w", err)
			}
		}

		if err := tx.Where("user_id = ?", source.ID).Delete(&refreshTokenModel{}).Error; err != nil {
			return fmt.Errorf("auth: merge delete refresh: %w", err)
		}

		transferEmail := survivor.Email == "" && source.Email != ""
		sourceEmail := source.Email
		if err := tx.Where("id = ?", source.ID).Delete(&userModel{}).Error; err != nil {
			return fmt.Errorf("auth: merge delete source: %w", err)
		}

		// source удалён — partial-unique (email <> '') освобождён; переносим email.
		// Конфликт крайне маловероятен (email глобально-уникален), но savepoint
		// изолирует его: 23505 откатит только вложенную tx, не всё слияние.
		if transferEmail {
			emailErr := tx.Transaction(func(tx2 *gorm.DB) error {
				return tx2.Model(&userModel{}).Where("id = ? AND email = ''", survivor.ID).
					Updates(map[string]any{"email": sourceEmail, "updated_at": now}).Error
			})
			switch {
			case emailErr == nil:
				survivor.Email = sourceEmail
			case isUniqueViolation(emailErr):
				// email внезапно занят — survivor остаётся без канона
			default:
				return fmt.Errorf("auth: merge transfer email: %w", emailErr)
			}
		}

		var idents []identityModel
		if err := tx.Where("user_id = ?", survivor.ID).
			Order("created_at asc").Find(&idents).Error; err != nil {
			return fmt.Errorf("auth: merge read identities: %w", err)
		}

		survivor.UpdatedAt = now
		out.Survivor = survivor.toDomain()
		out.MovedHabitIDs = movedHabitIDs
		out.Identities = make([]domain.Identity, 0, len(idents))
		for _, m := range idents {
			out.Identities = append(out.Identities, m.toDomain())
		}
		return nil
	})
	if err != nil {
		return domain.MergeResult{}, err
	}
	return out, nil
}

// ListIdentitiesByProvider возвращает все привязки провайдера (напр. telegram) —
// боту для утренней рассылки (userID + subject=tg-id по каждому линкованному чату).
func (r *AuthRepo) ListIdentitiesByProvider(ctx context.Context, provider string) ([]domain.Identity, error) {
	var models []identityModel
	if err := r.db.WithContext(ctx).Where("provider = ?", provider).
		Order("created_at asc").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("auth: list identities by provider: %w", err)
	}
	out := make([]domain.Identity, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain())
	}
	return out, nil
}

// FindIdentitySubject — subject привязки провайдера у пользователя
// (sender превращает userID в telegram chat id).
func (r *AuthRepo) FindIdentitySubject(ctx context.Context, userID, provider string) (string, error) {
	var m identityModel
	err := r.db.WithContext(ctx).Where("user_id = ? AND provider = ?", userID, provider).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", domain.ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("auth: find identity subject: %w", err)
	}
	return m.Subject, nil
}

// DeleteUser полностью удаляет аккаунт и все его данные (GDPR / danger zone).
func (r *AuthRepo) DeleteUser(ctx context.Context, userID string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ?", userID).Delete(&userModel{})
		if res.Error != nil {
			return fmt.Errorf("auth: delete user: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return domain.ErrNotFound
		}
		for _, del := range []struct {
			model any
			where string
		}{
			{&completionModel{}, "user_id = ?"},
			{&shareModel{}, "user_id = ?"},
			{&habitModel{}, "user_id = ?"},
			{&categoryModel{}, "user_id = ?"},
			{&identityModel{}, "user_id = ?"},
			{&refreshTokenModel{}, "user_id = ?"},
		} {
			if err := tx.Where(del.where, userID).Delete(del.model).Error; err != nil {
				return fmt.Errorf("auth: delete user data: %w", err)
			}
		}
		return nil
	})
}

// ExportUser собирает полную выгрузку данных аккаунта одним снапшотом.
func (r *AuthRepo) ExportUser(ctx context.Context, userID string) (domain.UserExport, error) {
	db := r.db.WithContext(ctx)
	var out domain.UserExport

	var u userModel
	err := db.Where("id = ?", userID).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.UserExport{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.UserExport{}, fmt.Errorf("auth: export user: %w", err)
	}
	out.User = u.toDomain()

	idents, err := r.ListIdentities(ctx, userID)
	if err != nil {
		return domain.UserExport{}, err
	}
	out.Identities = idents

	var hm []habitModel
	if err := db.Where("user_id = ?", userID).Order("position asc").Find(&hm).Error; err != nil {
		return domain.UserExport{}, fmt.Errorf("auth: export habits: %w", err)
	}
	for _, m := range hm {
		h, err := m.toDomain()
		if err != nil {
			return domain.UserExport{}, err
		}
		out.Habits = append(out.Habits, h)
	}

	var cm []completionModel
	if err := db.Where("user_id = ?", userID).Order("local_date asc").Find(&cm).Error; err != nil {
		return domain.UserExport{}, fmt.Errorf("auth: export completions: %w", err)
	}
	for _, m := range cm {
		out.Completions = append(out.Completions, domain.Completion{
			ID: m.ID, HabitID: m.HabitID, UserID: m.UserID, LocalDate: m.LocalDate,
			Value: m.Value, Status: domain.CompletionStatus(m.Status), Note: m.Note,
			ClientID: m.ClientID, CreatedAt: m.CreatedAt,
		})
	}

	var cats []categoryModel
	if err := db.Where("user_id = ?", userID).Order("position asc").Find(&cats).Error; err != nil {
		return domain.UserExport{}, fmt.Errorf("auth: export categories: %w", err)
	}
	for _, m := range cats {
		out.Categories = append(out.Categories, domain.Category{
			ID: m.ID, UserID: m.UserID, Name: m.Name, Color: m.Color,
			Position: m.Position, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
		})
	}

	var sm []shareModel
	if err := db.Where("user_id = ?", userID).Find(&sm).Error; err != nil {
		return domain.UserExport{}, fmt.Errorf("auth: export shares: %w", err)
	}
	for _, m := range sm {
		out.Shares = append(out.Shares, domain.HabitShare{
			ID: m.ID, HabitID: m.HabitID, UserID: m.UserID, CreatedAt: m.CreatedAt,
		})
	}
	return out, nil
}

// SaveRefresh сохраняет новое звено refresh.
func (r *AuthRepo) SaveRefresh(ctx context.Context, t domain.RefreshToken) error {
	m := refreshTokenModel{
		ID:        t.ID,
		UserID:    t.UserID,
		TokenHash: t.TokenHash,
		FamilyID:  t.FamilyID,
		ParentID:  t.ParentID,
		ExpiresAt: t.ExpiresAt,
		CreatedAt: t.CreatedAt,
	}

	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return fmt.Errorf("auth: save refresh: %w", err)
	}
	return nil
}

// FindRefresh ищет звено по хэшу токена.
func (r *AuthRepo) FindRefresh(ctx context.Context, tokenHash string) (domain.RefreshToken, error) {
	var m refreshTokenModel
	err := r.db.WithContext(ctx).Where("token_hash = ?", tokenHash).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.RefreshToken{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.RefreshToken{}, fmt.Errorf("auth: find refresh: %w", err)
	}
	return domain.RefreshToken{
		ID:        m.ID,
		UserID:    m.UserID,
		TokenHash: m.TokenHash,
		FamilyID:  m.FamilyID,
		ParentID:  m.ParentID,
		ExpiresAt: m.ExpiresAt,
		UsedAt:    m.UsedAt,
		RevokedAt: m.RevokedAt,
		CreatedAt: m.CreatedAt,
	}, nil
}

// MarkUsed помечает звено потраченным (ротация).
func (r *AuthRepo) MarkUsed(ctx context.Context, id string, at time.Time) error {
	return r.db.WithContext(ctx).Model(&refreshTokenModel{}).Where("id = ?", id).Update("used_at", at).Error
}

// RevokeFamily отзывает всю цепочку ротаций (reuse-detection).
func (r *AuthRepo) RevokeFamily(ctx context.Context, familyID string, at time.Time) error {
	return r.db.WithContext(ctx).Model(&refreshTokenModel{}).Where("family_id = ? AND revoked_at IS NULL", familyID).Update("revoked_at", at).Error
}

// RevokeUser отзывает все refresh пользователя (logout all).
func (r *AuthRepo) RevokeUser(ctx context.Context, userID string, at time.Time) error {
	return r.db.WithContext(ctx).Model(&refreshTokenModel{}).
		Where("user_id = ? AND revoked_at IS NULL", userID).
		Update("revoked_at", at).Error
}

// RevokeByID отзывает одно звено (logout текущей сессии).
func (r *AuthRepo) RevokeByID(ctx context.Context, id string, at time.Time) error {
	return r.db.WithContext(ctx).Model(&refreshTokenModel{}).
		Where("id = ?", id).Update("revoked_at", at).Error
}
