package opensanctions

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

func TestOpenSanctionsForcedLaborWROAndFinding(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "forced_labor.csv")
	csvBody := `id,schema,name,countries,identifiers,sanctions,dataset,first_seen,last_seen
cbp-1,Company,Acme Garments Ltd.,cn,,Withhold Release Order (WRO) - 2023-06-15,us_cbp_forced_labor,2023-06-15,2024-01-01
cbp-2,Company,Beta Palm Oil Corp.,my,,CBP Finding - 2022-01-28,us_cbp_forced_labor,2022-01-28,2024-01-01
`
	if err := os.WriteFile(p, []byte(csvBody), 0o644); err != nil {
		t.Fatal(err)
	}

	src := &Source{
		Base: &sources.Base{},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	batch := sources.RawBatch{
		Files: []sources.RawFile{{Tag: "dataset:us_cbp_forced_labor", Path: p}},
	}

	var recs []sources.IncidentRecord
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}

	if len(recs) != 2 {
		t.Fatalf("expected 2 forced labor incidents, got %d", len(recs))
	}
	// WRO -> charged, ForcedOrChildLabor=true, labor.forced_child_labor
	if recs[0].Status != db.StatusCharged || !recs[0].Facts.ForcedOrChildLabor || recs[0].Issues[0] != "labor.forced_child_labor" {
		t.Fatalf("unexpected WRO record: %+v", recs[0])
	}
	// Finding -> adjudicated, ForcedOrChildLabor=true
	if recs[1].Status != db.StatusAdjudicated || !recs[1].Facts.ForcedOrChildLabor || recs[1].Issues[0] != "labor.forced_child_labor" {
		t.Fatalf("unexpected Finding record: %+v", recs[1])
	}
}
