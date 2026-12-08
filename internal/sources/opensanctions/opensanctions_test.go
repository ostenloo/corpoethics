package opensanctions

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestParseSanctionsCSVFiltersCompaniesAndExtractsLEI(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "targets.simple.csv")
	csvData := `"id","schema","name","aliases","birth_date","countries","addresses","identifiers","sanctions","phones","emails","program_ids","dataset","first_seen","last_seen","last_change"
"NK-1","Vessel","Abrau","","","ru","","IMO9422964","2026-07-24;vessel sanction","","","","eu_fsf","2026-07-24","2026-12-08","2026-12-08"
"NK-2","Person","Jane Doe","","1970-01-01","ru","","","2025-01-10;individual","","","","us_ofac_sdn","2025-01-10","2026-12-08","2026-12-08"
"NK-3","Company","Acme Defense Holdings Ltd","ACME DEF","","ru;cy","","5493001KJTIIGC8Y1R12;REG123","2024-05-01;OFAC SDN Executive Order 14024","","","","us_ofac_sdn;eu_fsf","2024-05-01","2026-12-08","2026-12-08"
`
	if err := os.WriteFile(path, []byte(csvData), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New(nil, nil)
	var out []sources.IncidentRecord
	for rec, err := range s.Parse(context.Background(), sources.RawBatch{
		Files: []sources.RawFile{{Tag: "sanctions-targets", Path: path}},
	}) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, rec.(sources.IncidentRecord))
	}
	if len(out) != 1 {
		t.Fatalf("got %d records, want 1 corporate entity", len(out))
	}
	got := out[0]
	if got.Issues[0] != "hr.conflict_sanctions" || got.Status != db.StatusAdjudicated {
		t.Errorf("issue/status = %v/%s", got.Issues, got.Status)
	}
	if !got.Facts.SanctionsListing {
		t.Error("expected SanctionsListing = true")
	}
	if got.Parties[0].Country != "RU" {
		t.Errorf("country = %q, want RU", got.Parties[0].Country)
	}
	if got.Parties[0].Keys[db.SchemeLEI] != "5493001KJTIIGC8Y1R12" {
		t.Errorf("LEI = %q, want 5493001KJTIIGC8Y1R12", got.Parties[0].Keys[db.SchemeLEI])
	}
}
