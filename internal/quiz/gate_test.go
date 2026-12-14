package quiz

import (
	"testing"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/seed"
)

func TestEvaluateGateThresholdsAndRanking(t *testing.T) {
	cfg := DefaultConfig()
	cov := &db.ConsumerCoverage{
		Parents:    1000,
		TotalReach: 2000,
		Issues: []db.ConsumerIssueCoverage{
			{
				IssueCode:               "consumer.product_safety",
				WithIncident10y:         200,
				WithAny:                 200,
				DistinctScores:          25,
				WeightedWithAny:         0.04,
				ConflictingChainRecords: 10,
				Sources:                 []db.ConsumerSourceCount{{Source: "openfda", Incidents: 500}},
			},
			{
				IssueCode:       "env.pollution",
				WithIncident10y: 100,
				WithAny:         100,
				DistinctScores:  15,
				WeightedWithAny: 0.05, // higher weighted -> rank 1
				Sources:         []db.ConsumerSourceCount{{Source: "echo", Incidents: 200}},
			},
			{
				IssueCode:       "below.parents",
				WithIncident10y: 99, // just under 100
				WithAny:         99,
				DistinctScores:  20,
				WeightedWithAny: 0.02,
				Sources:         []db.ConsumerSourceCount{{Source: "echo", Incidents: 200}},
			},
			{
				IssueCode:       "below.scores",
				WithIncident10y: 150,
				WithAny:         150,
				DistinctScores:  14, // just under 15
				WeightedWithAny: 0.02,
				Sources:         []db.ConsumerSourceCount{{Source: "echo", Incidents: 200}},
			},
			{
				IssueCode:               "above.conflict",
				WithIncident10y:         150,
				WithAny:                 150,
				DistinctScores:          20,
				WeightedWithAny:         0.02,
				ConflictingChainRecords: 31, // 31/200 = 15.5% > 15%
				Sources:                 []db.ConsumerSourceCount{{Source: "echo", Incidents: 200}},
			},
			{
				IssueCode:       "no.case",
				WithIncident10y: 200,
				WithAny:         200,
				DistinctScores:  30,
				WeightedWithAny: 0.06,
				Sources:         []db.ConsumerSourceCount{{Source: "echo", Incidents: 200}},
			},
		},
	}
	activeCases := map[string]int{
		"consumer.product_safety": 2,
		"env.pollution":           1,
		"below.parents":           1,
		"below.scores":            1,
		"above.conflict":          1,
		// no.case has 0 active cases
	}

	decs := EvaluateGate(cov, activeCases, cfg)
	byCode := map[string]GateDecision{}
	for _, d := range decs {
		byCode[d.IssueCode] = d
	}

	if !byCode["env.pollution"].Available || byCode["env.pollution"].Rank != 1 {
		t.Fatalf("expected env.pollution available rank 1, got %+v", byCode["env.pollution"])
	}
	if !byCode["consumer.product_safety"].Available || byCode["consumer.product_safety"].Rank != 2 {
		t.Fatalf("expected product_safety available rank 2, got %+v", byCode["consumer.product_safety"])
	}
	for _, fail := range []string{"below.parents", "below.scores", "above.conflict", "no.case"} {
		if byCode[fail].Available {
			t.Fatalf("expected %s to be unavailable, got %+v", fail, byCode[fail])
		}
	}
}

func TestEvalIncidentCaseCheckRejectsInvalidCases(t *testing.T) {
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	c := seed.QuizCase{
		ID:                "c1",
		IssueCode:         "labor.wage_theft",
		Kind:              "incident",
		CompanyEntitySlug: "acme",
		VerifiedBy:        "austin",
		VerifiedOn:        "2026-12-10",
	}

	// Dismissed -> inactive
	r := evalIncidentCaseCheck(c, db.IncidentCaseCheck{
		Found: true, HasIssue: true, Status: db.StatusDismissed,
		AnnouncedOn: now.AddDate(-1, 0, 0), ResolvesToCompany: true,
	}, now)
	if r.Active {
		t.Fatalf("dismissed incident must be inactive")
	}

	// Allegation -> inactive
	r = evalIncidentCaseCheck(c, db.IncidentCaseCheck{
		Found: true, HasIssue: true, Status: db.StatusAllegation,
		AnnouncedOn: now.AddDate(-1, 0, 0), ResolvesToCompany: true,
	}, now)
	if r.Active {
		t.Fatalf("allegation incident must be inactive")
	}

	// 11 years old -> inactive
	r = evalIncidentCaseCheck(c, db.IncidentCaseCheck{
		Found: true, HasIssue: true, Status: db.StatusSettled,
		AnnouncedOn: now.AddDate(-11, 0, 0), ResolvesToCompany: true,
	}, now)
	if r.Active {
		t.Fatalf("11-year-old incident must be inactive")
	}

	// Valid -> active
	r = evalIncidentCaseCheck(c, db.IncidentCaseCheck{
		Found: true, HasIssue: true, Status: db.StatusAdjudicated,
		AnnouncedOn: now.AddDate(-2, 0, 0), ResolvesToCompany: true,
	}, now)
	if !r.Active {
		t.Fatalf("valid adjudicated incident should be active: %+v", r)
	}
}

func TestSelectCaseForSeedDeterministic(t *testing.T) {
	pool := []seed.QuizCase{
		{ID: "c3", IssueCode: "env.pollution"},
		{ID: "c1", IssueCode: "env.pollution"},
		{ID: "c2", IssueCode: "env.pollution"},
	}
	a, ok := SelectCaseForSeed(pool, "env.pollution", 42)
	b, ok2 := SelectCaseForSeed(pool, "env.pollution", 42)
	if !ok || !ok2 || a.ID != b.ID {
		t.Fatalf("same seed must select same case: %+v vs %+v", a, b)
	}
}

func TestDeriveV4WeightsAndTopThree(t *testing.T) {
	answers := map[string]int{
		"a": 2,
		"b": 2,
		"c": 2,
		"d": 2,
		"e": 1,
		"f": 0,
	}

	// Skipping top-3 leaves all "a lot" at 1.0
	wSkip, err := DeriveV4Weights(answers, nil)
	if err != nil {
		t.Fatal(err)
	}
	if wSkip["a"] != 1.0 || wSkip["d"] != 1.0 || wSkip["e"] != 0.5 || wSkip["f"] != 0.0 {
		t.Fatalf("unexpected skipped weights: %+v", wSkip)
	}

	// Picking top-3 gives 1.0 to picked and 0.75 to other "a lot"
	wPick, err := DeriveV4Weights(answers, []string{"a", "b", "c"})
	if err != nil {
		t.Fatal(err)
	}
	if wPick["a"] != 1.0 || wPick["d"] != 0.75 || wPick["e"] != 0.5 || wPick["f"] != 0.0 {
		t.Fatalf("unexpected top-3 weights: %+v", wPick)
	}
}
