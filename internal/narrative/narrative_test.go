package narrative_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ostenloo/corpoethics/internal/narrative"
)

func load(t *testing.T) *narrative.Config {
	t.Helper()
	c, err := narrative.LoadConfig("../../config/narrative.yaml")
	if err != nil {
		t.Fatalf("load narrative config: %v", err)
	}
	return c
}

func f(v float64) *float64 { return &v }

// The mockup's headline is the contract: "Earth Keeper · Mixed alignment" over the
// six sentences. This reproduces it from the numbers behind it.
func TestBuildReproducesTheMockupSummary(t *testing.T) {
	c := load(t)
	got := c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 3.0, "labor": 1.0, "hr": 0.5},
		OverallScore: f(58), CoveredShare: 0.84,
		IssuesOK: 3, IssuesTotal: 5,
		Gap: &narrative.Gap{
			IssueLabel: "pollution", ProductsAffected: 2, ProductsTotal: 4,
			IncidentCount: 11, SinceYear: 2019,
			LeadCompany:  "Halvard Group",
			LeadIncident: "wastewater discharge violations",
			LeadStatus:   "settled",
		},
		ProductCount: 4,
		ParentConcentration: []narrative.ParentShare{
			{Name: "Halvard Group", Share: 0.38}, {Name: "Lumen Devices", Share: 0.23},
		},
		BestSwap: &narrative.Swap{
			Product: "Morningside Coffee", Alternative: "Field & Fern Roasters", Gain: 9,
		},
		UncoveredIssues: []string{"animal welfare"},
	})

	if got.ProfileType != "Earth Keeper" {
		t.Errorf("profile type = %q, want Earth Keeper", got.ProfileType)
	}
	if got.AlignmentBand != "Mixed alignment" {
		t.Errorf("band = %q, want Mixed alignment", got.AlignmentBand)
	}
	want := []string{
		"Your products line up with your values on 3 of the 5 issues you care about.",
		"Your biggest gap is pollution: 2 of your 4 products come from companies with 11 pollution cases since 2019, led by Halvard Group (wastewater discharge violations, settled).",
		"61% of what you use most goes to 2 parent companies: Halvard Group and Lumen Devices.",
		"Switching Morningside Coffee to Field & Fern Roasters would raise your score the most (+9).",
		"We don't have enough data on animal welfare yet, so it isn't counted.",
	}
	if len(got.Sentences) != len(want) {
		t.Fatalf("got %d sentences, want %d:\n%s", len(got.Sentences), len(want), dump(got))
	}
	for i, w := range want {
		if got.Sentences[i].Text != w {
			t.Errorf("sentence %d:\n got %q\nwant %q", i+1, got.Sentences[i].Text, w)
		}
		if len(got.Sentences[i].Refs) == 0 {
			t.Errorf("sentence %d carries no refs, so the UI cannot link it to evidence", i+1)
		}
	}
	if got.Version == "" {
		t.Error("no narrative_version returned")
	}
}

func TestProfileTypeNeedsADominantGroup(t *testing.T) {
	c := load(t)
	cases := []struct {
		name    string
		weights map[string]float64
		want    string
	}{
		{"clear environment lead", map[string]float64{"env": 3, "labor": 1}, "Earth Keeper"},
		{"clear labor lead", map[string]float64{"labor": 2, "consumer": 0.5}, "Worker Advocate"},
		{"governance", map[string]float64{"gov": 1}, "Fair Dealer"},
		{"human rights", map[string]float64{"hr": 2, "animals": 0.3}, "Rights Defender"},
		{"animals", map[string]float64{"animals": 1.5, "env": 0.5}, "Animal Ally"},
		{"consumers", map[string]float64{"consumer": 3, "gov": 1}, "Consumer Watchdog"},
		// A near-tie must not be named: 1.4x is below the 1.5x bar.
		{"near tie", map[string]float64{"env": 1.4, "labor": 1.0}, "Balanced"},
		{"exact tie", map[string]float64{"env": 1, "labor": 1}, "Balanced"},
		{"nothing weighted", map[string]float64{}, "Balanced"},
		{"all zero", map[string]float64{"env": 0, "labor": 0}, "Balanced"},
	}
	for _, tc := range cases {
		got := c.Build(narrative.Input{GroupWeights: tc.weights, IssuesTotal: 1})
		if got.ProfileType != tc.want {
			t.Errorf("%s: profile type = %q, want %q", tc.name, got.ProfileType, tc.want)
		}
	}
}

func TestAlignmentBands(t *testing.T) {
	c := load(t)
	cases := []struct {
		score   *float64
		covered float64
		want    string
	}{
		{f(90), 1.0, "Aligned"},
		{f(75), 1.0, "Aligned"},
		{f(74), 1.0, "Mixed alignment"},
		{f(50), 1.0, "Mixed alignment"},
		{f(49), 1.0, "Out of step"},
		{f(0), 1.0, "Out of step"},
		// Too little covered to judge, whatever the score says.
		{f(90), 0.4, "Not enough data yet"},
		{f(20), 0.49, "Not enough data yet"},
		{nil, 1.0, "Not enough data yet"},
	}
	for _, tc := range cases {
		got := c.Build(narrative.Input{
			GroupWeights: map[string]float64{"env": 1},
			OverallScore: tc.score, CoveredShare: tc.covered, IssuesTotal: 1,
		})
		if got.AlignmentBand != tc.want {
			score := "nil"
			if tc.score != nil {
				score = ftoa(*tc.score)
			}
			t.Errorf("score=%s covered=%.2f: band = %q, want %q",
				score, tc.covered, got.AlignmentBand, tc.want)
		}
	}
}

func TestSentencesAppearOnlyWhenTheirConditionHolds(t *testing.T) {
	c := load(t)
	// The minimum: only the sentence that always applies.
	got := c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 1},
		OverallScore: f(80), CoveredShare: 1, IssuesOK: 1, IssuesTotal: 1,
	})
	if len(got.Sentences) != 1 {
		t.Errorf("got %d sentences for a report with nothing to flag, want 1:\n%s",
			len(got.Sentences), dump(got))
	}
	if got.PoliticsLine != nil {
		t.Error("a politics line appeared without the user opting in")
	}

	// Two products is below the concentration threshold.
	got = c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 1}, IssuesTotal: 2, ProductCount: 2,
		ParentConcentration: []narrative.ParentShare{{Name: "A", Share: 0.9}},
	})
	for _, s := range got.Sentences {
		if strings.Contains(s.Text, "parent") {
			t.Errorf("concentration sentence appeared with only 2 products: %q", s.Text)
		}
	}

	// A swap below the gain threshold is not worth naming.
	got = c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 1}, IssuesTotal: 2,
		BestSwap: &narrative.Swap{Product: "X", Alternative: "Y", Gain: 2},
	})
	for _, s := range got.Sentences {
		if strings.Contains(s.Text, "Switching") {
			t.Errorf("a +2 swap was named; the bar is +5: %q", s.Text)
		}
	}
}

func TestDealbreakerSentence(t *testing.T) {
	c := load(t)
	got := c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 1}, IssuesOK: 1, IssuesTotal: 2,
		Dealbreaker: &narrative.DealbreakerHit{
			Company: "Halvard Group", IssueLabel: "Environment",
			IncidentTitle: "wastewater discharge violations at 3 plants",
			Status:        "settled", Year: 2024,
		},
	})
	want := "Halvard Group hits your Environment dealbreaker: wastewater discharge violations at 3 plants (settled, 2024)."
	found := false
	for _, s := range got.Sentences {
		if s.Text == want {
			found = true
		}
	}
	if !found {
		t.Errorf("dealbreaker sentence missing or wrong:\n%s", dump(got))
	}
}

// Status phrases are fixed so the same outcome always reads the same way.
func TestStatusPhrases(t *testing.T) {
	c := load(t)
	cases := map[string]string{
		"settled": "settled", "admitted": "pleaded guilty",
		"adjudicated": "found liable", "charged": "charged, not yet resolved",
		"allegation": "alleged", "dismissed": "dismissed", "overturned": "overturned",
	}
	for status, want := range cases {
		if got := c.StatusPhrase(status); got != want {
			t.Errorf("StatusPhrase(%q) = %q, want %q", status, got, want)
		}
	}
	// A status the config does not know degrades to something literal rather than
	// disappearing from the sentence.
	if got := c.StatusPhrase("something_new"); got != "something_new" {
		t.Errorf("unknown status = %q, want it echoed", got)
	}
}

// Political money is reported, never scored, so its line stays separate from the
// score sentences (spec v1 §6.7).
func TestPoliticsLineIsSeparate(t *testing.T) {
	c := load(t)
	got := c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 1}, IssuesOK: 1, IssuesTotal: 1,
		Politics: &narrative.Politics{Cycle: 2026, OpposedShare: 0.64, Party: "Republican candidates"},
	})
	if got.PoliticsLine == nil {
		t.Fatal("no politics line")
	}
	want := "In 2026, 64% of PAC money from your companies went to Republican candidates."
	if got.PoliticsLine.Text != want {
		t.Errorf("politics line = %q, want %q", got.PoliticsLine.Text, want)
	}
	for _, s := range got.Sentences {
		if strings.Contains(s.Text, "PAC") {
			t.Errorf("politics leaked into a score sentence: %q", s.Text)
		}
	}
}

func TestSummaryStaysUnderTheWordLimit(t *testing.T) {
	c := load(t)
	// Everything at once, with long names, which is the worst case.
	got := c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 3, "labor": 1},
		OverallScore: f(40), CoveredShare: 0.9, IssuesOK: 1, IssuesTotal: 6,
		Gap: &narrative.Gap{
			IssueLabel: "supply-chain abuse", ProductsAffected: 5, ProductsTotal: 9,
			IncidentCount: 41, SinceYear: 2015,
			LeadCompany:  "Some Very Long Holding Company Name Limited",
			LeadIncident: "a notably long incident title describing the matter at hand",
			LeadStatus:   "adjudicated",
		},
		Dealbreaker: &narrative.DealbreakerHit{
			Company: "Another Long Company Name Incorporated", IssueLabel: "Labor",
			IncidentTitle: "a second notably long incident title", Status: "admitted", Year: 2023,
		},
		ProductCount: 9,
		ParentConcentration: []narrative.ParentShare{
			{Name: "Parent One Holdings", Share: 0.3}, {Name: "Parent Two Group", Share: 0.25},
			{Name: "Parent Three Limited", Share: 0.2},
		},
		BestSwap:        &narrative.Swap{Product: "Something", Alternative: "Something Else", Gain: 12},
		UncoveredIssues: []string{"animal welfare", "tax avoidance", "deforestation"},
		Politics:        &narrative.Politics{Cycle: 2026, OpposedShare: 0.5, Party: "Democratic candidates"},
	})

	words := 0
	for _, s := range got.Sentences {
		words += len(strings.Fields(s.Text))
	}
	if words > c.MaxWords {
		t.Errorf("summary is %d words, over the %d limit:\n%s", words, c.MaxWords, dump(got))
	}
	// The always-applies sentence must survive trimming.
	if len(got.Sentences) == 0 || !strings.HasPrefix(got.Sentences[0].Text, "Your products line up") {
		t.Errorf("trimming dropped the opening sentence:\n%s", dump(got))
	}
	// The politics line is exempt from the limit and must still be there.
	if got.PoliticsLine == nil {
		t.Error("trimming dropped the politics line, which is not counted toward the limit")
	}
}

// No adjectives about the user, no moral verdicts (spec v2 §D.3).
func TestNoMoralVerdicts(t *testing.T) {
	c := load(t)
	got := c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 3, "labor": 1},
		OverallScore: f(22), CoveredShare: 0.9, IssuesOK: 0, IssuesTotal: 5,
		Gap: &narrative.Gap{IssueLabel: "pollution", ProductsAffected: 4, ProductsTotal: 4,
			IncidentCount: 20, SinceYear: 2018, LeadCompany: "X", LeadIncident: "y", LeadStatus: "admitted"},
		Dealbreaker: &narrative.DealbreakerHit{Company: "X", IssueLabel: "Environment",
			IncidentTitle: "y", Status: "admitted", Year: 2024},
		UncoveredIssues: []string{"animal welfare"},
	})
	banned := []string{"you should", "unethical", "immoral", "bad", "shameful",
		"irresponsible", "wrong", "guilty of", "shocking", "terrible", "worst offender"}
	all := strings.ToLower(dump(got))
	for _, b := range banned {
		if strings.Contains(all, b) {
			t.Errorf("summary contains a verdict word %q:\n%s", b, dump(got))
		}
	}
}

func TestJoinListReadsLikeASentence(t *testing.T) {
	c := load(t)
	cases := []struct {
		issues []string
		want   string
	}{
		{[]string{"animal welfare"}, "We don't have enough data on animal welfare yet, so it isn't counted."},
		{[]string{"animal welfare", "tax avoidance"},
			"We don't have enough data on animal welfare and tax avoidance yet, so they aren't counted."},
		{[]string{"a", "b", "c"},
			"We don't have enough data on a, b and c yet, so they aren't counted."},
	}
	for _, tc := range cases {
		got := c.Build(narrative.Input{
			GroupWeights: map[string]float64{"env": 1}, IssuesTotal: 1,
			UncoveredIssues: tc.issues,
		})
		found := false
		for _, s := range got.Sentences {
			if s.Text == tc.want {
				found = true
			}
		}
		if !found {
			t.Errorf("for %v, wanted:\n  %q\ngot:\n%s", tc.issues, tc.want, dump(got))
		}
	}
}

// Ten golden fixture profiles covering the spec v2 §D.3 snapshot requirement:
// all-good, all-none, dealbreaker, mixed with gap, politics opted-in, balanced tie,
// single product (no concentration), word-limit trimmed, small swap ignored, and
// multiple uncovered issues.
func TestGoldenFixtureSnapshots(t *testing.T) {
	c := load(t)
	fixtures := []struct {
		name         string
		in           narrative.Input
		wantType     string
		wantBand     string
		wantLines    []string
		wantPolitics string
	}{
		{
			name: "01_all_good",
			in: narrative.Input{
				GroupWeights: map[string]float64{"labor": 3.0, "env": 1.0},
				OverallScore: f(88), CoveredShare: 1.0,
				IssuesOK: 4, IssuesTotal: 4,
				ProductCount: 4,
				ParentConcentration: []narrative.ParentShare{
					{Name: "North Co-op", Share: 0.45},
					{Name: "Green Mill", Share: 0.30},
				},
			},
			wantType: "Worker Advocate",
			wantBand: "Aligned",
			wantLines: []string{
				"Your products line up with your values on 4 of the 4 issues you care about.",
				"75% of what you use most goes to 2 parent companies: North Co-op and Green Mill.",
			},
		},
		{
			name: "02_all_none",
			in: narrative.Input{
				GroupWeights:    map[string]float64{"animals": 2.0},
				OverallScore:    nil,
				CoveredShare:    0,
				IssuesOK:        0,
				IssuesTotal:     2,
				ProductCount:    2,
				UncoveredIssues: []string{"animal welfare", "tax avoidance"},
			},
			wantType: "Animal Ally",
			wantBand: "Not enough data yet",
			wantLines: []string{
				"Your products line up with your values on 0 of the 2 issues you care about.",
				"We don't have enough data on animal welfare and tax avoidance yet, so they aren't counted.",
			},
		},
		{
			name: "03_dealbreaker_hit",
			in: narrative.Input{
				GroupWeights: map[string]float64{"consumer": 3.0, "gov": 1.0},
				OverallScore: f(44), CoveredShare: 0.9,
				IssuesOK: 1, IssuesTotal: 3,
				Gap: &narrative.Gap{
					IssueLabel: "product safety", ProductsAffected: 1, ProductsTotal: 3,
					IncidentCount: 6, SinceYear: 2021,
					LeadCompany: "MegaCorp", LeadIncident: "recalled faulty batteries", LeadStatus: "adjudicated",
				},
				Dealbreaker: &narrative.DealbreakerHit{
					Company: "MegaCorp", IssueLabel: "product safety",
					IncidentTitle: "recalled faulty batteries", Status: "adjudicated", Year: 2024,
				},
				ProductCount:        3,
				ParentConcentration: []narrative.ParentShare{{Name: "MegaCorp", Share: 0.6}},
			},
			wantType: "Consumer Watchdog",
			wantBand: "Out of step",
			wantLines: []string{
				"Your products line up with your values on 1 of the 3 issues you care about.",
				"Your biggest gap is product safety: 1 of your 3 products comes from a company with 6 product safety cases since 2021, led by MegaCorp (recalled faulty batteries, found liable).",
				"MegaCorp hits your product safety dealbreaker: recalled faulty batteries (found liable, 2024).",
				"60% of what you use most goes to 1 parent company: MegaCorp.",
			},
		},
		{
			name: "04_mixed_with_gap_and_swap",
			in: narrative.Input{
				GroupWeights: map[string]float64{"env": 3.0, "labor": 1.0},
				OverallScore: f(58), CoveredShare: 0.84,
				IssuesOK: 3, IssuesTotal: 5,
				Gap: &narrative.Gap{
					IssueLabel: "pollution", ProductsAffected: 2, ProductsTotal: 4,
					IncidentCount: 11, SinceYear: 2019,
					LeadCompany: "Halvard Group", LeadIncident: "wastewater discharge violations", LeadStatus: "settled",
				},
				ProductCount: 4,
				ParentConcentration: []narrative.ParentShare{
					{Name: "Halvard Group", Share: 0.38}, {Name: "Lumen Devices", Share: 0.23},
				},
				BestSwap:        &narrative.Swap{Product: "Morningside Coffee", Alternative: "Field & Fern Roasters", Gain: 9},
				UncoveredIssues: []string{"animal welfare"},
			},
			wantType: "Earth Keeper",
			wantBand: "Mixed alignment",
			wantLines: []string{
				"Your products line up with your values on 3 of the 5 issues you care about.",
				"Your biggest gap is pollution: 2 of your 4 products come from companies with 11 pollution cases since 2019, led by Halvard Group (wastewater discharge violations, settled).",
				"61% of what you use most goes to 2 parent companies: Halvard Group and Lumen Devices.",
				"Switching Morningside Coffee to Field & Fern Roasters would raise your score the most (+9).",
				"We don't have enough data on animal welfare yet, so it isn't counted.",
			},
		},
		{
			name: "05_politics_opted_in",
			in: narrative.Input{
				GroupWeights: map[string]float64{"gov": 2.0},
				OverallScore: f(77), CoveredShare: 1.0,
				IssuesOK: 2, IssuesTotal: 2,
				ProductCount: 2,
				Politics:     &narrative.Politics{Cycle: 2026, OpposedShare: 0.68, Party: "Republican candidates"},
			},
			wantType: "Fair Dealer",
			wantBand: "Aligned",
			wantLines: []string{
				"Your products line up with your values on 2 of the 2 issues you care about.",
			},
			wantPolitics: "In 2026, 68% of PAC money from your companies went to Republican candidates.",
		},
		{
			name: "06_balanced_near_tie",
			in: narrative.Input{
				GroupWeights: map[string]float64{"labor": 1.3, "env": 1.0, "hr": 0.9},
				OverallScore: f(62), CoveredShare: 0.75,
				IssuesOK: 2, IssuesTotal: 3,
				ProductCount: 3,
				ParentConcentration: []narrative.ParentShare{
					{Name: "Alpha", Share: 0.4}, {Name: "Beta", Share: 0.3}, {Name: "Gamma", Share: 0.3},
				},
			},
			wantType: "Balanced",
			wantBand: "Mixed alignment",
			wantLines: []string{
				"Your products line up with your values on 2 of the 3 issues you care about.",
				"100% of what you use most goes to 3 parent companies: Alpha, Beta and Gamma.",
			},
		},
		{
			name: "07_single_product_no_concentration",
			in: narrative.Input{
				GroupWeights:        map[string]float64{"hr": 1.0},
				OverallScore:        f(75),
				CoveredShare:        1.0,
				IssuesOK:            1,
				IssuesTotal:         1,
				ProductCount:        1,
				ParentConcentration: []narrative.ParentShare{{Name: "Solo Inc.", Share: 1.0}},
			},
			wantType: "Rights Defender",
			wantBand: "Aligned",
			wantLines: []string{
				"Your products line up with your values on 1 of the 1 issue you care about.",
			},
		},
		{
			name: "08_partial_coverage_insufficient_band",
			in: narrative.Input{
				GroupWeights:    map[string]float64{"env": 1.0, "animals": 2.0},
				OverallScore:    f(82),
				CoveredShare:    0.33,
				IssuesOK:        1,
				IssuesTotal:     2,
				ProductCount:    2,
				UncoveredIssues: []string{"animal welfare"},
			},
			wantType: "Animal Ally",
			wantBand: "Not enough data yet",
			wantLines: []string{
				"Your products line up with your values on 1 of the 2 issues you care about.",
				"We don't have enough data on animal welfare yet, so it isn't counted.",
			},
		},
		{
			name: "09_small_swap_ignored_and_admitted_status",
			in: narrative.Input{
				GroupWeights: map[string]float64{"gov": 3.0},
				OverallScore: f(48), CoveredShare: 1.0,
				IssuesOK: 0, IssuesTotal: 1,
				Gap: &narrative.Gap{
					IssueLabel: "antitrust", ProductsAffected: 1, ProductsTotal: 1,
					IncidentCount: 1, SinceYear: 2023,
					LeadCompany: "Monolith", LeadIncident: "price fixing conspiracy", LeadStatus: "admitted",
				},
				ProductCount: 1,
				BestSwap:     &narrative.Swap{Product: "Widget", Alternative: "Better Widget", Gain: 4.9},
			},
			wantType: "Fair Dealer",
			wantBand: "Out of step",
			wantLines: []string{
				"Your products line up with your values on 0 of the 1 issue you care about.",
				"Your biggest gap is antitrust: your one product comes from a company with 1 antitrust case since 2023, led by Monolith (price fixing conspiracy, pleaded guilty).",
			},
		},
		{
			name: "10_multi_uncovered_and_charged_gap",
			in: narrative.Input{
				GroupWeights: map[string]float64{"labor": 3.0, "animals": 1.0, "gov": 1.0},
				OverallScore: f(40), CoveredShare: 0.6,
				IssuesOK: 1, IssuesTotal: 4,
				Gap: &narrative.Gap{
					IssueLabel: "wage theft", ProductsAffected: 2, ProductsTotal: 3,
					IncidentCount: 4, SinceYear: 2020,
					LeadCompany: "FastShip", LeadIncident: "unpaid warehouse shifts", LeadStatus: "charged",
				},
				ProductCount:    3,
				UncoveredIssues: []string{"animal welfare", "deforestation", "tax avoidance"},
			},
			wantType: "Worker Advocate",
			wantBand: "Out of step",
			wantLines: []string{
				"Your products line up with your values on 1 of the 4 issues you care about.",
				"Your biggest gap is wage theft: 2 of your 3 products come from companies with 4 wage theft cases since 2020, led by FastShip (unpaid warehouse shifts, charged, not yet resolved).",
				"We don't have enough data on animal welfare, deforestation and tax avoidance yet, so they aren't counted.",
			},
		},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			got := c.Build(fx.in)
			if got.ProfileType != fx.wantType {
				t.Errorf("profile_type = %q, want %q", got.ProfileType, fx.wantType)
			}
			if got.AlignmentBand != fx.wantBand {
				t.Errorf("alignment_band = %q, want %q", got.AlignmentBand, fx.wantBand)
			}
			if len(got.Sentences) != len(fx.wantLines) {
				t.Fatalf("got %d sentences, want %d:\n%s", len(got.Sentences), len(fx.wantLines), dump(got))
			}
			for i, want := range fx.wantLines {
				if got.Sentences[i].Text != want {
					t.Errorf("sentence %d:\n got %q\nwant %q", i+1, got.Sentences[i].Text, want)
				}
				if len(got.Sentences[i].Refs) == 0 {
					t.Errorf("sentence %d has empty refs", i+1)
				}
			}
			if fx.wantPolitics == "" {
				if got.PoliticsLine != nil {
					t.Errorf("unexpected politics_line: %q", got.PoliticsLine.Text)
				}
			} else {
				if got.PoliticsLine == nil || got.PoliticsLine.Text != fx.wantPolitics {
					t.Errorf("politics_line = %v, want %q", got.PoliticsLine, fx.wantPolitics)
				}
			}
		})
	}
}

func dump(s narrative.Summary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "  [%s · %s]\n", s.ProfileType, s.AlignmentBand)
	for _, x := range s.Sentences {
		fmt.Fprintf(&b, "  - %s\n", x.Text)
	}
	if s.PoliticsLine != nil {
		fmt.Fprintf(&b, "  * %s\n", s.PoliticsLine.Text)
	}
	return b.String()
}

func ftoa(v float64) string { return fmt.Sprintf("%.0f", v) }

// Real agency titles run to hundreds of characters, and the first live report read
// "1 of your 1 product come from companies with 1 case ... (Food recall: BrightFarms
// Southwest Chipotle Salad Kit Ready to eat salad kit containing green lettuce
// (grown by indoors at BrightFar…, settled)". Both halves of that are fixed here.
func TestGapSentenceAgreesAndStaysReadable(t *testing.T) {
	c := load(t)

	// A single product: no "1 of your 1 product come from".
	got := c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 1}, IssuesOK: 2, IssuesTotal: 4,
		Gap: &narrative.Gap{
			IssueLabel: "product safety", ProductsAffected: 1, ProductsTotal: 1,
			IncidentCount: 1, SinceYear: 2024, LeadCompany: "BrightFarms",
			LeadIncident: "Food recall: BrightFarms Southwest Chipotle Salad Kit Ready to eat salad kit containing green lettuce (grown by indoors at BrightFar…",
			LeadStatus:   "settled",
		},
	})
	gap := sentenceContaining(got, "biggest gap")
	if gap == "" {
		t.Fatalf("no gap sentence:\n%s", dump(got))
	}
	for _, bad := range []string{"1 of your 1", "product come from", "products come from a company"} {
		if strings.Contains(gap, bad) {
			t.Errorf("gap sentence contains %q: %s", bad, gap)
		}
	}
	if !strings.Contains(gap, "your one product comes from a company") {
		t.Errorf("single-product phrasing missing: %s", gap)
	}
	// The quoted title is trimmed to something readable and never ends mid-word or
	// with an unbalanced bracket.
	if len(gap) > 220 {
		t.Errorf("gap sentence is %d chars, too long to read: %s", len(gap), gap)
	}
	if strings.Contains(gap, "BrightFar…") {
		t.Errorf("the source's own mid-word truncation survived: %s", gap)
	}
	if strings.Count(gap, "(") != strings.Count(gap, ")") {
		t.Errorf("unbalanced brackets: %s", gap)
	}

	// Several products out of several: plural verb.
	got = c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 1}, IssuesOK: 1, IssuesTotal: 3,
		Gap: &narrative.Gap{
			IssueLabel: "pollution", ProductsAffected: 2, ProductsTotal: 4,
			IncidentCount: 11, SinceYear: 2019, LeadCompany: "Halvard Group",
			LeadIncident: "wastewater discharge violations", LeadStatus: "settled",
		},
	})
	gap = sentenceContaining(got, "biggest gap")
	if !strings.Contains(gap, "2 of your 4 products come from companies") {
		t.Errorf("plural phrasing wrong: %s", gap)
	}

	// One product out of several: singular verb, singular company.
	got = c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 1}, IssuesOK: 2, IssuesTotal: 3,
		Gap: &narrative.Gap{
			IssueLabel: "pollution", ProductsAffected: 1, ProductsTotal: 4,
			IncidentCount: 3, SinceYear: 2021, LeadCompany: "X", LeadIncident: "y", LeadStatus: "settled",
		},
	})
	gap = sentenceContaining(got, "biggest gap")
	if !strings.Contains(gap, "1 of your 4 products comes from a company") {
		t.Errorf("mixed singular phrasing wrong: %s", gap)
	}
}

func TestShortenNeverEndsMidWordOrUnbalanced(t *testing.T) {
	c := load(t)
	long := "Civil penalty assessed against the operator for discharge of pollutants into waters of the United States without a permit"
	got := c.Build(narrative.Input{
		GroupWeights: map[string]float64{"env": 1}, IssuesTotal: 2,
		Gap: &narrative.Gap{
			IssueLabel: "pollution", ProductsAffected: 2, ProductsTotal: 3,
			IncidentCount: 4, SinceYear: 2020,
			LeadCompany: "Some Co", LeadIncident: long, LeadStatus: "adjudicated",
		},
	})
	gap := sentenceContaining(got, "biggest gap")
	// Trimmed, and the trailing word is a real one rather than a preposition.
	trimmedPart := gap[strings.Index(gap, "led by"):]
	for _, dangling := range []string{" of…", " at…", " the…", " into…", " for…", " and…"} {
		if strings.Contains(trimmedPart, dangling) {
			t.Errorf("title ends on a dangling word (%q): %s", dangling, trimmedPart)
		}
	}
	if strings.Count(gap, "(") != strings.Count(gap, ")") {
		t.Errorf("unbalanced brackets: %s", gap)
	}
}

func sentenceContaining(s narrative.Summary, needle string) string {
	for _, x := range s.Sentences {
		if strings.Contains(x.Text, needle) {
			return x.Text
		}
	}
	return ""
}
