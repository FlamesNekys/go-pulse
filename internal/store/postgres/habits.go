package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// HabitRepo — доступ к привычкам через GORM (удовлетворяет порт http.HabitStore).
type HabitRepo struct {
	db *gorm.DB
}

// List возвращает привычки пользователя; includeArchived=false — только активные.
func (r *HabitRepo) List(ctx context.Context, userID string, includeArchived bool) ([]domain.Habit, error) {
	q := r.db.WithContext(ctx).Where("user_id = ?", userID)
	if !includeArchived {
		q = q.Where("archived_at IS NULL")
	}
	var models []habitModel
	err := q.Order("position asc").Find(&models).Error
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

// Update частично меняет привычку. Возвращает актуальную версию или ErrNotFound.
func (r *HabitRepo) Update(ctx context.Context, userID, id string, p domain.HabitPatch) (domain.Habit, error) {
	updates := map[string]any{"updated_at": time.Now().UTC()}
	if p.Title != nil {
		updates["title"] = *p.Title
	}
	if p.Emoji != nil {
		updates["emoji"] = *p.Emoji
	}
	if p.Color != nil {
		updates["color"] = *p.Color
	}
	if p.CategoryID != nil {
		updates["category_id"] = *p.CategoryID
	}
	if p.TargetCount != nil {
		updates["target_count"] = *p.TargetCount
	}
	if p.Frequency != nil {
		payload, err := json.Marshal(*p.Frequency)
		if err != nil {
			return domain.Habit{}, fmt.Errorf("habits: marshal frequency: %w", err)
		}
		updates["frequency_kind"] = string(p.Frequency.Kind)
		updates["frequency_payload"] = string(payload)
	}
	res := r.db.WithContext(ctx).Model(&habitModel{}).
		Where("id = ? AND user_id = ?", id, userID).Updates(updates)
	if res.Error != nil {
		return domain.Habit{}, fmt.Errorf("habits: update: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.Habit{}, domain.ErrNotFound
	}
	return r.Get(ctx, userID, id)
}

// Archive помечает привычку архивной (мягкое удаление — не рвёт историю completions).
func (r *HabitRepo) Archive(ctx context.Context, userID, id string) error {
	now := time.Now().UTC()
	res := r.db.WithContext(ctx).Model(&habitModel{}).
		Where("id = ? AND user_id = ? AND archived_at IS NULL", id, userID).
		Updates(map[string]any{"archived_at": now, "updated_at": now})
	if res.Error != nil {
		return fmt.Errorf("habits: archive: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// Restore снимает привычку с архива. Идемпотентности нет намеренно:
// restore неархивной привычки — ошибка клиента (404), как и несуществующей.
func (r *HabitRepo) Restore(ctx context.Context, userID, id string) error {
	now := time.Now().UTC()
	res := r.db.WithContext(ctx).Model(&habitModel{}).
		Where("id = ? AND user_id = ? AND archived_at IS NOT NULL", id, userID).
		Updates(map[string]any{"archived_at": nil, "updated_at": now})
	if res.Error != nil {
		return fmt.Errorf("habits: restore: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// Delete жёстко удаляет привычку и её отметки в одной транзакции.
func (r *HabitRepo) Delete(ctx context.Context, userID, id string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Where("id = ? AND user_id = ?", id, userID).Delete(&habitModel{})
		if res.Error != nil {
			return fmt.Errorf("habits: delete: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return domain.ErrNotFound
		}
		if err := tx.Where("habit_id = ? AND user_id = ?", id, userID).
			Delete(&completionModel{}).Error; err != nil {
			return fmt.Errorf("habits: delete completions: %w", err)
		}
		return nil
	})
}

// Reorder присваивает position по порядку в orderedIDs, только своим привычкам.
func (r *HabitRepo) Reorder(ctx context.Context, userID string, orderedIDs []string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for pos, id := range orderedIDs {
			if err := tx.Model(&habitModel{}).Where("id = ? AND user_id = ?", id, userID).
				Update("position", pos).Error; err != nil {
				return fmt.Errorf("habits: reorder: %w", err)
			}
		}
		return nil
	})
}
