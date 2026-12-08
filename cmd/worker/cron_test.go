package main

import (
	"testing"
	"time"
)

func mustSchedule(t *testing.T, expr string) *cronExpr {
	t.Helper()
	s, err := cronSchedule(expr)
	if err != nil {
		t.Fatalf("cronSchedule(%q): %v", expr, err)
	}
	return s.(*cronExpr)
}

// Every expression in seed/sources.yaml must parse, or the worker refuses to start.
func TestSeededCronExpressionsParse(t *testing.T) {
	for _, expr := range []string{
		"0 3 * * 0", "0 4 1 1,4,7,10 *", "0 3 * * 1", "0 5 1 * *",
		"0 6 * * 2", "0 6 * * 3", "0 6 * * 4", "0 7 * * 2", "0 7 * * 3",
		"0 7 * * 4", "0 8 2 * *", "0 8 3 * *", "0 9 5 1,4,7,10 *", "0 9 4 * *",
		"0 2 * * *", "30 2 * * *", "15 * * * *", "0 1 * * *", "0 6 * * 5",
		"0 4 * * 6", "0 10 6 * *", "0 11 7 * *",
	} {
		if _, err := cronSchedule(expr); err != nil {
			t.Errorf("cronSchedule(%q): %v", expr, err)
		}
	}
}

func TestWeeklySchedule(t *testing.T) {
	// "0 6 * * 2" is 06:00 every Tuesday.
	c := mustSchedule(t, "0 6 * * 2")
	from := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC) // a Monday
	next := c.Next(from)
	if next.Weekday() != time.Tuesday || next.Hour() != 6 || next.Minute() != 0 {
		t.Errorf("next = %s, want Tuesday 06:00", next.Format(time.RFC1123))
	}
	if got := next.Format("2006-01-02"); got != "2026-12-08" {
		t.Errorf("next date = %s, want 2026-12-08", got)
	}
}

func TestMonthlySchedule(t *testing.T) {
	// "0 8 2 * *" is 08:00 on the 2nd of each month.
	c := mustSchedule(t, "0 8 2 * *")
	next := c.Next(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if got := next.Format("2006-01-02 15:04"); got != "2027-01-02 08:00" {
		t.Errorf("next = %s, want 2027-01-02 08:00", got)
	}
}

func TestQuarterlySchedule(t *testing.T) {
	// "0 4 1 1,4,7,10 *" is 04:00 on the 1st of January, April, July and October.
	c := mustSchedule(t, "0 4 1 1,4,7,10 *")
	next := c.Next(time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC))
	if got := next.Format("2006-01-02 15:04"); got != "2027-01-01 04:00" {
		t.Errorf("next = %s, want 2027-01-01 04:00", got)
	}
	next = c.Next(time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC))
	if got := next.Format("2006-01-02"); got != "2027-04-01" {
		t.Errorf("after February, next = %s, want 2027-04-01", got)
	}
}

func TestHourlySchedule(t *testing.T) {
	c := mustSchedule(t, "15 * * * *")
	next := c.Next(time.Date(2026, 12, 7, 9, 20, 0, 0, time.UTC))
	if got := next.Format("15:04"); got != "10:15" {
		t.Errorf("next = %s, want 10:15", got)
	}
}

func TestStepAndRangeFields(t *testing.T) {
	c := mustSchedule(t, "*/15 9-17 * * 1-5")
	// From Monday 09:05, the next firing is 09:15.
	next := c.Next(time.Date(2026, 12, 7, 9, 5, 0, 0, time.UTC))
	if got := next.Format("15:04"); got != "09:15" {
		t.Errorf("next = %s, want 09:15", got)
	}
	// From Friday 17:50 the next firing is Monday 09:00.
	next = c.Next(time.Date(2026, 12, 11, 17, 50, 0, 0, time.UTC))
	if next.Weekday() != time.Monday || next.Format("15:04") != "09:00" {
		t.Errorf("next = %s, want Monday 09:00", next.Format(time.RFC1123))
	}
}

// Standard cron unions a restricted day-of-month with a restricted day-of-week
// rather than intersecting them.
func TestDayOfMonthAndDayOfWeekAreUnioned(t *testing.T) {
	c := mustSchedule(t, "0 4 1 * 0")
	// 2027-01-01 is a Friday; it still fires because the day of month matches.
	next := c.Next(time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC))
	if got := next.Format("2006-01-02"); got != "2027-01-01" {
		t.Errorf("next = %s, want 2027-01-01 (day of month matches)", got)
	}
	// 2027-01-03 is a Sunday; that fires too.
	next = c.Next(time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
	if got := next.Format("2006-01-02"); got != "2027-01-03" {
		t.Errorf("next = %s, want 2027-01-03 (Sunday)", got)
	}
}

func TestBadExpressionsAreRejected(t *testing.T) {
	for _, expr := range []string{
		"", "0 6 * *", "0 6 * * * *", "60 6 * * *", "0 24 * * *",
		"0 6 32 * *", "0 6 * 13 *", "0 6 * * 9", "x 6 * * *", "0 6 5-1 * *",
	} {
		if _, err := cronSchedule(expr); err == nil {
			t.Errorf("cronSchedule(%q) should have failed", expr)
		}
	}
}

func TestNextIsStrictlyInTheFuture(t *testing.T) {
	c := mustSchedule(t, "0 6 * * 2")
	exact := time.Date(2026, 12, 8, 6, 0, 0, 0, time.UTC) // a Tuesday at 06:00
	next := c.Next(exact)
	if !next.After(exact) {
		t.Errorf("Next(%s) = %s; a schedule must advance", exact, next)
	}
	if got := next.Format("2006-01-02 15:04"); got != "2026-12-15 06:00" {
		t.Errorf("next = %s, want the following Tuesday", got)
	}
}
