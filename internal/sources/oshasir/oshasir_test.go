package oshasir

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestParseOSHASIR(t *testing.T) {
	csvData := `"ID","UPA","EventDate","Employer","Address1","Address2","City","State","Zip","Latitude","Longitude","Primary NAICS","Hospitalized","Amputation","Loss of Eye","Inspection","Final Narrative","Nature","NatureTitle","Part of Body","Part of Body Title","Event","EventTitle","Source","SourceTitle","Secondary Source","Secondary Source Title","FederalState"
"2015010015","931176",1/1/2015,"Acme Manufacturing LLC","123 Main St",,"AUSTIN","TEXAS","78701",30.26,-97.74,"339999",1.00,0.00,0.00,"1018519","Employee fractured leg after falling from ladder.","111","Fractures","513","Lower leg(s)","1214","Fall","5721","Ladder","","","1"
"2015010016","930267",5/12/2024,"Widget Corp","456 Oak Ave",,"OHIO CITY","OHIO","45874",40.77,-84.61,"332710",1.00,1.00,0.00,"","Operator lost fingertip in press.","1311","Amputations","4422","Fingertip(s)","6411","Caught in machinery","","","","","1"
`
	tmp := filepath.Join(t.TempDir(), "sir.csv")
	if err := os.WriteFile(tmp, []byte(csvData), 0o600); err != nil {
		t.Fatal(err)
	}
	src := New(&sources.Base{}, nil)
	var recs []sources.IncidentRecord
	for r, err := range src.Parse(context.Background(), sources.RawBatch{
		Files: []sources.RawFile{{Path: tmp}},
	}) {
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		recs = append(recs, r.(sources.IncidentRecord))
	}
	if len(recs) != 2 {
		t.Fatalf("got %d records, want 2", len(recs))
	}
	if recs[0].ID != "osha_sir:2015010015" || recs[0].Status != db.StatusAdmitted || recs[0].Facts.OSHASerious || recs[0].Facts.SeriousInjuries != 1 {
		t.Errorf("unexpected rec[0]: %+v", recs[0])
	}
	if recs[0].Evidence[0].URL != "https://www.osha.gov/ords/imis/establishment.inspection_detail?id=1018519" {
		t.Errorf("unexpected inspection url: %s", recs[0].Evidence[0].URL)
	}
	if !recs[1].Facts.OSHASerious || recs[1].Facts.SeriousInjuries != 2 || recs[1].Evidence[0].URL != portalURL {
		t.Errorf("unexpected rec[1]: serious=%v injuries=%d url=%s", recs[1].Facts.OSHASerious, recs[1].Facts.SeriousInjuries, recs[1].Evidence[0].URL)
	}
}
