package nlrb

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestMapStatus(t *testing.T) {
	cases := []struct {
		status, reason, want string
	}{
		{"Open", "", db.StatusAllegation},
		{"Closed", "Settlement Agreement", db.StatusSettled},
		{"Closed", "Board Order - Compliance", db.StatusAdjudicated},
		{"Closed", "Dismissal", db.StatusDismissed},
		{"Closed", "Withdrawal Non-adjusted", db.StatusDismissed},
	}
	for _, tc := range cases {
		if got := MapStatus(tc.status, tc.reason); got != tc.want {
			t.Errorf("MapStatus(%q, %q) = %q, want %q", tc.status, tc.reason, got, tc.want)
		}
	}
}

func TestParseNLRBCSV(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nlrb.csv")
	csvData := `Case Number,Case Name,Case Type,Date Filed,Date Closed,Status,Reason Closed,Charged Party,Allegations
19-CA-310001,Acme Roasters Inc.,CA,01/15/2025,06/20/2025,Closed,Settlement Agreement,Acme Roasters Inc.,8(a)(3) Discharge
19-RC-310002,Acme Election,RC,02/01/2025,,Open,,Acme Roasters Inc.,
19-CA-310003,Beta Logistics LLC,CA,03/10/2025,,Open,,Beta Logistics LLC,8(a)(1) Coercive Rules
`
	if err := os.WriteFile(path, []byte(csvData), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New(nil, nil)
	var out []sources.IncidentRecord
	for rec, err := range s.Parse(context.Background(), sources.RawBatch{
		Files: []sources.RawFile{{Tag: "nlrb-cases", Path: path}},
	}) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, rec.(sources.IncidentRecord))
	}
	if len(out) != 2 {
		t.Fatalf("got %d CA cases, want 2 (RC petition skipped)", len(out))
	}
	if out[0].Status != db.StatusSettled || out[0].Issues[0] != "labor.union_busting" {
		t.Errorf("first case status/issue = %q/%v", out[0].Status, out[0].Issues)
	}
	if out[1].Status != db.StatusAllegation {
		t.Errorf("second case status = %q, want allegation", out[1].Status)
	}
}
