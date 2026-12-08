package score_test

import (
	"testing"

	"github.com/ostenloo/corpoethics/internal/score"
)

func TestMapRatingTo100(t *testing.T) {
	// KnowTheChain: 0–100, higher is better.
	got, ok := score.MapRatingTo100(72, 0, 100, true)
	if !ok || got != 72 {
		t.Errorf("higher-is-better 72/100 = %.0f (ok=%v), want 72", got, ok)
	}
	// Inverted 1–5 risk scale: lower is better.
	got, ok = score.MapRatingTo100(1, 1, 5, false)
	if !ok || got != 100 {
		t.Errorf("lower-is-better 1 on [1,5] = %.0f (ok=%v), want 100", got, ok)
	}
	got, ok = score.MapRatingTo100(4, 1, 5, false)
	if !ok || got != 25 {
		t.Errorf("lower-is-better 4 on [1,5] = %.0f (ok=%v), want 25", got, ok)
	}
	// Out-of-range clamps cleanly.
	got, ok = score.MapRatingTo100(120, 0, 100, true)
	if !ok || got != 100 {
		t.Errorf("clamped high = %.0f, want 100", got)
	}
	// Invalid scale rejected.
	if _, ok := score.MapRatingTo100(50, 100, 100, true); ok {
		t.Error("zero-width scale should return ok=false")
	}
}

func TestNormalizeMetricPerBillionRevenue(t *testing.T) {
	sn := score.SizeNorm{EmployeesPerBillion: 10000, MinDivisor: 1}
	rev := 10e9 // $10B
	got := score.NormalizeMetric(500_000, &rev, nil, sn)
	if got != 50_000 {
		t.Errorf("500k tonnes / $10B = %v, want 50000", got)
	}
	// Fallback to employees when revenue unknown.
	emp := 20000 // ~ $2B equivalent
	got = score.NormalizeMetric(100_000, nil, &emp, sn)
	if got != 50_000 {
		t.Errorf("100k tonnes / 20k employees = %v, want 50000", got)
	}
}

func TestBlendScoreWeights(t *testing.T) {
	cfg, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Blend.IncidentWeight != 0.6 || cfg.Blend.RatingWeight != 0.4 {
		t.Fatalf("unexpected blend weights: %+v", cfg.Blend)
	}
	inc, rat := 50.0, 100.0
	got := cfg.BlendScore(&inc, &rat)
	if got == nil || *got != 70 {
		t.Errorf("0.6*50 + 0.4*100 = %v, want 70", got)
	}
	// Rating alone when no incident score exists.
	got = cfg.BlendScore(nil, &rat)
	if got == nil || *got != 100 {
		t.Errorf("rating alone = %v, want 100", got)
	}
	// Neither -> nil.
	if got := cfg.BlendScore(nil, nil); got != nil {
		t.Errorf("nil+nil = %v, want nil", *got)
	}
}
