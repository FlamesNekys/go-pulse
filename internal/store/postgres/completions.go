package postgres

import (
	"context"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// CompletionRepo — доступ к отметкам через GORM.
// Методы Upsert/Delete → удовлетворяют порт http.CompletionStore.
type CompletionRepo struct {
	db *gorm.DB
}

// Upsert вставляет отметку. clause.OnConflict по (habit_id, local_date)
// делает операцию идемпотентной на уровне БД — повторный чек-ин за тот же
// день обновит статус, а не создаст дубль (аналог ON CONFLICT DO UPDATE).
func (r *CompletionRepo) Upsert(ctx context.Context, c domain.Completion) error {
	m := completionModel{
		ID: c.ID, HabitID: c.HabitID, UserID: c.UserID, LocalDate: c.LocalDate,
		Value: c.Value, Status: string(c.Status), Note: c.Note,
		ClientID: c.ClientID, CreatedAt: c.CreatedAt,
	}
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "habit_id"}, {Name: "local_date"}},
		DoUpdates: clause.AssignmentColumns([]string{"value", "status", "note"}),
	}).Create(&m).Error
	if err != nil {
		return fmt.Errorf("completions: upsert: %w", err)
	}
	return nil
}

// RecentDates возвращает последние N локальных дат со статусом done —
// сырьё для пересчёта стрика.
func (r *CompletionRepo) RecentDates(ctx context.Context, habitID string, limit int) ([]string, error) {
	var dates []string
	err := r.db.WithContext(ctx).
		Model(&completionModel{}).
		Where("habit_id = ? AND status = ?", habitID, "done").
		Order("local_date desc").
		Limit(limit).
		Pluck("local_date", &dates).Error
	if err != nil {
		return nil, fmt.Errorf("completions: recent: %w", err)
	}
	return dates, nil
}

// DoneDatesByUser возвращает все done-даты пользователя, сгруппированные по
// привычке — одним запросом (без N+1). Сырьё для исторического максимума серии
// (streak.Longest) в /stats.
func (r *CompletionRepo) DoneDatesByUser(ctx context.Context, userID string) (map[string][]string, error) {
	var rows []struct {
		HabitID   string
		LocalDate string
	}
	err := r.db.WithContext(ctx).
		Model(&completionModel{}).
		Select("habit_id", "local_date").
		Where("user_id = ? AND status = ?", userID, "done").
		Order("local_date asc").
		Scan(&rows).Error
	if err != nil {
		return nil, fmt.Errorf("completions: done dates by user: %w", err)
	}
	out := make(map[string][]string)
	for _, row := range rows {
		out[row.HabitID] = append(out[row.HabitID], row.LocalDate)
	}
	return out, nil
}

// Range возвращает отметки пользователя за диапазон дат (включительно).
// Строки-даты сравниваются лексикографически — для формата YYYY-MM-DD это корректно.
func (r *CompletionRepo) Range(ctx context.Context, userID, habitID, from, to string) ([]domain.Completion, error) {
	q := r.db.WithContext(ctx).
		Where("user_id = ? AND local_date >= ? AND local_date <= ?", userID, from, to)
	if habitID != "" {
		q = q.Where("habit_id = ?", habitID)
	}
	var models []completionModel
	if err := q.Order("local_date desc").Find(&models).Error; err != nil {
		return nil, fmt.Errorf("completions: range: %w", err)
	}
	out := make([]domain.Completion, 0, len(models))
	for _, m := range models {
		out = append(out, domain.Completion{
			ID:        m.ID,
			HabitID:   m.HabitID,
			UserID:    m.UserID,
			LocalDate: m.LocalDate,
			Value:     m.Value,
			Status:    domain.CompletionStatus(m.Status),
			Note:      m.Note,
			ClientID:  m.ClientID,
			CreatedAt: m.CreatedAt,
		})
	}
	return out, nil
}

// Delete снимает отметку. Возвращает ErrNotFound, если строки не было.
func (r *CompletionRepo) Delete(ctx context.Context, userID, habitID, localDate string) error {
	res := r.db.WithContext(ctx).
		Where("user_id = ? AND habit_id = ? AND local_date = ?", userID, habitID, localDate).
		Delete(&completionModel{})
	if res.Error != nil {
		return fmt.Errorf("completions: delete: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}
