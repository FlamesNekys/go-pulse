package telegram

import (
	"testing"
	"time"

	_ "time/tzdata"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

func iptr(i int) *int { return &i }

func atUTC(h, m int) time.Time { return time.Date(2026, 7, 14, h, m, 0, 0, time.UTC) }

func TestDueNudge(t *testing.T) {
	cfg := SchedulerConfig{NudgeHour: 8}
	quiet := domain.UserPrefs{QuietFrom: "23:00", QuietTo: "07:00"}

	if !dueNudge(cfg, quiet, atUTC(8, 5)) {
		t.Error("due at global default hour 08:xx")
	}
	if dueNudge(cfg, quiet, atUTC(9, 0)) {
		t.Error("not due at 09:00")
	}
	if dueNudge(cfg, domain.UserPrefs{NudgeHour: iptr(-1)}, atUTC(8, 0)) {
		t.Error("user-disabled must not be due")
	}
	// свой час 6:00, но он внутри тихих часов 23–07 => подавляем
	if dueNudge(cfg, domain.UserPrefs{NudgeHour: iptr(6), QuietFrom: "23:00", QuietTo: "07:00"}, atUTC(6, 0)) {
		t.Error("quiet hours must suppress nudge")
	}
	if !dueNudge(cfg, domain.UserPrefs{NudgeHour: iptr(8)}, atUTC(8, 0)) {
		t.Error("due at custom hour 08 (no quiet)")
	}
}

func TestDueDigest(t *testing.T) {
	monday := time.Date(2026, 7, 13, 9, 0, 0, 0, time.UTC)
	if monday.Weekday() != time.Monday {
		t.Fatalf("fixture not Monday: %v", monday.Weekday())
	}
	cfg := SchedulerConfig{NudgeHour: -1, DigestWeekday: int(time.Monday), DigestHour: 9}

	if !dueDigest(cfg, domain.UserPrefs{}, monday) {
		t.Error("due Monday 09:00")
	}
	if dueDigest(cfg, domain.UserPrefs{}, monday.AddDate(0, 0, 1)) {
		t.Error("not due Tuesday")
	}
	if dueDigest(cfg, domain.UserPrefs{}, time.Date(2026, 7, 13, 10, 0, 0, 0, time.UTC)) {
		t.Error("not due at wrong hour")
	}
	if dueDigest(cfg, domain.UserPrefs{NudgeHour: iptr(-1)}, monday) {
		t.Error("user-disabled reminders => no digest")
	}
	if dueDigest(SchedulerConfig{DigestWeekday: -1}, domain.UserPrefs{}, monday) {
		t.Error("digest globally off")
	}
	// тихие часы гасят и дайджест
	if dueDigest(cfg, domain.UserPrefs{QuietFrom: "08:00", QuietTo: "10:00"}, monday) {
		t.Error("quiet hours must suppress digest")
	}
}
