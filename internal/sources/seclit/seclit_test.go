package seclit

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestSECLitStructuredListingAndSkipCounting(t *testing.T) {
	src := &Source{
		Base: &sources.Base{},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	fixture := filepath.Join("..", "..", "..", "testdata", "raw", "sec_lit", "listing.html")
	batch := sources.RawBatch{
		Files: []sources.RawFile{{Tag: "listing-0", Path: fixture}},
	}

	var recs []sources.IncidentRecord
	skipped := 0
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			if errors.Is(err, sources.ErrSkip) {
				skipped++
				continue
			}
			t.Fatalf("unexpected parse error: %v", err)
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}

	// LR-26100 (adjudicated + AAER) and LR-26101 (charged); LR-26102 (individual only) and LR-26103 (empty respondents) skipped.
	if len(recs) != 2 {
		t.Fatalf("expected 2 incidents, got %d", len(recs))
	}
	if skipped != 2 {
		t.Fatalf("expected 2 skipped releases, got %d", skipped)
	}

	r0 := recs[0]
	if r0.ID != "sec_lit:LR-26100" || r0.Status != db.StatusAdjudicated {
		t.Fatalf("expected LR-26100 adjudicated, got %+v", r0)
	}
	if !strings.Contains(r0.Summary, "[AAER-4510]") {
		t.Fatalf("expected AAER tag in summary: %q", r0.Summary)
	}
	if len(r0.Parties) != 1 || r0.Parties[0].RawName != "Acme Holdings Corp" {
		t.Fatalf("expected only corporate respondent (John Doe skipped), got %+v", r0.Parties)
	}

	r1 := recs[1]
	if r1.ID != "sec_lit:LR-26101" || r1.Status != db.StatusCharged {
		t.Fatalf("expected LR-26101 charged, got %+v", r1)
	}
	if len(r1.Issues) != 1 || r1.Issues[0] != "gov.securities_fraud" {
		t.Fatalf("expected only gov.securities_fraud, got %v", r1.Issues)
	}
}
