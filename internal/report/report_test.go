package report_test

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/narrative"
	"github.com/ostenloo/corpoethics/internal/report"
)

func fp(v float64) *float64 { return &v }

func loadNar(t *testing.T) *narrative.Config {
	t.Helper()
	cfg, err := narrative.LoadConfig("../../config/narrative.yaml")
	if err != nil {
		t.Fatalf("load narrative config: %v", err)
	}
	return cfg
}

// Ten fixture profiles required by spec v3 ("Tests and budget"):
// Values-only, Politics-only, Both, all keep, one item with no alternatives,
// a company with no PAC money, a user who skipped every political statement,
// a user placed on one axis only, all items unmatched, and a 30-item profile.
func TestTenFixtureProfilesAndRefsResolve(t *testing.T) {
	nar := loadNar(t)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	pid := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	idHalvard := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	idLumen := uuid.MustParse("33333333-3333-3333-3333-333333333333")
	idAtlas := uuid.MustParse("44444444-4444-4444-4444-444444444444")
	idField := uuid.MustParse("55555555-5555-5555-5555-555555555555")
	idNorth := uuid.MustParse("66666666-6666-6666-6666-666666666666")

	baseProducts := []report.ProductInput{
		{
			ItemID: "coffee", Label: "Morningside Coffee", Usage: "daily", CategoryName: "Coffee",
			Owner: report.CompanyInput{EntityID: idHalvard, Name: "Halvard Group", ValuesScore: fp(41), Economy: fp(38), Choices: fp(-28)},
			Candidates: []report.CompanyInput{
				{EntityID: idField, Name: "Field & Fern Roasters", ValuesScore: fp(87), Economy: fp(-34), Choices: fp(46)},
			},
			IssueScores:   map[string]float64{"env.pollution": 34, "consumer.product_safety": 61},
			IssueIncCount: map[string]int{"env.pollution": 8},
			IssueSinceYr:  map[string]int{"env.pollution": 2019},
		},
		{
			ItemID: "phone", Label: "Lumen X2 phone", Usage: "daily", CategoryName: "Phones",
			Owner: report.CompanyInput{EntityID: idLumen, Name: "Lumen Devices", ValuesScore: fp(80), Economy: fp(-8), Choices: fp(18)},
			Candidates: []report.CompanyInput{
				{EntityID: idNorth, Name: "Northwind Mobile", ValuesScore: fp(72), Economy: fp(-48), Choices: fp(8)},
			},
			IssueScores:   map[string]float64{"env.pollution": 70, "consumer.product_safety": 80},
			IssueIncCount: map[string]int{"env.pollution": 1},
			IssueSinceYr:  map[string]int{"env.pollution": 2021},
		},
		{
			ItemID: "card", Label: "Sapphire card", Usage: "weekly", CategoryName: "Banking",
			Owner:         report.CompanyInput{EntityID: idAtlas, Name: "Atlas Financial", ValuesScore: fp(47), Economy: fp(56), Choices: fp(-46)},
			IssueScores:   map[string]float64{"env.pollution": 40, "consumer.product_safety": 55},
			IssueIncCount: map[string]int{"env.pollution": 2},
			IssueSinceYr:  map[string]int{"env.pollution": 2020},
		},
	}

	weights := map[string]float64{"env.pollution": 1.0, "consumer.product_safety": 0.75}
	labels := map[string]string{"env.pollution": "Pollution", "consumer.product_safety": "Product safety"}
	youBoth := db.PoliticalPosition{Economy: fp(-22), Choices: fp(34)}

	thirty := make([]report.ProductInput, 30)
	for i := range thirty {
		thirty[i] = baseProducts[i%len(baseProducts)]
		thirty[i].ItemID = fmt.Sprintf("item-%02d", i+1)
		thirty[i].Label = fmt.Sprintf("Product %02d", i+1)
	}

	fixtures := []struct {
		name      string
		in        report.ComputeInput
		wantSteps int
		check     func(t *testing.T, p report.Payload)
	}{
		{
			name: "01_values_only",
			in: report.ComputeInput{
				ProfileID: pid, Mode: "values", Length: "medium", UpdatedAt: now,
				ScoringVersion: "2026.12.3", Balance: 0, IssueWeights: weights, IssueLabels: labels,
				Products: baseProducts, Narrative: nar,
			},
			wantSteps: 1,
			check: func(t *testing.T, p report.Payload) {
				if _, ok := p.ByBalance["0"]; !ok {
					t.Fatal("missing by_balance.0")
				}
				if p.EffectiveMode != "values" {
					t.Errorf("effective_mode = %q, want values", p.EffectiveMode)
				}
			},
		},
		{
			name: "02_politics_only",
			in: report.ComputeInput{
				ProfileID: pid, Mode: "politics", Length: "short", UpdatedAt: now,
				ScoringVersion: "2026.12.3", Balance: 1, You: youBoth,
				Products: baseProducts, Narrative: nar,
			},
			wantSteps: 1,
			check: func(t *testing.T, p report.Payload) {
				if _, ok := p.ByBalance["100"]; !ok {
					t.Fatal("missing by_balance.100")
				}
			},
		},
		{
			name: "03_both",
			in: report.ComputeInput{
				ProfileID: pid, Mode: "both", Length: "medium", UpdatedAt: now,
				ScoringVersion: "2026.12.3", Balance: 0.5, IssueWeights: weights, IssueLabels: labels,
				You: youBoth, Products: baseProducts, Unmatched: []string{"Juno Mart"}, Narrative: nar,
			},
			wantSteps: 5,
			check: func(t *testing.T, p report.Payload) {
				// Fit at p=0 equals values match; at p=1 equals closeness.
				s0 := p.ByBalance["0"].Swaps
				s100 := p.ByBalance["100"].Swaps
				for _, sw := range s0 {
					if sw.OwnerFit != nil && sw.OwnerValues != nil && *sw.OwnerFit != *sw.OwnerValues {
						t.Errorf("p=0 fit=%d != values=%d for %s", *sw.OwnerFit, *sw.OwnerValues, sw.Product)
					}
				}
				for _, sw := range s100 {
					if sw.OwnerFit != nil && sw.OwnerClose != nil && *sw.OwnerFit != *sw.OwnerClose {
						t.Errorf("p=100 fit=%d != closeness=%d for %s", *sw.OwnerFit, *sw.OwnerClose, sw.Product)
					}
				}
			},
		},
		{
			name: "04_all_keep",
			in: report.ComputeInput{
				ProfileID: pid, Mode: "values", Length: "short", UpdatedAt: now,
				ScoringVersion: "2026.12.3", IssueWeights: weights, IssueLabels: labels,
				Products: []report.ProductInput{baseProducts[1]}, Narrative: nar,
			},
			wantSteps: 1,
			check: func(t *testing.T, p report.Payload) {
				if p.ByBalance["0"].Swaps[0].Kind != "keep" {
					t.Errorf("expected keep card, got %s", p.ByBalance["0"].Swaps[0].Kind)
				}
			},
		},
		{
			name: "05_no_alternatives",
			in: report.ComputeInput{
				ProfileID: pid, Mode: "values", Length: "short", UpdatedAt: now,
				ScoringVersion: "2026.12.3", IssueWeights: weights, IssueLabels: labels,
				Products: []report.ProductInput{baseProducts[2]}, Narrative: nar,
			},
			wantSteps: 1,
			check: func(t *testing.T, p report.Payload) {
				if p.ByBalance["0"].Swaps[0].Kind != "none" {
					t.Errorf("expected none card, got %s", p.ByBalance["0"].Swaps[0].Kind)
				}
			},
		},
		{
			name: "06_company_no_pac_money",
			in: report.ComputeInput{
				ProfileID: pid, Mode: "both", Length: "medium", UpdatedAt: now,
				ScoringVersion: "2026.12.3", Balance: 0.5, IssueWeights: weights, IssueLabels: labels,
				You: youBoth,
				Products: []report.ProductInput{{
					ItemID: "local", Label: "Local Roaster", Usage: "daily", CategoryName: "Coffee",
					Owner: report.CompanyInput{EntityID: idField, Name: "Local Roaster", ValuesScore: fp(90)},
				}},
				Narrative: nar,
			},
			wantSteps: 5,
			check: func(t *testing.T, p report.Payload) {
				sw := p.ByBalance["50"].Swaps[0]
				if sw.FitBasis != "values" || sw.OwnerFit == nil || *sw.OwnerFit != 90 {
					t.Errorf("no-PAC company fit=%v basis=%q, want 90/values", sw.OwnerFit, sw.FitBasis)
				}
				mp := report.BuildMap(p)
				if len(mp.Companies) != 1 || mp.Companies[0].Placed {
					t.Errorf("expected unplaced company on map, got %+v", mp.Companies)
				}
			},
		},
		{
			name: "07_skipped_all_politics",
			in: report.ComputeInput{
				ProfileID: pid, Mode: "both", Length: "short", UpdatedAt: now,
				ScoringVersion: "2026.12.3", IssueWeights: weights, IssueLabels: labels,
				You: db.PoliticalPosition{}, Products: baseProducts, Narrative: nar,
			},
			wantSteps: 1,
			check: func(t *testing.T, p report.Payload) {
				if p.EffectiveMode != "values" || p.HasPoliticalPos {
					t.Errorf("expected fallback to values mode when no position, got mode=%s hasPos=%v", p.EffectiveMode, p.HasPoliticalPos)
				}
			},
		},
		{
			name: "08_one_axis_only",
			in: report.ComputeInput{
				ProfileID: pid, Mode: "both", Length: "short", UpdatedAt: now,
				ScoringVersion: "2026.12.3", IssueWeights: weights, IssueLabels: labels,
				You: db.PoliticalPosition{Economy: fp(-20)}, Products: baseProducts, Narrative: nar,
			},
			wantSteps: 5,
			check: func(t *testing.T, p report.Payload) {
				if !p.HasPoliticalPos || p.You.Choices != nil {
					t.Errorf("expected economy-only placement, got %+v", p.You)
				}
			},
		},
		{
			name: "09_all_unmatched",
			in: report.ComputeInput{
				ProfileID: pid, Mode: "values", Length: "short", UpdatedAt: now,
				ScoringVersion: "2026.12.3", IssueWeights: weights, IssueLabels: labels,
				Unmatched: []string{"Mystery Brand A", "Mystery Brand B"}, Narrative: nar,
			},
			wantSteps: 1,
			check: func(t *testing.T, p report.Payload) {
				if len(p.Products) != 0 || len(p.Unmatched) != 2 {
					t.Errorf("expected 0 products and 2 unmatched, got %d / %d", len(p.Products), len(p.Unmatched))
				}
			},
		},
		{
			name: "10_thirty_items",
			in: report.ComputeInput{
				ProfileID: pid, Mode: "both", Length: "long", UpdatedAt: now,
				ScoringVersion: "2026.12.3", Balance: 0.5, IssueWeights: weights, IssueLabels: labels,
				You: youBoth, Products: thirty, Narrative: nar,
			},
			wantSteps: 5,
			check: func(t *testing.T, p report.Payload) {
				if len(p.Products) != 30 {
					t.Errorf("got %d products, want 30", len(p.Products))
				}
			},
		},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			p := report.Compute(fx.in)
			if len(p.ByBalance) != fx.wantSteps {
				t.Fatalf("by_balance has %d steps, want %d", len(p.ByBalance), fx.wantSteps)
			}
			raw, err := json.Marshal(p)
			if err != nil {
				t.Fatalf("marshal payload: %v", err)
			}
			var doc any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatalf("unmarshal payload: %v", err)
			}
			// Verify every summary bullet's refs resolve in the serialized JSON payload.
			for k, step := range p.ByBalance {
				words := 0
				for _, b := range step.Summary {
					words += len(strings.Fields(b.Text))
					for _, ref := range b.Refs {
						if !refExists(doc, ref) {
							t.Errorf("step %s bullet %q: ref %q does not resolve in payload", k, b.Text, ref)
						}
					}
				}
				if words > 120 {
					t.Errorf("step %s summary has %d words, exceeds 120", k, words)
				}
			}
			fx.check(t, p)
		})
	}
}

func refExists(root any, path string) bool {
	cur := root
	for _, seg := range strings.Split(path, ".") {
		if idx := strings.IndexByte(seg, '['); idx >= 0 && strings.HasSuffix(seg, "]") {
			key := seg[:idx]
			n, err := strconv.Atoi(seg[idx+1 : len(seg)-1])
			if err != nil {
				return false
			}
			m, ok := cur.(map[string]any)
			if !ok {
				return false
			}
			arr, ok := m[key].([]any)
			if !ok || n < 0 || n >= len(arr) {
				return false
			}
			cur = arr[n]
			continue
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return false
		}
		v, exists := m[seg]
		if !exists {
			return false
		}
		cur = v
	}
	return true
}
