package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AuthRepo — доступ к users и refresh_tokens.
type AuthRepo struct {
	db *gorm.DB
}

func (s *Store) Auth() *AuthRepo {
	return &AuthRepo{db: s.db}
}

// UpsertUser находит/создаёт пользователя по (provider, subject) и возвращает id.
func (r *AuthRepo) UpsertUser(ctx context.Context, u domain.User) (string, error) {
	m := userModel{
		ID:          u.ID,
		Provider:    u.Provider,
		Subject:     u.Subject,
		Email:       u.Email,
		DisplayName: u.DisplayName,
		CreatedAt:   u.CreatedAt,
		UpdatedAt:   u.UpdatedAt,
	}
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "provider"}, {Name: "subject"}},
		DoUpdates: clause.AssignmentColumns([]string{"email", "display_name", "updated_at"}),
	}).Create(&m).Error
	if err != nil {
		return "", fmt.Errorf("auth: upsert user: %w", err)
	}
	// после OnConflict m.ID может остаться нашим (INSERT) или требовать перечитывания (UPDATE)
	var got userModel
	if err := r.db.WithContext(ctx).Where("provider = ? AND subject = ?", u.Provider, u.Subject).First(&got).Error; err != nil {
		return "", fmt.Errorf("auth: read user: %w", err)
	}
	return got.ID, nil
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
