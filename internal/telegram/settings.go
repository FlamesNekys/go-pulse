package telegram

import (
	"context"
	"strconv"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// Настройки напоминаний бота — inline-меню без conversation-state: каждое
// действие едет в callback-data, состояние не храним. Точное время/зону веб даёт
// в широком диапазоне; бот правит на удобной сетке (час) и пресетах.

// commonZones — курируемый список IANA-зон (охват основных смещений, включая
// получасовые). Технические имена одинаковы в обеих локалях — не i18n.
var commonZones = []string{
	"Etc/UTC",
	"Europe/London", "Europe/Berlin", "Europe/Moscow", "Europe/Kyiv",
	"Asia/Tehran", "Asia/Dubai", "Asia/Karachi", "Asia/Kolkata",
	"Asia/Almaty", "Asia/Bangkok", "Asia/Shanghai", "Asia/Tokyo",
	"Australia/Sydney",
	"America/Sao_Paulo", "America/New_York", "America/Chicago",
	"America/Denver", "America/Los_Angeles", "Pacific/Honolulu",
}

// quietPresets — «from-to» пресеты тихих часов (значение "off" = выключено).
var quietPresets = []string{"22:00-07:00", "23:00-07:00", "23:00-08:00", "00:00-08:00", "01:00-09:00"}

func (bot *Bot) handleSettings(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())

	userID, err := bot.resolveUser(ctx, c)
	if err != nil {
		return c.Send(tr(lang, keyNeedsLink))
	}
	p := bot.prefsFor(ctx, userID)
	text, markup := bot.settingsMenu(p, lang)
	return c.Send(text, markup)
}

// respondPrefsMenu перечитывает prefs и правит меню на месте (после мутации).
func (bot *Bot) respondPrefsMenu(ctx context.Context, c tele.Context, lang Lang, toast string) error {
	userID, err := bot.resolveUser(ctx, c)
	if err != nil {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyNeedsLink), ShowAlert: true})
	}
	p := bot.prefsFor(ctx, userID)
	text, markup := bot.settingsMenu(p, lang)
	if editErr := c.Edit(text, markup); editErr != nil {
		_ = c.Send(text, markup)
	}
	return c.Respond(&tele.CallbackResponse{Text: toast})
}

func (bot *Bot) handleSettingsCB(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	return bot.respondPrefsMenu(ctx, c, bot.langFor(ctx, c.Sender()), "")
}

// --- под-меню (правка на месте) ---

func (bot *Bot) handleTzMenu(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())
	if _, err := bot.resolveUser(ctx, c); err != nil {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyNeedsLink), ShowAlert: true})
	}
	_ = c.Edit(tr(lang, keyTzPrompt), tzMenuMarkup(lang))
	return c.Respond()
}

func (bot *Bot) handleHourMenu(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())
	if _, err := bot.resolveUser(ctx, c); err != nil {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyNeedsLink), ShowAlert: true})
	}
	_ = c.Edit(tr(lang, keyHourPrompt), hourMenuMarkup(lang))
	return c.Respond()
}

func (bot *Bot) handleQuietMenu(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())
	if _, err := bot.resolveUser(ctx, c); err != nil {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyNeedsLink), ShowAlert: true})
	}
	_ = c.Edit(tr(lang, keyQuietPrompt), quietMenuMarkup(lang))
	return c.Respond()
}

// --- мутации ---

func (bot *Bot) handleSetTz(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())
	tz := c.Data()
	if _, err := time.LoadLocation(tz); err != nil { // валидация IANA
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
	}
	userID, err := bot.resolveUser(ctx, c)
	if err != nil {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyNeedsLink), ShowAlert: true})
	}
	if err := bot.prefs.SetTimezone(ctx, userID, tz); err != nil {
		bot.log.ErrorContext(ctx, "tg set tz", "err", err)
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
	}
	return bot.respondPrefsMenu(ctx, c, lang, tr(lang, keySettingsSaved))
}

func (bot *Bot) handleSetHour(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())
	hour, ok := parseHourChoice(c.Data())
	if !ok {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
	}
	userID, err := bot.resolveUser(ctx, c)
	if err != nil {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyNeedsLink), ShowAlert: true})
	}
	if err := bot.prefs.SetNudgeHour(ctx, userID, hour); err != nil {
		bot.log.ErrorContext(ctx, "tg set hour", "err", err)
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
	}
	return bot.respondPrefsMenu(ctx, c, lang, tr(lang, keySettingsSaved))
}

func (bot *Bot) handleSetQuiet(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())
	from, to, ok := parseQuietChoice(c.Data())
	if !ok {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
	}
	userID, err := bot.resolveUser(ctx, c)
	if err != nil {
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyNeedsLink), ShowAlert: true})
	}
	if err := bot.prefs.SetQuietHours(ctx, userID, from, to); err != nil {
		bot.log.ErrorContext(ctx, "tg set quiet", "err", err)
		return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
	}
	return bot.respondPrefsMenu(ctx, c, lang, tr(lang, keySettingsSaved))
}

// parseHourChoice: "off" => *(-1) выключено; "def" => nil (глобальный дефолт);
// "0".."23" => конкретный локальный час.
func parseHourChoice(s string) (*int, bool) {
	switch s {
	case "def":
		return nil, true
	case "off":
		off := -1
		return &off, true
	}
	h, err := strconv.Atoi(s)
	if err != nil || h < 0 || h > 23 {
		return nil, false
	}
	return &h, true
}

// parseQuietChoice: "off" => from==to (тихих часов нет); "HH:MM-HH:MM" => окно.
func parseQuietChoice(s string) (from, to string, ok bool) {
	if s == "off" {
		return "00:00", "00:00", true
	}
	parts := strings.SplitN(s, "-", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	if _, ok := domain.ParseHHMM(parts[0]); !ok {
		return "", "", false
	}
	if _, ok := domain.ParseHHMM(parts[1]); !ok {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// --- рендер ---

func (bot *Bot) settingsMenu(p domain.UserPrefs, lang Lang) (string, *tele.ReplyMarkup) {
	var b strings.Builder
	b.WriteString(tr(lang, keySettingsTitle))
	b.WriteString("\n\n")
	b.WriteString(tr(lang, keySettingsTz, tzLabel(p)))
	b.WriteString("\n")
	b.WriteString(tr(lang, keySettingsReminder, bot.reminderLabel(p, lang)))
	b.WriteString("\n")
	b.WriteString(tr(lang, keySettingsQuiet, quietLabel(p, lang)))

	m := &tele.ReplyMarkup{}
	rows := []tele.Row{
		m.Row(m.Data(tr(lang, keyBtnTz), uniqueTzMenu)),
		m.Row(m.Data(tr(lang, keyBtnReminder), uniqueHourMenu)),
		m.Row(m.Data(tr(lang, keyBtnQuiet), uniqueQuietMenu)),
	}
	if bot.webAppURL != "" {
		rows = append(rows, m.Row(m.WebApp(tr(lang, keyBtnOpenApp), &tele.WebApp{URL: bot.webAppURL})))
	}
	m.Inline(rows...)
	return b.String(), m
}

func tzMenuMarkup(lang Lang) *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	rows := make([]tele.Row, 0, len(commonZones)/2+2)
	for i := 0; i < len(commonZones); i += 2 {
		row := tele.Row{m.Data(zoneLabel(commonZones[i]), uniqueSetTz, commonZones[i])}
		if i+1 < len(commonZones) {
			row = append(row, m.Data(zoneLabel(commonZones[i+1]), uniqueSetTz, commonZones[i+1]))
		}
		rows = append(rows, row)
	}
	rows = append(rows, m.Row(m.Data(tr(lang, keyBtnBack), uniqueSettings)))
	m.Inline(rows...)
	return m
}

func hourMenuMarkup(lang Lang) *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	rows := make([]tele.Row, 0, 8)
	for h := 0; h < 24; h += 4 {
		row := make(tele.Row, 0, 4)
		for j := h; j < h+4; j++ {
			row = append(row, m.Data(hourLabel(j), uniqueSetHour, strconv.Itoa(j)))
		}
		rows = append(rows, row)
	}
	rows = append(rows,
		m.Row(m.Data(tr(lang, keyBtnDefault), uniqueSetHour, "def"), m.Data(tr(lang, keyBtnOff), uniqueSetHour, "off")),
		m.Row(m.Data(tr(lang, keyBtnBack), uniqueSettings)),
	)
	m.Inline(rows...)
	return m
}

func quietMenuMarkup(lang Lang) *tele.ReplyMarkup {
	m := &tele.ReplyMarkup{}
	rows := make([]tele.Row, 0, len(quietPresets)+2)
	for _, preset := range quietPresets {
		rows = append(rows, m.Row(m.Data(quietPresetLabel(preset), uniqueSetQuiet, preset)))
	}
	rows = append(rows,
		m.Row(m.Data(tr(lang, keyBtnQuietOff), uniqueSetQuiet, "off")),
		m.Row(m.Data(tr(lang, keyBtnBack), uniqueSettings)),
	)
	m.Inline(rows...)
	return m
}

// --- лейблы ---

func tzLabel(p domain.UserPrefs) string {
	tz := p.Timezone
	if tz == "" {
		tz = domain.DefaultTimezone
	}
	return zoneLabel(tz)
}

// zoneLabel — "Europe/Moscow (+03:00)" с текущим смещением зоны.
func zoneLabel(tz string) string {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return tz
	}
	return tz + " (" + time.Now().In(loc).Format("-07:00") + ")"
}

func (bot *Bot) reminderLabel(p domain.UserPrefs, lang Lang) string {
	hour, enabled := p.EffectiveNudgeHour(bot.sched.NudgeHour)
	if !enabled {
		return tr(lang, keySettingsReminderOff)
	}
	label := hourLabel(hour)
	if p.NudgeHour == nil {
		return tr(lang, keySettingsReminderDefault, label)
	}
	return label
}

func quietLabel(p domain.UserPrefs, lang Lang) string {
	if p.QuietFrom == "" || p.QuietTo == "" || p.QuietFrom == p.QuietTo {
		return tr(lang, keySettingsReminderOff)
	}
	return p.QuietFrom + "–" + p.QuietTo
}

func quietPresetLabel(preset string) string {
	return strings.Replace(preset, "-", "–", 1)
}

func hourLabel(h int) string {
	if h < 10 {
		return "0" + strconv.Itoa(h) + ":00"
	}
	return strconv.Itoa(h) + ":00"
}
