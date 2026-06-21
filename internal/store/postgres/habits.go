package postgres

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// HabitRepo — доступ к привычкам через GORM.
// Имеет методы ListActive/Create → удовлетворяет порт http.HabitStore.
type HabitRepo struct {
	db *gorm.DB
}

// ListActive возвращает неархивированные привычки пользователя.
func (r *HabitRepo) ListActive(ctx context.Context, userID string) ([]domain.Habit, error) {
	var models []habitModel
	err := r.db.WithContext(ctx).
		Where("user_id = ? AND archived_at IS NULL", userID).
		Order("position asc").
		Find(&models).Error
	if err != nil {
		return nil, fmt.Errorf("habits: list: %w", err)
	}

	out := make([]domain.Habit, 0, len(models))
	for _, m := range models {
		h, err := m.toDomain()
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

// Create вставляет привычку
func (r *HabitRepo) Create(ctx context.Context, h domain.Habit) error {
	m, err := toHabitModel(h)
	if err != nil {
		return err
	}
	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return fmt.Errorf("habits: create: %w", err)
	}
	return nil
}

// Get возвращает привычку или domain.ErrNotFound.
func (r *HabitRepo) Get(ctx context.Context, userID, id string) (domain.Habit, error) {
	var m habitModel
	err := r.db.WithContext(ctx).
		Where("id = ? AND user_id = ?", id, userID).
		First(&m).Error

	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.Habit{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Habit{}, fmt.Errorf("habits: get: %w", err)
	}
	return m.toDomain()
}
