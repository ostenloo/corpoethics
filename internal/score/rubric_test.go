package score_test

import (
	"math"
	"testing"
	"time"

	"github.com/ostenloo/corpoethics/internal/score"
)

func load(t *testing.T) *score.Config {
	t.Helper()
	c, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatalf("load scoring config: %v", err)
	}
	return c
}

func usd(v float64) *float64 { return &v }
func count(v int) *int       { return &v }

func TestSeverityRubric(t *testing.T) {
	c := load(t)
	cases := []struct {
		name  string
		facts score.Facts
		want  int
	}{
		// Level 5: any of deaths, criminal conviction, >= $100M, forced/child labor, >= 1M affected.
		{"a death outranks a small penalty", score.Facts{Deaths: 1, PenaltyUSD: usd(5000)}, 5},
		{"guilty plea", score.Facts{CriminalConviction: true}, 5},
		{"penalty at 100M", score.Facts{PenaltyUSD: usd(100e6)}, 5},
		{"child labor finding", score.Facts{ForcedOrChildLabor: true}, 5},
		{"a million affected", score.Facts{AffectedCount: count(1_000_000)}, 5},
		// Level 4.
		{"penalty 10M", score.Facts{PenaltyUSD: usd(10e6)}, 4},
		{"penalty just under 100M", score.Facts{PenaltyUSD: usd(99_999_999)}, 4},
		{"willful OSHA violation", score.Facts{OSHAWillfulOrRepeat: true, PenaltyUSD: usd(12000)}, 4},
		{"serious injuries", score.Facts{SeriousInjuries: 3}, 4},
		{"500k affected", score.Facts{AffectedCount: count(500_000)}, 4},
		// Level 3.
		{"penalty 1M", score.Facts{PenaltyUSD: usd(1e6)}, 3},
		{"OSHA serious at 50k", score.Facts{OSHASerious: true, PenaltyUSD: usd(50_000)}, 3},
		{"50k affected", score.Facts{AffectedCount: count(50_000)}, 3},
		// Level 2.
		{"penalty 100k", score.Facts{PenaltyUSD: usd(100_000)}, 2},
		{"penalty just under 1M", score.Facts{PenaltyUSD: usd(999_999)}, 2},
		// Level 1 fallback.
		{"small penalty", score.Facts{PenaltyUSD: usd(2500)}, 1},
		{"no measurable penalty", score.Facts{}, 1},
		{"OSHA serious below the penalty floor", score.Facts{OSHASerious: true, PenaltyUSD: usd(10_000)}, 1},
	}
	for _, tc := range cases {
		got, basis := c.Severity(tc.facts)
		if got != tc.want {
			t.Errorf("%s: severity = %d (%s), want %d", tc.name, got, basis, tc.want)
		}
		if basis == "" {
			t.Errorf("%s: severity_basis is empty", tc.name)
		}
	}
}

func TestSeverityTakesTheHighestMatchingRule(t *testing.T) {
	c := load(t)
	// A $200k penalty alone is level 2, but a death makes the same record level 5.
	lvl, _ := c.Severity(score.Facts{PenaltyUSD: usd(200_000)})
	if lvl != 2 {
		t.Fatalf("penalty-only severity = %d, want 2", lvl)
	}
	lvl, basis := c.Severity(score.Facts{PenaltyUSD: usd(200_000), Deaths: 2})
	if lvl != 5 {
		t.Errorf("with deaths, severity = %d (%s), want 5", lvl, basis)
	}
}

func TestSeverityPointsMatchSpec(t *testing.T) {
	c := load(t)
	want := map[int]float64{1: 1, 2: 3, 3: 9, 4: 27, 5: 81}
	for level, pts := range want {
		if got := c.SeverityPoints[level]; got != pts {
			t.Errorf("severity %d points = %v, want %v", level, got, pts)
		}
	}
}

func TestStatusMultipliers(t *testing.T) {
	c := load(t)
	want := map[string]float64{
		"adjudicated": 1.0, "admitted": 1.0, "settled": 0.8,
		"charged": 0.6, "allegation": 0.3, "dismissed": 0, "overturned": 0,
	}
	for status, m := range want {
		if got := c.StatusMultiplier(status); got != m {
			t.Errorf("status %q multiplier = %v, want %v", status, got, m)
		}
	}
	// An unrecognised status must never beat an allegation.
	if c.StatusMultiplier("something_new") > c.StatusMultiplier("allegation") {
		t.Error("unknown status scores above an allegation")
	}
}

func TestRecencyHalvesEveryHalfLife(t *testing.T) {
	c := load(t)
	asOf := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	year := func(y int) time.Time { return time.Date(y, 12, 7, 0, 0, 0, 0, time.UTC) }

	if got := c.Recency(asOf, asOf); math.Abs(got-1) > 1e-9 {
		t.Errorf("recency today = %v, want 1", got)
	}
	if got := c.Recency(year(2021), asOf); math.Abs(got-0.5) > 0.01 {
		t.Errorf("recency after one half-life = %v, want 0.5", got)
	}
	if got := c.Recency(year(2016), asOf); math.Abs(got-0.25) > 0.01 {
		t.Errorf("recency after two half-lives = %v, want 0.25", got)
	}
	// A future announcement date is a data error, not a bonus.
	if got := c.Recency(year(2030), asOf); got != 1 {
		t.Errorf("recency for a future date = %v, want 1", got)
	}
}

func TestPointsCombineRubricStatusAndAge(t *testing.T) {
	c := load(t)
	asOf := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	// A settled severity-4 incident from five years ago: 27 * 0.8 * 0.5 = 10.8.
	got := c.Points(4, "settled", time.Date(2021, 12, 7, 0, 0, 0, 0, time.UTC), asOf)
	if math.Abs(got-10.8) > 0.1 {
		t.Errorf("points = %v, want 10.8", got)
	}
	// A dismissed incident contributes nothing, whatever its severity.
	if got := c.Points(5, "dismissed", asOf, asOf); got != 0 {
		t.Errorf("dismissed points = %v, want 0", got)
	}
}

func TestRollupWeights(t *testing.T) {
	c := load(t)
	acquired := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	after := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)
	before := time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC)

	if w := c.RollupWeight("respondent", after, &acquired); w != 1 {
		t.Errorf("controlled subsidiary weight = %v, want 1", w)
	}
	if w := c.RollupWeight("franchisee", after, &acquired); w != 0.25 {
		t.Errorf("franchisee weight = %v, want 0.25", w)
	}
	if w := c.RollupWeight("respondent", before, &acquired); w != 0.25 {
		t.Errorf("pre-acquisition weight = %v, want 0.25", w)
	}
	// Both discounts apply: the largest single discount, not the product.
	if w := c.RollupWeight("franchisee", before, &acquired); w != 0.25 {
		t.Errorf("franchisee + pre-acquisition weight = %v, want 0.25", w)
	}
	if w := c.RollupWeight("respondent", before, nil); w != 1 {
		t.Errorf("unknown acquisition date weight = %v, want 1", w)
	}
}

func TestSizeNormalizationUsesSquareRoot(t *testing.T) {
	c := load(t)
	// $100B revenue -> sqrt(100) = 10.
	div, known := c.SizeDivisor(usd(100e9), nil)
	if !known || math.Abs(div-10) > 1e-9 {
		t.Errorf("divisor for $100B = %v (known=%v), want 10", div, known)
	}
	// A small company is never flattered by a divisor below 1.
	div, known = c.SizeDivisor(usd(100e6), nil)
	if !known || div != 1 {
		t.Errorf("divisor for $0.1B = %v, want 1", div)
	}
	// Employees stand in for missing revenue: 250,000 / 10,000 = 25 -> sqrt = 5.
	div, known = c.SizeDivisor(nil, count(250_000))
	if !known || math.Abs(div-5) > 1e-9 {
		t.Errorf("divisor for 250k employees = %v, want 5", div)
	}
	// Neither known: factor 1, and the caller must flag size_unknown.
	div, known = c.SizeDivisor(nil, nil)
	if known || div != 1 {
		t.Errorf("divisor with no size = %v (known=%v), want 1 and unknown", div, known)
	}
}
