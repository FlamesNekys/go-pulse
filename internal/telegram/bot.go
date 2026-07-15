// Package telegram — Telegram-бот Pulse на telebot.v3.
//
// Бот нативно закрывает быстрые сценарии поверх существующего Mini App:
// привязка аккаунта (/start <code>), one-tap чек-ин из чата (/today с
// inline-кнопками-тогглами), стрики, статистика, настройки напоминаний и
// утренний «пинок»/недельный дайджест. Веб-логику Mini App бот не дублирует —
// кнопка/меню web_app ведут на тот же фронт-URL.
//
// Инвариант канона: чек-ин повторяет путь REST — синхронный CompletionRepo.Upsert
// плюс публикация domain.CompletionCreated (единый контракт для всех каналов);
// снятие — CompletionRepo.Delete. Стрик считается в Go (streak.Current) и кешируется.
//
// «Сегодня» считается в таймзоне пользователя (domain.UserPrefs), а не в UTC.
// Планировщик пинка/дайджеста уважает per-user время и тихие часы. Режим
// доставки апдейтов — long polling (dev) или webhook (prod, ENV-гейт).
package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"

	"github.com/FlamesNekys/pulse-backend/internal/auth"
	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/events"
)

// HabitReader — список активных привычек и проверка владения.
type HabitReader interface {
	List(ctx context.Context, userID string, includeArchived bool) ([]domain.Habit, error)
	Get(ctx context.Context, userID, id string) (domain.Habit, error)
}

// CompletionRW — статус дня + канонический чек-ин/снятие + история для стриков.
type CompletionRW interface {
	Range(ctx context.Context, userID, habitID, from, to string) ([]domain.Completion, error)
	Upsert(ctx context.Context, c domain.Completion) error
	Delete(ctx context.Context, userID, habitID, localDate string) error
	RecentDates(ctx context.Context, habitID string, limit int) ([]string, error)
	DoneDatesByUser(ctx context.Context, userID string) (map[string][]string, error)
}

// StreakRW — кэш стриков (cache-aside): пачкой читаем, точечно освежаем.
type StreakRW interface {
	GetMany(ctx context.Context, habitIDs []string) (map[string]int, error)
	Set(ctx context.Context, habitID string, value int) error
}

// FeedCache — инвалидация кэша веб-фида после записи (консистентность с фронтом).
type FeedCache interface {
	Del(ctx context.Context, keys ...string) error
}

// Deduper — «первый раз за период» (SET NX + TTL): планировщик так не шлёт
// пинок/дайджест дважды на пользователя при нескольких тиках или рестарте.
type Deduper interface {
	Once(ctx context.Context, key string, ttl time.Duration) (bool, error)
}

// PrefsStore — предпочтения напоминаний (таймзона, час пинка, тихие часы).
type PrefsStore interface {
	GetPrefs(ctx context.Context, userID string) (domain.UserPrefs, error)
	ListPrefs(ctx context.Context, userIDs []string) (map[string]domain.UserPrefs, error)
	SetTimezone(ctx context.Context, userID, tz string) error
	SetNudgeHour(ctx context.Context, userID string, hour *int) error
	SetQuietHours(ctx context.Context, userID, from, to string) error
}

// UserLinker — резолв и привязка identity (реализует postgres.AuthRepo).
type UserLinker interface {
	FindUserIDByIdentity(ctx context.Context, provider, subject string) (string, error)
	LinkIdentity(ctx context.Context, userID string, c domain.IdentityClaim) (domain.Identity, error)
	ResolveIdentity(ctx context.Context, c domain.IdentityClaim) (domain.User, error)
}

// IdentityLister — перечисление привязок провайдера (для утренней рассылки).
type IdentityLister interface {
	ListIdentitiesByProvider(ctx context.Context, provider string) ([]domain.Identity, error)
}

// LocaleStore — хранилище выбранной локали по Telegram id.
type LocaleStore interface {
	Get(ctx context.Context, tgID int64) (locale string, ok bool, err error)
	Set(ctx context.Context, tgID int64, locale string) error
}

// WebhookOptions включает webhook-режим (prod). nil/пустой PublicURL => long polling (dev).
type WebhookOptions struct {
	PublicURL string // публичный HTTPS-URL, зарегистрированный в Telegram
	Addr      string // локальный listen-адрес HTTP (TLS терминирует ingress)
	Secret    string // X-Telegram-Bot-Api-Secret-Token
}

// Deps — явные зависимости бота (без param-soup в конструкторе).
type Deps struct {
	Log       *slog.Logger
	Pub       events.Publisher
	Habits    HabitReader
	Comps     CompletionRW
	Streaks   StreakRW
	Cache     FeedCache
	Dedup     Deduper
	Prefs     PrefsStore
	Users     UserLinker
	Idents    IdentityLister
	Links     *auth.LinkCodes
	Logins    *auth.LoginCodes
	Locales   LocaleStore
	WebAppURL string
	Webhook   *WebhookOptions
	Scheduler SchedulerConfig
}

// callback-unique'и (стабильные — старые кнопки должны продолжать роутиться).
const (
	uniqueToggle  = "hbtgl"
	uniqueRefresh = "hbref"
	uniqueSetLang = "setlang"

	uniqueSettings  = "stgs"
	uniqueTzMenu    = "stzm"
	uniqueSetTz     = "stz"
	uniqueHourMenu  = "snhm"
	uniqueSetHour   = "snh"
	uniqueQuietMenu = "sqhm"
	uniqueSetQuiet  = "sqh"
)

const provTelegram = "telegram"

// Bot оборачивает *tele.Bot и зависимости.
type Bot struct {
	b         *tele.Bot
	log       *slog.Logger
	pub       events.Publisher
	habits    HabitReader
	comps     CompletionRW
	streaks   StreakRW
	cache     FeedCache
	dedup     Deduper
	prefs     PrefsStore
	users     UserLinker
	idents    IdentityLister
	links     *auth.LinkCodes
	logins    *auth.LoginCodes
	locales   LocaleStore
	webAppURL string
	wh        *tele.Webhook   // непусто в webhook-режиме
	whAddr    string          // локальный listen-адрес HTTP webhook-сервера
	whSecret  string          // X-Telegram-Bot-Api-Secret-Token
	sched     SchedulerConfig // глобальные дефолты расписания (для планировщика и /settings)
}

// New создаёт бота. Режим апдейтов выбирается по Deps.Webhook: непустой
// PublicURL => webhook (prod), иначе long polling (dev).
func New(token string, d Deps) (*Bot, error) {
	settings := tele.Settings{
		Token:     token,
		OnError:   onError(d.Log),
		ParseMode: tele.ModeHTML, // тела сообщений — HTML (жир/курсив/моно); юзер-контент экранируем esc()
	}
	var wh *tele.Webhook
	if d.Webhook != nil && d.Webhook.PublicURL != "" {
		// Listen пуст: HTTP-сервер поднимаем сами (constant-time secret, 403,
		// /healthz) — telebot только регистрирует webhook и читает канал апдейтов.
		wh = &tele.Webhook{
			SecretToken:    d.Webhook.Secret,
			AllowedUpdates: []string{"message", "callback_query"},
			DropUpdates:    true,
			Endpoint:       &tele.WebhookEndpoint{PublicURL: d.Webhook.PublicURL},
		}
		settings.Poller = wh
	} else {
		settings.Poller = &tele.LongPoller{Timeout: 10 * time.Second}
	}

	b, err := tele.NewBot(settings)
	if err != nil {
		return nil, fmt.Errorf("telegram: new bot: %w", err)
	}
	bot := &Bot{
		b:         b,
		log:       d.Log,
		pub:       d.Pub,
		habits:    d.Habits,
		comps:     d.Comps,
		streaks:   d.Streaks,
		cache:     d.Cache,
		dedup:     d.Dedup,
		prefs:     d.Prefs,
		users:     d.Users,
		idents:    d.Idents,
		links:     d.Links,
		logins:    d.Logins,
		locales:   d.Locales,
		webAppURL: d.WebAppURL,
		wh:        wh,
		sched:     d.Scheduler,
	}
	if d.Webhook != nil {
		bot.whAddr = d.Webhook.Addr
		bot.whSecret = d.Webhook.Secret
	}
	bot.b.Use(recoverMW(d.Log), logMW(d.Log))
	bot.routes()
	return bot, nil
}

func (bot *Bot) routes() {
	bot.b.Handle("/start", bot.handleStart)
	bot.b.Handle("/done", bot.handleDone)
	bot.b.Handle("/today", bot.handleToday)
	bot.b.Handle("/stats", bot.handleStats)
	bot.b.Handle("/settings", bot.handleSettings)
	bot.b.Handle("/reminders", bot.handleSettings)
	bot.b.Handle("/language", bot.handleLanguage)
	bot.b.Handle("/help", bot.handleHelp)
	bot.b.Handle("/app", bot.handleApp)

	bot.b.Handle(&tele.Btn{Unique: uniqueToggle}, bot.handleToggle)
	bot.b.Handle(&tele.Btn{Unique: uniqueRefresh}, bot.handleRefresh)
	bot.b.Handle(&tele.Btn{Unique: uniqueSetLang}, bot.handleSetLang)

	bot.b.Handle(&tele.Btn{Unique: uniqueSettings}, bot.handleSettingsCB)
	bot.b.Handle(&tele.Btn{Unique: uniqueTzMenu}, bot.handleTzMenu)
	bot.b.Handle(&tele.Btn{Unique: uniqueSetTz}, bot.handleSetTz)
	bot.b.Handle(&tele.Btn{Unique: uniqueHourMenu}, bot.handleHourMenu)
	bot.b.Handle(&tele.Btn{Unique: uniqueSetHour}, bot.handleSetHour)
	bot.b.Handle(&tele.Btn{Unique: uniqueQuietMenu}, bot.handleQuietMenu)
	bot.b.Handle(&tele.Btn{Unique: uniqueSetQuiet}, bot.handleSetQuiet)
}

// Configure выставляет локализованное меню команд, дефолтную web_app menu-button
// и локализованный профиль (описания). Отдельно от New (сетевые вызовы) — один раз на старте.
func (bot *Bot) Configure(ctx context.Context) error {
	if err := bot.b.SetCommands(botCommands(LangEN), ""); err != nil {
		return fmt.Errorf("telegram: set commands en: %w", err)
	}
	if err := bot.b.SetCommands(botCommands(LangRU), string(LangRU)); err != nil {
		return fmt.Errorf("telegram: set commands ru: %w", err)
	}
	// Профиль бота (описание в пустом чате + короткое описание на карточке).
	// language "" — дефолт/фоллбэк (EN), "ru" — русский.
	for _, l := range []struct {
		lang Lang
		code string
	}{{LangEN, ""}, {LangRU, string(LangRU)}} {
		if err := bot.b.SetMyDescription(tr(l.lang, keyBotDescription), l.code); err != nil {
			return fmt.Errorf("telegram: set description %q: %w", l.code, err)
		}
		if err := bot.b.SetMyShortDescription(tr(l.lang, keyBotShortDescription), l.code); err != nil {
			return fmt.Errorf("telegram: set short description %q: %w", l.code, err)
		}
	}
	if bot.webAppURL != "" {
		// Глобальная (без chat_id) дефолт-кнопка меню → Mini App. У setChatMenuButton
		// нет language_code, поэтому текст нейтральный (бренд).
		mb := tele.MenuButton{
			Type:   tele.MenuButtonWebApp,
			Text:   tr(LangEN, keyMenuButton),
			WebApp: &tele.WebApp{URL: bot.webAppURL},
		}
		if _, err := bot.b.Raw("setChatMenuButton", map[string]any{"menu_button": mb}); err != nil {
			return fmt.Errorf("telegram: set menu button: %w", err)
		}
	}
	return nil
}

// setChatCommands ставит меню команд для КОНКРЕТНОГО чата на выбранном языке —
// per-chat scope перекрывает языковой дефолт из Configure (так меню «/» следует
// за выбором /language, а не за языком Telegram-клиента). Best-effort.
func (bot *Bot) setChatCommands(ctx context.Context, chatID int64, lang Lang) {
	scope := tele.CommandScope{Type: tele.CommandScopeChat, ChatID: chatID}
	if err := bot.b.SetCommands(botCommands(lang), scope); err != nil {
		bot.log.WarnContext(ctx, "tg set commands per-chat", "err", err)
	}
}

func botCommands(lang Lang) []tele.Command {
	return []tele.Command{
		{Text: "today", Description: tr(lang, keyCmdToday)},
		{Text: "stats", Description: tr(lang, keyCmdStats)},
		{Text: "reminders", Description: tr(lang, keyCmdReminders)},
		{Text: "app", Description: tr(lang, keyCmdApp)},
		{Text: "language", Description: tr(lang, keyCmdLanguage)},
		{Text: "help", Description: tr(lang, keyCmdHelp)},
	}
}

// langFor определяет локаль: сохранённый выбор (Redis по tg-id) → авто-детект из
// LanguageCode → EN. Не роняет запрос при ошибке Redis (деградация к авто-детекту).
func (bot *Bot) langFor(ctx context.Context, sender *tele.User) Lang {
	if sender == nil {
		return LangEN
	}
	if bot.locales != nil {
		if v, ok, err := bot.locales.Get(ctx, sender.ID); err != nil {
			bot.log.WarnContext(ctx, "tg locale get", "err", err)
		} else if ok {
			return resolveLang(v)
		}
	}
	return resolveLang(sender.LanguageCode)
}

// resolveUser превращает отправителя в userID Pulse (через identities).
// domain.ErrNotFound означает «аккаунт не привязан».
func (bot *Bot) resolveUser(ctx context.Context, c tele.Context) (string, error) {
	return bot.users.FindUserIDByIdentity(ctx, provTelegram, strconv.FormatInt(c.Sender().ID, 10))
}

// prefsFor загружает предпочтения пользователя с безопасным UTC-фоллбэком, чтобы
// дата/пинок никогда не падали из-за недоступного стора.
func (bot *Bot) prefsFor(ctx context.Context, userID string) domain.UserPrefs {
	def := domain.UserPrefs{
		Timezone:  domain.DefaultTimezone,
		QuietFrom: domain.DefaultQuietFrom,
		QuietTo:   domain.DefaultQuietTo,
	}
	if bot.prefs == nil {
		return def
	}
	p, err := bot.prefs.GetPrefs(ctx, userID)
	if err != nil {
		bot.log.WarnContext(ctx, "tg get prefs", "err", err)
		return def
	}
	return p
}

// handleStart: без кода — приветствие; с кодом — привязка чата к аккаунту.
func (bot *Bot) handleStart(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())

	code := strings.TrimSpace(c.Message().Payload)
	if code == "" {
		return c.Send(tr(lang, keyStartWelcome))
	}
	// login_<code> — deep-link вход (фоллбэк веб-виджета).
	if loginCode, ok := strings.CutPrefix(code, "login_"); ok {
		return bot.handleLogin(ctx, c, lang, loginCode)
	}

	userID, err := bot.links.Consume(ctx, strings.ToUpper(code))
	if errors.Is(err, auth.ErrBadLinkCode) {
		return c.Send(tr(lang, keyStartBadCode))
	}
	if err != nil {
		bot.log.ErrorContext(ctx, "tg link code", "err", err)
		return c.Send(tr(lang, keyStartLinkError))
	}
	_, err = bot.users.LinkIdentity(ctx, userID, domain.IdentityClaim{
		Provider:    provTelegram,
		Subject:     strconv.FormatInt(c.Sender().ID, 10),
		DisplayName: c.Sender().FirstName,
	})
	switch {
	case errors.Is(err, domain.ErrIdentityTaken):
		return c.Send(tr(lang, keyStartIdentityTaken))
	case errors.Is(err, domain.ErrConflict):
		return c.Send(tr(lang, keyStartIdentityConflict))
	case err != nil:
		bot.log.ErrorContext(ctx, "tg link identity", "err", err)
		return c.Send(tr(lang, keyStartLinkError))
	}
	return c.Send(tr(lang, keyStartLinked))
}

// handleLogin: deep-link вход. Telegram уже аутентифицировал отправителя, поэтому
// резолвим/создаём его identity и проставляем userID в pending login-сессию —
// ожидающий веб заберёт токены опросом.
func (bot *Bot) handleLogin(ctx context.Context, c tele.Context, lang Lang, code string) error {
	if bot.logins == nil {
		return c.Send(tr(lang, keyLoginUnavailable))
	}
	user, err := bot.users.ResolveIdentity(ctx, domain.IdentityClaim{
		Provider:    provTelegram,
		Subject:     strconv.FormatInt(c.Sender().ID, 10),
		DisplayName: c.Sender().FirstName,
	})
	if err != nil {
		bot.log.ErrorContext(ctx, "tg login resolve", "err", err)
		return c.Send(tr(lang, keyLoginResolveError))
	}
	if err = bot.logins.Attach(ctx, code, user.ID, user.DisplayName); err != nil {
		if errors.Is(err, auth.ErrBadLoginCode) {
			return c.Send(tr(lang, keyLoginExpired))
		}
		bot.log.ErrorContext(ctx, "tg login attach", "err", err)
		return c.Send(tr(lang, keyLoginError))
	}
	return c.Send(tr(lang, keyLoginDone))
}

// handleDone: легаси быстрый чек-ин по id. Мягко направляем на /today.
func (bot *Bot) handleDone(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())

	habitID := strings.TrimSpace(c.Message().Payload)
	if habitID == "" {
		return c.Send(tr(lang, keyDoneUsage))
	}
	userID, err := bot.resolveUser(ctx, c)
	if errors.Is(err, domain.ErrNotFound) {
		return c.Send(tr(lang, keyDoneNeedsLink))
	}
	if err != nil {
		bot.log.ErrorContext(ctx, "tg resolve user", "err", err)
		return c.Send(tr(lang, keyDoneError))
	}
	date := bot.prefsFor(ctx, userID).LocalDate(time.Now())
	if _, tErr := bot.toggleOn(ctx, userID, habitID, date); tErr != nil {
		if errors.Is(tErr, domain.ErrNotFound) {
			return c.Send(tr(lang, keyDoneNotFound))
		}
		bot.log.ErrorContext(ctx, "tg done", "err", tErr)
		return c.Send(tr(lang, keyDoneError))
	}
	return c.Send(tr(lang, keyDoneOk))
}

// handleLanguage показывает выбор языка inline-кнопками.
func (bot *Bot) handleLanguage(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())

	m := &tele.ReplyMarkup{}
	m.Inline(m.Row(
		m.Data(tr(lang, keyBtnLangEN), uniqueSetLang, string(LangEN)),
		m.Data(tr(lang, keyBtnLangRU), uniqueSetLang, string(LangRU)),
	))
	return c.Send(tr(lang, keyLanguagePrompt), m)
}

// handleSetLang сохраняет выбор языка и подтверждает на выбранном языке.
func (bot *Bot) handleSetLang(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	lang := resolveLang(c.Data())
	if bot.locales != nil && c.Sender() != nil {
		if err := bot.locales.Set(ctx, c.Sender().ID, string(lang)); err != nil {
			bot.log.ErrorContext(ctx, "tg locale set", "err", err)
			return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyErrGeneric), ShowAlert: true})
		}
	}
	// Меню команд («/») Telegram привязывает к языку КЛИЕНТА (SetCommands на
	// старте по language_code), а не к выбору в боте — поэтому смена на EN
	// оставляла RU-подсказки. Ставим per-chat scope с выбранным языком: он
	// перекрывает языковой дефолт (правило «самый узкий scope побеждает»).
	if c.Sender() != nil {
		bot.setChatCommands(ctx, c.Sender().ID, lang)
	}
	if err := c.Edit(tr(lang, keyLanguageSet)); err != nil {
		_ = c.Send(tr(lang, keyLanguageSet))
	}
	return c.Respond(&tele.CallbackResponse{Text: tr(lang, keyLanguageSet)})
}

// handleHelp — краткая справка.
func (bot *Bot) handleHelp(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Send(tr(bot.langFor(ctx, c.Sender()), keyHelp))
}

// handleApp — кнопка открытия Mini App (web_app). Без URL — сообщение-заглушка.
func (bot *Bot) handleApp(c tele.Context) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lang := bot.langFor(ctx, c.Sender())

	if bot.webAppURL == "" {
		return c.Send(tr(lang, keyAppUnavailable))
	}
	m := &tele.ReplyMarkup{}
	m.Inline(m.Row(m.WebApp(tr(lang, keyBtnOpenApp), &tele.WebApp{URL: bot.webAppURL})))
	return c.Send(tr(lang, keyAppPrompt), m)
}

// Send отправляет произвольное сообщение пользователю (используется sender'ом).
func (bot *Bot) Send(chatID int64, text string) error {
	_, err := bot.b.Send(tele.ChatID(chatID), text)
	return err
}

// Start блокирует горутину (запускать через go bot.Start()). В webhook-режиме
// регистрирует webhook и читает канал апдейтов; HTTP-сервер — bot.ServeWebhook.
func (bot *Bot) Start() { bot.b.Start() }

// Stop корректно останавливает поллер/webhook.
func (bot *Bot) Stop() { bot.b.Stop() }
