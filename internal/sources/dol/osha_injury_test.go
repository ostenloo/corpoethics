package dol

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestOSHAParseWithAccidentInjuryAndPartialViolations(t *testing.T) {
	dir := t.TempDir()
	inspPath := filepath.Join(dir, "insp.json")
	violPath := filepath.Join(dir, "viol.json")
	injPath := filepath.Join(dir, "inj.json")

	// Two inspections: 1001 has a violation + fatality + hospitalized injury; 1002 has no violations yet.
	inspJSON := `{"data":[
		{"activity_nr":"1001","estab_name":"Acme Steel Co","site_state":"PA","naics_code":"331110","open_date":"2024-03-01","close_case_date":"2024-06-15"},
		{"activity_nr":"1002","estab_name":"No Viol Corp","site_state":"OH","naics_code":"331110","open_date":"2024-04-01"}
	]}`
	violJSON := `{"data":[
		{"activity_nr":"1001","citation_id":"01001A","viol_type":"S","issuance_date":"2024-04-10","current_penalty":"15000","nr_instances":"1"}
	]}`
	injJSON := `{"data":[
		{"rel_insp_nr":"1001","degree_of_inj":"1","event_date":"2024-02-28"},
		{"rel_insp_nr":"1001","degree_of_inj":"2","event_date":"2024-02-28"},
		{"rel_insp_nr":"1001","degree_of_inj":"2","event_date":"2024-02-28"},
		{"rel_insp_nr":"1002","degree_of_inj":"1","event_date":"2024-03-20"}
	]}`

	for p, body := range map[string]string{inspPath: inspJSON, violPath: violJSON, injPath: injJSON} {
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	o := NewOSHA(&sources.Base{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	batch := sources.RawBatch{
		Files: []sources.RawFile{
			{ID: 1, Tag: "inspections", Path: inspPath},
			{ID: 2, Tag: "violations", Path: violPath},
			{ID: 3, Tag: "injuries", Path: injPath},
		},
	}

	var recs []sources.IncidentRecord
	for rec, err := range o.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("unexpected parse error: %v", err)
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}

	// Constraint: inspection 1002 has no violations seen yet, so it emits nothing.
	if len(recs) != 1 {
		t.Fatalf("expected 1 incident, got %d", len(recs))
	}
	inc := recs[0]
	if inc.ID != "1001" {
		t.Fatalf("expected activity 1001, got %s", inc.ID)
	}
	if inc.Facts.Deaths != 1 {
		t.Fatalf("expected Deaths=1 from accident_injury, got %d", inc.Facts.Deaths)
	}
	if inc.Facts.SeriousInjuries != 2 {
		t.Fatalf("expected SeriousInjuries=2 from accident_injury, got %d", inc.Facts.SeriousInjuries)
	}
}
