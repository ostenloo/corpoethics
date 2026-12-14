package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dedupe"
	"github.com/ostenloo/corpoethics/internal/graph"
	"github.com/ostenloo/corpoethics/internal/quiz"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
	"github.com/ostenloo/corpoethics/internal/sources"
	"github.com/ostenloo/corpoethics/internal/sources/registry"
	"github.com/ostenloo/corpoethics/internal/sources/rollcall"
)

// Deps are what the workers need. Nothing here reaches internal/llm: LLM jobs are
// phase 2 and live on their own queue (5.8).
type Deps struct {
	DB       *db.DB
	Scoring  *score.Config
	Seeds    *seed.Seeds
	Registry registry.Deps
	Resolver *resolve.Resolver
	Graph    *graph.Builder
	Dedupe   *dedupe.Runner
	Score    *score.Runner
	Ingest   *sources.Runner
	Alerts   *AlertRunner
	Log      *slog.Logger
}

// Register wires every worker onto the queue.
func Register(w *river.Workers, d Deps) {
	river.AddWorker(w, &ingestWorker{d: d})
	river.AddWorker(w, &resolveWorker{d: d})
	river.AddWorker(w, &graphWorker{d: d})
	river.AddWorker(w, &dedupeWorker{d: d})
	river.AddWorker(w, &rescoreWorker{d: d})
	river.AddWorker(w, &stalenessWorker{d: d})
	river.AddWorker(w, &cleanupProfilesWorker{d: d})
	river.AddWorker(w, &politicsPositionsWorker{d: d})
	river.AddWorker(w, &featuredChainsWorker{d: d})
	river.AddWorker(w, &quizGateWorker{d: d})
}

// ingestWorker runs one source, then enqueues the stages that depend on it:
// resolution, then dedupe, then a rescore of the entities it touched (5.7).
type ingestWorker struct {
	river.WorkerDefaults[IngestArgs]
	d Deps
}

func (w *ingestWorker) Work(ctx context.Context, job *river.Job[IngestArgs]) error {
	src, err := registry.Build(w.d.Registry, job.Args.Source)
	if err != nil {
		// An unknown source will never succeed, so there is nothing to retry.
		return river.JobCancel(err)
	}
	stats, err := w.d.Ingest.Run(ctx, src)
	if err != nil {
		return fmt.Errorf("ingest %s: %w", job.Args.Source, err)
	}

	sourceID, err := w.d.DB.SourceIDByName(ctx, job.Args.Source)
	if err != nil {
		return err
	}
	touched, err := w.d.DB.TouchedEntities(ctx, sourceID)
	if err != nil {
		return err
	}

	client := river.ClientFromContext[pgx.Tx](ctx)
	if client == nil {
		w.d.Log.Warn("no queue client in context; follow-up stages were not enqueued",
			"source", job.Args.Source)
		return nil
	}

	// An ownership source changes the graph, so consensus and closure rebuild before
	// anything is scored against them.
	if isOwnershipSource(job.Args.Source) {
		if _, err := client.Insert(ctx, GraphArgs{}, nil); err != nil {
			return err
		}
	}
	if _, err := client.Insert(ctx, ResolveArgs{Limit: 50000}, nil); err != nil {
		return err
	}
	if _, err := client.Insert(ctx, DedupeArgs{}, nil); err != nil {
		return err
	}
	// Scoring is restricted to the touched entities and their ancestors (5.7).
	ancestors, err := w.d.DB.AncestorsOfMany(ctx, touched)
	if err != nil {
		return err
	}
	ids := dedupeIDs(append(touched, ancestors...))
	if _, err := client.Insert(ctx, RescoreArgs{EntityIDs: ids}, nil); err != nil {
		return err
	}

	w.d.Log.Info("ingest finished", "source", job.Args.Source,
		"loaded", stats.Loaded, "rejected", stats.Rejected,
		"touched_entities", len(touched), "rescore_entities", len(ids))
	return nil
}

func isOwnershipSource(name string) bool {
	for _, n := range registry.OwnershipNames() {
		if n == name {
			return true
		}
	}
	return false
}

// resolveWorker attaches unmatched incident parties to entities (5.3).
type resolveWorker struct {
	river.WorkerDefaults[ResolveArgs]
	d Deps
}

func (w *resolveWorker) Work(ctx context.Context, job *river.Job[ResolveArgs]) error {
	limit := job.Args.Limit
	if limit <= 0 {
		limit = 10000
	}
	parties, err := w.d.DB.PartiesToResolve(ctx, limit)
	if err != nil {
		return err
	}
	var auto, review, unmatched int
	for _, p := range parties {
		if err := ctx.Err(); err != nil {
			return err
		}
		res, err := w.d.Resolver.ApplyParty(ctx, p.IncidentID, p.RawName, p.Role, resolve.Hints{})
		if err != nil {
			return fmt.Errorf("resolve %q: %w", p.RawName, err)
		}
		switch res.Status {
		case db.MatchAuto, db.MatchConfirmed:
			auto++
		case db.MatchNeedsReview:
			review++
		default:
			unmatched++
		}
	}
	w.d.Log.Info("resolution pass complete", "considered", len(parties),
		"auto", auto, "needs_review", review, "unmatched", unmatched)
	return nil
}

// graphWorker rebuilds ownership consensus and the closure (5.2).
type graphWorker struct {
	river.WorkerDefaults[GraphArgs]
	d Deps
}

func (w *graphWorker) Work(ctx context.Context, job *river.Job[GraphArgs]) error {
	_, err := w.d.Graph.Rebuild(ctx)
	return err
}

// dedupeWorker merges incidents describing the same event (5.5).
type dedupeWorker struct {
	river.WorkerDefaults[DedupeArgs]
	d Deps
}

func (w *dedupeWorker) Work(ctx context.Context, job *river.Job[DedupeArgs]) error {
	_, err := w.d.Dedupe.Run(ctx)
	return err
}

// rescoreWorker recomputes scores, narrowly or in full (6, 5.7).
type rescoreWorker struct {
	river.WorkerDefaults[RescoreArgs]
	d Deps
}

func (w *rescoreWorker) Work(ctx context.Context, job *river.Job[RescoreArgs]) error {
	started := time.Now()
	var n int
	var err error
	if len(job.Args.EntityIDs) == 0 {
		n, err = w.d.Score.RescoreAll(ctx)
	} else {
		n, err = w.d.Score.Rescore(ctx, job.Args.EntityIDs)
	}
	if err != nil {
		return err
	}
	w.d.Log.Info("rescore complete", "entities", n,
		"duration", time.Since(started).Round(time.Millisecond))
	return nil
}

// stalenessWorker logs every source that has fallen behind its max_staleness, which
// is also what /v1/meta/sources reports (5.7).
type stalenessWorker struct {
	river.WorkerDefaults[StalenessArgs]
	d Deps
}

func (w *stalenessWorker) Work(ctx context.Context, job *river.Job[StalenessArgs]) error {
	srcs, err := w.d.DB.ListSources(ctx)
	if err != nil {
		return err
	}
	stale := 0
	for _, s := range srcs {
		if !s.Enabled || !s.Stale {
			continue
		}
		stale++
		w.d.Log.Error("source is stale", "source", s.Name,
			"max_staleness", s.MaxStaleness.String(), "last_success_at", s.LastSuccessAt)
	}
	if stale == 0 {
		w.d.Log.Info("every enabled source is fresh", "sources", len(srcs))
	}
	if w.d.Alerts != nil {
		if err := w.d.Alerts.Run(ctx); err != nil {
			w.d.Log.Error("alert check failed", "err", err)
		}
	}
	return nil
}

// cleanupProfilesWorker deletes anonymous profiles unviewed for 12 months (v2 E.4).
type cleanupProfilesWorker struct {
	river.WorkerDefaults[CleanupProfilesArgs]
	d Deps
}

func (w *cleanupProfilesWorker) Work(ctx context.Context, job *river.Job[CleanupProfilesArgs]) error {
	cutoff := time.Now().AddDate(0, -12, 0)
	deleted, err := w.d.DB.DeleteStaleProfiles(ctx, cutoff)
	if err != nil {
		return err
	}
	w.d.Log.Info("profile retention cleanup complete", "deleted", deleted, "cutoff", cutoff.Format("2006-01-02"))
	return nil
}

type politicsPositionsWorker struct {
	river.WorkerDefaults[PoliticsPositionsArgs]
	d Deps
}

func (w *politicsPositionsWorker) Work(ctx context.Context, job *river.Job[PoliticsPositionsArgs]) error {
	if w.d.Seeds == nil {
		return nil
	}
	cur := time.Now().Year()
	if cur%2 != 0 {
		cur++
	}
	if len(w.d.Seeds.QuizBills) > 0 {
		_, err := rollcall.ComputeCompanyPositionsFromBills(ctx, w.d.DB, w.d.Seeds.QuizBills,
			cur-2, cur, rollcall.DefaultMaxSDFromEnv(), w.d.Log)
		return err
	}
	_, err := rollcall.ComputeCompanyPositions(ctx, w.d.DB, w.d.Seeds.QuizPolitics.Statements,
		cur-2, cur, rollcall.DefaultMaxSDFromEnv(), w.d.Log)
	return err
}

type featuredChainsWorker struct {
	river.WorkerDefaults[FeaturedChainsArgs]
	d Deps
}

func (w *featuredChainsWorker) Work(ctx context.Context, job *river.Job[FeaturedChainsArgs]) error {
	chains, err := rollcall.RebuildFeaturedChains(ctx, w.d.DB, w.d.Scoring.Rollup.MaxDepth, 10, "")
	if err != nil {
		return err
	}
	w.d.Log.Info("featured chains rebuilt", "count", len(chains))
	return nil
}

type quizGateWorker struct {
	river.WorkerDefaults[QuizGateArgs]
	d Deps
}

func (w *quizGateWorker) Work(ctx context.Context, job *river.Job[QuizGateArgs]) error {
	if w.d.Seeds == nil {
		return nil
	}
	qcfg, err := quiz.LoadConfig("config/quiz.yaml")
	if err != nil {
		qcfg = quiz.DefaultConfig()
	}
	checks, err := quiz.CheckCases(ctx, w.d.DB, w.d.Seeds.QuizCases, time.Now().UTC())
	if err != nil {
		return err
	}
	for _, ch := range checks {
		if !ch.Active {
			w.d.Log.Warn("quiz case inactive", "case_id", ch.Case.ID,
				"issue", ch.Case.IssueCode, "reason", ch.Reason)
		}
	}
	decs, err := quiz.RunGate(ctx, w.d.DB, w.d.Seeds, qcfg, false)
	if err != nil {
		return err
	}
	avail := 0
	for _, d := range decs {
		if d.Available {
			avail++
		}
	}
	w.d.Log.Info("quiz issue availability gate updated", "available", avail, "total", len(decs))
	return nil
}

func dedupeIDs(ids []uuid.UUID) []uuid.UUID {
	seen := make(map[uuid.UUID]bool, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
