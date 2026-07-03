// Package domain — чистые доменные сущности и бизнес-правила.
//
// Здесь НЕТ импортов БД, HTTP, Kafka — только язык предметной области
package domain

import "time"

// FrequencyKind — как часто привычку нужно выполнять.
type FrequencyKind string

const (
	FrequencyDaily      FrequencyKind = "daily"
	FrequencyWeeklyN    FrequencyKind = "weekly_n"
	FrequencyCustomDays FrequencyKind = "custom_days"
)

// Frequency повторяет frequency_payload из схемы pulse (Drizzle).
type Frequency struct {
	Kind     FrequencyKind `json:"kind"`
	N        int           `json:"n,omitempty"`
	DaysMask int           `json:"daysMask,omitempty"`
}

// Habit — привычка пользователя.
type Habit struct {
	ID          string
	UserID      string
	Title       string
	Emoji       string
	Color       string
	CategoryID  *string
	Frequency   Frequency
	TargetCount int
	Position    int
	ArchivedAt  *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// IsArchived — пример доменного метода: поведение живёт рядом с данными.
func (h Habit) IsArchived() bool { return h.ArchivedAt != nil }

// HabitPatch — частичное изменение привычки (nil-поле = не менять).
type HabitPatch struct {
	Title       *string
	Emoji       *string
	Color       *string
	CategoryID  *string
	Frequency   *Frequency
	TargetCount *int
}
