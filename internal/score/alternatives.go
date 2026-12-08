package score

import (
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
)

// Alternative is a candidate substitute and everything needed to judge it (6.8).
type Alternative struct {
	EntityID       uuid.UUID `json:"-"`
	Name           string    `json:"-"`
	UltimateParent uuid.UUID `json:"-"`
	Personal       Personal  `json:"-"`
	Ratings        []db.Rating
	Scores         []db.IssueScore

	PersonalScore float64 `json:"personal_score"`
	Reason        string  `json:"reason"`
}

// RankAlternatives applies the gates of 6.8: a candidate must sit under a different
// ultimate parent, have coverage on enough of the user's weighted issues, and beat
// the current personal score by the configured margin. Candidates are ranked by
// personal score, with positive signals as the tie-break, and the top few returned.
//
// The reason string is assembled from the issue deltas and the candidate's
// certifications. It is never free prose.
func (c *Config) RankAlternatives(
	currentParent uuid.UUID,
	currentScore *float64,
	currentScores []db.IssueScore,
	weights map[string]float64,
	candidates []Alternative,
) []Alternative {
	if currentScore == nil {
		return nil // nothing to beat: the current item has no personal score
	}
	currentByIssue := map[string]db.IssueScore{}
	for _, s := range currentScores {
		currentByIssue[s.IssueCode] = s
	}

	kept := make([]Alternative, 0, len(candidates))
	for _, cand := range candidates {
		if cand.UltimateParent == currentParent || cand.EntityID == currentParent {
			continue // same money at the top of the chain
		}
		if cand.Personal.CoveredWeightShare < c.Alternatives.MinCoverageShare {
			continue // too little is known about it to recommend it
		}
		if cand.Personal.Score == nil || *cand.Personal.Score < *currentScore+c.Alternatives.MinScoreGain {
			continue
		}
		cand.PersonalScore = *cand.Personal.Score
		cand.Reason = buildReason(currentByIssue, cand, weights)
		kept = append(kept, cand)
	}

	sort.SliceStable(kept, func(i, j int) bool {
		if kept[i].PersonalScore != kept[j].PersonalScore {
			return kept[i].PersonalScore > kept[j].PersonalScore
		}
		return positiveSignalStrength(kept[i].Ratings) > positiveSignalStrength(kept[j].Ratings)
	})
	if len(kept) > c.Alternatives.Limit {
		kept = kept[:c.Alternatives.Limit]
	}
	return kept
}

// positiveSignalStrength ranks certifications for the tie-break only. Ratings are
// never netted against harms (6.6).
func positiveSignalStrength(ratings []db.Rating) float64 {
	var best float64
	for _, r := range ratings {
		if r.Value == nil {
			continue
		}
		v := *r.Value
		if r.ScaleMax != nil && r.ScaleMin != nil && *r.ScaleMax > *r.ScaleMin {
			v = (v - *r.ScaleMin) / (*r.ScaleMax - *r.ScaleMin)
		}
		if !r.HigherIsBetter {
			v = -v
		}
		if v > best {
			best = v
		}
	}
	return best
}

// buildReason names the two issues where the candidate most improves on the current
// product, weighted by how much the user cares, plus any certification it holds.
func buildReason(current map[string]db.IssueScore, cand Alternative, weights map[string]float64) string {
	type delta struct {
		issue string
		gain  float64
	}
	var deltas []delta
	for _, s := range cand.Scores {
		if s.DisplayScore == nil || s.Coverage == db.CoverageNone {
			continue
		}
		cur, ok := current[s.IssueCode]
		if !ok || cur.DisplayScore == nil || cur.Coverage == db.CoverageNone {
			continue
		}
		w := weights[s.IssueCode]
		if w <= 0 {
			continue
		}
		if gain := (*s.DisplayScore - *cur.DisplayScore) * w; gain > 0 {
			deltas = append(deltas, delta{issue: s.IssueCode, gain: gain})
		}
	}
	sort.Slice(deltas, func(i, j int) bool {
		if deltas[i].gain != deltas[j].gain {
			return deltas[i].gain > deltas[j].gain
		}
		return deltas[i].issue < deltas[j].issue
	})

	var parts []string
	for i, d := range deltas {
		if i == 2 {
			break
		}
		parts = append(parts, fmt.Sprintf("fewer %s incidents", issueLabel(d.issue)))
	}
	for _, r := range cand.Ratings {
		if r.Source == "bcorp" {
			parts = append(parts, "B Corp certified")
			break
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "better overall score on your issues")
	}
	return strings.Join(parts, "; ")
}

// issueLabel turns an issue code into the words used in a reason string.
func issueLabel(code string) string {
	if i := strings.IndexByte(code, '.'); i >= 0 {
		code = code[i+1:]
	}
	return strings.ReplaceAll(code, "_", " ")
}
