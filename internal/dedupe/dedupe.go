// Package dedupe merges incidents that describe the same event across sources, and
// sends the pairs it cannot settle to review (spec 5.5).
package dedupe

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
)

// Runner performs one dedupe pass.
type Runner struct {
	DB  *db.DB
	Cfg *score.Config
	Log *slog.Logger
}

// New builds a dedupe runner.
func New(d *db.DB, cfg *score.Config, log *slog.Logger) *Runner {
	return &Runner{DB: d, Cfg: cfg, Log: log}
}

// Result reports what a pass did.
type Result struct {
	Candidates int
	Merged     int
	Queued     int
	Duration   time.Duration
}

// Run finds candidate duplicates and merges only the unambiguous ones.
//
// Candidates share a resolved entity, a top-level issue, and an announcement date
// within the window. In v1 a pair merges automatically only when the penalties match
// within the configured tolerance; every other pair goes to review, because merging
// two different enforcement actions would understate a company's record and splitting
// one action in two would overstate it.
func (r *Runner) Run(ctx context.Context) (Result, error) {
	started := time.Now()
	var res Result

	pairs, err := r.DB.DedupeCandidates(ctx, r.Cfg.Dedupe.WindowDays)
	if err != nil {
		return res, fmt.Errorf("find candidates: %w", err)
	}
	res.Candidates = len(pairs)

	// A merged incident must not go on to absorb others, so the pass tracks what it
	// has already folded away.
	merged := map[string]bool{}

	for _, p := range pairs {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if merged[p.A.String()] || merged[p.B.String()] {
			continue
		}

		if r.penaltiesAgree(p.PenaltyA, p.PenaltyB) {
			// The survivor is the earlier announcement: the first source to report
			// the event. Ties go to the lower id so a re-run picks the same one.
			survivor, absorbed := p.A, p.B
			if p.AnnouncedB.Before(p.AnnouncedA) {
				survivor, absorbed = p.B, p.A
			}
			if err := r.DB.MergeIncidents(ctx, survivor, absorbed); err != nil {
				return res, fmt.Errorf("merge %s into %s: %w", absorbed, survivor, err)
			}
			merged[absorbed.String()] = true
			res.Merged++
			continue
		}

		_, created, err := r.DB.EnqueueReview(ctx, db.ReviewDedupe, map[string]any{
			"incident_a": p.A, "incident_b": p.B,
			"announced_a": p.AnnouncedA, "announced_b": p.AnnouncedB,
		}, map[string]any{
			"penalty_a": p.PenaltyA, "penalty_b": p.PenaltyB,
			"reason": "penalties differ by more than the merge tolerance",
		})
		if err != nil {
			return res, fmt.Errorf("queue dedupe review: %w", err)
		}
		if created {
			res.Queued++
		}
	}

	res.Duration = time.Since(started)
	r.Log.Info("dedupe pass complete", "candidates", res.Candidates,
		"merged", res.Merged, "queued_for_review", res.Queued,
		"duration", res.Duration.Round(time.Millisecond))
	return res, nil
}

// penaltiesAgree reports whether two penalties are close enough to treat the
// incidents as one event. Two records that both state no penalty agree trivially,
// which is why a matching penalty alone is not enough to merge without one: the
// candidate query already requires a shared entity, issue and date window.
func (r *Runner) penaltiesAgree(a, b *float64) bool {
	if a == nil || b == nil {
		return false
	}
	if *a == 0 && *b == 0 {
		return false
	}
	larger := math.Max(math.Abs(*a), math.Abs(*b))
	if larger == 0 {
		return false
	}
	return math.Abs(*a-*b)/larger <= r.Cfg.Dedupe.PenaltyTolerance
}
