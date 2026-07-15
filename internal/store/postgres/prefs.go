package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// Предпочтения напоминаний бота живут в тех же строках users (AuthRepo владеет
// users). Форматы согласованы с веб-D1: timezone — IANA, тихие часы — "HH:MM".

func (m userModel) toPrefs() domain.UserPrefs {
	p := domain.UserPrefs{
		Timezone:  m.Timezone,
		NudgeHour: m.NudgeHour,
		QuietFrom: m.QuietFrom,
		QuietTo:   m.QuietTo,
	}
	if p.Timezone == "" {
		p.Timezone = domain.DefaultTimezone
	}
	if p.QuietFrom == "" {
		p.QuietFrom = domain.DefaultQuietFrom
	}
	if p.QuietTo == "" {
		p.QuietTo = domain.DefaultQuietTo
	}
	return p
}

// GetPrefs читает предпочтения напоминаний одного пользователя.
func (r *AuthRepo) GetPrefs(ctx context.Context, userID string) (domain.UserPrefs, error) {
	var m userModel
	err := r.db.WithContext(ctx).Where("id = ?", userID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return domain.UserPrefs{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.UserPrefs{}, fmt.Errorf("auth: get prefs: %w", err)
	}
	return m.toPrefs(), nil
}

// ListPrefs читает предпочтения пачкой (один IN-запрос) — для планировщика,
// чтобы не делать N+1 по всем telegram-привязкам.
func (r *AuthRepo) ListPrefs(ctx context.Context, userIDs []string) (map[string]domain.UserPrefs, error) {
	out := make(map[string]domain.UserPrefs, len(userIDs))
	if len(userIDs) == 0 {
		return out, nil
	}
	var models []userModel
	if err := r.db.WithContext(ctx).Where("id IN ?", userIDs).Find(&models).Error; err != nil {
		return nil, fmt.Errorf("auth: list prefs: %w", err)
	}
	for _, m := range models {
		out[m.ID] = m.toPrefs()
	}
	return out, nil
}

// SetTimezone сохраняет IANA-таймзону пользователя (валидацию делает вызывающий).
func (r *AuthRepo) SetTimezone(ctx context.Context, userID, tz string) error {
	return r.updateUser(ctx, userID, map[string]any{"timezone": tz})
}

// SetNudgeHour сохраняет локальный час пинка. nil => NULL (глобальный дефолт),
// значение <0 => пользователь выключил пинок.
func (r *AuthRepo) SetNudgeHour(ctx context.Context, userID string, hour *int) error {
	var val any
	if hour != nil {
		val = *hour
	}
	return r.updateUser(ctx, userID, map[string]any{"nudge_hour": val})
}

// SetQuietHours сохраняет тихие часы ("HH:MM"; from==to => тихих часов нет).
func (r *AuthRepo) SetQuietHours(ctx context.Context, userID, from, to string) error {
	return r.updateUser(ctx, userID, map[string]any{"quiet_from": from, "quiet_to": to})
}

func (r *AuthRepo) updateUser(ctx context.Context, userID string, fields map[string]any) error {
	fields["updated_at"] = time.Now().UTC()
	res := r.db.WithContext(ctx).Model(&userModel{}).Where("id = ?", userID).Updates(fields)
	if res.Error != nil {
		return fmt.Errorf("auth: update prefs: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return domain.ErrNotFound
	}
	return nil
}
