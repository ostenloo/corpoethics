package report

import (
	"testing"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/seed"
)

func TestHasEvidenceDistinguishesAbsenceFromRecords(t *testing.T) {
	score100 := 100.0
	if HasEvidence(db.IssueScore{IssueCode: "labor.wage_theft", Coverage: db.CoverageGood, DisplayScore: &score100, IncidentCount: 0, Basis: db.BasisIncidents}) {
		t.Fatalf("0 incidents and no metric must NOT count as evidence")
	}
	if !HasEvidence(db.IssueScore{IssueCode: "labor.wage_theft", Coverage: db.CoverageGood, DisplayScore: &score100, IncidentCount: 1, Basis: db.BasisIncidents}) {
		t.Fatalf("1 incident must count as evidence")
	}
	if !HasEvidence(db.IssueScore{IssueCode: "gov.tax_avoidance", Coverage: db.CoverageGood, DisplayScore: &score100, IncidentCount: 0, Basis: db.BasisMetric}) {
		t.Fatalf("metric basis must count as evidence")
	}
}

func TestV7MirrorReportHidesOverallBelowTwoMatchedAndShowsNoRecords(t *testing.T) {
	p1 := uuid.New()
	p2 := uuid.New()
	val40 := 40.0

	in := ComputeInput{
		ProfileID:    uuid.New(),
		Mode:         "values",
		IssueWeights: map[string]float64{"labor.wage_theft": 1.0},
		IssueLabels:  map[string]string{"labor.wage_theft": "Wage theft"},
		Products: []ProductInput{
			{
				ItemID:        "item-1",
				Label:         "Brand A",
				Usage:         "daily",
				Owner:         CompanyInput{EntityID: p1, Name: "Parent A", ValuesScore: &val40},
				IssueScores:   map[string]float64{"labor.wage_theft": 40},
				IssueIncCount: map[string]int{"labor.wage_theft": 3},
			},
			{
				ItemID:        "item-2",
				Label:         "Brand B",
				Usage:         "daily",
				Owner:         CompanyInput{EntityID: p2, Name: "Parent B", ValuesScore: nil}, // no records found
				IssueScores:   map[string]float64{},
				IssueIncCount: map[string]int{},
			},
		},
		V7: V7Input{
			QuizVersion: 4,
			IssueCopy: map[string]seed.QuizIssueCopy{
				"labor.wage_theft": {IssueCode: "labor.wage_theft", Label: "Wage theft", Plain: "Not paying workers."},
			},
		},
	}

	payload := Compute(in)

	// Spec v7 §6.1: fewer than 2 matched products -> overall Values match is hidden (nil).
	if payload.ByBalance["0"].Overall.Values != nil {
		t.Fatalf("expected overall Values to be nil with only 1 matched product, got %v", *payload.ByBalance["0"].Overall.Values)
	}
	if payload.Mirror == nil {
		t.Fatalf("expected Mirror sections to be populated")
	}
	if payload.Mirror.ValuesBase.MatchedProducts != 1 || payload.Mirror.ValuesBase.TotalProducts != 2 {
		t.Fatalf("unexpected ValuesBase: %+v", payload.Mirror.ValuesBase)
	}
	if len(payload.Mirror.NoRecordsParents) != 1 || payload.Mirror.NoRecordsParents[0].Name != "Parent B" {
		t.Fatalf("expected Parent B in NoRecordsParents, got %+v", payload.Mirror.NoRecordsParents)
	}
	if len(payload.Mirror.OnRecord) != 1 || payload.Mirror.OnRecord[0].ParentName != "Parent A" {
		t.Fatalf("expected Parent A in OnRecord, got %+v", payload.Mirror.OnRecord)
	}
	if len(payload.Mirror.Gaps) != 1 {
		t.Fatalf("expected 1 gap sentence, got %v", payload.Mirror.Gaps)
	}
}
