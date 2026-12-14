package tri

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestTRIAggregatesThreeFacilitiesAndSkipsBlankParent(t *testing.T) {
	src := &Source{
		Base:  &sources.Base{},
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Years: []int{2023},
	}
	fixture := filepath.Join("..", "..", "..", "testdata", "raw", "tri", "tri_2023.csv")
	batch := sources.RawBatch{
		Files: []sources.RawFile{{Tag: "tri-2023", Path: fixture}},
	}

	var recs []sources.RatingRecord
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		recs = append(recs, rec.(sources.RatingRecord))
	}

	if len(recs) != 1 {
		t.Fatalf("expected 1 aggregated parent record, got %d: %+v", len(recs), recs)
	}
	r := recs[0]
	if r.Metric != "tri_total_releases_lbs" || r.Basis != db.RatingBasisMetric || r.HigherIsBetter {
		t.Fatalf("unexpected metric metadata: %+v", r)
	}
	if r.IssueCode == nil || *r.IssueCode != "env.pollution" {
		t.Fatalf("expected env.pollution, got %v", r.IssueCode)
	}
	if r.Value == nil || *r.Value != 50001.0 {
		t.Fatalf("expected 50001.0 lbs across 3 facilities, got %v", r.Value)
	}
	if r.Entity.Scheme != "duns" || r.Entity.Value != "001213214" || r.Entity.CreateIfMissing {
		t.Fatalf("expected lookup-only duns=001213214, got %+v", r.Entity)
	}
}
