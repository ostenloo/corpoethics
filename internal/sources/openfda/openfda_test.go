package openfda

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func parseFixtures(t *testing.T) ([]sources.IncidentRecord, []error) {
	t.Helper()
	s := &Source{Base: &sources.Base{RunID: 1},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	batch := sources.RawBatch{RunID: 1, Files: []sources.RawFile{
		{ID: 21, Path: "../../../testdata/raw/openfda/food_enforcement_sample.json", Tag: "recalls:food"},
		{ID: 22, Path: "../../../testdata/raw/openfda/drug_enforcement_sample.json", Tag: "recalls:drug"},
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

func TestParseEnforcementReports(t *testing.T) {
	recs, errs := parseFixtures(t)
	if len(recs) < 20 {
		t.Fatalf("parsed %d recalls, want at least 20 (errors: %v)", len(recs), errs)
	}
	seenID := map[string]bool{}
	for _, r := range recs {
		if r.ID == "" {
			t.Error("recall has no recall_number")
		}
		if seenID[r.ID] {
			t.Errorf("duplicate record id %s: the upsert key would collide", r.ID)
		}
		seenID[r.ID] = true

		if len(r.Issues) != 1 || r.Issues[0] != "consumer.product_safety" {
			t.Errorf("%s issues = %v, want [consumer.product_safety]", r.ID, r.Issues)
		}
		if len(r.Parties) != 1 || r.Parties[0].RawName == "" {
			t.Errorf("%s has no recalling firm to resolve", r.ID)
		}
		if len(r.Evidence) == 0 || !r.Evidence[0].Verified {
			t.Errorf("%s has no verified evidence", r.ID)
		}
		if !strings.Contains(r.Evidence[0].Quote, "recall_number=") {
			t.Errorf("%s quote lacks the record key: %q", r.ID, r.Evidence[0].Quote)
		}
		if r.AnnouncedOn.IsZero() {
			t.Errorf("%s has no announced_on", r.ID)
		}
		if len(r.Country) != 2 {
			t.Errorf("%s country = %q, want an ISO-2 code", r.ID, r.Country)
		}
	}
}

// A recall is a corrective action. Recording it as an admission of wrongdoing, or
// inferring deaths from the FDA's risk classification, would both overstate what the
// record says.
func TestRecallsAreNotTreatedAsAdmissionsOrHarm(t *testing.T) {
	recs, _ := parseFixtures(t)
	for _, r := range recs {
		switch r.Status {
		case db.StatusSettled, db.StatusAdjudicated:
		default:
			t.Errorf("%s status = %q, want settled or adjudicated", r.ID, r.Status)
		}
		if r.Facts.Deaths != 0 || r.Facts.SeriousInjuries != 0 {
			t.Errorf("%s claims %d deaths and %d injuries from a recall classification",
				r.ID, r.Facts.Deaths, r.Facts.SeriousInjuries)
		}
		if r.Facts.CriminalConviction {
			t.Errorf("%s marks a recall as a criminal conviction", r.ID)
		}
	}
}

func TestClassIRecallStillScoresLow(t *testing.T) {
	cfg, err := score.LoadConfig("../../../config/scoring.yaml")
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	recs, _ := parseFixtures(t)
	for _, r := range recs {
		level, basis := cfg.Severity(r.Facts)
		// With no penalty and no realised harm, a recall is a level-1 signal. That is
		// correct: it is weaker evidence than a willful safety violation.
		if level != 1 {
			t.Errorf("%s scored severity %d (%s); a recall with no penalty should be 1",
				r.ID, level, basis)
		}
	}
}

func TestCountryCodes(t *testing.T) {
	for in, want := range map[string]string{
		"United States": "US", "Canada": "CA", "china": "CN", "Narnia": "",
	} {
		if got := countryCode(in); got != want {
			t.Errorf("countryCode(%q) = %q, want %q", in, got, want)
		}
	}
}
