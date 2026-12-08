package score

import (
	"sort"

	"github.com/ostenloo/corpoethics/internal/db"
)

// WeightedIssue is one issue's contribution to a personal score.
type WeightedIssue struct {
	Issue    string   `json:"issue"`
	Score    *float64 `json:"score"`
	Weight   float64  `json:"weight"`
	Coverage string   `json:"coverage"`
}

// Personal is a profile-weighted verdict on one entity (6.7).
type Personal struct {
	Score                *float64        `json:"personal_score"`
	UncoveredWeightShare float64         `json:"uncovered_weight_share"`
	ByIssue              []WeightedIssue `json:"by_issue"`
	CoveredWeightShare   float64         `json:"-"`
}

// PersonalScore is the weighted mean of issue scores over the issues the user cares
// about that have coverage. It also reports what share of the user's weight had no
// coverage at all, so the report can say so plainly rather than implying a clean
// company (6.4, 6.7).
func (c *Config) PersonalScore(weights map[string]float64, scores []db.IssueScore) Personal {
	byIssue := make(map[string]db.IssueScore, len(scores))
	for _, s := range scores {
		byIssue[s.IssueCode] = s
	}

	var weightedSum, coveredWeight, totalWeight float64
	out := Personal{ByIssue: make([]WeightedIssue, 0, len(weights))}

	for issue, w := range weights {
		if w <= 0 {
			continue
		}
		totalWeight += w
		s, known := byIssue[issue]
		wi := WeightedIssue{Issue: issue, Weight: w, Coverage: db.CoverageNone}
		if known {
			wi.Coverage = s.Coverage
			wi.Score = s.DisplayScore
		}
		if known && s.Coverage != db.CoverageNone && s.DisplayScore != nil {
			weightedSum += w * *s.DisplayScore
			coveredWeight += w
		}
		out.ByIssue = append(out.ByIssue, wi)
	}
	sort.Slice(out.ByIssue, func(i, j int) bool { return out.ByIssue[i].Issue < out.ByIssue[j].Issue })

	if totalWeight > 0 {
		out.UncoveredWeightShare = (totalWeight - coveredWeight) / totalWeight
		out.CoveredWeightShare = coveredWeight / totalWeight
	}
	if coveredWeight > 0 {
		score := weightedSum / coveredWeight
		out.Score = &score
	}
	return out
}

// DealbreakerHits counts the dealbreaker issues an entity trips: any incident with
// severity at or above the threshold and a status that has actually been established,
// whatever the company's average (6.7).
func (c *Config) DealbreakerHits(dealbreakers []string, incidents []db.Incident) []string {
	if len(dealbreakers) == 0 {
		return nil
	}
	watched := make(map[string]bool, len(dealbreakers))
	for _, code := range dealbreakers {
		watched[code] = true
	}
	qualifying := make(map[string]bool, len(c.Personalization.DealbreakerStatuses))
	for _, s := range c.Personalization.DealbreakerStatuses {
		qualifying[s] = true
	}

	hit := map[string]bool{}
	for _, in := range incidents {
		if in.Severity < c.Personalization.DealbreakerMinSeverity || !qualifying[in.Status] {
			continue
		}
		for _, code := range in.Issues {
			if watched[code] {
				hit[code] = true
			}
		}
	}
	out := make([]string, 0, len(hit))
	for code := range hit {
		out = append(out, code)
	}
	sort.Strings(out)
	return out
}

// UsageWeight converts a usage frequency into the weight an item carries in the
// overall score. An unstated frequency counts fully, so a silent quiz answer never
// quietly discounts a product.
func (c *Config) UsageWeight(usage *string) float64 {
	if usage == nil {
		return 1
	}
	if w, ok := c.Personalization.UsageWeights[*usage]; ok {
		return w
	}
	return 1
}

// PoliticalSummary reports political money factually, and scores it only against a
// stated preference (6.7).
type PoliticalSummary struct {
	Cycle            int                `json:"cycle,omitempty"`
	TotalUSD         float64            `json:"total_usd"`
	ByParty          map[string]float64 `json:"by_party,omitempty"`
	LobbyingByIssue  map[string]float64 `json:"lobbying_by_issue,omitempty"`
	LobbyingTotalUSD float64            `json:"lobbying_total_usd,omitempty"`
	ToOpposedShare   *float64           `json:"to_opposed_parties_share"`
	ToOpposedUSD     *float64           `json:"to_opposed_parties_usd,omitempty"`
}

// SummarizePolitical aggregates PAC flows by party and lobbying by issue. The
// opposed-party share is computed only when the user stated a preference; with none
// set, politics is shown as facts and given no score.
func SummarizePolitical(flows []db.PoliticalFlow, prefs *db.PoliticalPrefs) PoliticalSummary {
	s := PoliticalSummary{ByParty: map[string]float64{}, LobbyingByIssue: map[string]float64{}}
	for _, f := range flows {
		if f.Cycle > s.Cycle {
			s.Cycle = f.Cycle
		}
		switch f.Channel {
		case db.ChannelPAC:
			party := "unknown"
			if f.Party != nil && *f.Party != "" {
				party = *f.Party
			}
			s.ByParty[party] += f.AmountUSD
			s.TotalUSD += f.AmountUSD
		case db.ChannelLobbying:
			issue := "unspecified"
			if f.IssueCode != nil && *f.IssueCode != "" {
				issue = *f.IssueCode
			}
			s.LobbyingByIssue[issue] += f.AmountUSD
			s.LobbyingTotalUSD += f.AmountUSD
		}
	}
	if prefs == nil || len(prefs.OpposeParties) == 0 {
		return s
	}
	var opposed float64
	for _, party := range prefs.OpposeParties {
		opposed += s.ByParty[party]
	}
	s.ToOpposedUSD = &opposed
	if s.TotalUSD > 0 {
		share := opposed / s.TotalUSD
		s.ToOpposedShare = &share
	}
	return s
}
