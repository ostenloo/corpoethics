package db

import (
	"strings"
	"testing"
	"time"
)

func TestYearDateBounds(t *testing.T) {
	cases := []struct {
		year int
		from string
		to   string
	}{
		{1, "0001-01-01", "0001-12-31"},
		{2024, "2024-01-01", "2024-12-31"},
		{2025, "2025-01-01", "2025-12-31"},
		{9999, "9999-01-01", "9999-12-31"},
	}
	for _, tc := range cases {
		from, to := YearDateBounds(tc.year)
		if from.Location() != time.UTC || to.Location() != time.UTC {
			t.Errorf("YearDateBounds(%d) locations = (%v, %v), want UTC", tc.year, from.Location(), to.Location())
		}
		if got := from.Format("2006-01-02"); got != tc.from {
			t.Errorf("YearDateBounds(%d) from = %s, want %s", tc.year, got, tc.from)
		}
		if got := to.Format("2006-01-02"); got != tc.to {
			t.Errorf("YearDateBounds(%d) to = %s, want %s", tc.year, got, tc.to)
		}
	}
}

func TestExplorerYearSQLContracts(t *testing.T) {
	q, err := loadQueries()
	if err != nil {
		t.Fatalf("loadQueries: %v", err)
	}
	groupSQL := q.get("GroupIncidents")
	if !strings.Contains(groupSQL, "$8::date") || !strings.Contains(groupSQL, "$9::date") {
		t.Errorf("GroupIncidents SQL missing optional year bounds $8::date/$9::date:\n%s", groupSQL)
	}
	countsSQL := q.get("GroupIncidentYearCounts")
	if strings.Contains(countsSQL, "$5") || strings.Contains(countsSQL, "$8") {
		t.Errorf("GroupIncidentYearCounts SQL must remain across all matching years:\n%s", countsSQL)
	}
}
