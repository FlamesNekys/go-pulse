package http

import (
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

type habitDTO struct {
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	Emoji       string           `json:"emoji,omitempty"`
	Color       string           `json:"color,omitempty"`
	CategoryID  *string          `json:"categoryId,omitempty"`
	Frequency   domain.Frequency `json:"frequency"`
	TargetCount int              `json:"targetCount"`
	Position    int              `json:"position"`
	ArchivedAt  *time.Time       `json:"archivedAt,omitempty"`
	Streak      int              `json:"streak"`
}

func toHabitDTO(h domain.Habit, streak int) habitDTO {
	return habitDTO{
		ID:          h.ID,
		Title:       h.Title,
		Emoji:       h.Emoji,
		Color:       h.Color,
		CategoryID:  h.CategoryID,
		Frequency:   h.Frequency,
		TargetCount: h.TargetCount,
		Position:    h.Position,
		ArchivedAt:  h.ArchivedAt,
		Streak:      streak,
	}
}

type createHabitReq struct {
	Title       string           `json:"title"`
	Emoji       string           `json:"emoji"`
	Color       string           `json:"color"`
	CategoryID  *string          `json:"categoryId"`
	Frequency   domain.Frequency `json:"frequency"`
	TargetCount int              `json:"targetCount"`
}

// updateHabitReq — PATCH: все поля-указатели, nil = «не менять».
type updateHabitReq struct {
	Title       *string           `json:"title"`
	Emoji       *string           `json:"emoji"`
	Color       *string           `json:"color"`
	CategoryID  *string           `json:"categoryId"`
	Frequency   *domain.Frequency `json:"frequency"`
	TargetCount *int              `json:"targetCount"`
}

type reorderReq struct {
	Order []string `json:"order"` // id привычек в новом порядке
}

type checkInReq struct {
	HabitID   string `json:"habitId"`
	LocalDate string `json:"localDate"`
	Status    string `json:"status"`
	Value     int    `json:"value"`
	Note      string `json:"note"`
	ClientID  string `json:"clientId"`
}

type batchCheckInReq struct {
	Items []checkInReq `json:"items"`
}

type completionDTO struct {
	HabitID   string `json:"habitId"`
	LocalDate string `json:"localDate"`
	Status    string `json:"status"`
	Value     int    `json:"value"`
	Note      string `json:"note,omitempty"`
}

func toCompletionDTO(c domain.Completion) completionDTO {
	return completionDTO{
		HabitID:   c.HabitID,
		LocalDate: c.LocalDate,
		Status:    string(c.Status),
		Value:     c.Value,
		Note:      c.Note,
	}
}

type shareCreatedDTO struct {
	ShareID string `json:"shareId"`
}

// publicShareDTO — ВСЁ, что уходит в публичный мир. Whitelist по построению.
type publicShareDTO struct {
	Title  string `json:"title"`
	Streak int    `json:"streak"`
}

type categoryDTO struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color,omitempty"`
	Position int    `json:"position"`
}
