package domain

import "time"

// HabitShare — публичная ссылка на привычку. shareID неугадываем (256 бит).
// Одна активная ссылка на (UserID, HabitID) — инвариант хранилища.
type HabitShare struct {
	ID        string // shareID — токен из crypto/rand (base64url)
	HabitID   string
	UserID    string
	CreatedAt time.Time
}
