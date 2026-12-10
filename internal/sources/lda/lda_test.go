package lda

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestParseLDAFilingsDedupesAmendmentsAndSplitsIssues(t *testing.T) {
	sample := `{
	  "count": 4,
	  "results": [
	    {
	      "filing_uuid": "orig-1",
	      "filing_type": "Q1",
	      "filing_year": 2025,
	      "filing_period": "first_quarter",
	      "expenses": "100000.00",
	      "income": null,
	      "dt_posted": "2025-04-15T10:00:00Z",
	      "registrant": {"id": 10, "name": "Acme Corp"},
	      "client": {"id": 100, "name": "Acme Corp", "client_government_entity": false},
	      "lobbying_activities": [
	        {"general_issue_code": "TAX"},
	        {"general_issue_code": "ENV"}
	      ]
	    },
	    {
	      "filing_uuid": "amend-1",
	      "filing_type": "Q1A",
	      "filing_year": 2025,
	      "filing_period": "first_quarter",
	      "expenses": "120000.00",
	      "income": null,
	      "dt_posted": "2025-05-01T10:00:00Z",
	      "registrant": {"id": 10, "name": "Acme Corp"},
	      "client": {"id": 100, "name": "Acme Corp", "client_government_entity": false},
	      "lobbying_activities": [
	        {"general_issue_code": "TAX"},
	        {"general_issue_code": "ENV"}
	      ]
	    },
	    {
	      "filing_uuid": "outside-1",
	      "filing_type": "Q1",
	      "filing_year": 2025,
	      "filing_period": "first_quarter",
	      "expenses": null,
	      "income": "40000.00",
	      "dt_posted": "2025-04-20T10:00:00Z",
	      "registrant": {"id": 20, "name": "K Street Firm LLC"},
	      "client": {"id": 100, "name": "Acme Corp", "client_government_entity": false},
	      "lobbying_activities": [
	        {"general_issue_code": "TAX"}
	      ]
	    },
	    {
	      "filing_uuid": "gov-1",
	      "filing_type": "Q1",
	      "filing_year": 2025,
	      "filing_period": "first_quarter",
	      "expenses": null,
	      "income": "50000.00",
	      "dt_posted": "2025-04-20T10:00:00Z",
	      "registrant": {"id": 20, "name": "K Street Firm LLC"},
	      "client": {"id": 200, "name": "City of Austin", "client_government_entity": true},
	      "lobbying_activities": [
	        {"general_issue_code": "BUD"}
	      ]
	    }
	  ]
	}`
	dir := t.TempDir()
	path := filepath.Join(dir, "lda_2025.json")
	if err := os.WriteFile(path, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}

	s := &Source{Base: &sources.Base{RunID: 1}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	batch := sources.RawBatch{RunID: 1, Files: []sources.RawFile{{ID: 3, Path: path, Tag: "lda:2025"}}}

	var recs []sources.PoliticalRecord
	for rec, err := range s.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		recs = append(recs, rec.(sources.PoliticalRecord))
	}
	// Amended Q1A ($120k split TAX=$60k, ENV=$60k) replaces Q1 ($100k);
	// outside firm adds TAX=$40k -> total TAX=$100k, ENV=$60k. City of Austin skipped.
	if len(recs) != 2 {
		t.Fatalf("got %d records, want 2: %+v", len(recs), recs)
	}
	byIssue := map[string]float64{}
	for _, r := range recs {
		if r.Channel != "lobbying" || r.Cycle != 2025 || r.IssueCode == nil {
			t.Errorf("unexpected record shape: %+v", r)
		}
		byIssue[*r.IssueCode] = r.AmountUSD
	}
	if byIssue["ENV"] != 60000 || byIssue["TAX"] != 100000 {
		t.Errorf("totals = %v, want ENV=60000 TAX=100000", byIssue)
	}
}
