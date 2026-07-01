package streak

import "testing"

// Табличный тест — каноничный стиль тестирования в Go.
func TestCurrent(t *testing.T) {
	cases := []struct {
		name  string
		today string
		dates []string
		want  int
	}{
		{"empty", "2026-06-18", nil, 0},
		{"single today", "2026-06-18", []string{"2026-06-18"}, 1},
		{"three in a row", "2026-06-18", []string{"2026-06-18", "2026-06-17", "2026-06-16"}, 3},
		{"gap breaks streak", "2026-06-18", []string{"2026-06-18", "2026-06-16"}, 1},
		{"missing today", "2026-06-18", []string{"2026-06-17", "2026-06-16"}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Current(tc.today, tc.dates); got != tc.want {
				t.Fatalf("Current() = %d, want %d", got, tc.want)
			}
		})
	}
}
