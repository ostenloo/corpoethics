package db

import (
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// intervalString renders a Go duration for Postgres' interval parser.
func intervalString(d time.Duration) string {
	return fmt.Sprintf("%d seconds", int64(d.Seconds()))
}

// pgInterval scans a Postgres interval into a Go duration. Months are approximated
// at 30 days, which is accurate enough for staleness thresholds.
type pgInterval struct{ iv pgtype.Interval }

func (p *pgInterval) ScanInterval(v pgtype.Interval) error { p.iv = v; return nil }

// Duration converts the scanned interval.
func (p pgInterval) Duration() time.Duration {
	return time.Duration(p.iv.Microseconds)*time.Microsecond +
		time.Duration(p.iv.Days)*24*time.Hour +
		time.Duration(p.iv.Months)*30*24*time.Hour
}

// ParseInterval reads the human intervals used in seed/sources.yaml ("10 days",
// "36 hours", "45d").
func ParseInterval(s string) (time.Duration, error) {
	var n int
	var unit string
	if _, err := fmt.Sscanf(s, "%d %s", &n, &unit); err != nil {
		// Allow Go-style durations too ("240h").
		if d, derr := time.ParseDuration(s); derr == nil {
			return d, nil
		}
		return 0, fmt.Errorf("interval %q: want \"<n> days|hours|minutes\"", s)
	}
	switch unit {
	case "day", "days", "d":
		return time.Duration(n) * 24 * time.Hour, nil
	case "hour", "hours", "h":
		return time.Duration(n) * time.Hour, nil
	case "minute", "minutes", "min", "m":
		return time.Duration(n) * time.Minute, nil
	default:
		return 0, fmt.Errorf("interval %q: unknown unit %q", s, unit)
	}
}
