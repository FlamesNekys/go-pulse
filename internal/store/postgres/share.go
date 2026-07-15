package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type ShareRepo struct{ db *gorm.DB }

func (s *Store) Shares() *ShareRepo { return &ShareRepo{db: s.db} }

func (r *ShareRepo) Create(ctx context.Context, s domain.HabitShare) (domain.HabitShare, error) {
	m := shareModel{ID: s.ID, UserID: s.UserID, HabitID: s.HabitID, CreatedAt: s.CreatedAt}
	// Идемпотентно: при конфликте (user_id, habit_id) ничего не вставляем.
	if err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "habit_id"}},
		DoNothing: true,
	}).Create(&m).Error; err != nil {
		return domain.HabitShare{}, fmt.Errorf("shares: create: %w", err)
	}
	// Читаем актуальную строку (могла существовать → вернётся прежний shareID).
	var out shareModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND habit_id = ?", s.UserID, s.HabitID).First(&out).Error; err != nil {
		return domain.HabitShare{}, fmt.Errorf("shares: read-back: %w", err)
	}
	return domain.HabitShare{ID: out.ID, UserID: out.UserID, HabitID: out.HabitID, CreatedAt: out.CreatedAt}, nil
}

func (r *ShareRepo) GetByID(ctx context.Context, shareID string) (domain.HabitShare, error) {
	var m shareModel
	if err := r.db.WithContext(ctx).Where("id = ?", shareID).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.HabitShare{}, domain.ErrNotFound
		}
		return domain.HabitShare{}, fmt.Errorf("share: get: %w", err)
	}
	return domain.HabitShare{ID: m.ID, UserID: m.UserID, HabitID: m.HabitID, CreatedAt: m.CreatedAt}, nil
}

func (r *ShareRepo) ListByUser(ctx context.Context, userID string) (map[string]string, error) {
	var models []shareModel
	if err := r.db.WithContext(ctx).
		Where("user_id = ?", userID).Find(&models).Error; err != nil {
		return nil, fmt.Errorf("shares: list by user: %w", err)
	}
	out := make(map[string]string, len(models))
	for _, m := range models {
		out[m.HabitID] = m.ID
	}
	return out, nil
}

func (r *ShareRepo) DeleteByHabit(ctx context.Context, userID, habitID string) error {
	// Идемпотентно: удаляем по (user, habit); отсутствие строки — не ошибка.
	if err := r.db.WithContext(ctx).
		Where("user_id = ? AND habit_id = ?", userID, habitID).
		Delete(&shareModel{}).Error; err != nil {
		return fmt.Errorf("shares: delete: %w", err)
	}
	return nil
}
