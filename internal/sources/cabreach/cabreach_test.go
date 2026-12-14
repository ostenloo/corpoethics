package cabreach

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

func TestCABreachParsesNoticesAndIncludesNotifierCaveat(t *testing.T) {
	src := &Source{
		Base: &sources.Base{},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	fixture := filepath.Join("..", "..", "..", "testdata", "raw", "ca_breach", "breaches.csv")
	batch := sources.RawBatch{
		Files: []sources.RawFile{{Tag: "ca-breach-csv", Path: fixture}},
	}

	var recs []sources.IncidentRecord
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}

	if len(recs) != 3 {
		t.Fatalf("expected 3 notices (two from same company), got %d", len(recs))
	}
	if recs[0].ID == recs[1].ID {
		t.Fatalf("two distinct notices from same company must have distinct IDs")
	}
	if recs[0].Status != db.StatusSettled || recs[0].Issues[0] != "consumer.privacy_data" {
		t.Fatalf("unexpected status/issue: %+v", recs[0])
	}
	if recs[0].OccurredFrom == nil || recs[0].OccurredTo == nil {
		t.Fatalf("expected OccurredFrom and OccurredTo from range")
	}
	if !strings.Contains(recs[0].Evidence[0].Quote, "notifying organization may not be") {
		t.Fatalf("expected notifier caveat in evidence quote: %q", recs[0].Evidence[0].Quote)
	}
	if recs[2].DedupeKey != "breach|healthco medical group|2024-03" {
		t.Fatalf("unexpected dedupe key: %q", recs[2].DedupeKey)
	}
}
