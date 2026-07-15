// Package streak — чистая функция расчёта серии (streak).
//
// Никаких импортов БД/Redis: на вход — даты выполнений, на выход — длина
// текущей серии. Такую логику тривиально покрыть unit-тестами.
package streak

import (
	"sort"
	"time"
)

const dateLayout = "2006-01-02"

// Current считает текущую серию подряд идущих дней до today включительно.
// dates — локальные даты выполнений (YYYY-MM-DD), порядок не важен.
func Current(today string, dates []string) int {
	done := make(map[string]struct{}, len(dates))
	for _, d := range dates {
		done[d] = struct{}{}
	}

	t, err := time.Parse(dateLayout, today)
	if err != nil {
		return 0
	}

	streak := 0

	for {
		key := t.Format(dateLayout)
		if _, ok := done[key]; !ok {
			break
		}
		streak++
		t = t.AddDate(0, 0, -1)
	}

	return streak
}

// Longest считает самую длинную серию подряд идущих дней за всю историю dates
// (исторический максимум для /stats). Даты — YYYY-MM-DD, порядок и дубли не важны.
func Longest(dates []string) int {
	seen := make(map[string]struct{}, len(dates))
	days := make([]time.Time, 0, len(dates))
	for _, d := range dates {
		if _, ok := seen[d]; ok {
			continue
		}
		t, err := time.Parse(dateLayout, d)
		if err != nil {
			continue
		}
		seen[d] = struct{}{}
		days = append(days, t)
	}
	if len(days) == 0 {
		return 0
	}
	sort.Slice(days, func(i, j int) bool { return days[i].Before(days[j]) })

	best, cur := 1, 1
	for i := 1; i < len(days); i++ {
		// Даты распарсены как UTC-полночь, поэтому соседние календарные дни
		// отстоят ровно на 24h (без DST-искажений).
		if days[i].Sub(days[i-1]) == 24*time.Hour {
			cur++
		} else {
			cur = 1
		}
		if cur > best {
			best = cur
		}
	}
	return best
}
