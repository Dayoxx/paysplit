package web

import (
	"testing"
	"time"
)

func TestNextPayDate(t *testing.T) {
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, lagos) }
	cases := []struct {
		now    time.Time
		payDay int
		want   string
	}{
		{day(2026, time.December, 14), 28, "2026-12-28"},
		{day(2026, time.December, 28), 28, "2026-12-28"}, // today counts
		{day(2026, time.December, 29), 28, "2027-01-28"}, // rolls into next year
		{day(2026, time.December, 31), 5, "2027-01-05"},
		{day(2026, time.January, 31), 28, "2026-02-28"},
	}
	for _, c := range cases {
		if got := nextPayDate(c.now, c.payDay).Format("2006-01-02"); got != c.want {
			t.Errorf("nextPayDate(%s, %d) = %s, want %s", c.now.Format("2006-01-02"), c.payDay, got, c.want)
		}
	}
}

func TestParseCycleDate(t *testing.T) {
	if _, ok := parseCycleDate(time.Now().Format("2006-01-02")); !ok {
		t.Error("today should be accepted")
	}
	for _, bad := range []string{"", "not-a-date", "1999-01-01", "2999-01-01"} {
		if _, ok := parseCycleDate(bad); ok {
			t.Errorf("parseCycleDate(%q) accepted, want rejected", bad)
		}
	}
}
