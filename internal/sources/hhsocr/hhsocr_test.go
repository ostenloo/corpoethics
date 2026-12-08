package hhsocr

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

func TestParseHHSOCRCSV(t *testing.T) {
	csvBody := `Name of Covered Entity,State,Covered Entity Type,Individuals Affected,Breach Submission Date,Type of Breach,Location of Breached Information,Business Associate Present,Web Description
Change Healthcare Inc.,TN,Business Associate,"100,000,000",07/19/2024,Hacking/IT Incident,Network Server,Yes,Ransomware attack compromised protected health information.
Tiny Clinic LLC,TX,Healthcare Provider,120,05/01/2024,Loss,Paper/Films,No,Below 500 threshold.
`
	dir := t.TempDir()
	path := filepath.Join(dir, "breaches.csv")
	if err := os.WriteFile(path, []byte(csvBody), 0o600); err != nil {
		t.Fatal(err)
	}

	s := &Source{Base: &sources.Base{RunID: 1}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	batch := sources.RawBatch{RunID: 1, Files: []sources.RawFile{{ID: 5, Path: path, Tag: "hhs-ocr-csv"}}}

	var recs []sources.IncidentRecord
	for rec, err := range s.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}
	if len(recs) != 1 {
		t.Fatalf("got %d records, want 1 (>=500 affected only)", len(recs))
	}
	r := recs[0]
	if r.Facts.AffectedCount == nil || *r.Facts.AffectedCount != 100000000 {
		t.Errorf("AffectedCount = %v, want 100000000", r.Facts.AffectedCount)
	}
	if r.Status != db.StatusSettled {
		t.Errorf("Status = %q, want settled", r.Status)
	}
	if len(r.Issues) != 1 || r.Issues[0] != "consumer.privacy_data" {
		t.Errorf("Issues = %v, want [consumer.privacy_data]", r.Issues)
	}
	if r.AnnouncedOn.Format("2006-01-02") != "2024-07-19" {
		t.Errorf("AnnouncedOn = %s, want 2024-07-19", r.AnnouncedOn.Format("2006-01-02"))
	}
}
