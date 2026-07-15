package telegram

import (
	"context"
	"strings"
	"testing"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

// /stats показывает исторический максимум серии (streak.Longest), даже когда он
// в прошлом и больше текущей серии.
func TestStatsLongest(t *testing.T) {
	bot, comps, streaks, _, _ := newTestBot([]domain.Habit{habit("h1", "Run", "🏃")})
	ctx := context.Background()
	for _, d := range []string{"2026-06-01", "2026-06-02", "2026-06-03", testDate} {
		comps.store["h1|"+d] = domain.Completion{
			HabitID: "h1", UserID: "u1", LocalDate: d, Status: domain.StatusDone, Value: 1,
		}
	}
	streaks.store["h1"] = 1 // текущая серия = 1 (сегодня), рекорд = 3 (июнь)

	text, err := bot.statsView(ctx, "u1", testDate, LangEN)
	if err != nil {
		t.Fatalf("statsView: %v", err)
	}
	if !strings.Contains(text, "best 3") {
		t.Errorf("stats missing per-habit record:\n%s", text)
	}
	if !strings.Contains(text, "Record run · <b>Run</b> 🔥3") {
		t.Errorf("stats missing longest-ever line:\n%s", text)
	}
}
