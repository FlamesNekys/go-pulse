package notifier

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/events"
)

// TelegramClient — отправка сообщения в чат (реализует telegram.Bot).
type TelegramClient interface {
	Send(chatID int64, text string) error
}

// IdentityReader — резолв telegram-привязки пользователя (реализует postgres.AuthRepo).
type IdentityReader interface {
	FindIdentitySubject(ctx context.Context, userID, provider string) (string, error)
}

// Sender — консьюмер pulse.notifications.v1: доставляет NotificationRequested
// в Telegram. Канал "push" обслуживает BFF (web-push по подпискам в D1),
// поэтому здесь пропускается.
type Sender struct {
	log   *slog.Logger
	tg    TelegramClient
	users IdentityReader
}

func NewSender(log *slog.Logger, tg TelegramClient, users IdentityReader) *Sender {
	return &Sender{log: log, tg: tg, users: users}
}

// Handle реализует events.Handler.
func (s *Sender) Handle(ctx context.Context, _ []byte, value []byte) error {
	var evt domain.NotificationRequested
	if err := json.Unmarshal(value, &evt); err != nil {
		s.log.WarnContext(ctx, "sender: bad event", "err", err)
		return events.Permanent(err) // битый JSON — в DLQ, ретраи бессмысленны
	}
	if evt.Channel != "telegram" {
		return nil
	}
	subject, err := s.users.FindIdentitySubject(ctx, evt.UserID, "telegram")
	if errors.Is(err, domain.ErrNotFound) {
		// у пользователя нет привязки — уведомление некуда доставить, не ретраим
		return nil
	}
	if err != nil {
		return fmt.Errorf("sender: resolve telegram identity: %w", err)
	}
	chatID, err := strconv.ParseInt(subject, 10, 64)
	if err != nil {
		s.log.WarnContext(ctx, "sender: bad telegram subject", "subject", subject)
		return events.Permanent(err)
	}
	text := evt.Title
	if evt.Body != "" {
		text += "\n" + evt.Body
	}
	if err := s.tg.Send(chatID, text); err != nil {
		return fmt.Errorf("sender: telegram send: %w", err) // ретрай/DLQ решает консьюмер
	}
	return nil
}
