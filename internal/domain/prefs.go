package domain

import (
	"strconv"
	"strings"
	"time"
)

// Дефолты предпочтений — согласованы с веб-D1 (server/db/schema.ts):
// IANA-таймзона Etc/UTC, тихие часы 23:00–07:00 локального времени.
const (
	DefaultTimezone  = "Etc/UTC"
	DefaultQuietFrom = "23:00"
	DefaultQuietTo   = "07:00"
)

// UserPrefs — предпочтения доставки напоминаний бота (per-user).
//
// Форматы намеренно повторяют веб-D1, чтобы Telegram-пинок и веб-пуши не
// расходились: Timezone — IANA-строка, тихие часы — "HH:MM" ЛОКАЛЬНОГО времени,
// окно может пересекать полночь, QuietFrom==QuietTo означает «тихих часов нет»
// (тот же sentinel, что isWithinDnd на вебе).
type UserPrefs struct {
	Timezone  string // IANA-зона (напр. "Europe/Moscow"); "" => UTC
	NudgeHour *int   // локальный час пинка; nil => глобальный дефолт, <0 => пользователь выключил
	QuietFrom string // "HH:MM" локального времени
	QuietTo   string
}

// Location парсит Timezone в *time.Location с фоллбэком UTC (устойчиво к пустой
// или неизвестной зоне). Требует встроенной tzdata в бинаре (см. time/tzdata).
func (p UserPrefs) Location() *time.Location {
	if p.Timezone == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(p.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// LocalDate — «сегодня» (YYYY-MM-DD) в таймзоне пользователя.
func (p UserPrefs) LocalDate(now time.Time) string {
	return now.In(p.Location()).Format("2006-01-02")
}

// EffectiveNudgeHour решает, слать ли утренний пинок и в какой ЛОКАЛЬНЫЙ час.
// NudgeHour==nil => глобальный дефолт (globalHour<0 => выключено);
// NudgeHour<0 => пользователь выключил; 0..23 => его час.
func (p UserPrefs) EffectiveNudgeHour(globalHour int) (hour int, enabled bool) {
	h := globalHour
	if p.NudgeHour != nil {
		h = *p.NudgeHour
	}
	if h < 0 || h > 23 {
		return 0, false
	}
	return h, true
}

// NudgeDisabledByUser — пользователь ЯВНО отключил напоминания. Тогда молчит и
// недельный дайджест: это осознанное «не беспокоить меня из бота».
func (p UserPrefs) NudgeDisabledByUser() bool {
	return p.NudgeHour != nil && *p.NudgeHour < 0
}

// InQuietHours — попадает ли локальное время в тихие часы (зеркало web isWithinDnd).
// from==to => тихих часов нет; окно может пересекать полночь (from>to).
func (p UserPrefs) InQuietHours(localNow time.Time) bool {
	from, ok1 := ParseHHMM(p.QuietFrom)
	to, ok2 := ParseHHMM(p.QuietTo)
	if !ok1 || !ok2 || from == to {
		return false
	}
	cur := localNow.Hour()*60 + localNow.Minute()
	if from < to {
		return cur >= from && cur < to
	}
	return cur >= from || cur < to
}

// ParseHHMM разбирает "HH:MM" в минуты с полуночи; ok=false на некорректном вводе.
func ParseHHMM(s string) (int, bool) {
	h, m, ok := splitHHMM(s)
	if !ok {
		return 0, false
	}
	return h*60 + m, true
}

func splitHHMM(s string) (hh, mm int, ok bool) {
	parts := strings.SplitN(strings.TrimSpace(s), ":", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
}
