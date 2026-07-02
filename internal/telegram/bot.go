// Package telegram — Telegram-бот на telebot.v3.
//
// Бот решает две задачи Pulse: (1) привязка аккаунта (/start <link-token>),
// (2) быстрый чек-ин из чата (/done). На /done бот публикует то же событие
// domain.CompletionCreated, что и REST API — единый контракт для всех каналов.
package telegram

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	tele "gopkg.in/telebot.v3"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/events"
)

// Bot оборачивает *tele.Bot и зависимости.
type Bot struct {
	b   *tele.Bot
	log *slog.Logger
	pub events.Publisher
}

// New создаёт бота в режиме long polling (webhook настраивается отдельно).
func New(token string, log *slog.Logger, pub events.Publisher) (*Bot, error) {
	b, err := tele.NewBot(tele.Settings{
		Token:  token,
		Poller: &tele.LongPoller{Timeout: 10 * time.Second},
	})
	if err != nil {
		return nil, fmt.Errorf("telegram: new bot: %w", err)
	}
	bot := &Bot{b: b, log: log, pub: pub}
	bot.routes()
	return bot, nil
}

func (bot *Bot) routes() {
	bot.b.Handle("/start", func(c tele.Context) error {
		return c.Send("Привет! Это Pulse. Пришли /done <habitId>, чтобы отметить привычку.")
	})

	bot.b.Handle("/done", func(c tele.Context) error {
		habitID := c.Message().Payload
		if habitID == "" {
			return c.Send("Использование: /done <habitId>")
		}
		evt := domain.CompletionCreated{
			HabitID:   habitID,
			UserID:    fmt.Sprintf("tg:%d", c.Sender().ID), // в проде — резолв через telegram_links
			LocalDate: time.Now().UTC().Format("2006-01-02"),
			Status:    "done",
			At:        time.Now().UTC(),
		}
		if err := bot.pub.Publish(context.Background(), habitID, evt); err != nil {
			bot.log.ErrorContext(context.Background(), "tg publish", "err", err)
			return c.Send("Не получилось отметить, попробуй позже.")
		}
		return c.Send("Отметил ✅")
	})
}

// Send отправляет произвольное сообщение пользователю (используется sender'ом).
func (bot *Bot) Send(chatID int64, text string) error {
	_, err := bot.b.Send(tele.ChatID(chatID), text)
	return err
}

// Start блокирует горутину (запускать через go bot.Start()).
func (bot *Bot) Start() { bot.b.Start() }

// Stop корректно останавливает поллер.
func (bot *Bot) Stop() { bot.b.Stop() }
