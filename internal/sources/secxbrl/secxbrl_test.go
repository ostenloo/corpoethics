package secxbrl

import (
	"archive/zip"
	"context"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestSECXBRLTaxRateComputationAndEdgeCases(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "companyfacts.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)

	addJSON := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Normal positive pretax company: tax=150+200+250=600, pretax=1000+1000+1000=3000 => 0.20
	addJSON("CIK0000320193.json", `{
		"cik": 320193,
		"entityName": "Apple Inc.",
		"facts": {"us-gaap": {
			"IncomeTaxesPaidNet": {"units": {"USD": [
				{"start":"2021-10-01","end":"2022-09-24","val":150,"fy":2022,"fp":"FY","form":"10-K","filed":"2022-10-28"},
				{"start":"2022-09-25","end":"2023-09-30","val":200,"fy":2023,"fp":"FY","form":"10-K","filed":"2023-11-03"},
				{"start":"2023-10-01","end":"2024-09-28","val":250,"fy":2024,"fp":"FY","form":"10-K","filed":"2024-11-01"}
			]}},
			"IncomeLossFromContinuingOperationsBeforeIncomeTaxesExtraordinaryItemsNoncontrollingInterest": {"units": {"USD": [
				{"start":"2021-10-01","end":"2022-09-24","val":1000,"fy":2022,"fp":"FY","form":"10-K","filed":"2022-10-28"},
				{"start":"2022-09-25","end":"2023-09-30","val":1000,"fy":2023,"fp":"FY","form":"10-K","filed":"2023-11-03"},
				{"start":"2023-10-01","end":"2024-09-28","val":1000,"fy":2024,"fp":"FY","form":"10-K","filed":"2024-11-01"}
			]}}
		}}
	}`)

	// 2. Negative 3-year pretax income -> must be skipped
	addJSON("CIK0000000002.json", `{
		"cik": 2,
		"entityName": "Loss Corp",
		"facts": {"us-gaap": {
			"IncomeTaxesPaidNet": {"units": {"USD": [
				{"start":"2022-01-01","end":"2022-12-31","val":10,"fy":2022,"fp":"FY","form":"10-K","filed":"2023-02-01"},
				{"start":"2023-01-01","end":"2023-12-31","val":10,"fy":2023,"fp":"FY","form":"10-K","filed":"2024-02-01"},
				{"start":"2024-01-01","end":"2024-12-31","val":10,"fy":2024,"fp":"FY","form":"10-K","filed":"2025-02-01"}
			]}},
			"IncomeLossFromContinuingOperationsBeforeIncomeTaxesExtraordinaryItemsNoncontrollingInterest": {"units": {"USD": [
				{"start":"2022-01-01","end":"2022-12-31","val":-500,"fy":2022,"fp":"FY","form":"10-K","filed":"2023-02-01"},
				{"start":"2023-01-01","end":"2023-12-31","val":-200,"fy":2023,"fp":"FY","form":"10-K","filed":"2024-02-01"},
				{"start":"2024-01-01","end":"2024-12-31","val":100,"fy":2024,"fp":"FY","form":"10-K","filed":"2025-02-01"}
			]}}
		}}
	}`)

	// 3. Out-of-range rate (tax=500, pretax=100 => 5.0) -> clamped to 1.0
	addJSON("CIK0000000003.json", `{
		"cik": 3,
		"entityName": "High Tax Corp",
		"facts": {"us-gaap": {
			"IncomeTaxesPaidNet": {"units": {"USD": [
				{"start":"2022-01-01","end":"2022-12-31","val":200,"fy":2022,"fp":"FY","form":"10-K","filed":"2023-02-01"},
				{"start":"2023-01-01","end":"2023-12-31","val":200,"fy":2023,"fp":"FY","form":"10-K","filed":"2024-02-01"},
				{"start":"2024-01-01","end":"2024-12-31","val":100,"fy":2024,"fp":"FY","form":"10-K","filed":"2025-02-01"}
			]}},
			"IncomeLossFromContinuingOperationsBeforeIncomeTaxesMinorityInterestAndIncomeLossFromEquityMethodInvestments": {"units": {"USD": [
				{"start":"2022-01-01","end":"2022-12-31","val":30,"fy":2022,"fp":"FY","form":"10-K","filed":"2023-02-01"},
				{"start":"2023-01-01","end":"2023-12-31","val":30,"fy":2023,"fp":"FY","form":"10-K","filed":"2024-02-01"},
				{"start":"2024-01-01","end":"2024-12-31","val":40,"fy":2024,"fp":"FY","form":"10-K","filed":"2025-02-01"}
			]}}
		}}
	}`)

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	src := &Source{
		Base: &sources.Base{},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	batch := sources.RawBatch{
		Files: []sources.RawFile{{Tag: "companyfacts", Path: zipPath}},
	}

	got := map[string]sources.RatingRecord{}
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		rr := rec.(sources.RatingRecord)
		got[rr.Entity.Value] = rr
	}

	if len(got) != 2 {
		t.Fatalf("expected 2 records (Loss Corp skipped), got %d", len(got))
	}

	apple := got["0000320193"]
	if apple.Metric != "cash_effective_tax_rate" || !apple.HigherIsBetter || apple.Basis != db.RatingBasisMetric {
		t.Fatalf("unexpected apple metadata: %+v", apple)
	}
	if apple.Value == nil || math.Abs(*apple.Value-0.20) > 1e-9 {
		t.Fatalf("expected apple rate 0.20, got %v", apple.Value)
	}
	if apple.NormalizedValue == nil || math.Abs(*apple.NormalizedValue-0.20) > 1e-9 {
		t.Fatalf("expected apple normalized rate 0.20 (no revenue division), got %v", apple.NormalizedValue)
	}

	clamped := got["0000000003"]
	if clamped.Value == nil || *clamped.Value != 1.0 {
		t.Fatalf("expected clamped rate 1.0, got %v", clamped.Value)
	}
}
