package domain

import (
	"testing"
	"time"

	_ "time/tzdata" // детерминированный LoadLocation в тестах без системного tzdata
)

func iptr(i int) *int { return &i }

func TestUserPrefsLocalDate(t *testing.T) {
	// 2026-07-14 23:30 UTC → в Москве (+3) уже 2026-07-15.
	now := time.Date(2026, 7, 14, 23, 30, 0, 0, time.UTC)
	if got := (UserPrefs{Timezone: "Europe/Moscow"}).LocalDate(now); got != "2026-07-15" {
		t.Errorf("Moscow LocalDate = %q, want 2026-07-15", got)
	}
	if got := (UserPrefs{}).LocalDate(now); got != "2026-07-14" {
		t.Errorf("empty tz LocalDate = %q, want 2026-07-14 (UTC)", got)
	}
	if got := (UserPrefs{Timezone: "Bogus/Zone"}).LocalDate(now); got != "2026-07-14" {
		t.Errorf("bogus tz LocalDate = %q, want 2026-07-14 (UTC fallback)", got)
	}
}

func TestEffectiveNudgeHour(t *testing.T) {
	cases := []struct {
		name    string
		nudge   *int
		global  int
		want    int
		enabled bool
	}{
		{"nil inherits global", nil, 8, 8, true},
		{"nil, global disabled", nil, -1, 0, false},
		{"explicit hour", iptr(6), 8, 6, true},
		{"explicit disabled", iptr(-1), 8, 0, false},
		{"explicit out of range", iptr(99), 8, 0, false},
	}
	for _, c := range cases {
		h, en := (UserPrefs{NudgeHour: c.nudge}).EffectiveNudgeHour(c.global)
		if h != c.want || en != c.enabled {
			t.Errorf("%s: got (%d,%v), want (%d,%v)", c.name, h, en, c.want, c.enabled)
		}
	}
}

func TestInQuietHours(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 7, 14, h, m, 0, 0, time.UTC) }
	cases := []struct {
		name     string
		from, to string
		clock    time.Time
		want     bool
	}{
		{"cross-midnight late", "23:00", "07:00", at(23, 30), true},
		{"cross-midnight early", "23:00", "07:00", at(6, 0), true},
		{"cross-midnight outside", "23:00", "07:00", at(12, 0), false},
		{"end exclusive", "23:00", "07:00", at(7, 0), false},
		{"same-day inside", "13:00", "14:00", at(13, 30), true},
		{"same-day outside", "13:00", "14:00", at(15, 0), false},
		{"disabled from==to", "08:00", "08:00", at(8, 0), false},
		{"malformed", "bad", "07:00", at(2, 0), false},
	}
	for _, c := range cases {
		if got := (UserPrefs{QuietFrom: c.from, QuietTo: c.to}).InQuietHours(c.clock); got != c.want {
			t.Errorf("%s: InQuietHours = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNudgeDisabledByUser(t *testing.T) {
	if (UserPrefs{}).NudgeDisabledByUser() {
		t.Error("nil must not be disabled")
	}
	if !(UserPrefs{NudgeHour: iptr(-1)}).NudgeDisabledByUser() {
		t.Error("-1 must be disabled")
	}
	if (UserPrefs{NudgeHour: iptr(8)}).NudgeDisabledByUser() {
		t.Error("8 must not be disabled")
	}
}
