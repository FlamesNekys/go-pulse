package telegram

import (
	"fmt"
	"strings"
)

// Lang — поддерживаемая локаль бота. EN — дефолт и фоллбэк, RU — вторая.
type Lang string

const (
	LangEN Lang = "en"
	LangRU Lang = "ru"
)

// resolveLang приводит код локали (Telegram LanguageCode или сохранённый выбор)
// к поддерживаемой. Всё, что начинается с "ru" — русский, остальное — английский.
func resolveLang(code string) Lang {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(code)), "ru") {
		return LangRU
	}
	return LangEN
}

type msgKey int

const (
	// команды (описания в меню)
	keyCmdToday msgKey = iota
	keyCmdStats
	keyCmdReminders
	keyCmdApp
	keyCmdLanguage
	keyCmdHelp

	// /start, привязка, deep-link login
	keyStartWelcome
	keyStartBadCode
	keyStartLinkError
	keyStartLinked
	keyStartIdentityTaken
	keyStartIdentityConflict
	keyLoginUnavailable
	keyLoginResolveError
	keyLoginExpired
	keyLoginError
	keyLoginDone

	// /done (легаси быстрый чек-ин по id)
	keyDoneUsage
	keyDoneNeedsLink
	keyDoneNotFound
	keyDoneError
	keyDoneOk

	// общие
	keyNeedsLink
	keyErrGeneric

	// /today (vital-monitor редизайн)
	keyTodayHeader
	keyTodaySummary
	keyTodayEmpty
	keyBtnRefresh
	keyBtnOpenApp
	keyToggleDone
	keyToggleUndone
	keyPulseFull // «весь день закрыт» (все done)
	keyPulseSome // «ещё %d» (частично)
	keyPulseNone // «ровная линия» (ноль)
	keyWeekTag   // краткий тег недельного спарклайна («7d»/«7д»)
	keyDoneLabel // подпись под баром «done/сделано»

	// /stats
	keyStatsHeader
	keyStatsWeek
	keyStatsBest
	keyStatsEmpty
	keyStatsDoneToday
	keyStatsRecord
	keyStatsLongest

	// /language
	keyLanguagePrompt
	keyLanguageSet
	keyBtnLangEN
	keyBtnLangRU

	// /help
	keyHelp

	// /app + меню
	keyAppPrompt
	keyAppUnavailable
	keyMenuButton

	// nudge + digest
	keyNudgeIntro
	keyDigestHeader
	keyDigestTotal

	// /settings (напоминания)
	keySettingsTitle
	keySettingsTz
	keySettingsReminder
	keySettingsReminderOff
	keySettingsReminderDefault
	keySettingsQuiet
	keySettingsSaved
	keyTzPrompt
	keyHourPrompt
	keyQuietPrompt
	keyBtnTz
	keyBtnReminder
	keyBtnQuiet
	keyBtnBack
	keyBtnOff
	keyBtnDefault
	keyBtnQuietOff

	// профиль бота
	keyBotDescription
	keyBotShortDescription

	keyCount // sentinel: число ключей каталога (для теста полноты)
)

// messages — двуязычный каталог. Ключ есть в обоих языках; tr при отсутствии RU
// падает на EN. %d/%s — параметры (см. соответствующие вызовы tr).
var messages = map[msgKey]map[Lang]string{
	keyCmdToday:     {LangEN: "Today's habits — one tap to check in", LangRU: "Привычки на сегодня — отметить в один тап"},
	keyCmdStats:     {LangEN: "Your streaks and weekly progress", LangRU: "Стрики и прогресс за неделю"},
	keyCmdReminders: {LangEN: "Timezone, reminder time and quiet hours", LangRU: "Таймзона, время напоминаний и тихие часы"},
	keyCmdApp:       {LangEN: "Open the Pulse app", LangRU: "Открыть приложение Pulse"},
	keyCmdLanguage:  {LangEN: "Change language", LangRU: "Сменить язык"},
	keyCmdHelp:      {LangEN: "How the bot works", LangRU: "Как работает бот"},

	keyStartWelcome: {
		LangEN: "🫀 <b>Pulse</b>\n\nHabits, one beat at a time. Check in right here in the chat, keep your streak alive, and get one gentle nudge a day.\n\n<b>Get on the pulse</b>\nGrab a link code in the app's settings, then send it here:\n<code>/start your-code</code>\n\nThen <b>/today</b> shows your habits — tap once to check in.",
		LangRU: "🫀 <b>Pulse</b>\n\nПривычки — по одному удару за раз. Отмечай прямо в чате, держи стрик живым и получай один мягкий пинок в день.\n\n<b>Поймать пульс</b>\nВозьми код привязки в настройках приложения и пришли его сюда:\n<code>/start твой-код</code>\n\nПосле этого <b>/today</b> покажет привычки — один тап, чтобы отметить.",
	},
	keyStartBadCode:          {LangEN: "That code didn't work or expired. Grab a fresh one in the app settings.", LangRU: "Код не подошёл или истёк. Возьми новый в настройках приложения."},
	keyStartLinkError:        {LangEN: "Couldn't link right now, try again later.", LangRU: "Не получилось привязать, попробуй позже."},
	keyStartLinked:           {LangEN: "✅ <b>On the pulse.</b> Telegram is linked.\nTap <b>/today</b> to check in your first habit.", LangRU: "✅ <b>Пульс пойман.</b> Telegram привязан.\nЖми <b>/today</b>, чтобы отметить первую привычку."},
	keyStartIdentityTaken:    {LangEN: "This Telegram is already linked to another Pulse account. Unlink it there first.", LangRU: "Этот Telegram уже привязан к другому аккаунту Pulse. Сначала отвяжи его там."},
	keyStartIdentityConflict: {LangEN: "Your account already has another Telegram linked.", LangRU: "К аккаунту уже привязан другой Telegram."},
	keyLoginUnavailable:      {LangEN: "Sign-in via the bot is unavailable right now.", LangRU: "Вход через бота сейчас недоступен."},
	keyLoginResolveError:     {LangEN: "Couldn't sign in. Go back to the app and try again.", LangRU: "Не получилось войти. Вернись в приложение и попробуй снова."},
	keyLoginExpired:          {LangEN: "The sign-in link expired. Request a new one in the app.", LangRU: "Ссылка входа устарела. Вернись в приложение и запроси новую."},
	keyLoginError:            {LangEN: "Couldn't sign in, try again later.", LangRU: "Не получилось войти, попробуй позже."},
	keyLoginDone:             {LangEN: "Done ✅ Head back to the app — sign-in will finish itself.", LangRU: "Готово ✅ Вернись в приложение — вход завершится сам."},

	keyDoneUsage:     {LangEN: "Usage: <code>/done habitId</code>. Easier: just tap /today.", LangRU: "Использование: <code>/done habitId</code>. Проще — жми /today."},
	keyDoneNeedsLink: {LangEN: "Link your account first: get a code in the app settings, then <code>/start your-code</code>.", LangRU: "Сначала привяжи аккаунт: код — в настройках приложения, затем <code>/start твой-код</code>."},
	keyDoneNotFound:  {LangEN: "Habit not found.", LangRU: "Привычка не найдена."},
	keyDoneError:     {LangEN: "Couldn't check in, try again later.", LangRU: "Не получилось отметить, попробуй позже."},
	keyDoneOk:        {LangEN: "Checked in ✅", LangRU: "Отметил ✅"},

	keyNeedsLink:  {LangEN: "Link your Pulse account first: get a code in the app settings, then send <code>/start your-code</code>.", LangRU: "Сначала привяжи аккаунт Pulse: код — в настройках приложения, затем пришли <code>/start твой-код</code>."},
	keyErrGeneric: {LangEN: "Something went wrong, try again later.", LangRU: "Что-то пошло не так, попробуй позже."},

	keyTodayHeader:  {LangEN: "🫀 <b>Pulse</b> · %s", LangRU: "🫀 <b>Pulse</b> · %s"},
	keyTodaySummary: {LangEN: "Done: %d of %d", LangRU: "Сделано: %d из %d"},
	keyTodayEmpty:   {LangEN: "No habits on the monitor yet. Add a few in the app and come back 👇", LangRU: "На мониторе пока пусто. Добавь пару привычек в приложении и возвращайся 👇"},
	keyBtnRefresh:   {LangEN: "↻ Refresh", LangRU: "↻ Обновить"},
	keyBtnOpenApp:   {LangEN: "Open app ▸", LangRU: "Открыть ▸"},
	keyToggleDone:   {LangEN: "Beat logged 🔥", LangRU: "Удар засчитан 🔥"},
	keyToggleUndone: {LangEN: "Beat cleared", LangRU: "Удар снят"},
	keyPulseFull:    {LangEN: "Full beat — the whole day, closed.", LangRU: "Полный удар — весь день закрыт."},
	keyPulseSome:    {LangEN: "Steady rhythm — %d more to go.", LangRU: "Ровный ритм — ещё %d."},
	keyPulseNone:    {LangEN: "Flatline. One tap starts the beat.", LangRU: "Ровная линия. Один тап — и пошёл ритм."},
	keyWeekTag:      {LangEN: "7d", LangRU: "7д"},
	keyDoneLabel:    {LangEN: "done", LangRU: "готово"},

	keyStatsHeader:    {LangEN: "📊 <b>Your rhythm</b>", LangRU: "📊 <b>Твой ритм</b>"},
	keyStatsWeek:      {LangEN: "<b>%d</b> beats this week", LangRU: "<b>%d</b> ударов за неделю"},
	keyStatsBest:      {LangEN: "Top streak · <b>%s</b> 🔥%d", LangRU: "Лучшая серия · <b>%s</b> 🔥%d"},
	keyStatsEmpty:     {LangEN: "The monitor's quiet — no habits yet. Add some in the app.", LangRU: "Монитор молчит — привычек пока нет. Добавь их в приложении."},
	keyStatsDoneToday: {LangEN: "done today", LangRU: "сделано сегодня"},
	keyStatsRecord:    {LangEN: "best %d", LangRU: "рекорд %d"},
	keyStatsLongest:   {LangEN: "Record run · <b>%s</b> 🔥%d", LangRU: "Рекорд серии · <b>%s</b> 🔥%d"},

	keyLanguagePrompt: {LangEN: "Choose a language:", LangRU: "Выбери язык:"},
	keyLanguageSet:    {LangEN: "Language set to English 🇬🇧", LangRU: "Язык переключён на русский 🇷🇺"},
	keyBtnLangEN:      {LangEN: "English", LangRU: "English"},
	keyBtnLangRU:      {LangEN: "Русский", LangRU: "Русский"},

	keyHelp: {
		LangEN: "🫀 <b>Pulse</b> — keep your habits on a steady beat.\n\n<b>/today</b> — today's monitor; tap a habit to log its beat, tap again to clear.\n<b>/stats</b> — streaks and your weekly rhythm.\n<b>/reminders</b> — timezone, nudge time, quiet hours.\n<b>/app</b> — open the full app.\n<b>/language</b> — switch language.\n\nStreaks 🔥 climb with every day in a row. Everything syncs with the app the instant you tap.",
		LangRU: "🫀 <b>Pulse</b> — держи привычки на ровном ритме.\n\n<b>/today</b> — монитор на сегодня; тап по привычке засчитывает удар, ещё тап — снимает.\n<b>/stats</b> — стрики и ритм недели.\n<b>/reminders</b> — таймзона, время пинка, тихие часы.\n<b>/app</b> — открыть полное приложение.\n<b>/language</b> — сменить язык.\n\nСтрики 🔥 растут с каждым днём подряд. Всё синхронизируется с приложением мгновенно.",
	},

	keyAppPrompt:      {LangEN: "Open the Pulse app 👇", LangRU: "Открой приложение Pulse 👇"},
	keyAppUnavailable: {LangEN: "The app link isn't configured yet.", LangRU: "Ссылка на приложение пока не настроена."},
	keyMenuButton:     {LangEN: "Pulse", LangRU: "Pulse"},

	keyNudgeIntro:   {LangEN: "🌅 <b>Morning.</b> The monitor's ready when you are.", LangRU: "🌅 <b>Утро.</b> Монитор готов, когда готов ты."},
	keyDigestHeader: {LangEN: "📅 <b>Your week on the monitor</b>", LangRU: "📅 <b>Твоя неделя на мониторе</b>"},
	keyDigestTotal:  {LangEN: "<b>%d</b> beats over 7 days", LangRU: "<b>%d</b> ударов за 7 дней"},

	keySettingsTitle:           {LangEN: "⚙️ Reminder settings", LangRU: "⚙️ Настройки напоминаний"},
	keySettingsTz:              {LangEN: "🌍 Timezone: %s", LangRU: "🌍 Таймзона: %s"},
	keySettingsReminder:        {LangEN: "⏰ Reminder: %s", LangRU: "⏰ Напоминание: %s"},
	keySettingsReminderOff:     {LangEN: "off", LangRU: "выкл."},
	keySettingsReminderDefault: {LangEN: "%s (default)", LangRU: "%s (по умолчанию)"},
	keySettingsQuiet:           {LangEN: "🌙 Quiet hours: %s", LangRU: "🌙 Тихие часы: %s"},
	keySettingsSaved:           {LangEN: "Saved ✅", LangRU: "Сохранено ✅"},
	keyTzPrompt:                {LangEN: "Choose your timezone:", LangRU: "Выбери таймзону:"},
	keyHourPrompt:              {LangEN: "Choose your reminder time (local):", LangRU: "Выбери время напоминания (локальное):"},
	keyQuietPrompt:             {LangEN: "Choose quiet hours (no reminders):", LangRU: "Выбери тихие часы (без напоминаний):"},
	keyBtnTz:                   {LangEN: "🌍 Timezone", LangRU: "🌍 Таймзона"},
	keyBtnReminder:             {LangEN: "⏰ Reminder time", LangRU: "⏰ Время напоминания"},
	keyBtnQuiet:                {LangEN: "🌙 Quiet hours", LangRU: "🌙 Тихие часы"},
	keyBtnBack:                 {LangEN: "‹ Back", LangRU: "‹ Назад"},
	keyBtnOff:                  {LangEN: "Turn off", LangRU: "Выключить"},
	keyBtnDefault:              {LangEN: "Default", LangRU: "По умолчанию"},
	keyBtnQuietOff:             {LangEN: "No quiet hours", LangRU: "Без тихих часов"},

	keyBotDescription: {
		LangEN: "Pulse helps you build habits 🫀 Check in with one tap right from the chat, keep your streaks alive, and get a gentle daily nudge. Link your account in the app settings, then send /today.",
		LangRU: "Pulse помогает держать привычки 🫀 Отмечай их в один тап прямо в чате, держи стрики и получай мягкое напоминание каждый день. Привяжи аккаунт в настройках приложения и жми /today.",
	},
	keyBotShortDescription: {
		LangEN: "Build habits with one-tap check-ins, streaks and daily nudges 🫀",
		LangRU: "Привычки в один тап: чек-ины, стрики и ежедневные напоминания 🫀",
	},
}

// tr переводит ключ на язык lang с EN-фоллбэком и подстановкой аргументов.
func tr(lang Lang, key msgKey, args ...any) string {
	forms, ok := messages[key]
	if !ok {
		return ""
	}
	s, ok := forms[lang]
	if !ok || s == "" {
		s = forms[LangEN]
	}
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}
