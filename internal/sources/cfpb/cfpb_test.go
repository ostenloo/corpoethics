package cfpb

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestCFPBProductMappingAndAggregation(t *testing.T) {
	src := &Source{
		Base:  &sources.Base{},
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Years: []int{2023, 2024, 2025},
	}
	fixture := filepath.Join("..", "..", "..", "testdata", "raw", "cfpb", "complaints.csv")
	batch := sources.RawBatch{
		Files: []sources.RawFile{{Tag: "complaints", Path: fixture}},
	}

	got := map[string]sources.RatingRecord{}
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		rr := rec.(sources.RatingRecord)
		if rr.Basis != db.RatingBasisMetric || rr.HigherIsBetter {
			t.Fatalf("expected metric with HigherIsBetter=false, got %+v", rr)
		}
		if rr.Entity.CreateIfMissing || rr.Entity.Scheme != "cfpb_name" {
			t.Fatalf("expected lookup-only cfpb_name ref, got %+v", rr.Entity)
		}
		got[rr.ID+"|"+rr.Metric] = rr
	}

	// JPMORGAN 2024 predatory_finance: 2 complaints (Mortgage + Credit card), 1 monetary relief, 1 untimely.
	// 2020 row must be excluded.
	check := func(key string, want float64) {
		t.Helper()
		r, ok := got[key]
		if !ok || r.Value == nil || *r.Value != want {
			t.Fatalf("%s: got %+v (ok=%v), want %.0f", key, r, ok, want)
		}
	}
	check("cfpb:jpmorgan chase & co.:2024:consumer.predatory_finance|cfpb_complaints", 2)
	check("cfpb:jpmorgan chase & co.:2024:consumer.predatory_finance|cfpb_monetary_relief", 1)
	check("cfpb:jpmorgan chase & co.:2024:consumer.predatory_finance|cfpb_untimely", 1)

	// JPMORGAN 2024 fraud_deception: 1 checking account complaint, 1 monetary relief, 0 untimely.
	check("cfpb:jpmorgan chase & co.:2024:consumer.fraud_deception|cfpb_complaints", 1)
	check("cfpb:jpmorgan chase & co.:2024:consumer.fraud_deception|cfpb_monetary_relief", 1)
	check("cfpb:jpmorgan chase & co.:2024:consumer.fraud_deception|cfpb_untimely", 0)

	// WELLS FARGO 2024 predatory_finance: 1 debt collection complaint.
	check("cfpb:wells fargo & company:2024:consumer.predatory_finance|cfpb_complaints", 1)
}
