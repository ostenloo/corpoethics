package cpsc

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestParseUnits(t *testing.T) {
	cases := map[string]int{
		"About 14,000":                  14000,
		"About 1.2 million (in the US)": 1200000,
		"500":                           500,
		"About 2.5 thousand":            2500,
		"unknown":                       0,
	}
	for in, want := range cases {
		if got := ParseUnits(in); got != want {
			t.Errorf("ParseUnits(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestParseCPSCJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "recalls.json")
	sample := `[
		{
			"RecallID": 11080,
			"RecallNumber": "27116",
			"RecallDate": "2026-12-03T00:00:00",
			"Title": "Fantasia Trading Recalls AnkerWork Speakers Due to Fire Hazard",
			"Description": "Lithium-ion battery can overheat.",
			"URL": "https://cpsc.gov/Recalls/2027/Fantasia-Trading",
			"Manufacturers": [],
			"Importers": [],
			"Distributors": [],
			"Products": [{"Name": "AnkerWork S500", "NumberOfUnits": "About 14,000"}],
			"Injuries": [{"Name": "No injuries have been reported."}],
			"Hazards": [{"Name": "Battery can overheat, posing fire hazard."}]
		},
		{
			"RecallID": 11081,
			"RecallNumber": "27117",
			"RecallDate": "2026-11-15T00:00:00",
			"Title": "Acme Toys Recalls Magnetic Balls",
			"Description": "Small magnets.",
			"URL": "https://cpsc.gov/Recalls/2027/Acme",
			"Manufacturers": [{"Name": "Acme Toys Inc."}],
			"Products": [{"Name": "MagBall", "NumberOfUnits": "About 150,000"}],
			"Injuries": [{"Name": "Two reports of serious burn injuries."}],
			"Hazards": [{"Name": "Ingestion hazard."}]
		}
	]`
	if err := os.WriteFile(path, []byte(sample), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New(nil, nil)
	var out []sources.IncidentRecord
	for rec, err := range s.Parse(context.Background(), sources.RawBatch{
		Files: []sources.RawFile{{Tag: "recalls-2026", Path: path}},
	}) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, rec.(sources.IncidentRecord))
	}
	if len(out) != 2 {
		t.Fatalf("got %d recalls, want 2", len(out))
	}
	if out[0].Parties[0].RawName != "Fantasia Trading" {
		t.Errorf("fallback party = %q, want Fantasia Trading", out[0].Parties[0].RawName)
	}
	if out[0].Facts.AffectedCount == nil || *out[0].Facts.AffectedCount != 14000 {
		t.Errorf("units = %v, want 14000", out[0].Facts.AffectedCount)
	}
	if out[0].Facts.Deaths != 0 || out[0].Facts.SeriousInjuries != 0 {
		t.Errorf("no-injury recall flagged injuries: %+v", out[0].Facts)
	}
	if out[1].Status != db.StatusSettled || out[1].Facts.SeriousInjuries != 1 {
		t.Errorf("second recall status/injuries = %q/%d", out[1].Status, out[1].Facts.SeriousInjuries)
	}
}
