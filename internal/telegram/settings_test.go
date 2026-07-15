package telegram

import (
	"testing"

	_ "time/tzdata"

	"github.com/FlamesNekys/pulse-backend/internal/domain"
)

func TestParseHourChoice(t *testing.T) {
	if h, ok := parseHourChoice("def"); !ok || h != nil {
		t.Errorf("def => (nil,true), got (%v,%v)", h, ok)
	}
	if h, ok := parseHourChoice("off"); !ok || h == nil || *h != -1 {
		t.Errorf("off => (-1,true), got (%v,%v)", h, ok)
	}
	if h, ok := parseHourChoice("8"); !ok || h == nil || *h != 8 {
		t.Errorf("8 => (8,true), got (%v,%v)", h, ok)
	}
	if _, ok := parseHourChoice("24"); ok {
		t.Error("24 out of range must be invalid")
	}
	if _, ok := parseHourChoice("x"); ok {
		t.Error("non-numeric must be invalid")
	}
}

func TestParseQuietChoice(t *testing.T) {
	if from, to, ok := parseQuietChoice("off"); !ok || from != to {
		t.Errorf("off => from==to, got (%q,%q,%v)", from, to, ok)
	}
	if from, to, ok := parseQuietChoice("23:00-07:00"); !ok || from != "23:00" || to != "07:00" {
		t.Errorf("preset parse got (%q,%q,%v)", from, to, ok)
	}
	if _, _, ok := parseQuietChoice("bad"); ok {
		t.Error("malformed must be invalid")
	}
	if _, _, ok := parseQuietChoice("25:00-07:00"); ok {
		t.Error("25:00 must be invalid")
	}
}

func TestReminderLabel(t *testing.T) {
	bot := &Bot{sched: SchedulerConfig{NudgeHour: 8}}
	if got := bot.reminderLabel(domain.UserPrefs{}, LangEN); got != "08:00 (default)" {
		t.Errorf("default reminder label = %q", got)
	}
	if got := bot.reminderLabel(domain.UserPrefs{NudgeHour: iptr(6)}, LangEN); got != "06:00" {
		t.Errorf("explicit reminder label = %q", got)
	}
	if got := bot.reminderLabel(domain.UserPrefs{NudgeHour: iptr(-1)}, LangEN); got != "off" {
		t.Errorf("disabled reminder label = %q", got)
	}
}

func TestQuietLabel(t *testing.T) {
	if got := quietLabel(domain.UserPrefs{QuietFrom: "23:00", QuietTo: "07:00"}, LangEN); got != "23:00–07:00" {
		t.Errorf("quiet label = %q", got)
	}
	if got := quietLabel(domain.UserPrefs{QuietFrom: "08:00", QuietTo: "08:00"}, LangEN); got != "off" {
		t.Errorf("disabled quiet label = %q", got)
	}
}
