package cpr

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const fixture = "../../../testdata/raw/cpr/corp-crime-sample.csv"

// parseFixture runs the adapter's Parse over the recorded sample, which is 60 rows
// chosen to cover every disposition and a spread of crime codes. The test never hits
// the network (spec 8.2).
func parseFixture(t *testing.T) ([]sources.IncidentRecord, []error) {
	t.Helper()
	s := &Source{
		Base: &sources.Base{RunID: 1},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	batch := sources.RawBatch{RunID: 1, Files: []sources.RawFile{
		{ID: 7, Path: fixture, Tag: "cases"},
	}}
	var recs []sources.IncidentRecord
	var errs []error
	for rec, err := range s.Parse(context.Background(), batch) {
		if err != nil {
			errs = append(errs, err)
			continue
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}
	return recs, errs
}

func TestParseRegistryRows(t *testing.T) {
	recs, errs := parseFixture(t)
	if len(recs) == 0 {
		t.Fatalf("parsed no incidents (errors: %v)", errs)
	}
	t.Logf("parsed %d incidents, rejected %d rows", len(recs), len(errs))

	for _, r := range recs {
		if r.ID == "" {
			t.Error("incident has no stable record id")
		}
		if len(r.Issues) == 0 {
			t.Errorf("%s has no issue codes", r.ID)
		}
		// Every incident must link to the record it came from, with a verified quote
		// holding the record's key fields (8.3).
		if len(r.Evidence) == 0 {
			t.Fatalf("%s has no evidence", r.ID)
		}
		ev := r.Evidence[0]
		if ev.URL == "" || !ev.Verified {
			t.Errorf("%s evidence url=%q verified=%v", r.ID, ev.URL, ev.Verified)
		}
		if !strings.Contains(ev.Quote, "COMPANY=") || !strings.Contains(ev.Quote, "CASE_ID=") {
			t.Errorf("%s quote does not hold the record's key fields: %q", r.ID, ev.Quote)
		}
		if len(r.Parties) != 1 || r.Parties[0].RawName == "" {
			t.Errorf("%s has no named party to resolve", r.ID)
		}
		if r.Parties[0].Role != db.RoleDefendant {
			t.Errorf("%s party role = %q, want defendant", r.ID, r.Parties[0].Role)
		}
		if r.AnnouncedOn.IsZero() {
			t.Errorf("%s has no announced_on", r.ID)
		}
		if r.Country != "US" && len(r.Country) != 2 {
			t.Errorf("%s country = %q", r.ID, r.Country)
		}
		if r.DedupeKey == "" {
			t.Errorf("%s has no dedupe key", r.ID)
		}
	}
}

func TestDispositionsMapToStatus(t *testing.T) {
	recs, _ := parseFixture(t)
	seen := map[string]bool{}
	for _, r := range recs {
		seen[r.Status] = true
		switch r.Status {
		case db.StatusAdmitted, db.StatusAdjudicated:
			if !r.Facts.CriminalConviction {
				t.Errorf("%s is %s but not marked a criminal conviction", r.ID, r.Status)
			}
		case db.StatusSettled, db.StatusCharged, db.StatusDismissed, db.StatusOverturned:
			if r.Facts.CriminalConviction {
				t.Errorf("%s is %s but marked a criminal conviction", r.ID, r.Status)
			}
		default:
			t.Errorf("%s has unexpected status %q", r.ID, r.Status)
		}
	}
	// The sample deliberately covers guilty pleas, agreements and dismissals.
	for _, want := range []string{db.StatusAdmitted, db.StatusSettled, db.StatusDismissed} {
		if !seen[want] {
			t.Errorf("no incident with status %q in the sample", want)
		}
	}
}

func TestGuiltyPleaScoresAtTheTopOfTheRubric(t *testing.T) {
	cfg, err := score.LoadConfig("../../../config/scoring.yaml")
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	recs, _ := parseFixture(t)
	found := false
	for _, r := range recs {
		if r.Status != db.StatusAdmitted {
			continue
		}
		found = true
		level, basis := cfg.Severity(r.Facts)
		if level != 5 {
			t.Errorf("%s: guilty plea scored severity %d (%s), want 5", r.ID, level, basis)
		}
		if !strings.Contains(basis, "criminal_conviction") {
			t.Errorf("%s: severity_basis = %q, want the conviction rule", r.ID, basis)
		}
	}
	if !found {
		t.Skip("no guilty plea in the sample")
	}
}

func TestUnmappableCrimeCodesAreDroppedNotGuessed(t *testing.T) {
	_, errs := parseFixture(t)
	// The sample includes "Other" and "Immigration" rows, which have no honest home
	// in the v1 taxonomy. They must be rejected with a reason, not filed anywhere.
	var dropped int
	for _, err := range errs {
		if !strings.Contains(err.Error(), "has no issue mapping") {
			continue
		}
		dropped++
		// A deliberate drop must be distinguishable from a parse failure, or a
		// source with a known drop rate permanently reports itself degraded.
		if !errors.Is(err, sources.ErrSkip) {
			t.Errorf("an unmapped crime code was reported as a failure, not a skip: %v", err)
		}
	}
	if dropped == 0 {
		t.Error("no row was dropped for an unmapped crime code; the sample contains Other/Immigration rows")
	}
	recs, _ := parseFixture(t)
	for _, r := range recs {
		for _, issue := range r.Issues {
			if issue == "" || !strings.Contains(issue, ".") {
				t.Errorf("%s carries a non-leaf issue code %q", r.ID, issue)
			}
		}
	}
}

func TestIssueMappingsAreInTheSeededTaxonomy(t *testing.T) {
	// Every code this adapter can emit must exist in seed/issues.yaml, or the insert
	// would fail on the foreign key at 2am instead of here.
	seeded := map[string]bool{}
	for _, code := range []string{
		"labor.wage_theft", "labor.worker_safety", "labor.forced_child_labor",
		"labor.discrimination", "labor.union_busting",
		"env.pollution", "env.climate", "env.deforestation_biodiversity",
		"consumer.product_safety", "consumer.fraud_deception", "consumer.privacy_data",
		"consumer.predatory_finance",
		"gov.bribery_corruption", "gov.antitrust", "gov.securities_fraud", "gov.tax_avoidance",
		"hr.supply_chain_abuse", "hr.conflict_sanctions", "animals.welfare",
		"politics.party_contributions", "politics.lobbying",
	} {
		seeded[code] = true
	}
	for crime, issues := range crimeIssues {
		for _, issue := range issues {
			if !seeded[issue] {
				t.Errorf("crime code %q maps to %q, which is not in the issue taxonomy", crime, issue)
			}
		}
	}
}

// TestEveryEmittedIssueIsClaimedInTheSeed keeps the taxonomy honest about what this
// adapter actually produces. If seed/issues.yaml does not list `cpr` against an issue
// the adapter emits, the API reports `coverage: "none"` for an issue it holds real
// convictions on — the system claiming not to have data it has.
func TestEveryEmittedIssueIsClaimedInTheSeed(t *testing.T) {
	seeds, err := seed.Load("../../../seed")
	if err != nil {
		t.Fatal(err)
	}
	claimed := seeds.IssueSources()

	emitted := map[string]bool{}
	for _, issues := range crimeIssues {
		for _, issue := range issues {
			emitted[issue] = true
		}
	}
	for issue := range emitted {
		listed := false
		for _, src := range claimed[issue] {
			if src == "cpr" {
				listed = true
			}
		}
		if !listed {
			t.Errorf("the adapter emits %s but seed/issues.yaml does not list cpr against it, "+
				"so the API would report coverage \"none\" for it", issue)
		}
	}

	// And the reverse: the seed must not promise cpr coverage the adapter never
	// delivers, which would report "good" on an issue nothing looked at.
	for issue, srcs := range claimed {
		for _, src := range srcs {
			if src == "cpr" && !emitted[issue] {
				t.Errorf("seed/issues.yaml lists cpr against %s, but the adapter never emits it", issue)
			}
		}
	}
}
