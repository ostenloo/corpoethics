package narrative

import (
	"fmt"
	"math"
	"strings"
)

// Bullet is one rendered summary bullet (spec v3). Refs name the payload paths
// the bullet reads so every claim is verified against the report JSON.
type Bullet struct {
	Text string   `json:"text"`
	Refs []string `json:"refs"`
}

// SwapSummary describes the top swap card for a balance step.
type SwapSummary struct {
	Product     string
	Owner       string
	FitNow      int
	Alternative string
	FitAlt      int
	SwapIndex   int
}

// GapSummary describes the lowest-scoring weighted issue bar (< 50).
type GapSummary struct {
	IssueLabel       string
	ProductsAffected int
	ProductsTotal    int
	IncidentCount    int
	SinceYear        int
	BarIndex         int
}

// PoliticsExtremes holds the closest and farthest owner companies on the map.
type PoliticsExtremes struct {
	ClosestName  string
	ClosestDist  int
	FarthestName string
	FarthestDist int
}

// ParentShare is one ultimate parent's usage-weighted share (0..1).
type ParentShare struct {
	Name  string
	Share float64
}

// Input holds everything the v3 summary templates read for one balance step.
type Input struct {
	BalanceKey          string // "0", "25", "50", "75", "100"
	HasValues           bool
	HasPolitics         bool
	UserHasPosition     bool
	BestSwap            *SwapSummary
	KeepProducts        []string
	Gap                 *GapSummary
	Politics            *PoliticsExtremes
	MatchedProducts     int
	ParentConcentration []ParentShare
}

// Build renders up to 5 bullets in spec v3 order, capped at MaxWords (120).
// Never names a political party, never says left/right, never mentions
// dealbreakers, data coverage, or "not enough data".
func (c *Config) Build(in Input) []Bullet {
	out := make([]Bullet, 0, 5)
	wordsUsed := 0
	maxWords := c.MaxWords
	if maxWords <= 0 {
		maxWords = 120
	}

	add := func(text string, refs ...string) {
		wc := len(strings.Fields(text))
		if len(out) > 0 && wordsUsed+wc > maxWords {
			return
		}
		out = append(out, Bullet{Text: text, Refs: refs})
		wordsUsed += wc
	}

	// 1. At least one swap card.
	if sw := in.BestSwap; sw != nil {
		add(
			fmt.Sprintf("Your best swap: %s, from %s (%d) to %s (%d).",
				sw.Product, sw.Owner, sw.FitNow, sw.Alternative, sw.FitAlt),
			fmt.Sprintf("by_balance.%s.swaps[%d]", in.BalanceKey, sw.SwapIndex),
		)
	}

	// 2. At least one keep card.
	if len(in.KeepProducts) > 0 {
		verb, pron := "fits", "its"
		if len(in.KeepProducts) > 1 {
			verb, pron = "fit", "their"
		}
		add(
			fmt.Sprintf("%s already %s you better than %s alternatives.",
				joinNatural(in.KeepProducts), verb, pron),
			fmt.Sprintf("by_balance.%s.swaps", in.BalanceKey),
		)
	}

	// 3. Mode includes Values, and some issue bar < 50.
	if in.HasValues && in.Gap != nil {
		g := in.Gap
		caseWord := "cases"
		if g.IncidentCount == 1 {
			caseWord = "case"
		}
		var text string
		if g.ProductsAffected == 1 && g.ProductsTotal == 1 {
			text = fmt.Sprintf("On values, your biggest gap is %s: your product comes from a company with %d %s %s since %d.",
				strings.ToLower(g.IssueLabel), g.IncidentCount, strings.ToLower(g.IssueLabel), caseWord, g.SinceYear)
		} else {
			verb, comp := "come", "companies"
			if g.ProductsAffected == 1 {
				verb, comp = "comes", "a company"
			}
			text = fmt.Sprintf("On values, your biggest gap is %s: %d of your %d products %s from %s with %d %s %s since %d.",
				strings.ToLower(g.IssueLabel), g.ProductsAffected, g.ProductsTotal, verb, comp,
				g.IncidentCount, strings.ToLower(g.IssueLabel), caseWord, g.SinceYear)
		}
		add(text, fmt.Sprintf("issue_bars[%d]", g.BarIndex))
	}

	// 4. Mode includes Politics, and the user has a position.
	if in.HasPolitics && in.UserHasPosition && in.Politics != nil {
		p := in.Politics
		if p.ClosestName == p.FarthestName {
			add(
				fmt.Sprintf("Politically, the company behind your products is %s (%d %s away).",
					p.ClosestName, p.ClosestDist, pointWord(p.ClosestDist)),
				"you", "products",
			)
		} else {
			add(
				fmt.Sprintf("Politically, the closest company behind your products is %s (%d %s away) and the farthest is %s (%d %s away).",
					p.ClosestName, p.ClosestDist, pointWord(p.ClosestDist),
					p.FarthestName, p.FarthestDist, pointWord(p.FarthestDist)),
				"you", "products",
			)
		}
	}

	// 5. >= 3 matched products.
	minProds := c.MinProductsForConcentration
	if minProds <= 0 {
		minProds = 3
	}
	if in.MatchedProducts >= minProds && len(in.ParentConcentration) > 0 {
		top := in.ParentConcentration
		if len(top) > 3 {
			top = top[:3]
		}
		var share float64
		names := make([]string, 0, len(top))
		for _, p := range top {
			share += p.Share
			names = append(names, p.Name)
		}
		pct := int(math.Round(share * 100))
		parentWord := "parent companies"
		if len(names) == 1 {
			parentWord = "parent company"
		}
		add(
			fmt.Sprintf("%d%% of what you use most goes to %d %s: %s.",
				pct, len(names), parentWord, joinNatural(names)),
			"parent_concentration",
		)
	}

	return out
}

func pointWord(d int) string {
	if d == 1 {
		return "point"
	}
	return "points"
}

func joinNatural(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	default:
		return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
	}
}
