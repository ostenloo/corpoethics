package lda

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

func TestLDA203InHouseOnlyAndSkipsOutsideFirms(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "ld203.json")
	payload := `{
		"results": [
			{
				"filing_uuid": "u1",
				"filing_year": 2023,
				"registrant": {"id": 10, "name": "Microsoft Corporation", "description": "Software company"},
				"client": {"id": 10, "name": "Microsoft Corporation"},
				"contribution_items": [
					{"contribution_type": "feca", "amount": "5000.00", "date": "2023-05-01"},
					{"contribution_type": "feca", "amount": "2500.00", "date": "2023-06-01"}
				]
			},
			{
				"filing_uuid": "u2",
				"filing_year": 2024,
				"registrant": {"id": 10, "name": "Microsoft Corporation", "description": "Software company"},
				"client": {"id": 10, "name": "Microsoft Corporation"},
				"contribution_items": [
					{"contribution_type": "feca", "amount": "3000.00", "date": "2024-02-01"}
				]
			},
			{
				"filing_uuid": "u3",
				"filing_year": 2024,
				"registrant": {"id": 20, "name": "Akin Gump Strauss Hauer & Feld LLP", "description": "Law and lobbying firm"},
				"client": {"id": 10, "name": "Microsoft Corporation"},
				"contribution_items": [
					{"contribution_type": "feca", "amount": "50000.00", "date": "2024-03-01"}
				]
			},
			{
				"filing_uuid": "u4",
				"filing_year": 2024,
				"registrant": {"id": 30, "name": "Capitol Government Relations LLC", "description": "Government relations"},
				"contribution_items": [
					{"contribution_type": "feca", "amount": "20000.00", "date": "2024-04-01"}
				]
			}
		]
	}`
	if err := os.WriteFile(p, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}

	src := &Source203{
		Base: &sources.Base{},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	batch := sources.RawBatch{
		Files: []sources.RawFile{{Tag: "ld203-page", Path: p}},
	}

	var recs []sources.PoliticalRecord
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		recs = append(recs, rec.(sources.PoliticalRecord))
	}

	if len(recs) != 1 {
		t.Fatalf("expected 1 in-house registrant record (outside firms skipped), got %d: %+v", len(recs), recs)
	}
	r := recs[0]
	if r.Channel != db.ChannelLobbyistContrib || r.Cycle != 2024 || r.AmountUSD != 10500 {
		t.Fatalf("unexpected record: %+v", r)
	}
	if r.Entity.CreateIfMissing || r.Entity.AllowFuzzy {
		t.Fatalf("lda203 must be lookup-only")
	}
}
