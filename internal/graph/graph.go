// Package graph reconciles the ownership sources and rebuilds the controlling-chain
// closure, sending whatever it cannot settle to the review queue (spec 5.2).
package graph

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
)

// Builder rebuilds the consensus view and the closure table.
type Builder struct {
	DB       *db.DB
	Log      *slog.Logger
	MaxDepth int
}

// New builds a graph builder. maxDepth caps the recursive closure walk.
func New(d *db.DB, log *slog.Logger, maxDepth int) *Builder {
	if maxDepth <= 0 {
		maxDepth = 12
	}
	return &Builder{DB: d, Log: log, MaxDepth: maxDepth}
}

// Result reports what a rebuild produced.
type Result struct {
	ClosureRows int64
	Conflicts   int
	Cycles      int
	Queued      int
	Duration    time.Duration
}

// Rebuild recomputes consensus, then the closure, then queues every conflict and
// cycle for a human. It runs nightly and after any ownership ingest (5.7).
func (b *Builder) Rebuild(ctx context.Context) (Result, error) {
	started := time.Now()
	var res Result

	if err := b.DB.RefreshConsensus(ctx); err != nil {
		return res, fmt.Errorf("refresh consensus: %w", err)
	}
	rows, err := b.DB.RebuildClosure(ctx, b.MaxDepth)
	if err != nil {
		return res, fmt.Errorf("rebuild closure: %w", err)
	}
	res.ClosureRows = rows

	if err := b.DB.RefreshConsumerParents(ctx); err != nil {
		b.Log.Warn("refresh consumer_parents failed", "err", err)
	}

	// Conflicts: two sources name different current controlling parents. The higher
	// authority already won in the view; the disagreement still needs a human,
	// because the usual cause is a source that has not caught up with an
	// acquisition or a spin-off (5.2).
	conflicts, err := b.DB.ConflictChildren(ctx)
	if err != nil {
		return res, fmt.Errorf("list conflicts: %w", err)
	}
	res.Conflicts = len(conflicts)
	queued, err := b.queue(ctx, db.ReviewOwnershipConflict, conflicts)
	if err != nil {
		return res, err
	}
	res.Queued += queued

	// Cycles: the closure walk refuses to revisit a node, which breaks the cycle at
	// whichever edge it reached last. The cycle itself is still wrong data.
	cycles, err := b.DB.CycleChildren(ctx)
	if err != nil {
		return res, fmt.Errorf("list cycles: %w", err)
	}
	res.Cycles = len(cycles)
	queued, err = b.queue(ctx, db.ReviewOwnershipCycle, cycles)
	if err != nil {
		return res, err
	}
	res.Queued += queued

	res.Duration = time.Since(started)
	b.Log.Info("ownership graph rebuilt",
		"closure_rows", res.ClosureRows, "conflicts", res.Conflicts,
		"cycles", res.Cycles, "queued_for_review", res.Queued,
		"duration", res.Duration.Round(time.Millisecond))
	return res, nil
}

// queue adds one review item per affected child, with the competing claims attached
// so `ce review` can show them without another query.
func (b *Builder) queue(ctx context.Context, kind string, children []uuid.UUID) (int, error) {
	queued := 0
	for _, child := range children {
		entity, err := b.DB.GetEntity(ctx, child)
		if err != nil {
			if err == db.ErrNotFound {
				continue
			}
			return queued, err
		}
		claims, err := b.consensusRows(ctx, child)
		if err != nil {
			return queued, err
		}
		_, created, err := b.DB.EnqueueReview(ctx, kind, map[string]any{
			"entity_id": child,
			"name":      entity.Name,
			"kind":      string(entity.Kind),
		}, claims)
		if err != nil {
			return queued, fmt.Errorf("queue %s for %s: %w", kind, child, err)
		}
		if created {
			queued++
		}
	}
	return queued, nil
}

// claim is one source's assertion about a child's parent.
type claim struct {
	ParentID    uuid.UUID  `json:"parent_id"`
	ParentName  string     `json:"parent_name"`
	Relation    string     `json:"relation"`
	StakePct    *float64   `json:"stake_pct,omitempty"`
	ValidFrom   *time.Time `json:"valid_from,omitempty"`
	Controlling bool       `json:"controlling"`
	Authority   int16      `json:"authority"`
	Sources     []string   `json:"sources"`
	Chosen      bool       `json:"chosen"`
}

func (b *Builder) consensusRows(ctx context.Context, child uuid.UUID) ([]claim, error) {
	rows, err := b.DB.Pool.Query(ctx, b.DB.SQL("ConsensusForChild"), child)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []claim
	var parentIDs []uuid.UUID
	for rows.Next() {
		var c claim
		var conflict bool
		if err := rows.Scan(&c.ParentID, &c.Relation, &c.StakePct, &c.ValidFrom,
			&c.Controlling, &c.Authority, &c.Sources, &c.Chosen, &conflict); err != nil {
			return nil, err
		}
		out = append(out, c)
		parentIDs = append(parentIDs, c.ParentID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	names, err := b.DB.GetEntities(ctx, parentIDs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if e, ok := names[out[i].ParentID]; ok {
			out[i].ParentName = e.Name
		}
	}
	return out, nil
}
