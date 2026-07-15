package streak

import "testing"

func TestLongest(t *testing.T) {
	cases := []struct {
		name  string
		dates []string
		want  int
	}{
		{"empty", nil, 0},
		{"single", []string{"2026-07-14"}, 1},
		{"three in a row", []string{"2026-07-12", "2026-07-13", "2026-07-14"}, 3},
		{"gap breaks run", []string{"2026-07-10", "2026-07-11", "2026-07-14", "2026-07-15"}, 2},
		{"unordered with dupes", []string{"2026-07-15", "2026-07-13", "2026-07-14", "2026-07-14", "2026-07-11"}, 3},
		{"record not most recent", []string{"2026-01-01", "2026-01-02", "2026-01-03", "2026-01-04", "2026-07-14"}, 4},
		{"across month boundary", []string{"2026-07-30", "2026-07-31", "2026-08-01", "2026-08-02"}, 4},
		{"garbage ignored", []string{"not-a-date", "2026-07-14"}, 1},
	}
	for _, c := range cases {
		if got := Longest(c.dates); got != c.want {
			t.Errorf("%s: Longest = %d, want %d", c.name, got, c.want)
		}
	}
}
