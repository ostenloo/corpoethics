package nhtsa

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestParseNHTSARecalls(t *testing.T) {
	sample := `{
	  "results": [
	    {
	      "Manufacturer": "Ford Motor Company",
	      "NHTSACampaignNumber": "24V486000",
	      "ReportReceivedDate": "28/06/2024",
	      "Component": "STEERING:COLUMN",
	      "Summary": "Ford Motor Company is recalling certain 2024 F-150 vehicles due to steering shaft fastener.",
	      "Consequence": "Loss of steering control increases crash risk."
	    },
	    {
	      "Manufacturer": "Ford Motor Company",
	      "NHTSACampaignNumber": "24V486000",
	      "ReportReceivedDate": "28/06/2024",
	      "Component": "STEERING:COLUMN",
	      "Summary": "Duplicate across another model."
	    }
	  ]
	}`
	dir := t.TempDir()
	path := filepath.Join(dir, "ford.json")
	if err := os.WriteFile(path, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}

	s := &Source{Base: &sources.Base{RunID: 1}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	batch := sources.RawBatch{RunID: 1, Files: []sources.RawFile{{ID: 9, Path: path, Tag: "nhtsa:ford"}}}

	var recs []sources.IncidentRecord
	for rec, err := range s.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}
	if len(recs) != 1 {
		t.Fatalf("got %d records, want 1 deduplicated campaign", len(recs))
	}
	r := recs[0]
	if r.ID != "nhtsa:24V486000" {
		t.Errorf("ID = %q, want nhtsa:24V486000", r.ID)
	}
	if r.AnnouncedOn.Format("2006-01-02") != "2024-06-28" {
		t.Errorf("AnnouncedOn = %s, want 2024-06-28 (DD/MM/YYYY)", r.AnnouncedOn.Format("2006-01-02"))
	}
	if r.Status != db.StatusSettled {
		t.Errorf("Status = %q, want settled", r.Status)
	}
	if len(r.Issues) != 1 || r.Issues[0] != "consumer.product_safety" {
		t.Errorf("Issues = %v, want [consumer.product_safety]", r.Issues)
	}
	if len(r.Evidence) != 1 || !r.Evidence[0].Verified {
		t.Errorf("Evidence = %+v, want verified", r.Evidence)
	}
}
