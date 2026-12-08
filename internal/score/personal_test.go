package score_test

import (
	"math"
	"testing"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
)

func scoreRow(issue string, display *float64, coverage string) db.IssueScore {
	return db.IssueScore{IssueCode: issue, DisplayScore: display, Coverage: coverage}
}

func TestPersonalScoreIgnoresUncoveredIssues(t *testing.T) {
	c := load(t)
	weights := map[string]float64{
		"labor.wage_theft":      1.0,
		"env.pollution":         0.5,
		"consumer.privacy_data": 1.0, // no v1 source: coverage none
	}
	scores := []db.IssueScore{
		scoreRow("labor.wage_theft", usd(40), db.CoverageGood),
		scoreRow("env.pollution", usd(80), db.CoverageGood),
		scoreRow("consumer.privacy_data", nil, db.CoverageNone),
	}
	p := c.PersonalScore(weights, scores)
	// (1.0*40 + 0.5*80) / 1.5 = 53.33
	if p.Score == nil || math.Abs(*p.Score-53.333) > 0.01 {
		t.Errorf("personal score = %v, want 53.33", p.Score)
	}
	// 1.0 of the 2.5 total weight had no coverage.
	if math.Abs(p.UncoveredWeightShare-0.4) > 1e-9 {
		t.Errorf("uncovered weight share = %v, want 0.4", p.UncoveredWeightShare)
	}
	if len(p.ByIssue) != 3 {
		t.Errorf("by_issue has %d entries, want 3 (uncovered issues are still reported)", len(p.ByIssue))
	}
}

func TestPersonalScoreIsNilWhenNothingIsCovered(t *testing.T) {
	c := load(t)
	p := c.PersonalScore(
		map[string]float64{"animals.welfare": 1},
		[]db.IssueScore{scoreRow("animals.welfare", nil, db.CoverageNone)},
	)
	if p.Score != nil {
		t.Errorf("personal score = %v, want nil: no data is not a clean score", *p.Score)
	}
	if p.UncoveredWeightShare != 1 {
		t.Errorf("uncovered weight share = %v, want 1", p.UncoveredWeightShare)
	}
}

func TestDealbreakers(t *testing.T) {
	c := load(t)
	incidents := []db.Incident{
		{Severity: 4, Status: db.StatusSettled, Issues: []string{"labor.wage_theft"}},
		{Severity: 5, Status: db.StatusAllegation, Issues: []string{"env.pollution"}},  // not established
		{Severity: 3, Status: db.StatusAdjudicated, Issues: []string{"env.pollution"}}, // below threshold
		{Severity: 5, Status: db.StatusDismissed, Issues: []string{"gov.antitrust"}},   // dismissed
	}
	hits := c.DealbreakerHits([]string{"labor.wage_theft", "env.pollution", "gov.antitrust"}, incidents)
	if len(hits) != 1 || hits[0] != "labor.wage_theft" {
		t.Errorf("dealbreaker hits = %v, want [labor.wage_theft]", hits)
	}
	if hits := c.DealbreakerHits(nil, incidents); hits != nil {
		t.Errorf("with no dealbreakers set, hits = %v, want none", hits)
	}
}

func TestUsageWeights(t *testing.T) {
	c := load(t)
	daily, rarely := "daily", "rarely"
	if w := c.UsageWeight(&daily); w != 1 {
		t.Errorf("daily weight = %v, want 1", w)
	}
	if w := c.UsageWeight(&rarely); w != 0.1 {
		t.Errorf("rarely weight = %v, want 0.1", w)
	}
	if w := c.UsageWeight(nil); w != 1 {
		t.Errorf("unstated usage weight = %v, want 1", w)
	}
}

func TestPoliticsIsFactsOnlyWithoutAPreference(t *testing.T) {
	rep, dem := "REP", "DEM"
	flows := []db.PoliticalFlow{
		{Cycle: 2026, Channel: db.ChannelPAC, Party: &rep, AmountUSD: 800_000},
		{Cycle: 2026, Channel: db.ChannelPAC, Party: &dem, AmountUSD: 450_000},
		{Cycle: 2026, Channel: db.ChannelLobbying, IssueCode: strptr("TAX"), AmountUSD: 2_000_000},
	}
	// No stated preference: totals are reported, no direction is scored.
	s := score.SummarizePolitical(flows, nil)
	if s.ToOpposedShare != nil {
		t.Errorf("opposed share = %v, want nil with no preference set", *s.ToOpposedShare)
	}
	if s.TotalUSD != 1_250_000 {
		t.Errorf("PAC total = %v, want 1250000", s.TotalUSD)
	}
	if s.LobbyingTotalUSD != 2_000_000 {
		t.Errorf("lobbying total = %v, want 2000000", s.LobbyingTotalUSD)
	}

	// With a preference, the share is of PAC money only.
	s = score.SummarizePolitical(flows, &db.PoliticalPrefs{OpposeParties: []string{"REP"}})
	if s.ToOpposedShare == nil || math.Abs(*s.ToOpposedShare-0.64) > 0.001 {
		t.Errorf("opposed share = %v, want 0.64", s.ToOpposedShare)
	}
}

func TestAlternativesGates(t *testing.T) {
	c := load(t)
	parent := uuid.New()
	current := usd(50)
	currentScores := []db.IssueScore{scoreRow("labor.wage_theft", usd(50), db.CoverageGood)}
	weights := map[string]float64{"labor.wage_theft": 1}

	alt := func(name string, parentID uuid.UUID, personal float64, covered float64) score.Alternative {
		p := personal
		return score.Alternative{
			EntityID: uuid.New(), Name: name, UltimateParent: parentID,
			Personal: score.Personal{Score: &p, CoveredWeightShare: covered},
			Scores:   []db.IssueScore{scoreRow("labor.wage_theft", &p, db.CoverageGood)},
		}
	}

	candidates := []score.Alternative{
		alt("same owner", parent, 90, 1.0),           // rejected: same ultimate parent
		alt("too similar", uuid.New(), 55, 1.0),      // rejected: gain below 10
		alt("too little known", uuid.New(), 95, 0.5), // rejected: coverage share below 0.70
		alt("good pick", uuid.New(), 75, 1.0),        // kept
		alt("better pick", uuid.New(), 88, 1.0),      // kept, ranked first
	}
	got := c.RankAlternatives(parent, current, currentScores, weights, candidates)
	if len(got) != 2 {
		t.Fatalf("alternatives = %d (%v), want 2", len(got), names(got))
	}
	if got[0].Name != "better pick" || got[1].Name != "good pick" {
		t.Errorf("ranking = %v, want [better pick, good pick]", names(got))
	}
	if got[0].Reason == "" {
		t.Error("alternative has no machine-generated reason")
	}
	if want := "fewer wage theft incidents"; got[0].Reason != want {
		t.Errorf("reason = %q, want %q", got[0].Reason, want)
	}
}

func TestAlternativesNeedACurrentScore(t *testing.T) {
	c := load(t)
	if got := c.RankAlternatives(uuid.New(), nil, nil, nil, nil); got != nil {
		t.Errorf("alternatives without a current score = %v, want none", got)
	}
}

func names(alts []score.Alternative) []string {
	out := make([]string, len(alts))
	for i, a := range alts {
		out[i] = a.Name
	}
	return out
}

func strptr(s string) *string { return &s }
