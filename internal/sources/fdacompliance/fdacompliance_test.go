package fdacompliance

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestFDAComplianceStatusesAndFEI(t *testing.T) {
	src := &Source{
		Base: &sources.Base{},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	fixture := filepath.Join("..", "..", "..", "testdata", "raw", "fda_compliance", "actions.csv")
	batch := sources.RawBatch{
		Files: []sources.RawFile{{Tag: "fda-compliance-csv", Path: fixture}},
	}

	var recs []sources.IncidentRecord
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}

	if len(recs) != 3 {
		t.Fatalf("expected 3 FDA compliance actions, got %d", len(recs))
	}
	if recs[0].Status != db.StatusAllegation || recs[0].Parties[0].Keys["fei"] != "3001234567" {
		t.Fatalf("expected warning letter -> allegation with FEI, got %+v", recs[0])
	}
	if recs[1].Status != db.StatusAdjudicated || recs[2].Status != db.StatusAdjudicated {
		t.Fatalf("expected injunction and seizure -> adjudicated, got %s and %s", recs[1].Status, recs[2].Status)
	}
}
