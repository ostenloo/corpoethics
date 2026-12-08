package echo

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const fixture = "../../../testdata/raw/echo/case_downloads_sample.zip"

func parseFixture(t *testing.T) ([]sources.IncidentRecord, []error) {
	t.Helper()
	s := &Source{Base: &sources.Base{RunID: 1},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	batch := sources.RawBatch{RunID: 1, Files: []sources.RawFile{
		{ID: 11, Path: fixture, Tag: "cases"},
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

func TestParseEnforcementCases(t *testing.T) {
	recs, errs := parseFixture(t)
	if len(recs) == 0 {
		t.Fatalf("parsed no cases (errors: %v)", errs)
	}
	t.Logf("parsed %d cases, rejected %d rows", len(recs), len(errs))

	for _, r := range recs {
		if r.ID == "" {
			t.Error("case has no ACTIVITY_ID")
		}
		if len(r.Issues) != 1 || r.Issues[0] != "env.pollution" {
			t.Errorf("%s issues = %v, want [env.pollution]", r.ID, r.Issues)
		}
		if len(r.Parties) == 0 {
			t.Errorf("%s has no respondent", r.ID)
		}
		if r.Parties[0].Role != db.RoleRespondent {
			t.Errorf("%s first party role = %q, want respondent", r.ID, r.Parties[0].Role)
		}
		if len(r.Evidence) == 0 || !r.Evidence[0].Verified {
			t.Errorf("%s has no verified evidence", r.ID)
		}
		if !strings.HasPrefix(r.Evidence[0].URL, "https://echo.epa.gov/") {
			t.Errorf("%s evidence url = %q, want an ECHO case report link", r.ID, r.Evidence[0].URL)
		}
		if !strings.Contains(r.Evidence[0].Quote, "ACTIVITY_ID=") {
			t.Errorf("%s quote lacks the record key: %q", r.ID, r.Evidence[0].Quote)
		}
		if r.AnnouncedOn.IsZero() {
			t.Errorf("%s has no announced_on", r.ID)
		}
		if r.Agency == "" || r.Country != "US" {
			t.Errorf("%s agency=%q country=%q", r.ID, r.Agency, r.Country)
		}
		if len(r.Summary) > 500 {
			t.Errorf("%s summary is %d chars, too long for a card", r.ID, len(r.Summary))
		}
	}
}

func TestOutcomesMapToStatus(t *testing.T) {
	recs, _ := parseFixture(t)
	seen := map[string]int{}
	for _, r := range recs {
		seen[r.Status]++
	}
	// The fixture spans final orders, unilateral orders, settlements and dismissals.
	for _, want := range []string{db.StatusAdjudicated, db.StatusCharged,
		db.StatusSettled, db.StatusDismissed} {
		if seen[want] == 0 {
			t.Errorf("no case with status %q; got %v", want, seen)
		}
	}
	for status := range seen {
		switch status {
		case db.StatusAdjudicated, db.StatusCharged, db.StatusSettled,
			db.StatusDismissed, db.StatusOverturned, db.StatusAdmitted:
		default:
			t.Errorf("unexpected status %q", status)
		}
	}
}

func TestBookkeepingRowsAreSkipped(t *testing.T) {
	recs, _ := parseFixture(t)
	// "Combined With Another Case(s)" rows point at a different case; loading them
	// would double-count the real enforcement.
	for _, r := range recs {
		if strings.Contains(r.Summary, "Combined With Another Case") {
			t.Errorf("%s is a bookkeeping row and should have been skipped", r.ID)
		}
	}
	// The fixture holds two such rows, so the parsed count must be below the total.
	if len(recs) >= 26 {
		t.Errorf("parsed %d of 26 fixture rows; the bookkeeping rows were not skipped", len(recs))
	}
}

func TestPenaltyFeedsTheRubric(t *testing.T) {
	recs, _ := parseFixture(t)
	withPenalty := 0
	for _, r := range recs {
		if r.Facts.PenaltyUSD != nil {
			withPenalty++
			if *r.Facts.PenaltyUSD <= 0 {
				t.Errorf("%s has a non-positive penalty %v", r.ID, *r.Facts.PenaltyUSD)
			}
		}
	}
	if withPenalty == 0 {
		t.Error("no case carried a penalty; the rubric would score every case at level 1")
	}
}

func TestCleanNameFixesICISPadding(t *testing.T) {
	cases := map[string]string{
		"CHING MEI U.S.A. LTD                    ":        "CHING MEI U.S.A. LTD",
		"Dale A. Nicholson Trust dba Speedy�s Truck Stop": "Dale A. Nicholson Trust dba Speedy's Truck Stop",
		"  Pets of Bel Air ,":                             "Pets of Bel Air",
	}
	for in, want := range cases {
		if got := cleanName(in); got != want {
			t.Errorf("cleanName(%q) = %q, want %q", in, got, want)
		}
	}
}
