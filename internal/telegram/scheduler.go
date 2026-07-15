package telegram

import (
	"context"
	"strconv"
	"time"

	tele "gopkg.in/telebot.v3"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// SchedulerConfig — глобальные дефолты расписания; per-user предпочтения их
// переопределяют (см. domain.UserPrefs).
type SchedulerConfig struct {
	NudgeHour     int // локальный час пинка по умолчанию; <0 => пинок по умолчанию выключен
	DigestWeekday int // день недельного дайджеста (0=Вс..6=Сб, как time.Weekday); <0 => выключен
	DigestHour    int // локальный час дайджеста
}

const (
	// Тик планировщика. Даёт per-user доставку в ЛОКАЛЬНЫЙ час без глобального
	// UTC-часа: на каждом тике сверяем локальное время каждого пользователя.
	schedulerTick = 15 * time.Minute
	// Пауза между отправками — держим ~20 msg/s под лимитами Telegram.
	schedulerPace = 50 * time.Millisecond
)

// StartScheduler запускает тик-планировщик пинка/дайджеста с учётом per-user TZ,
// времени и тихих часов (конфиг — bot.sched из Deps). Крутится всегда: даже при
// выключенных глобальных дефолтах персональные напоминания из /reminders должны
// срабатывать. Тик дешёвый (раз в 15 мин, 1 чтение identities + 1 prefs) и на
// пустом наборе привязок сразу выходит.
func (bot *Bot) StartScheduler(ctx context.Context) {
	if bot.idents == nil {
		bot.log.WarnContext(ctx, "tg scheduler disabled: no identity lister")
		return
	}
	go bot.scheduleLoop(ctx)
}

func (bot *Bot) scheduleLoop(ctx context.Context) {
	t := time.NewTicker(schedulerTick)
	defer t.Stop()
	// Первый прогон сразу: рестарт в «час пинка» не должен пропустить день
	// (дедуп по Redis защитит от повтора внутри того же дня/недели).
	bot.runSchedule(ctx, time.Now())
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			bot.runSchedule(ctx, now)
		}
	}
}

// runSchedule на одном тике решает по каждой telegram-привязке, наступил ли её
// ЛОКАЛЬНЫЙ час пинка/дайджеста, и шлёт (с дедупом). Чтения — 1 (identities) + 1
// (prefs пачкой), без N+1.
func (bot *Bot) runSchedule(ctx context.Context, now time.Time) {
	cfg := bot.sched
	idents, err := bot.idents.ListIdentitiesByProvider(ctx, provTelegram)
	if err != nil {
		bot.log.WarnContext(ctx, "tg scheduler list identities", "err", err)
		return
	}
	if len(idents) == 0 {
		return
	}
	userIDs := make([]string, 0, len(idents))
	for _, id := range idents {
		userIDs = append(userIDs, id.UserID)
	}
	prefs := map[string]domain.UserPrefs{}
	if bot.prefs != nil {
		if p, perr := bot.prefs.ListPrefs(ctx, userIDs); perr != nil {
			bot.log.WarnContext(ctx, "tg scheduler list prefs", "err", perr)
		} else {
			prefs = p
		}
	}

	nudges, digests := 0, 0
	for _, id := range idents {
		select {
		case <-ctx.Done():
			return
		default:
		}
		tgID, perr := strconv.ParseInt(id.Subject, 10, 64)
		if perr != nil {
			continue
		}
		p := prefs[id.UserID]
		if p.Timezone == "" {
			p.Timezone = domain.DefaultTimezone // отсутствующие prefs => UTC-дефолты
		}
		local := now.In(p.Location())

		sent := false
		if dueNudge(cfg, p, local) && bot.sendNudge(ctx, id.UserID, tgID, local) {
			nudges++
			sent = true
		}
		// Пинок и дайджест в один тик не совмещаем (не спамим двумя сообщениями).
		if !sent && dueDigest(cfg, p, local) && bot.sendDigest(ctx, id.UserID, tgID, local) {
			digests++
			sent = true
		}
		if sent {
			time.Sleep(schedulerPace)
		}
	}
	if nudges+digests > 0 {
		bot.log.InfoContext(ctx, "tg scheduler tick",
			"nudges", nudges, "digests", digests, "recipients", len(idents))
	}
}

// dueNudge — наступил ли локальный час пинка (и не в тихие часы).
func dueNudge(cfg SchedulerConfig, p domain.UserPrefs, local time.Time) bool {
	hour, enabled := p.EffectiveNudgeHour(cfg.NudgeHour)
	if !enabled || local.Hour() != hour {
		return false
	}
	return !p.InQuietHours(local)
}

// dueDigest — сегодня день дайджеста и наступил его локальный час (и не тихо).
// Явное отключение пинка пользователем гасит и дайджест.
func dueDigest(cfg SchedulerConfig, p domain.UserPrefs, local time.Time) bool {
	if cfg.DigestWeekday < 0 || cfg.DigestWeekday > 6 || p.NudgeDisabledByUser() {
		return false
	}
	if int(local.Weekday()) != cfg.DigestWeekday || local.Hour() != cfg.DigestHour {
		return false
	}
	return !p.InQuietHours(local)
}

// sendNudge шлёт утреннюю today-карточку. Не беспокоим тех, у кого нет активных
// привычек или уже всё сделано. Дедуп — одна доставка на пользователя в сутки.
func (bot *Bot) sendNudge(ctx context.Context, userID string, tgID int64, local time.Time) bool {
	date := local.Format("2006-01-02")
	card, err := bot.loadTodayCard(ctx, userID, date)
	if err != nil {
		bot.log.WarnContext(ctx, "tg nudge load", "err", err, "userId", userID)
		return false
	}
	if len(card.items) == 0 || allDone(card.items) {
		return false
	}
	if !bot.claimOnce(ctx, "tg:nudge:"+strconv.FormatInt(tgID, 10)+":"+date, 26*time.Hour) {
		return false
	}
	lang := bot.langFor(ctx, &tele.User{ID: tgID})
	text := tr(lang, keyNudgeIntro) + "\n\n" + todayText(card, date, lang)
	markup := buildTodayMarkup(card.items, date, bot.webAppURL, lang)
	if _, sendErr := bot.b.Send(tele.ChatID(tgID), text, markup); sendErr != nil {
		bot.log.WarnContext(ctx, "tg nudge send", "err", sendErr, "chatId", tgID)
		return false
	}
	return true
}

// claimOnce — идемпотентность доставки через дедупер. При отсутствии/сбое
// дедупера доставляем (пропущенное напоминание хуже редкого повтора).
func (bot *Bot) claimOnce(ctx context.Context, key string, ttl time.Duration) bool {
	if bot.dedup == nil {
		return true
	}
	ok, err := bot.dedup.Once(ctx, key, ttl)
	if err != nil {
		bot.log.WarnContext(ctx, "tg dedup", "err", err)
		return true
	}
	return ok
}

func allDone(items []todayItem) bool {
	for _, it := range items {
		if !it.done {
			return false
		}
	}
	return true
}
