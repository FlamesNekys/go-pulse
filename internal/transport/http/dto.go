package http

import "github.com/FlamesNekys/pulse-backend/internal/domain"

type habitDTO struct {
	ID          string           `json:"id"`
	Title       string           `json:"title"`
	Emoji       string           `json:"emoji,omitempty"`
	Color       string           `json:"color,omitempty"`
	Frequency   domain.Frequency `json:"frequency"`
	TargetCount int              `json:"targetCount"`
	Streak      int              `json:"streak"`
}

type createHabitReq struct {
	Title       string           `json:"title"`
	Emoji       string           `json:"emoji"`
	Color       string           `json:"color"`
	Frequency   domain.Frequency `json:"frequency"`
	TargetCount int              `json:"targetCount"`
}

type checkInReq struct {
	HabitID   string `json:"habitId"`
	LocalDate string `json:"localDate"`
	Status    string `json:"status"`
	Value     int    `json:"value"`
	Note      string `json:"note"`
	ClientID  string `json:"clientId"`
}

func toHabitDTO(h domain.Habit, streak int) habitDTO {
	return habitDTO{
		ID:          h.ID,
		Title:       h.Title,
		Emoji:       h.Emoji,
		Color:       h.Color,
		Frequency:   h.Frequency,
		TargetCount: h.TargetCount,
		Streak:      streak,
	}
}
