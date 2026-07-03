package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"gorm.io/gorm"
)

type CategoryRepo struct{ db *gorm.DB }

func (s *Store) Categories() *CategoryRepo { return &CategoryRepo{db: s.db} }

func (r *CategoryRepo) List(ctx context.Context, userID string) ([]domain.Category, error) {
	var ms []categoryModel
	if err := r.db.WithContext(ctx).Where("user_id = ?", userID).Order("position asc").Find(&ms).Error; err != nil {
		return nil, fmt.Errorf("categories: list: %w", err)
	}
	out := make([]domain.Category, 0, len(ms))
	for _, m := range ms {
		out = append(out, domain.Category{
			ID:        m.ID,
			UserID:    m.UserID,
			Name:      m.Name,
			Color:     m.Color,
			Position:  m.Position,
			CreatedAt: m.CreatedAt,
			UpdatedAt: m.UpdatedAt,
		})
	}
	return out, nil
}

func (r *CategoryRepo) Create(ctx context.Context, c domain.Category) error {
	m := categoryModel{
		ID:        c.ID,
		UserID:    c.UserID,
		Name:      c.Name,
		Color:     c.Color,
		Position:  c.Position,
		CreatedAt: c.CreatedAt,
		UpdatedAt: c.UpdatedAt,
	}
	if err := r.db.WithContext(ctx).Create(&m).Error; err != nil {
		return fmt.Errorf("categories: create: %w", err)
	}
	return nil
}

func (r *CategoryRepo) Update(ctx context.Context, userID, id, name, color string) (domain.Category, error) {
	res := r.db.WithContext(ctx).Model(&categoryModel{}).Where("id = ? AND user_id = ?", id, userID).
		Updates(map[string]any{"name": name, "color": color, "updated_at": time.Now().UTC()})
	if res.Error != nil {
		return domain.Category{}, fmt.Errorf("categories: update: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.Category{}, domain.ErrNotFound
	}
	var m categoryModel
	if err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return domain.Category{}, domain.ErrNotFound
		}
		return domain.Category{}, fmt.Errorf("categories: read: %w", err)
	}
	return domain.Category{ID: m.ID, UserID: m.UserID, Name: m.Name, Color: m.Color,
		Position: m.Position, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt}, nil
}

func (r *CategoryRepo) Delete(ctx context.Context, userID, id string) error {
	res := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", id, userID).Delete(&categoryModel{})
	if res.Error != nil {
		return fmt.Errorf("categories: delete: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}
