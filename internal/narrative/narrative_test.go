package narrative_test

import (
	"strings"
	"testing"

	"github.com/ostenloo/corpoethics/internal/narrative"
)

func loadCfg(t *testing.T) *narrative.Config {
	t.Helper()
	cfg, err := narrative.LoadConfig("../../config/narrative.yaml")
	if err != nil {
		t.Fatalf("load narrative config: %v", err)
	}
	return cfg
}

func TestAllFiveTemplatesAndWordCap(t *testing.T) {
	cfg := loadCfg(t)
	if cfg.Version != 3 {
		t.Fatalf("version = %d, want 3", cfg.Version)
	}
	bullets := cfg.Build(narrative.Input{
		BalanceKey:      "50",
		HasValues:       true,
		HasPolitics:     true,
		UserHasPosition: true,
		BestSwap: &narrative.SwapSummary{
			Product:     "Morningside Coffee",
			Owner:       "Halvard Group",
			FitNow:      28,
			Alternative: "Field & Fern Roasters",
			FitAlt:      85,
			SwapIndex:   0,
		},
		KeepProducts: []string{"Lumen X2 phone"},
		Gap: &narrative.GapSummary{
			IssueLabel:       "Pollution",
			ProductsAffected: 2,
			ProductsTotal:    4,
			IncidentCount:    11,
			SinceYear:        2019,
			BarIndex:         0,
		},
		Politics: &narrative.PoliticsExtremes{
			ClosestName:  "Lumen Devices",
			ClosestDist:  21,
			FarthestName: "Atlas Financial",
			FarthestDist: 112,
		},
		MatchedProducts: 4,
		ParentConcentration: []narrative.ParentShare{
			{Name: "Halvard Group", Share: 0.36},
			{Name: "Lumen Devices", Share: 0.25},
		},
	})

	if len(bullets) != 5 {
		t.Fatalf("got %d bullets, want 5: %+v", len(bullets), bullets)
	}
	if !strings.Contains(bullets[0].Text, "Your best swap: Morningside Coffee, from Halvard Group (28) to Field & Fern Roasters (85).") {
		t.Errorf("bullet 0 = %q", bullets[0].Text)
	}
	if !strings.Contains(bullets[1].Text, "Lumen X2 phone already fits you better than its alternatives.") {
		t.Errorf("bullet 1 = %q", bullets[1].Text)
	}
	if !strings.Contains(bullets[2].Text, "On values, your biggest gap is pollution: 2 of your 4 products come from companies with 11 pollution cases since 2019.") {
		t.Errorf("bullet 2 = %q", bullets[2].Text)
	}
	if !strings.Contains(bullets[3].Text, "Politically, the closest company behind your products is Lumen Devices (21 points away) and the farthest is Atlas Financial (112 points away).") {
		t.Errorf("bullet 3 = %q", bullets[3].Text)
	}
	if !strings.Contains(bullets[4].Text, "61% of what you use most goes to 2 parent companies: Halvard Group and Lumen Devices.") {
		t.Errorf("bullet 4 = %q", bullets[4].Text)
	}

	words := 0
	for _, b := range bullets {
		words += len(strings.Fields(b.Text))
		if len(b.Refs) == 0 {
			t.Errorf("bullet %q has no refs", b.Text)
		}
		lower := strings.ToLower(b.Text)
		for _, forbidden := range []string{"dealbreaker", "not enough data", "democrat", "republican", "left-wing", "right-wing"} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("bullet %q contains forbidden phrase %q", b.Text, forbidden)
			}
		}
	}
	if words > cfg.MaxWords {
		t.Errorf("total words = %d, exceeds cap %d", words, cfg.MaxWords)
	}
}

func TestPluralKeepProducts(t *testing.T) {
	cfg := loadCfg(t)
	bullets := cfg.Build(narrative.Input{
		BalanceKey:   "0",
		HasValues:    true,
		KeepProducts: []string{"Alpha", "Beta"},
	})
	if len(bullets) != 1 || bullets[0].Text != "Alpha and Beta already fit you better than their alternatives." {
		t.Fatalf("unexpected plural keep bullet: %+v", bullets)
	}
}
