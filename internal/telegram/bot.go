// Package telegram — Telegram-бот на telebot.v3.
//
// Бот решает две задачи Pulse: (1) привязка аккаунта (/start <link-token>),
// (2) быстрый чек-ин из чата (/done). На /done бот публикует то же событие
// domain.CompletionCreated, что и REST API — единый контракт для всех каналов.
package telegram

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	tele "gopkg.in/telebot.v3"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/events"
)

// HabitGetter — минимальный порт проверки владения (реализует postgres.HabitRepo).
type HabitGetter interface {
	Get(ctx context.Context, userID, id string) (domain.Habit, error)
}

// Bot оборачивает *tele.Bot и зависимости.
type Bot struct {
	b      *tele.Bot
	log    *slog.Logger
	pub    events.Publisher
	habits HabitGetter
}

// New создаёт бота в режиме long polling (webhook настраивается отдельно).
func New(token string, log *slog.Logger, pub events.Publisher, habits HabitGetter) (*Bot, error) {
	b, err := tele.NewBot(tele.Settings{
		Token:  token,
		Poller: &tele.LongPoller{Timeout: 10 * time.Second},
	})
	if err != nil {
		return nil, fmt.Errorf("telegram: new bot: %w", err)
	}
	bot := &Bot{b: b, log: log, pub: pub, habits: habits}
	bot.routes()
	return bot, nil
}

func (bot *Bot) routes() {
	bot.b.Handle("/start", func(c tele.Context) error {
		return c.Send("Привет! Это Pulse. Пришли /done <habitId>, чтобы отметить привычку.")
	})

	bot.b.Handle("/done", func(c tele.Context) error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		habitID := c.Message().Payload
		if habitID == "" {
			return c.Send("Использование: /done <habitId>")
		}
		userID := fmt.Sprintf("tg:%d", c.Sender().ID) // TODO: резолв через telegram_links

		// Инвариант: публикуем событие только по своей привычке.
		if _, err := bot.habits.Get(ctx, userID, habitID); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return c.Send("Привычка не найдена")
			}
			bot.log.ErrorContext(ctx, "tg habit lookup", "err", err)
			return c.Send("Не получилось отметить, попробуй позже.")
		}

		evt := domain.CompletionCreated{
			HabitID:   habitID,
			UserID:    fmt.Sprintf("tg:%d", c.Sender().ID),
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
