package telegram

import (
	"context"
	"errors"
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	tele "gopkg.in/telebot.v3"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/streak"
)

// todayItem — строка карточки /today: привычка + статус на дату + текущий стрик.
type todayItem struct {
	habit  domain.Habit
	done   bool
	streak int
}

// todayCard — данные карточки /today: строки-привычки + недельный ритм (доли
// done по 7 дням, индекс 6 = сегодня) для спарклайна.
type todayCard struct {
	items []todayItem
	week  [7]int
}

// loadTodayCard собирает карточку без N+1: List активных (1) + Range за 7 дней
// разом (1, покрывает и «сегодня», и спарклайн) + GetMany стриков (1, промахи —
// lazy-fill).
func (bot *Bot) loadTodayCard(ctx context.Context, userID, date string) (todayCard, error) {
	habits, err := bot.habits.List(ctx, userID, false)
	if err != nil {
		return todayCard{}, fmt.Errorf("telegram: list habits: %w", err)
	}
	weekStart := shiftDate(date, -6)
	comps, err := bot.comps.Range(ctx, userID, "", weekStart, date)
	if err != nil {
		return todayCard{}, fmt.Errorf("telegram: range completions: %w", err)
	}
	doneToday := make(map[string]bool, len(habits))
	var week [7]int
	for _, cmp := range comps {
		if cmp.Status != domain.StatusDone {
			continue
		}
		if cmp.LocalDate == date {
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
	streaks := bot.resolveStreaks(ctx, ids, date)
	items := make([]todayItem, 0, len(habits))
	for _, h := range habits {
		items = append(items, todayItem{habit: h, done: doneToday[h.ID], streak: streaks[h.ID]})
	}
	return todayCard{items: items, week: week}, nil
}

// dayIndex — смещение date от start в целых днях (даты — UTC-полночь, DST-safe).
func dayIndex(start, date string) int {
	s, e1 := time.Parse("2006-01-02", start)
	d, e2 := time.Parse("2006-01-02", date)
	if e1 != nil || e2 != nil {
		return -1
	}
	return int(math.Round(d.Sub(s).Hours() / 24))
}

// resolveStreaks — cache-aside: пачкой из кэша, промахи считаем из БД и греем кэш.
func (bot *Bot) resolveStreaks(ctx context.Context, ids []string, today string) map[string]int {
	out, err := bot.streaks.GetMany(ctx, ids)
	if err != nil {
		bot.log.WarnContext(ctx, "tg streaks getmany", "err", err)
		out = map[string]int{}
	}
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			out[id] = bot.refreshStreak(ctx, id, today)
		}
	}
	return out
}

// refreshStreak пересчитывает стрик одной привычки из committed-состояния БД
// (streak.Current — тот же расчёт, что у консьюмера) и кладёт в кэш.
func (bot *Bot) refreshStreak(ctx context.Context, habitID, today string) int {
	dates, err := bot.comps.RecentDates(ctx, habitID, 400)
	if err != nil {
		bot.log.WarnContext(ctx, "tg recent dates", "err", err)
		return 0
	}
	cur := streak.Current(today, dates)
	if setErr := bot.streaks.Set(ctx, habitID, cur); setErr != nil {
		bot.log.WarnContext(ctx, "tg cache streak", "err", setErr)
	}
	return cur
}

// toggle переключает отметку привычки на дату. Возвращает свежий стрик и новое
// состояние. Чек-ин — зеркало REST (Upsert + событие), снятие — Delete.
func (bot *Bot) toggle(ctx context.Context, userID, habitID, date string, currentlyDone bool) (int, bool, error) {
	if _, err := bot.habits.Get(ctx, userID, habitID); err != nil {
		return 0, currentlyDone, err
	}
	if currentlyDone {
		if err := bot.comps.Delete(ctx, userID, habitID, date); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return 0, currentlyDone, fmt.Errorf("telegram: delete completion: %w", err)
		}
		// ErrNotFound — отметки уже нет (гонка двойного тапа): считаем снятой.
	} else if err := bot.checkIn(ctx, userID, habitID, date); err != nil {
		return 0, currentlyDone, err
	}
	cur := bot.refreshStreak(ctx, habitID, date)
	bot.invalidateFeed(ctx, userID)
	return cur, !currentlyDone, nil
}

// toggleOn форсит отметку «сделано» (легаси /done): идемпотентно по (habit, date).
func (bot *Bot) toggleOn(ctx context.Context, userID, habitID, date string) (int, error) {
	if _, err := bot.habits.Get(ctx, userID, habitID); err != nil {
		return 0, err
	}
	if err := bot.checkIn(ctx, userID, habitID, date); err != nil {
		return 0, err
	}
	cur := bot.refreshStreak(ctx, habitID, date)
	bot.invalidateFeed(ctx, userID)
	return cur, nil
}

// checkIn повторяет путь REST applyCheckIn: синхронный Upsert (канон в БД) плюс
// публикация CompletionCreated (вехи/уведомления считает консьюмер). Владение
// проверяется вызывающим (habits.Get) — здесь только запись.
func (bot *Bot) checkIn(ctx context.Context, userID, habitID, date string) error {
	now := time.Now().UTC()
	comp := domain.Completion{
		ID:        uuid.NewString(),
		HabitID:   habitID,
		UserID:    userID,
		LocalDate: date,
		Value:     1,
		Status:    domain.StatusDone,
		ClientID:  "tg:" + habitID + ":" + date,
		CreatedAt: now,
	}
	if err := bot.comps.Upsert(ctx, comp); err != nil {
		return fmt.Errorf("telegram: upsert completion: %w", err)
	}
	evt := domain.CompletionCreated{
		HabitID:   habitID,
		UserID:    userID,
		LocalDate: date,
		Status:    string(domain.StatusDone),
		Value:     1,
		At:        now,
	}
	pubCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := bot.pub.Publish(pubCtx, habitID, evt); err != nil {
		bot.log.WarnContext(ctx, "tg publish completion", "err", err)
	}
	return nil
}

// invalidateFeed сбрасывает кэш веб-фида, чтобы фронт увидел свежий статус.
func (bot *Bot) invalidateFeed(ctx context.Context, userID string) {
	if bot.cache == nil {
		return
	}
	if err := bot.cache.Del(ctx, "feed:habits:"+userID); err != nil {
		bot.log.WarnContext(ctx, "tg feed invalidate", "err", err)
	}
}

// --- рендер (чистые функции) ---

func buildTodayMarkup(items []todayItem, date, webAppURL string, lang Lang) *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	rows := make([]tele.Row, 0, len(items)+1)
	for _, it := range items {
		rows = append(rows, m.Row(m.Data(todayButtonLabel(it), uniqueToggle, it.habit.ID, date)))
	}
	footer := tele.Row{m.Data(tr(lang, keyBtnRefresh), uniqueRefresh, date)}
	if webAppURL != "" {
		footer = append(footer, m.WebApp(tr(lang, keyBtnOpenApp), &tele.WebApp{URL: webAppURL}))
	}
	rows = append(rows, footer)
	m.Inline(rows...)
	return m
}

// todayButtonLabel — подпись inline-кнопки (plain text, БЕЗ HTML): статус-маркер
// + название + стрик у выполненных. ○ пусто / ✅ закрыто.
func todayButtonLabel(it todayItem) string {
	if it.done {
		s := "✅ " + it.habit.Title
		if it.streak > 0 {
			s += " · 🔥" + strconv.Itoa(it.streak)
		}
		return truncateRunes(s, 44)
	}
	return truncateRunes("○ "+it.habit.Title, 44)
}

// esc — HTML-экранирование юзер-контента (названия) для тел сообщений (ParseMode HTML).
func esc(s string) string { return html.EscapeString(s) }

// pulseBar — 8-сегментный прогресс-бар done/total (▰ заполнено, ▱ пусто).
func pulseBar(done, total int) string {
	const seg = 8
	if total <= 0 {
		return strings.Repeat("▱", seg)
	}
	fill := int(math.Round(float64(done) / float64(total) * seg))
	fill = max(0, min(seg, fill))
	return strings.Repeat("▰", fill) + strings.Repeat("▱", seg-fill)
}

// weekSpark — 7-символьный спарклайн: дневная доля done/total блоками ▁…█.
func weekSpark(week [7]int, total int) string {
	blocks := []rune("▁▂▃▄▅▆▇█")
	var b strings.Builder
	for _, c := range week {
		if total <= 0 || c <= 0 {
			b.WriteRune(blocks[0])
			continue
		}
		frac := math.Min(1, float64(c)/float64(total))
		b.WriteRune(blocks[int(math.Round(frac*float64(len(blocks)-1)))])
	}
	return b.String()
}

var weekdayShort = map[Lang][7]string{
	LangEN: {"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"},
	LangRU: {"вс", "пн", "вт", "ср", "чт", "пт", "сб"},
}
var monthShort = map[Lang][12]string{
	LangEN: {"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"},
	LangRU: {"янв", "фев", "мар", "апр", "мая", "июн", "июл", "авг", "сен", "окт", "ноя", "дек"},
}

// fmtDate — «Wed 15 Jul» / «ср 15 июл» из YYYY-MM-DD для шапки карточки.
func fmtDate(date string, lang Lang) string {
	t, err := time.Parse("2006-01-02", date)
	if err != nil {
		return date
	}
	wd, ok := weekdayShort[lang]
	if !ok {
		wd = weekdayShort[LangEN]
	}
	mo, ok := monthShort[lang]
	if !ok {
		mo = monthShort[LangEN]
	}
	return fmt.Sprintf("%s %d %s", wd[int(t.Weekday())], t.Day(), mo[int(t.Month())-1])
}

func brandLine(lang Lang, date string) string {
	return tr(lang, keyTodayHeader, fmtDate(date, lang))
}

// reactFire ставит нативную реакцию 🔥 на сообщение (флориш при закрытии дня).
func (bot *Bot) reactFire(msg *tele.Message) {
	if msg == nil {
		return
	}
	_, _ = bot.b.Raw("setMessageReaction", map[string]any{
		"chat_id":    msg.Chat.ID,
		"message_id": msg.ID,
		"reaction":   []map[string]string{{"type": "emoji", "emoji": "🔥"}},
	})
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

// todayText — карточка «vital monitor»: шапка + прогресс-бар дня + недельный
// спарклайн + одна строка «ритма». Названия привычек в теле не выводим (они в
// кнопках, plain-text), поэтому экранирование тут не нужно.
func todayText(card todayCard, date string, lang Lang) string {
	items := card.items
	if len(items) == 0 {
		return brandLine(lang, date) + "\n\n" + tr(lang, keyTodayEmpty)
	}
	done := 0
	for _, it := range items {
		if it.done {
			done++
		}
	}
	total := len(items)
	var b strings.Builder
	b.WriteString(brandLine(lang, date))
	b.WriteString("\n\n<code>")
	b.WriteString(pulseBar(done, total))
	b.WriteString("</code>  <b>")
	b.WriteString(strconv.Itoa(done) + "/" + strconv.Itoa(total))
	b.WriteString("</b> ")
	b.WriteString(tr(lang, keyDoneLabel))
	b.WriteString("\n<code>")
	b.WriteString(tr(lang, keyWeekTag) + " " + weekSpark(card.week, total))
	b.WriteString("</code>\n\n<i>")
	switch {
	case done == total:
		b.WriteString(tr(lang, keyPulseFull))
	case done == 0:
		b.WriteString(tr(lang, keyPulseNone))
	default:
		b.WriteString(tr(lang, keyPulseSome, total-done))
	}
	b.WriteString("</i>")
	return b.String()
}

func indexOfHabit(items []todayItem, habitID string) int {
	for i := range items {
		if items[i].habit.ID == habitID {
			return i
		}
	}
	return -1
}

// --- хендлеры ---

func (bot *Bot) handleToday(c tele.Context) error {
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
	date := bot.prefsFor(ctx, userID).LocalDate(time.Now())
	card, err := bot.loadTodayCard(ctx, userID, date)
	if err != nil {
		bot.log.ErrorContext(ctx, "tg today", "err", err)
		return c.Send(tr(lang, keyErrGeneric))
	}
	return c.Send(todayText(card, date, lang), buildTodayMarkup(card.items, date, bot.webAppURL, lang))
}

func (bot *Bot) handleRefresh(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())

	userID, err := bot.resolveUser(ctx, c)
	if err != nil {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyNeedsLink), ShowAlert: true})
	}
	date := bot.prefsFor(ctx, userID).LocalDate(time.Now())
	card, err := bot.loadTodayCard(ctx, userID, date)
	if err != nil {
		bot.log.ErrorContext(ctx, "tg refresh", "err", err)
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
	}
	bot.editToday(c, card, date, lang)
	return c.Respond()
}

func (bot *Bot) handleToggle(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())

	args := c.Args()
	if len(args) < 2 {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
	}
	habitID, date := args[0], args[1]

	userID, err := bot.resolveUser(ctx, c)
	if err != nil {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyNeedsLink), ShowAlert: true})
	}
	card, err := bot.loadTodayCard(ctx, userID, date)
	if err != nil {
		bot.log.ErrorContext(ctx, "tg toggle load", "err", err)
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
	}
	idx := indexOfHabit(card.items, habitID)
	if idx < 0 {
		bot.editToday(c, card, date, lang) // привычка исчезла — показываем актуальное
		return c.Respond()
	}
	newStreak, nowDone, err := bot.toggle(ctx, userID, habitID, date, card.items[idx].done)
	if err != nil {
		bot.log.ErrorContext(ctx, "tg toggle", "err", err)
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
	}
	card.items[idx].done = nowDone
	card.items[idx].streak = newStreak
	if nowDone {
		card.week[6]++ // сегодня — оптимистично в спарклайн
	} else if card.week[6] > 0 {
		card.week[6]--
	}
	bot.editToday(c, card, date, lang)

	// Закрыли весь день → нативная реакция 🔥 на карточку (делайт-флориш).
	if nowDone && allDone(card.items) {
		bot.reactFire(c.Message())
	}
	toast := tr(lang, keyToggleUndone)
	if nowDone {
		toast = tr(lang, keyToggleDone)
	}
	return c.Respond(&tele.CallbackResponse{Text: toast})
}

// editToday правит карточку на месте; если правка невозможна (старое сообщение) —
// шлёт свежую.
func (bot *Bot) editToday(c tele.Context, card todayCard, date string, lang Lang) {
	text := todayText(card, date, lang)
	markup := buildTodayMarkup(card.items, date, bot.webAppURL, lang)
	if err := c.Edit(text, markup); err != nil {
		_ = c.Send(text, markup)
	}
}
