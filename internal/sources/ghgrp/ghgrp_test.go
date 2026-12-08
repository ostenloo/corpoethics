package ghgrp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestParseParentShares(t *testing.T) {
	got := ParseParentShares("PUGET HOLDINGS LLC (100%)")
	if len(got) != 1 || got[0].Name != "PUGET HOLDINGS LLC" || got[0].Share != 1.0 {
		t.Fatalf("single parent = %+v", got)
	}

	got = ParseParentShares("EXXON MOBIL CORP (60%); CHEVRON CORP (40%)")
	if len(got) != 2 || got[0].Name != "EXXON MOBIL CORP" || got[0].Share != 0.6 ||
		got[1].Name != "CHEVRON CORP" || got[1].Share != 0.4 {
		t.Fatalf("split parents = %+v", got)
	}

	got = ParseParentShares("ALPHA INC; BETA LLC")
	if len(got) != 2 || got[0].Share != 0.5 || got[1].Share != 0.5 {
		t.Fatalf("unweighted split = %+v", got)
	}
}

func TestParseJoinsFacilitiesAndEmissions(t *testing.T) {
	dir := t.TempDir()
	facPath := filepath.Join(dir, "fac.json")
	emPath := filepath.Join(dir, "em.json")

	if err := os.WriteFile(facPath, []byte(`[
		{"facility_id": 1001, "year": 2023, "facility_name": "Plant A", "parent_company": "ACME ENERGY CORP (100%)"},
		{"facility_id": 1002, "year": 2023, "facility_name": "Joint Plant", "parent_company": "ACME ENERGY CORP (50%); BETA POWER (50%)"}
	]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(emPath, []byte(`[
		{"facility_id": 1001, "year": 2023, "co2e_emission": 100000},
		{"facility_id": 1002, "year": 2023, "co2e_emission": 40000}
	]`), 0o600); err != nil {
		t.Fatal(err)
	}

	s := New(nil, nil)
	batch := sources.RawBatch{
		Files: []sources.RawFile{
			{Tag: "facilities-2023-0", Path: facPath},
			{Tag: "emissions-2023-0", Path: emPath},
		},
	}

	got := map[string]sources.RatingRecord{}
	for rec, err := range s.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatal(err)
		}
		rr := rec.(sources.RatingRecord)
		got[rr.Entity.Name] = rr
	}
	if len(got) != 2 {
		t.Fatalf("got %d parent records, want 2: %+v", len(got), got)
	}
	acme := got["ACME ENERGY CORP"]
	if acme.Value == nil || *acme.Value != 120000 {
		t.Errorf("ACME tonnes = %v, want 120000", acme.Value)
	}
	if acme.Basis != db.RatingBasisMetric || acme.IssueCode == nil || *acme.IssueCode != "env.climate" {
		t.Errorf("ACME basis/issue = %q/%v, want metric/env.climate", acme.Basis, acme.IssueCode)
	}
	beta := got["BETA POWER"]
	if beta.Value == nil || *beta.Value != 20000 {
		t.Errorf("BETA tonnes = %v, want 20000", beta.Value)
	}
}
