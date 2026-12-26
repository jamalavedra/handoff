package core

import (
	"slices"
	"strings"
	"time"
)

// DueRange asks for tasks by when they're due, in calendar days and weeks as the caller counts them.
type DueRange struct {
	Due       string `json:"due,omitempty" jsonschema:"only tasks due: today (overdue ones included), tomorrow, this_week, next_week (calendar weeks), overdue, or none (no due date)"`
	Today     string `json:"today,omitempty" jsonschema:"for due: your local date (YYYY-MM-DD); defaults to today in UTC"`
	WeekStart string `json:"week_start,omitempty" jsonschema:"for due: monday (default) or sunday"`
}

// window is the days a range covers: from (zero when it has no start) up to, but not including, to.
func (r DueRange) window(now time.Time) (from, to time.Time, err error) {
	if !slices.Contains(dueRanges, r.Due) {
		return from, to, errf(ErrInvalid, "due must be one of %s", strings.Join(dueRanges, ", "))
	}
	today := closerToday(r.Today, now)
	first := time.Monday
	switch strings.ToLower(r.WeekStart) {
	case "", "monday":
	case "sunday":
		first = time.Sunday
	default:
		return from, to, errf(ErrInvalid, "week_start must be monday or sunday")
	}
	week := today.AddDate(0, 0, -(int(today.Weekday()-first)+7)%7)
	switch r.Due {
	case "overdue":
		return from, today, nil
	case "today":
		return from, today.AddDate(0, 0, 1), nil
	case "tomorrow":
		return today.AddDate(0, 0, 1), today.AddDate(0, 0, 2), nil
	case "this_week":
		return week, week.AddDate(0, 0, 7), nil
	default: // next_week
		return week.AddDate(0, 0, 7), week.AddDate(0, 0, 14), nil
	}
}
