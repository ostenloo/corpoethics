package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/riverqueue/river"
)

// cronSchedule parses the five-field cron expressions in seed/sources.yaml into a
// River schedule.
//
// River takes a PeriodicSchedule rather than a cron string, and the expressions here
// are the standard five fields with lists and step values, so a small parser keeps a
// cron dependency out of the build.
func cronSchedule(expr string) (river.PeriodicSchedule, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron %q: want 5 fields (minute hour dom month dow)", expr)
	}
	minute, err := parseField(fields[0], 0, 59)
	if err != nil {
		return nil, fmt.Errorf("cron %q minute: %w", expr, err)
	}
	hour, err := parseField(fields[1], 0, 23)
	if err != nil {
		return nil, fmt.Errorf("cron %q hour: %w", expr, err)
	}
	dom, err := parseField(fields[2], 1, 31)
	if err != nil {
		return nil, fmt.Errorf("cron %q day of month: %w", expr, err)
	}
	month, err := parseField(fields[3], 1, 12)
	if err != nil {
		return nil, fmt.Errorf("cron %q month: %w", expr, err)
	}
	dow, err := parseField(fields[4], 0, 6)
	if err != nil {
		return nil, fmt.Errorf("cron %q day of week: %w", expr, err)
	}
	return &cronExpr{minute: minute, hour: hour, dom: dom, month: month, dow: dow,
		domRestricted: fields[2] != "*", dowRestricted: fields[4] != "*"}, nil
}

// parseField expands "*", "5", "1,4,7", "*/15" and "1-5" into a set.
func parseField(field string, min, max int) (map[int]bool, error) {
	out := map[int]bool{}
	if field == "*" {
		for i := min; i <= max; i++ {
			out[i] = true
		}
		return out, nil
	}
	for _, part := range strings.Split(field, ",") {
		step := 1
		if i := strings.Index(part, "/"); i >= 0 {
			s, err := strconv.Atoi(part[i+1:])
			if err != nil || s < 1 {
				return nil, fmt.Errorf("bad step in %q", part)
			}
			step = s
			part = part[:i]
		}
		lo, hi := min, max
		switch {
		case part == "*" || part == "":
		case strings.Contains(part, "-"):
			bounds := strings.SplitN(part, "-", 2)
			a, err := strconv.Atoi(bounds[0])
			if err != nil {
				return nil, fmt.Errorf("bad range in %q", part)
			}
			b, err := strconv.Atoi(bounds[1])
			if err != nil {
				return nil, fmt.Errorf("bad range in %q", part)
			}
			lo, hi = a, b
		default:
			v, err := strconv.Atoi(part)
			if err != nil {
				return nil, fmt.Errorf("bad value %q", part)
			}
			lo, hi = v, v
		}
		if lo < min || hi > max || lo > hi {
			return nil, fmt.Errorf("value out of range in %q (want %d-%d)", part, min, max)
		}
		for v := lo; v <= hi; v += step {
			out[v] = true
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("field %q matches nothing", field)
	}
	return out, nil
}

// cronExpr implements river.PeriodicSchedule.
type cronExpr struct {
	minute, hour, dom, month, dow map[int]bool
	domRestricted, dowRestricted  bool
}

// Next returns the first minute after t that the expression matches.
func (c *cronExpr) Next(t time.Time) time.Time {
	// Start at the next whole minute and walk forward. Two years of minutes is far
	// beyond any expression here, and the loop exits on the first match.
	next := t.Truncate(time.Minute).Add(time.Minute)
	limit := next.AddDate(2, 0, 0)
	for ; next.Before(limit); next = next.Add(time.Minute) {
		if c.matches(next) {
			return next
		}
	}
	return limit
}

func (c *cronExpr) matches(t time.Time) bool {
	if !c.minute[t.Minute()] || !c.hour[t.Hour()] || !c.month[int(t.Month())] {
		return false
	}
	domOK, dowOK := c.dom[t.Day()], c.dow[int(t.Weekday())]
	switch {
	case c.domRestricted && c.dowRestricted:
		// Standard cron treats a restriction on both as a union, not an
		// intersection: "0 4 1 * 0" fires on the 1st and on Sundays.
		return domOK || dowOK
	case c.domRestricted:
		return domOK
	case c.dowRestricted:
		return dowOK
	default:
		return true
	}
}
