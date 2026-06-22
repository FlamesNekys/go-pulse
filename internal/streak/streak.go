// Package streak — чистая функция расчёта серии (streak).
//
// Никаких импортов БД/Redis: на вход — даты выполнений, на выход — длина
// текущей серии. Такую логику тривиально покрыть unit-тестами.
package streak

import "time"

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
