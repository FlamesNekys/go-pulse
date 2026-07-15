package telegram

import (
	"context"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	tele "gopkg.in/telebot.v3"
)

// recoverMW ловит панику в хендлере: логирует со стеком и структурными полями
// апдейта, гасит панику (бот продолжает жить), возвращает nil.
func recoverMW(log *slog.Logger) tele.MiddlewareFunc {
	return func(next tele.HandlerFunc) tele.HandlerFunc {
		return func(c tele.Context) (err error) {
			defer func() {
				if r := recover(); r != nil {
					log.ErrorContext(context.Background(), "tg panic recovered",
						append([]any{"panic", r, "stack", string(debug.Stack())}, updateFields(c)...)...)
					err = nil
				}
			}()
			return next(c)
		}
	}
}

// logMW пишет одну структурную строку на апдейт (тип, tg_id, команда/коллбек,
// длительность, ошибка). Единственный источник логов апдейта — OnError для
// ошибок хендлера намеренно молчит, чтобы не дублировать.
func logMW(log *slog.Logger) tele.MiddlewareFunc {
	return func(next tele.HandlerFunc) tele.HandlerFunc {
		return func(c tele.Context) error {
			start := time.Now()
			err := next(c)
			fields := append([]any{"dur_ms", time.Since(start).Milliseconds()}, updateFields(c)...)
			if err != nil {
				log.ErrorContext(context.Background(), "tg update", append(fields, "err", err)...)
			} else {
				log.InfoContext(context.Background(), "tg update", fields...)
			}
			return err
		}
	}
}

// onError — хук telebot для внутренних ошибок. Ошибки хендлера уже логирует
// logMW (c != nil), поэтому здесь только «безконтекстные» внутренние сбои.
func onError(log *slog.Logger) func(error, tele.Context) {
	return func(err error, c tele.Context) {
		if c != nil {
			return
		}
		log.ErrorContext(context.Background(), "tg internal error", "err", err)
	}
}

// updateFields собирает структурные поля апдейта для лога (без пользовательского
// текста — для сообщений логируем только команду, для коллбеков — unique).
func updateFields(c tele.Context) []any {
	if c == nil {
		return nil
	}
	fields := []any{"update_id", c.Update().ID}
	if s := c.Sender(); s != nil {
		fields = append(fields, "tg_id", s.ID)
	}
	switch {
	case c.Callback() != nil:
		fields = append(fields, "kind", "callback", "cb", firstToken(c.Callback().Data))
	case c.Message() != nil:
		fields = append(fields, "kind", "message", "cmd", firstToken(c.Message().Text))
	}
	return fields
}

// firstToken — первое «слово» до пробела, обрезанное (команда без аргументов /
// unique коллбека без payload). Пусто => "".
func firstToken(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, " \n\t|"); i >= 0 {
		s = s[:i]
	}
	return truncateRunes(s, 24)
}
