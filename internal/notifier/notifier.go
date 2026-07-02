// Package notifier — фоновый воркер: слушает Kafka, пересчитывает стрик и
// инициирует уведомления о вехах (7/30/100 дней).
package notifier

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
	"github.com/FlamesNekys/pulse-backend/internal/events"
	"github.com/FlamesNekys/pulse-backend/internal/store/postgres"
	"github.com/FlamesNekys/pulse-backend/internal/store/rediscache"
	"github.com/FlamesNekys/pulse-backend/internal/streak"
)

// milestones — серии, на которых стоит поздравить пользователя.
var milestones = map[int]bool{7: true, 30: true, 100: true, 365: true}

// Notifier держит зависимости воркера.
type Notifier struct {
	log     *slog.Logger
	comps   *postgres.CompletionRepo
	streaks *rediscache.StreakCounter
	pub     events.Publisher // топик notifications
}

func New(log *slog.Logger, comps *postgres.CompletionRepo, streaks *rediscache.StreakCounter, pub events.Publisher) *Notifier {
	return &Notifier{log: log, comps: comps, streaks: streaks, pub: pub}
}

// Handle реализует events.Handler: на каждое CompletionCreated пересчитывает
// серию и при достижении вехи публикует NotificationRequested.
func (n *Notifier) Handle(ctx context.Context, _ []byte, value []byte) error {
	var evt domain.CompletionCreated
	if err := json.Unmarshal(value, &evt); err != nil {
		n.log.WarnContext(ctx, "notifier: bad event", "err", err)
		return events.Permanent(err) // ← в DLQ, а не тихо терять
	}

	dates, err := n.comps.RecentDates(ctx, evt.HabitID, 400)
	if err != nil {
		return fmt.Errorf("notifier: recent dates: %w", err)
	}
	today := time.Now().UTC().Format("2006-01-02")
	current := streak.Current(today, dates)

	if err := n.streaks.Set(ctx, evt.HabitID, current); err != nil {
		n.log.WarnContext(ctx, "notifier: cache streak", "err", err)
	}
	n.log.InfoContext(ctx, "streak recomputed", "habitId", evt.HabitID, "streak", current)

	if milestones[current] {
		note := domain.NotificationRequested{
			UserID:  evt.UserID,
			Channel: "telegram",
			Title:   "Серия!",
			Body:    fmt.Sprintf("%d дней подряд - так держать!", current),
		}
		if err := n.pub.Publish(ctx, evt.UserID, note); err != nil {
			return fmt.Errorf("notifier: publish notification: %w", err)
		}
	}
	return nil
}
