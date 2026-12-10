package wikirate

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestParseBCorpCertificationStatus(t *testing.T) {
	b := savedBundle{
		Spec: bcorpSpecs[0],
		Answers: []apiAnswer{
			{ID: 1, CompanyID: 10, Company: "Patagonia, Inc.", MetricID: 13660491, Year: 2021, Value: "Certified"},
			{ID: 2, CompanyID: 10, Company: "Patagonia, Inc.", MetricID: 13660491, Year: 2022, Value: "Certified"},
			{ID: 3, CompanyID: 20, Company: "Old Cert Co", MetricID: 13660491, Year: 2022, Value: "De-certified"},
			{ID: 4, CompanyID: 30, Company: "Unknown Co", MetricID: 13660491, Year: 2022, Value: "Unknown"},
		},
		Companies: map[int]apiCompany{
			10: {ID: 10, Name: "Patagonia, Inc."},
		},
	}
	c10 := b.Companies[10]
	c10.Identifiers.Wikidata = "Q959656"
	b.Companies[10] = c10

	raw, _ := json.Marshal(b)
	path := filepath.Join(t.TempDir(), "bcorp.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	s := &Source{Base: &sources.Base{RunID: 1}, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), name: "bcorp", specs: bcorpSpecs}
	batch := sources.RawBatch{RunID: 1, Files: []sources.RawFile{{ID: 1, Path: path, Tag: "wikirate:b_corp_certified"}}}

	var recs []sources.RatingRecord
	for rec, err := range s.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, rec.(sources.RatingRecord))
	}
	if len(recs) != 2 {
		t.Fatalf("got %d records, want 2 (latest Certified + De-certified, Unknown skipped): %+v", len(recs), recs)
	}
	if recs[0].Basis != db.RatingBasisCertification || recs[0].Entity.QID != "Q959656" || *recs[0].Value != 1 || *recs[0].Year != 2022 {
		t.Errorf("recs[0] = %+v", recs[0])
	}
	if recs[0].IssueCode != nil {
		t.Errorf("bcorp certification must not attach to a harm issue code: %v", *recs[0].IssueCode)
	}
	if recs[1].Basis != db.RatingBasisCertification || *recs[1].Value != 0 {
		t.Errorf("recs[1] = %+v, want De-certified -> 0", recs[1])
	}
}

func TestParseWikirateBenchmarkRatings(t *testing.T) {
	v := 7.12
	b := savedBundle{
		Spec: benchmarkSpecs[0], // Fashion Transparency Index 0-10 -> hr.supply_chain_abuse
		Answers: []apiAnswer{
			{ID: 100, CompanyID: 5590, Company: "H&M", MetricID: 15519369, Year: 2025, Value: "7.12", ValueNumeric: &v},
		},
	}
	recs := parseBundle(b)
	if len(recs) != 1 {
		t.Fatalf("got %d recs, want 1", len(recs))
	}
	r := recs[0]
	if r.Basis != db.RatingBasisRating || r.IssueCode == nil || *r.IssueCode != "hr.supply_chain_abuse" {
		t.Errorf("unexpected rating: %+v", r)
	}
	if *r.ScaleMin != 0 || *r.ScaleMax != 10 || *r.Value != 7.12 {
		t.Errorf("unexpected scale/value: %+v", r)
	}
}
