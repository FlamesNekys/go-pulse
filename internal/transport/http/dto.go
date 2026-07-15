package http

import (
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

type habitDTO struct {
	ID           string           `json:"id"`
	Title        string           `json:"title"`
	Emoji        string           `json:"emoji,omitempty"`
	Color        string           `json:"color,omitempty"`
	CategoryID   *string          `json:"categoryId,omitempty"`
	CategoryName *string          `json:"categoryName,omitempty"`
	Frequency    domain.Frequency `json:"frequency"`
	TargetCount  int              `json:"targetCount"`
	Position     int              `json:"position"`
	ArchivedAt   *time.Time       `json:"archivedAt,omitempty"`
	Streak       int              `json:"streak"`
	Shared       bool             `json:"shared"`
	ShareID      *string          `json:"shareId,omitempty"`
}

// toHabitDTO собирает read-model привычки. shareID == "" означает «не расшарена»
// (тогда Shared=false, ShareID=nil); categoryName == nil — привычка без категории.
func toHabitDTO(h domain.Habit, streak int, shareID string, categoryName *string) habitDTO {
	dto := habitDTO{
		ID:           h.ID,
		Title:        h.Title,
		Emoji:        h.Emoji,
		Color:        h.Color,
		CategoryID:   h.CategoryID,
		CategoryName: categoryName,
		Frequency:    h.Frequency,
		TargetCount:  h.TargetCount,
		Position:     h.Position,
		ArchivedAt:   h.ArchivedAt,
		Streak:       streak,
		Shared:       shareID != "",
	}
	if shareID != "" {
		dto.ShareID = &shareID
	}
	return dto
}

type createHabitReq struct {
	Title       string           `json:"title"`
	Emoji       string           `json:"emoji"`
	Color       string           `json:"color"`
	CategoryID  *string          `json:"categoryId"`
	Frequency   domain.Frequency `json:"frequency"`
	TargetCount int              `json:"targetCount"`
	// ClientID — идемпотентность создания (offline-outbox at-least-once):
	// повторная досылка того же create не плодит вторую привычку.
	ClientID string `json:"clientId"`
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

// identityDTO — привязанный способ входа. Subject наружу не отдаём:
// клиенту он не нужен, а для email-провайдера дублирует email.
type identityDTO struct {
	Provider  string    `json:"provider"`
	Email     string    `json:"email,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

func toIdentityDTO(i domain.Identity) identityDTO {
	return identityDTO{Provider: i.Provider, Email: i.Email, CreatedAt: i.CreatedAt}
}

type meDTO struct {
	ID          string        `json:"id"`
	Email       string        `json:"email,omitempty"`
	DisplayName string        `json:"displayName,omitempty"`
	CreatedAt   time.Time     `json:"createdAt"`
	Identities  []identityDTO `json:"identities"`
}

func toMeDTO(u domain.User, idents []domain.Identity) meDTO {
	out := meDTO{ID: u.ID, Email: u.Email, DisplayName: u.DisplayName,
		CreatedAt: u.CreatedAt, Identities: make([]identityDTO, 0, len(idents))}
	for _, i := range idents {
		out.Identities = append(out.Identities, toIdentityDTO(i))
	}
	return out
}

// exportDTO — полная выгрузка данных аккаунта (переносимость/GDPR).
type exportDTO struct {
	User        meDTO           `json:"user"`
	Habits      []habitDTO      `json:"habits"`
	Completions []completionDTO `json:"completions"`
	Categories  []categoryDTO   `json:"categories"`
	ShareIDs    []string        `json:"shareIds"`
	ExportedAt  time.Time       `json:"exportedAt"`
}

func toExportDTO(e domain.UserExport) exportDTO {
	out := exportDTO{
		User:        toMeDTO(e.User, e.Identities),
		Habits:      make([]habitDTO, 0, len(e.Habits)),
		Completions: make([]completionDTO, 0, len(e.Completions)),
		Categories:  make([]categoryDTO, 0, len(e.Categories)),
		ShareIDs:    make([]string, 0, len(e.Shares)),
		ExportedAt:  time.Now().UTC(),
	}
	for _, h := range e.Habits {
		out.Habits = append(out.Habits, toHabitDTO(h, 0, "", nil))
	}
	for _, c := range e.Completions {
		out.Completions = append(out.Completions, toCompletionDTO(c))
	}
	for _, c := range e.Categories {
		out.Categories = append(out.Categories, categoryDTO{ID: c.ID, Name: c.Name, Color: c.Color, Position: c.Position})
	}
	for _, s := range e.Shares {
		out.ShareIDs = append(out.ShareIDs, s.ID)
	}
	return out
}
