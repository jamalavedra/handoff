package core

import (
	"testing"
	"time"
)

func TestDueWindow(t *testing.T) {
	const day = "2006-01-02"
	for _, x := range []struct{ today, due, weekStart, from, to string }{
		// Tuesday, October 13.
		{"2026-10-13", "today", "", "", "2026-10-14"},
		{"2026-10-13", "overdue", "", "", "2026-10-13"},
		{"2026-10-13", "tomorrow", "", "2026-10-14", "2026-10-15"},
		{"2026-10-13", "this_week", "", "2026-10-12", "2026-10-19"},
		{"2026-10-13", "next_week", "", "2026-10-19", "2026-10-26"},
		{"2026-10-13", "this_week", "sunday", "2026-10-11", "2026-10-18"},
		// A Sunday ends one week and starts the other; so does a Monday.
		{"2026-10-18", "this_week", "monday", "2026-10-12", "2026-10-19"},
		{"2026-10-18", "this_week", "Sunday", "2026-10-18", "2026-10-25"},
		{"2026-10-18", "next_week", "monday", "2026-10-19", "2026-10-26"},
		{"2026-10-19", "this_week", "monday", "2026-10-19", "2026-10-26"},
		{"2026-10-19", "this_week", "sunday", "2026-10-18", "2026-10-25"},
		// Across a year's end.
		{"2026-12-31", "tomorrow", "", "2027-01-01", "2027-01-02"},
		{"2026-12-31", "this_week", "", "2026-12-28", "2027-01-04"},
		{"2027-01-01", "next_week", "sunday", "2027-01-03", "2027-01-10"},
	} {
		now, _ := time.Parse(day, x.today)
		from, to, err := DueRange{Due: x.due, WeekStart: x.weekStart}.window(now.Add(23 * time.Hour))
		start := ""
		if !from.IsZero() {
			start = from.Format(day)
		}
		if err != nil || start != x.from || to.Format(day) != x.to {
			t.Errorf("%s on %s (%s): %s to %s, want %s to %s (%v)", x.due, x.today, x.weekStart, start, to.Format(day), x.from, x.to, err)
		}
	}
}
