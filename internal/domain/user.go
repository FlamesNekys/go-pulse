package domain

import (
	"strings"
	"time"
)

// User — аккаунт Pulse. Способы входа живут в Identity (1 user : N identities),
// поэтому у самого аккаунта нет provider/subject — только канонический профиль.
type User struct {
	ID          string
	Email       string // канонический нормализованный email; "" — неизвестен (telegram-only)
	DisplayName string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Identity — привязанный способ входа (google/github/email/telegram).
// Уникальна глобально по (Provider, Subject): один внешний аккаунт
// не может принадлежать двум пользователям Pulse.
type Identity struct {
	ID        string
	UserID    string
	Provider  string
	Subject   string // стабильный id у провайдера (sub OAuth, email, tg id)
	Email     string // email этой identity (нормализованный); "" если провайдер его не даёт
	CreatedAt time.Time
	UpdatedAt time.Time
}

// IdentityClaim — ПРОВЕРЕННАЯ внешняя identity (вход или привязка).
// EmailVerified=true разрешает авто-линковку к существующему аккаунту с тем же
// каноническим email; непроверенный email никогда не связывает аккаунты —
// иначе злоумышленник входом через провайдера без верификации угнал бы аккаунт.
type IdentityClaim struct {
	Provider      string
	Subject       string
	Email         string
	EmailVerified bool
	DisplayName   string
}

// NormalizeEmail приводит email к каноническому виду. Единственная точка
// нормализации: и ключи линковки, и хранение обязаны проходить через неё.
func NormalizeEmail(e string) string {
	return strings.ToLower(strings.TrimSpace(e))
}

// Normalize возвращает копию claim с каноническим email.
// Пустой email не может быть «верифицированным» — сбрасываем флаг.
func (c IdentityClaim) Normalize() IdentityClaim {
	c.Email = NormalizeEmail(c.Email)
	c.Subject = strings.TrimSpace(c.Subject)
	if c.Provider == "email" {
		// для email-провайдера subject — сам адрес: нормализуем и его,
		// иначе User@x.com и user@x.com станут разными субъектами
		c.Subject = NormalizeEmail(c.Subject)
	}
	if c.Email == "" {
		c.EmailVerified = false
	}
	return c
}

// AccountSummary — сводка аккаунта для превью слияния (link-конфликт).
// Счётчики покрывают ВСЕ habits/completions аккаунта (архивные не исключаются) —
// пользователю показываем полный объём переносимых данных.
type AccountSummary struct {
	ID              string
	Email           string
	DisplayName     string
	Providers       []string // провайдеры привязок (по одному на аккаунт-инвариант)
	HabitCount      int
	CompletionCount int
	CreatedAt       time.Time
}

// MergeResult — итог слияния: выживший аккаунт, его привязки после переноса
// и id перенесённых привычек (для ленивой инвалидации стрик-кэша source→survivor).
type MergeResult struct {
	Survivor      User
	Identities    []Identity
	MovedHabitIDs []string
}

// UserExport — полная выгрузка данных пользователя (переносимость данных).
type UserExport struct {
	User        User
	Identities  []Identity
	Habits      []Habit
	Completions []Completion
	Categories  []Category
	Shares      []HabitShare
}

// RefreshToken — звено цепочки ротации refresh-токенов.
type RefreshToken struct {
	ID        string
	UserID    string
	TokenHash string
	FamilyID  string
	ParentID  *string
	ExpiresAt time.Time
	UsedAt    *time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
}

func (t RefreshToken) Active(now time.Time) bool {
	return t.RevokedAt == nil && t.UsedAt == nil && now.Before(t.ExpiresAt)
}
