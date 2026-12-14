package ftc

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestFTCMapsTagsToIssuesAndStatus(t *testing.T) {
	src := &Source{
		Base: &sources.Base{},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	fixture := filepath.Join("..", "..", "..", "testdata", "raw", "ftc", "cases.html")
	batch := sources.RawBatch{
		Files: []sources.RawFile{{Tag: "ftc-listing", Path: fixture}},
	}

	var recs []sources.IncidentRecord
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}

	if len(recs) != 3 {
		t.Fatalf("expected 3 FTC cases, got %d", len(recs))
	}
	// 1. Privacy + Final Order -> consumer.privacy_data, adjudicated
	if recs[0].Issues[0] != "consumer.privacy_data" || recs[0].Status != db.StatusAdjudicated || recs[0].Parties[0].RawName != "Meta Platforms, Inc." {
		t.Fatalf("unexpected case 0: %+v", recs[0])
	}
	// 2. Competition + Complaint -> gov.antitrust, charged
	if recs[1].Issues[0] != "gov.antitrust" || recs[1].Status != db.StatusCharged || recs[1].Parties[0].RawName != "The Kroger Company" {
		t.Fatalf("unexpected case 1: %+v", recs[1])
	}
	// 3. Advertising + Stipulated Judgment + structured penalty -> consumer.fraud_deception, adjudicated, $12.5M
	if recs[2].Issues[0] != "consumer.fraud_deception" || recs[2].Status != db.StatusAdjudicated {
		t.Fatalf("unexpected case 2: %+v", recs[2])
	}
	if recs[2].Facts.PenaltyUSD == nil || *recs[2].Facts.PenaltyUSD != 12500000 {
		t.Fatalf("expected structured penalty 12500000, got %v", recs[2].Facts.PenaltyUSD)
	}
}
