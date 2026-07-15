package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// sendDigest шлёт недельную сводку отдельным сообщением. Дедуп — одна доставка
// на пользователя в ISO-неделю. Пустым (нет активных привычек) не беспокоим.
func (bot *Bot) sendDigest(ctx context.Context, userID string, tgID int64, local time.Time) bool {
	lang := bot.langFor(ctx, &tele.User{ID: tgID})
	text, ok, err := bot.digestText(ctx, userID, local, lang)
	if err != nil {
		bot.log.WarnContext(ctx, "tg digest build", "err", err, "userId", userID)
		return false
	}
	if !ok {
		return false
	}
	year, week := local.ISOWeek()
	key := fmt.Sprintf("tg:digest:%d:%d-%02d", tgID, year, week)
	if !bot.claimOnce(ctx, key, 8*24*time.Hour) {
		return false
	}
	var sendErr error
	if markup := bot.appMarkup(lang); markup != nil {
		_, sendErr = bot.b.Send(tele.ChatID(tgID), text, markup)
	} else {
		_, sendErr = bot.b.Send(tele.ChatID(tgID), text)
	}
	if sendErr != nil {
		bot.log.WarnContext(ctx, "tg digest send", "err", sendErr, "chatId", tgID)
		return false
	}
	return true
}

// digestText строит недельную сводку в TZ пользователя: всего чек-инов за 7 дней
// и по каждой привычке «N/7 + текущий стрик». ok=false => нет активных привычек.
func (bot *Bot) digestText(ctx context.Context, userID string, local time.Time, lang Lang) (string, bool, error) {
	today := local.Format("2006-01-02")
	weekStart := shiftDate(today, -6)
	habits, err := bot.habits.List(ctx, userID, false)
	if err != nil {
		return "", false, fmt.Errorf("telegram: digest list: %w", err)
	}
	if len(habits) == 0 {
		return "", false, nil
	}
	comps, err := bot.comps.Range(ctx, userID, "", weekStart, today)
	if err != nil {
		return "", false, fmt.Errorf("telegram: digest range: %w", err)
	}
	perHabit := make(map[string]int, len(habits))
	var week [7]int
	total := 0
	for _, cmp := range comps {
		if cmp.Status == domain.StatusDone {
			perHabit[cmp.HabitID]++
			total++
			if idx := dayIndex(weekStart, cmp.LocalDate); idx >= 0 && idx < 7 {
				week[idx]++
			}
		}
	}
	ids := make([]string, 0, len(habits))
	for _, h := range habits {
		ids = append(ids, h.ID)
	}
	streaks := bot.resolveStreaks(ctx, ids, today)

	var b strings.Builder
	b.WriteString(tr(lang, keyDigestHeader))
	b.WriteString("\n<code>")
	b.WriteString(tr(lang, keyWeekTag) + " " + weekSpark(week, len(habits)))
	b.WriteString("</code>  ")
	b.WriteString(tr(lang, keyDigestTotal, total))
	b.WriteString("\n\n")
	for _, h := range habits {
		emoji := h.Emoji
		if emoji == "" {
			emoji = "•"
		}
		b.WriteString(emoji + " <b>" + esc(h.Title) + "</b>  " + strconv.Itoa(perHabit[h.ID]) + "/7")
		if s := streaks[h.ID]; s > 0 {
			b.WriteString("  🔥" + strconv.Itoa(s))
		}
		b.WriteString("\n")
	}
	return b.String(), true, nil
}

// appMarkup — одно-кнопочная разметка «Открыть приложение» (web_app); nil без URL.
func (bot *Bot) appMarkup(lang Lang) *tele.ReplyMarkup {
	if bot.webAppURL == "" {
		return nil
	}
	m := &tele.ReplyMarkup{}
	m.Inline(m.Row(m.WebApp(tr(lang, keyBtnOpenApp), &tele.WebApp{URL: bot.webAppURL})))
	return m
}
