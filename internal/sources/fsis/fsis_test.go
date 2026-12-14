package fsis

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestFSISSkipsPublicHealthAlertsAndTagsClassI(t *testing.T) {
	src := &Source{
		Base: &sources.Base{},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	fixture := filepath.Join("..", "..", "..", "testdata", "raw", "fsis", "recalls.json")
	batch := sources.RawBatch{
		Files: []sources.RawFile{{Tag: "recalls", Path: fixture}},
	}

	var recs []sources.IncidentRecord
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}

	if len(recs) != 2 {
		t.Fatalf("expected 2 recalls (PHA skipped), got %d", len(recs))
	}

	r0 := recs[0]
	if r0.ID != "fsis:024-2024" || r0.Status != db.StatusSettled {
		t.Fatalf("unexpected recall 0: %+v", r0)
	}
	if !strings.Contains(r0.Summary, "[class_i]") {
		t.Fatalf("expected [class_i] tag in summary, got %q", r0.Summary)
	}
	if r0.Facts.Deaths != 0 || r0.Facts.SeriousInjuries != 0 {
		t.Fatalf("Class I alone must not set severity facts: %+v", r0.Facts)
	}
	if r0.Parties[0].Keys["fsis_est"] != "EST. 12612" {
		t.Fatalf("expected fsis_est key, got %+v", r0.Parties[0].Keys)
	}

	r1 := recs[1]
	if r1.ID != "fsis:010-2024" || strings.Contains(r1.Summary, "[class_i]") {
		t.Fatalf("unexpected Class II recall: %+v", r1)
	}
}
