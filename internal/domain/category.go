package domain

import "time"

// Category — группа привычек пользователя.
type Category struct {
	ID        string
	UserID    string
	Name      string
	Color     string
	Position  int
	CreatedAt time.Time
	UpdatedAt time.Time
}
