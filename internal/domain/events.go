package domain

import "time"

// CompletionCreated — доменное событие: пользователь отметил привычку.
// Публикуется API и ботом, потребляется notifier'ом.
type CompletionCreated struct {
	HabitID   string    `json:"habitId"`
	UserID    string    `json:"userId"`
	LocalDate string    `json:"localDate"`
	Status    string    `json:"status"`
	At        time.Time `json:"at"`
}

// NotificationRequested — заявка на уведомление (веха серии и т.п.).
type NotificationRequested struct {
	UserID  string `json:"userId"`
	Channel string `json:"channel"` // "telegram" | "push"
	Title   string `json:"title"`
	Body    string `json:"body"`
}
