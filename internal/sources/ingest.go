package sources

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ostenloo/corpoethics/internal/db"
)

// Base is embedded by every adapter. It carries the shared dependencies and the id
// of the run in progress, which the runner stamps before calling Fetch.
type Base struct {
	Store  *RawStore
	Loader *Loader
	RunID  int64
}

// SetRun stamps the current run. It satisfies RunAware.
func (b *Base) SetRun(runID int64) { b.RunID = runID }

// Load delegates to the shared loader, so an adapter gets Source.Load for free.
func (b *Base) Load(ctx context.Context, tx pgx.Tx, rec Record) error {
	return b.Loader.Load(ctx, tx, rec)
}

// RunAware is implemented by adapters that need the run id (every adapter that
// writes raw files).
type RunAware interface {
	SetRun(runID int64)
}

// PostRunner is an optional hook for adapters that emit summary review items
// (e.g. top unmatched employers in fec_indiv) after all records have been loaded.
type PostRunner interface {
	PostRun(ctx context.Context) error
}

// Stats is the outcome of one ingest run.
type Stats struct {
	Source  string
	RunID   int64
	Fetched int
	Loaded  int
	// Rejected counts records the run could not read: a malformed row, a reference
	// the graph cannot place. A high rate means something is wrong.
	Rejected int
	// Skipped counts records the source deliberately declined to emit. A known drop
	// rate is health, not degradation, so these never make a run partial.
	Skipped  int
	Duration time.Duration
	Status   db.RunStatus
}

// maxRejectRatio is how much of a batch may fail to read before the run is called
// partial rather than ok. A source that changed shape should be visible, not silently
// thin. Deliberate skips are excluded: see Stats.Skipped.
const maxRejectRatio = 0.02

// Runner executes one source end to end: fetch, store raw, parse, upsert.
type Runner struct {
	DB        *db.DB
	Log       *slog.Logger
	BatchSize int
	// MaxRejectsLogged caps the per-run rejection log so a broken parse does not
	// fill the disk with identical lines.
	MaxRejectsLogged int
}

// NewRunner builds an ingest runner.
func NewRunner(d *db.DB, log *slog.Logger) *Runner {
	return &Runner{DB: d, Log: log, BatchSize: 1000, MaxRejectsLogged: 25}
}

// Run ingests one source. Records are committed in batches, so a long bulk load makes
// progress that a later failure does not discard, and every record is upserted on
// (source, source_record_id) so a repeated run is a no-op.
func (r *Runner) Run(ctx context.Context, src Source) (Stats, error) {
	started := time.Now()
	stats := Stats{Source: src.Name()}

	sourceID, err := r.DB.SourceIDByName(ctx, src.Name())
	if err != nil {
		return stats, err
	}
	since, err := r.DB.LastSuccessfulRun(ctx, sourceID)
	if err != nil {
		return stats, err
	}
	runID, err := r.DB.StartRun(ctx, sourceID)
	if err != nil {
		return stats, err
	}
	stats.RunID = runID
	log := r.Log.With("source", src.Name(), "run_id", runID)

	finish := func(status db.RunStatus, runErr error) (Stats, error) {
		stats.Status = status
		stats.Duration = time.Since(started)
		if err := r.DB.FinishRun(ctx, runID, sourceID, status, stats.Fetched,
			stats.Loaded, stats.Rejected, stats.Skipped, runErr); err != nil {
			log.Error("could not close run", "err", err)
		}
		return stats, runErr
	}

	if ra, ok := src.(RunAware); ok {
		ra.SetRun(runID)
	}

	log.Info("fetching", "since", since)
	batch, err := src.Fetch(ctx, since)
	if err != nil {
		return finish(db.RunFailed, fmt.Errorf("fetch: %w", err))
	}
	batch.RunID = runID
	stats.Fetched = len(batch.Files)

	var pending []Record
	flush := func() error {
		if len(pending) == 0 {
			return nil
		}
		tx, err := r.DB.Pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		for _, rec := range pending {
			if err := src.Load(ctx, tx, rec); err != nil {
				// A record the graph cannot place yet is dropped rather than
				// guessed at; a real error fails the batch.
				if errors.Is(err, ErrSkip) {
					stats.Skipped++
					continue
				}
				if errors.Is(err, ErrUnknownEntity) || errors.Is(err, ErrAmbiguousEntity) {
					stats.Rejected++
					r.logReject(log, rec, err, stats.Rejected)
					continue
				}
				return fmt.Errorf("load %s: %w", rec.RecordID(), err)
			}
			stats.Loaded++
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		pending = pending[:0]
		return nil
	}

	for rec, parseErr := range src.Parse(ctx, batch) {
		if parseErr != nil {
			// A record the source chose not to emit is counted and passed over; a
			// malformed one is rejected. Either way the run continues.
			if errors.Is(parseErr, ErrSkip) {
				stats.Skipped++
				continue
			}
			stats.Rejected++
			r.logReject(log, nil, parseErr, stats.Rejected)
			continue
		}
		pending = append(pending, rec)
		if len(pending) >= r.BatchSize {
			if err := flush(); err != nil {
				return finish(db.RunFailed, err)
			}
			log.Info("progress", "loaded", stats.Loaded,
				"skipped", stats.Skipped, "rejected", stats.Rejected)
		}
		if err := ctx.Err(); err != nil {
			return finish(db.RunFailed, err)
		}
	}
	if err := flush(); err != nil {
		return finish(db.RunFailed, err)
	}
	if pr, ok := src.(PostRunner); ok {
		if err := pr.PostRun(ctx); err != nil {
			log.Warn("post-run hook failed", "err", err)
		}
	}

	status := db.RunOK
	if batch.Partial {
		status = db.RunPartial
	}
	readable := stats.Loaded + stats.Rejected
	if readable > 0 && float64(stats.Rejected)/float64(readable) > maxRejectRatio {
		status = db.RunPartial
		log.Warn("run partial: too many records could not be read",
			"loaded", stats.Loaded, "rejected", stats.Rejected)
	}
	// Spec v6 §6: log how many matched records roll up through a conflicting chain.
	if conflicts, err := r.DB.ConflictingChainMatchesForSource(ctx, sourceID); err == nil && conflicts > 0 {
		log.Info("conflicting ownership chains", "conflicting_chain_matches", conflicts)
	}
	log.Info("ingest complete", "status", status, "fetched", stats.Fetched,
		"loaded", stats.Loaded, "skipped", stats.Skipped, "rejected", stats.Rejected,
		"duration", time.Since(started).Round(time.Millisecond))
	return finish(status, nil)
}

func (r *Runner) logReject(log *slog.Logger, rec Record, err error, n int) {
	if n > r.MaxRejectsLogged {
		return
	}
	id := ""
	if rec != nil {
		id = rec.RecordID()
	}
	log.Warn("record rejected", "record_id", id, "err", err)
	if n == r.MaxRejectsLogged {
		log.Warn("further rejections will not be logged for this run", "limit", r.MaxRejectsLogged)
	}
}
