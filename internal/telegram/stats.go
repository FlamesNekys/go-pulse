package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/streak"
)

// statsView собирает сводку в TZ пользователя: активные привычки, отметки за
// 7 дней (1 Range), текущие стрики (GetMany + lazy-fill), исторический максимум
// серии (1 DoneDatesByUser + streak.Longest) и лучшую текущую/историческую серию.
// Тяжёлых запросов на привычку нет: чтения — константа по числу привычек.
func (bot *Bot) statsView(ctx context.Context, userID, today string, lang Lang) (string, error) {
	habits, err := bot.habits.List(ctx, userID, false)
	if err != nil {
		return "", fmt.Errorf("telegram: stats list: %w", err)
	}
	if len(habits) == 0 {
		return tr(lang, keyStatsEmpty), nil
	}
	weekStart := shiftDate(today, -6)
	comps, err := bot.comps.Range(ctx, userID, "", weekStart, today)
	if err != nil {
		return "", fmt.Errorf("telegram: stats range: %w", err)
	}
	weekCount := 0
	var week [7]int
	doneToday := make(map[string]bool, len(habits))
	for _, cmp := range comps {
		if cmp.Status != domain.StatusDone {
			continue
		}
		weekCount++
		if cmp.LocalDate == today {
			doneToday[cmp.HabitID] = true
		}
		if idx := dayIndex(weekStart, cmp.LocalDate); idx >= 0 && idx < 7 {
			week[idx]++
		}
	}
	ids := make([]string, 0, len(habits))
	for _, h := range habits {
		ids = append(ids, h.ID)
	}
	streaks := bot.resolveStreaks(ctx, ids, today)

	longest := map[string]int{}
	if byHabit, dErr := bot.comps.DoneDatesByUser(ctx, userID); dErr != nil {
		bot.log.WarnContext(ctx, "tg stats longest", "err", dErr) // деградация: без «рекордов»
	} else {
		for id, dates := range byHabit {
			longest[id] = streak.Longest(dates)
		}
	}

	var b strings.Builder
	b.WriteString(tr(lang, keyStatsHeader))
	b.WriteString("\n<code>")
	b.WriteString(tr(lang, keyWeekTag) + " " + weekSpark(week, len(habits)))
	b.WriteString("</code>  ")
	b.WriteString(tr(lang, keyStatsWeek, weekCount))
	b.WriteString("\n\n")

	bestTitle, bestStreak := "", 0
	recordTitle, recordStreak := "", 0
	for _, h := range habits {
		s := streaks[h.ID]
		emoji := h.Emoji
		if emoji == "" {
			emoji = "•"
		}
		b.WriteString(emoji + " <b>" + esc(h.Title) + "</b>  🔥" + strconv.Itoa(s))
		if best := longest[h.ID]; best > s {
			b.WriteString("  <i>" + tr(lang, keyStatsRecord, best) + "</i>")
		}
		if doneToday[h.ID] {
			b.WriteString("  ✅")
		}
		b.WriteString("\n")
		if s > bestStreak {
			bestStreak = s
			bestTitle = h.Title
		}
		if r := longest[h.ID]; r > recordStreak {
			recordStreak = r
			recordTitle = h.Title
		}
	}
	if bestStreak > 0 {
		b.WriteString("\n")
		b.WriteString(tr(lang, keyStatsBest, esc(bestTitle), bestStreak))
	}
	if recordStreak > 0 {
		b.WriteString("\n")
		b.WriteString(tr(lang, keyStatsLongest, esc(recordTitle), recordStreak))
	}
	return b.String(), nil
}

func (bot *Bot) handleStats(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())

	userID, err := bot.resolveUser(ctx, c)
	if errors.Is(err, domain.ErrNotFound) {
		return c.Send(tr(lang, keyNeedsLink))
	}
	if err != nil {
		bot.log.ErrorContext(ctx, "tg resolve user", "err", err)
		return c.Send(tr(lang, keyErrGeneric))
	}
	today := bot.prefsFor(ctx, userID).LocalDate(time.Now())
	text, err := bot.statsView(ctx, userID, today, lang)
	if err != nil {
		bot.log.ErrorContext(ctx, "tg stats", "err", err)
		return c.Send(tr(lang, keyErrGeneric))
	}
	return c.Send(text)
}

// shiftDate сдвигает YYYY-MM-DD на days дней (календарный сдвиг).
func shiftDate(date string, days int) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	return t.AddDate(0, 0, days).Format("2006-01-02")
}
