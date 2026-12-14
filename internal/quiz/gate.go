package quiz

import (
	"context"
	"fmt"
	"hash/fnv"
	"sort"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/seed"
)

// GateDecision is the outcome of evaluating one leaf issue against config/quiz.yaml.
type GateDecision struct {
	IssueCode        string
	Available        bool
	Rank             int
	WithAny          int
	WithIncident10y  int
	WithMetric       int
	DistinctScores   int
	WeightedWithAny  float64
	ConflictingShare float64
	ActiveCases      int
	Reason           string
}

// EvaluateGate decides which leaf issues are available for the Values quiz (spec v7 §2.1).
// activeCases maps issue_code -> count of active verified cases.
func EvaluateGate(cov *db.ConsumerCoverage, activeCases map[string]int, cfg *Config) []GateDecision {
	if cfg == nil {
		cfg = DefaultConfig()
	}
	g := cfg.ValuesGate

	decisions := make([]GateDecision, 0, len(cov.Issues))
	for _, iss := range cov.Issues {
		var totalEvidence int64
		for _, sc := range iss.Sources {
			totalEvidence += sc.Incidents + sc.Metrics
		}
		var conflictShare float64
		if totalEvidence > 0 {
			conflictShare = float64(iss.ConflictingChainRecords) / float64(totalEvidence)
		}
		active := activeCases[iss.IssueCode]

		var failures []string
		if int(iss.WithAny) < g.MinParentsWithAny {
			failures = append(failures, fmt.Sprintf("with_any %d < %d", iss.WithAny, g.MinParentsWithAny))
		}
		if int(iss.DistinctScores) < g.MinDistinctScores {
			failures = append(failures, fmt.Sprintf("distinct_scores %d < %d", iss.DistinctScores, g.MinDistinctScores))
		}
		if conflictShare > g.MaxConflictingChainShare {
			failures = append(failures, fmt.Sprintf("conflicting_share %.3f > %.3f", conflictShare, g.MaxConflictingChainShare))
		}
		if !g.IncludeMetricOnlyIssues && iss.WithIncident10y == 0 {
			failures = append(failures, "metric-only issue excluded")
		}
		if g.RequireCaseCard && active < 1 {
			failures = append(failures, "no active case card")
		}

		avail := len(failures) == 0
		reason := "passed"
		if !avail {
			reason = strings.Join(failures, "; ")
		}
		decisions = append(decisions, GateDecision{
			IssueCode:        iss.IssueCode,
			Available:        avail,
			WithAny:          int(iss.WithAny),
			WithIncident10y:  int(iss.WithIncident10y),
			WithMetric:       int(iss.WithMetric),
			DistinctScores:   int(iss.DistinctScores),
			WeightedWithAny:  iss.WeightedWithAny,
			ConflictingShare: conflictShare,
			ActiveCases:      active,
			Reason:           reason,
		})
	}

	// Rank available issues by weighted_with_any DESC, then with_any DESC, then issue_code ASC.
	sort.Slice(decisions, func(i, j int) bool {
		if decisions[i].Available != decisions[j].Available {
			return decisions[i].Available
		}
		if decisions[i].WeightedWithAny != decisions[j].WeightedWithAny {
			return decisions[i].WeightedWithAny > decisions[j].WeightedWithAny
		}
		if decisions[i].WithAny != decisions[j].WithAny {
			return decisions[i].WithAny > decisions[j].WithAny
		}
		return decisions[i].IssueCode < decisions[j].IssueCode
	})

	rank := 0
	for i := range decisions {
		if decisions[i].Available {
			rank++
			decisions[i].Rank = rank
		}
	}
	return decisions
}

// RunGate computes issue availability from consumer coverage + active cases,
// and writes quiz_issue_availability unless dryRun is true.
func RunGate(ctx context.Context, d *db.DB, seeds *seed.Seeds, cfg *Config, dryRun bool) ([]GateDecision, error) {
	if err := d.RefreshConsumerParents(ctx); err != nil {
		return nil, err
	}
	cov, err := d.ConsumerCoverageReport(ctx)
	if err != nil {
		return nil, err
	}
	checks, err := CheckCases(ctx, d, seeds.QuizCases, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	activeCounts := map[string]int{}
	for _, ch := range checks {
		if ch.Active {
			activeCounts[ch.Case.IssueCode]++
		}
	}
	decisions := EvaluateGate(cov, activeCounts, cfg)
	if dryRun {
		return decisions, nil
	}
	for _, dec := range decisions {
		if err := d.UpsertQuizIssueAvailability(ctx, db.QuizIssueAvailability{
			IssueCode:        dec.IssueCode,
			Available:        dec.Available,
			Rank:             dec.Rank,
			WithAny:          dec.WithAny,
			DistinctScores:   dec.DistinctScores,
			ConflictingShare: dec.ConflictingShare,
			WeightedWithAny:  dec.WeightedWithAny,
		}); err != nil {
			return decisions, err
		}
	}
	return decisions, nil
}

// SelectCaseForSeed deterministically picks one active case for issueCode from seedVal (spec v7 §3.4).
func SelectCaseForSeed(active []seed.QuizCase, issueCode string, seedVal int) (seed.QuizCase, bool) {
	var pool []seed.QuizCase
	for _, c := range active {
		if c.IssueCode == issueCode {
			pool = append(pool, c)
		}
	}
	if len(pool) == 0 {
		return seed.QuizCase{}, false
	}
	sort.Slice(pool, func(i, j int) bool { return pool[i].ID < pool[j].ID })
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%d|%s", seedVal, issueCode)
	idx := int(h.Sum64() % uint64(len(pool)))
	return pool[idx], true
}

// DeriveV4Weights turns v4 values_answers ({issue_code: 0|1|2}) and optional
// values_top (up to 3 issue codes) into issue weights (spec v7 §3.5):
//   - 0 -> 0.0
//   - 1 -> 0.5
//   - 2 -> 1.0 (or 0.75 if >= 4 issues were answered 2 and top is non-empty and doesn't include this issue)
func DeriveV4Weights(answers map[string]int, top []string) (map[string]float64, error) {
	out := make(map[string]float64, len(answers))
	aLotCount := 0
	for code, ans := range answers {
		if ans < 0 || ans > 2 {
			return nil, fmt.Errorf("values answer for %q must be 0, 1, or 2 (got %d)", code, ans)
		}
		if ans == 2 {
			aLotCount++
		}
	}
	if len(top) > 3 {
		return nil, fmt.Errorf("values_top may contain at most 3 issues (got %d)", len(top))
	}
	topSet := make(map[string]bool, len(top))
	for _, code := range top {
		if answers[code] != 2 {
			return nil, fmt.Errorf("values_top issue %q was not answered 'a lot' (2)", code)
		}
		topSet[code] = true
	}

	applyTop := aLotCount >= 4 && len(topSet) > 0
	for code, ans := range answers {
		switch ans {
		case 0:
			out[code] = 0.0
		case 1:
			out[code] = 0.5
		case 2:
			if applyTop && !topSet[code] {
				out[code] = 0.75
			} else {
				out[code] = 1.0
			}
		}
	}
	return out, nil
}
