// Package postgres — адаптер хранилища поверх GORM (ORM).
//
// Схема описывается Go-моделями с тегами `gorm:"..."`, схему применяют
// версионные миграции Atlas (`migrations/`), GORM-модели —
// источник для `atlas migrate diff`. GORM использует pgx как драйвер под капотом.
package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// Store держит соединение GORM и предоставляет репозитории.
type Store struct {
	db *gorm.DB
}

// New открывает соединение и настраивает пул. Схему создают МИГРАЦИИ (Atlas),
// а не AutoMigrate — см. [[G16 — Phase 10 · Версионные миграции (Atlas)]].
func New(ctx context.Context, dsn string, maxConns int32) (*Store, error) {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("postgres: open: %w", err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("postgres: sql db: %w", err)
	}
	sqlDB.SetMaxOpenConns(int(maxConns))
	sqlDB.SetMaxIdleConns(int(maxConns))
	sqlDB.SetConnMaxIdleTime(5 * time.Minute)
	sqlDB.SetConnMaxLifetime(30 * time.Minute) // ротация коннектов (прод-гигиена)

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		return nil, fmt.Errorf("postgres: ping: %w", err)
	}

	return &Store{db: db}, nil
}

// Close закрывает пул соединений.
func (s *Store) Close() {
	if sqlDB, err := s.db.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

// Ping проверяет доступность БД — для readiness-пробы (/readyz).
func (s *Store) Ping(ctx context.Context) error {
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.PingContext(ctx)
}

func (s *Store) Habits() *HabitRepo           { return &HabitRepo{db: s.db} }
func (s *Store) Completions() *CompletionRepo { return &CompletionRepo{db: s.db} }

// --- GORM-модели (persistence) отдельно от доменных типов ---

// userModel — аккаунт Pulse. Способы входа — в identityModel (1:N).
// Канонический email уникален среди непустых: он — ключ авто-линковки
// провайдеров, двух аккаунтов с одним email существовать не должно.
type userModel struct {
	ID          string `gorm:"primaryKey"`
	Email       string `gorm:"uniqueIndex:uniq_users_email,where:email <> ''"`
	DisplayName string
	// Предпочтения напоминаний бота (форматы согласованы с веб-D1):
	// Timezone — IANA-зона; NudgeHour — локальный час пинка (NULL => глобальный
	// дефолт); QuietFrom/QuietTo — тихие часы "HH:MM" локального времени.
	Timezone  string `gorm:"default:Etc/UTC"`
	NudgeHour *int
	QuietFrom string `gorm:"default:23:00"`
	QuietTo   string `gorm:"default:07:00"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (userModel) TableName() string {
	return "users"
}

// identityModel — привязанный способ входа. Глобальная уникальность
// (provider, subject) — арбитр гонок первых логинов: проигравший INSERT
// получает конфликт и перечитывает победителя.
type identityModel struct {
	ID        string `gorm:"primaryKey"`
	UserID    string `gorm:"index"`
	Provider  string `gorm:"uniqueIndex:uniq_identities_provider_subject,priority:1"`
	Subject   string `gorm:"uniqueIndex:uniq_identities_provider_subject,priority:2"`
	Email     string
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (identityModel) TableName() string { return "identities" }

// refreshTokenModel — opaque refresh. Храним ТОЛЬКО SHA-256 хэш (hex), не сам токен.
// FamilyID связывает цепочку ротаций: reuse одного звена => отзыв всей семьи.
type refreshTokenModel struct {
	ID        string     `gorm:"primaryKey"`
	UserID    string     `gorm:"index"`
	TokenHash string     `gorm:"uniqueIndex"` // hex(sha256(opaque))
	FamilyID  string     `gorm:"index"`
	ParentID  *string    // предыдущее звено ротации
	ExpiresAt time.Time  `gorm:"index"`
	UsedAt    *time.Time // проставляется при ротации (звено «потрачено»)
	RevokedAt *time.Time // logout или family-revoke
	CreatedAt time.Time
}

func (refreshTokenModel) TableName() string { return "refresh_tokens" }

// habitModel — строка таблицы habits. Теги gorm задают ключи/индексы,
// схему применяют миграции Atlas (`migrations/`), GORM-теги — источник для `atlas migrate diff`
type habitModel struct {
	ID               string `gorm:"primaryKey"`
	UserID           string `gorm:"index"`
	Title            string
	Emoji            string
	Color            string
	CategoryID       *string
	FrequencyKind    string
	FrequencyPayload string // JSON of domain.Frequency
	TargetCount      int    `gorm:"default:1"`
	Position         int
	ArchivedAt       *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (habitModel) TableName() string { return "habits" }

// completionModel — строка таблицы completions. Композитный уникальный
// индекс (habit_id, local_date) — тот самый инвариант из Pulse.
type completionModel struct {
	ID        string `gorm:"primaryKey"`
	HabitID   string `gorm:"uniqueIndex:uniq_habit_date,priority:1;index:idx_habit_date"`
	UserID    string `gorm:"index"`
	LocalDate string `gorm:"uniqueIndex:uniq_habit_date,priority:2"`
	Value     int    `gorm:"default:1"`
	Status    string
	Note      string
	ClientID  string
	CreatedAt time.Time
}

func (completionModel) TableName() string { return "completions" }

type categoryModel struct {
	ID        string `gorm:"primaryKey"`
	UserID    string `gorm:"index"`
	Name      string
	Color     string
	Position  int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// shareModel — строка таблицы habit_shares. Уникальный (user_id, habit_id)
// = одна активная ссылка на привычку (идемпотентность на уровне БД).
type shareModel struct {
	ID        string `gorm:"primaryKey"`
	UserID    string `gorm:"uniqueIndex:uniq_share_user_habit,priority:1;index"`
	HabitID   string `gorm:"uniqueIndex:uniq_share_user_habit,priority:2"`
	CreatedAt time.Time
}

func (shareModel) TableName() string { return "habit_shares" }

func (categoryModel) TableName() string { return "categories" }

// --- мапперы domain <-> model ---

func toHabitModel(h domain.Habit) (habitModel, error) {
	payload, err := json.Marshal(h.Frequency)
	if err != nil {
		return habitModel{}, fmt.Errorf("postgres: marshal frequency: %w", err)
	}
	return habitModel{
		ID: h.ID, UserID: h.UserID, Title: h.Title, Emoji: h.Emoji, Color: h.Color, CategoryID: h.CategoryID, FrequencyKind: string(h.Frequency.Kind), FrequencyPayload: string(payload), TargetCount: h.TargetCount, Position: h.Position, ArchivedAt: h.ArchivedAt, CreatedAt: h.CreatedAt, UpdatedAt: h.UpdatedAt,
	}, nil
}

func (m habitModel) toDomain() (domain.Habit, error) {
	var f domain.Frequency
	if m.FrequencyPayload != "" {
		if err := json.Unmarshal([]byte(m.FrequencyPayload), &f); err != nil {
			return domain.Habit{}, fmt.Errorf("postgres: unmarshal frequency: %w", err)
		}
	}
	return domain.Habit{
		ID: m.ID, UserID: m.UserID, Title: m.Title, Emoji: m.Emoji, Color: m.Color, CategoryID: m.CategoryID, Frequency: f, TargetCount: m.TargetCount, Position: m.Position, ArchivedAt: m.ArchivedAt, CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt,
	}, nil
}
