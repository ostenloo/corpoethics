package main

import (
	"strings"
	"testing"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
)

func TestFormatConsumerCoverageDeterministic(t *testing.T) {
	iqr := 24.5
	rep := &db.ConsumerCoverage{
		Parents:    100,
		TotalReach: 500,
		Issues: []db.ConsumerIssueCoverage{
			{
				IssueCode:               "consumer.product_safety",
				Parents:                 100,
				WithIncident10y:         40,
				WithMetric:              0,
				WithAny:                 40,
				DistinctScores:          15,
				ScoreIQR:                &iqr,
				WeightedWithAny:         0.62,
				ConflictingChainRecords: 3,
				Sources: []db.ConsumerSourceCount{
					{Source: "cpsc", Incidents: 12},
					{Source: "openfda", Incidents: 30},
				},
			},
			{
				IssueCode: "env.climate",
				Parents:   100,
				Sources:   []db.ConsumerSourceCount{},
			},
		},
		Politics: db.ConsumerPoliticsCoverage{
			PACAxes0: 60,
			PACAxes1: 10,
			PACAxes2: 30,
		},
	}

	day := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	md1 := formatConsumerCoverageMarkdown(rep, day)
	md2 := formatConsumerCoverageMarkdown(rep, day)
	if md1 != md2 {
		t.Fatalf("markdown output not deterministic")
	}
	if !strings.Contains(md1, "| `consumer.product_safety` | 100 | 40 | 0 | 40 | 15 | 24.5 | 62.0% | 3 | cpsc:12, openfda:30 |") {
		t.Fatalf("unexpected markdown row:\n%s", md1)
	}
	if !strings.Contains(md1, "PAC positions: 0 axes = 60, 1 axis = 10, 2 axes = 30") {
		t.Fatalf("missing politics summary:\n%s", md1)
	}

	tbl := formatConsumerCoverageTable(rep)
	if !strings.Contains(tbl, "consumer.product_safety") || !strings.Contains(tbl, "cpsc:12, openfda:30") {
		t.Fatalf("unexpected table output:\n%s", tbl)
	}
}
