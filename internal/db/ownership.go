package db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Ownership relations (spec 4).
const (
	RelSubsidiary = "subsidiary"
	RelBrandOf    = "brand_of"
	RelProductOf  = "product_of"
	RelStake      = "stake"
)

// OwnershipEdge is one sourced, time-bounded ownership claim.
type OwnershipEdge struct {
	ChildID        uuid.UUID
	ParentID       uuid.UUID
	Relation       string
	StakePct       *float64
	ValidFrom      *time.Time
	ValidTo        *time.Time
	SourceID       int16
	SourceRecordID string
	RawFileID      *int64
}

// UpsertOwnershipEdge stores an edge idempotently: re-running a source over the same
// raw batch leaves the same rows.
func (d *DB) UpsertOwnershipEdge(ctx context.Context, e OwnershipEdge) (int64, error) {
	if e.ChildID == e.ParentID {
		return 0, fmt.Errorf("self-ownership edge for %s", e.ChildID)
	}
	var id int64
	err := d.Pool.QueryRow(ctx, d.q.get("UpsertOwnershipEdge"),
		e.ChildID, e.ParentID, e.Relation, e.StakePct, e.ValidFrom, e.ValidTo,
		e.SourceID, e.SourceRecordID, e.RawFileID).Scan(&id)
	return id, err
}

// RefreshConsensus recomputes the consensus view. CONCURRENTLY keeps readers served,
// but needs a populated view, so the first refresh falls back to the blocking form.
func (d *DB) RefreshConsensus(ctx context.Context) error {
	if _, err := d.Pool.Exec(ctx, d.q.get("RefreshConsensus")); err != nil {
		if _, err2 := d.Pool.Exec(ctx, d.q.get("RefreshConsensusBlocking")); err2 != nil {
			return fmt.Errorf("refresh consensus: %w (concurrent attempt: %v)", err2, err)
		}
	}
	return nil
}

// RebuildClosure recomputes the controlling-chain closure and swaps it in atomically.
// DELETE + INSERT inside one transaction means readers keep seeing the previous graph
// until commit and never observe a half-built one, without the ACCESS EXCLUSIVE lock
// a TRUNCATE would take.
func (d *DB) RebuildClosure(ctx context.Context, maxDepth int) (int64, error) {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, d.q.get("DeleteClosure")); err != nil {
		return 0, fmt.Errorf("clear closure: %w", err)
	}
	tag, err := tx.Exec(ctx, d.q.get("BuildClosureSeed"))
	if err != nil {
		return 0, fmt.Errorf("build closure depth 1: %w", err)
	}
	total := tag.RowsAffected()
	for depth := 2; depth <= maxDepth; depth++ {
		step, err := tx.Exec(ctx, d.q.get("BuildClosureStep"), depth)
		if err != nil {
			return 0, fmt.Errorf("build closure depth %d: %w", depth, err)
		}
		n := step.RowsAffected()
		total += n
		if n == 0 {
			break
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return total, nil
}

// CycleChildren lists entities caught in an ownership cycle, for review (5.2).
func (d *DB) CycleChildren(ctx context.Context) ([]uuid.UUID, error) {
	return d.uuidList(ctx, "CycleChildren")
}

// ConflictChildren lists children whose sources disagree on the controlling parent.
func (d *DB) ConflictChildren(ctx context.Context) ([]uuid.UUID, error) {
	return d.uuidList(ctx, "ConflictChildren")
}

func (d *DB) uuidList(ctx context.Context, query string, args ...any) ([]uuid.UUID, error) {
	rows, err := d.Pool.Query(ctx, d.q.get(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LineageStep is one rung of the chain from an entity up to its ultimate parent.
type LineageStep struct {
	Depth    int        `json:"depth"`
	ID       uuid.UUID  `json:"id"`
	Slug     string     `json:"slug"`
	Name     string     `json:"name"`
	Kind     string     `json:"kind"`
	Relation string     `json:"relation"`
	StakePct *float64   `json:"stake_pct,omitempty"`
	Since    *time.Time `json:"since"`
	Sources  []string   `json:"sources"`
	Conflict bool       `json:"conflict"`
	Minority bool       `json:"minority,omitempty"`
}

// Lineage returns the controlling chain above an entity, nearest parent first.
func (d *DB) Lineage(ctx context.Context, id uuid.UUID, maxDepth int) ([]LineageStep, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("Lineage"), id, maxDepth)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LineageStep{}
	for rows.Next() {
		var s LineageStep
		if err := rows.Scan(&s.Depth, &s.ID, &s.Slug, &s.Name, &s.Kind, &s.Relation, &s.StakePct,
			&s.Since, &s.Sources, &s.Conflict); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// MinorityOwners lists partial owners, which are shown but never walked for roll-up.
func (d *DB) MinorityOwners(ctx context.Context, id uuid.UUID) ([]LineageStep, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("MinorityOwners"), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LineageStep{}
	for rows.Next() {
		s := LineageStep{Minority: true}
		if err := rows.Scan(&s.ID, &s.Slug, &s.Name, &s.Kind, &s.Relation, &s.StakePct, &s.Since, &s.Sources); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// UltimateParent returns the top of the controlling chain, or the entity itself when
// it has no parent. That is where the money goes, so it carries the group score (6.5).
func (d *DB) UltimateParent(ctx context.Context, id uuid.UUID) (uuid.UUID, error) {
	var out uuid.UUID
	err := d.Pool.QueryRow(ctx, d.q.get("UltimateParent"), id).Scan(&out)
	return out, err
}

// Descendant is a controlled entity below an ancestor.
type Descendant struct {
	ID             uuid.UUID  `json:"id"`
	Slug           string     `json:"slug,omitempty"`
	Name           string     `json:"name,omitempty"`
	Kind           string     `json:"kind,omitempty"`
	Depth          int        `json:"depth"`
	EffectiveStake *float64   `json:"effective_stake,omitempty"`
	AcquiredOn     *time.Time `json:"acquired_on,omitempty"`
}

// Subsidiaries pages the descendants of an entity (GET /subsidiaries).
func (d *DB) Subsidiaries(ctx context.Context, id uuid.UUID, maxDepth int, after *uuid.UUID, limit int) ([]Descendant, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("Subsidiaries"), id, maxDepth, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Descendant{}
	for rows.Next() {
		var s Descendant
		if err := rows.Scan(&s.ID, &s.Slug, &s.Name, &s.Kind, &s.Depth, &s.EffectiveStake, &s.AcquiredOn); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// DescendantsOf returns the closure rows under an entity, for score roll-up (6.3).
func (d *DB) DescendantsOf(ctx context.Context, id uuid.UUID) ([]Descendant, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("DescendantsOf"), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Descendant{}
	for rows.Next() {
		var s Descendant
		if err := rows.Scan(&s.ID, &s.Depth, &s.EffectiveStake, &s.AcquiredOn); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// AncestorsOfMany returns every ancestor of the given entities, so an ingest can
// rescore exactly the entities it touched and their parents (5.7).
func (d *DB) AncestorsOfMany(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return d.uuidList(ctx, "AncestorsOfMany", ids)
}

// EdgeCountsBySource is printed by `ce bootstrap` (5.1).
func (d *DB) EdgeCountsBySource(ctx context.Context) (map[string]int64, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("EdgeCountsBySource"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var name string
		var n int64
		if err := rows.Scan(&name, &n); err != nil {
			return nil, err
		}
		out[name] = n
	}
	return out, rows.Err()
}

// ClosureSize reports how many ancestor/descendant pairs the graph holds.
func (d *DB) ClosureSize(ctx context.Context) (int64, error) {
	var n int64
	err := d.Pool.QueryRow(ctx, d.q.get("ClosureSize")).Scan(&n)
	return n, err
}

// DescendantsOfMany returns closure rows for many ancestors in one round trip, keyed
// by ancestor. The scoring engine uses it to score entities in batches.
func (d *DB) DescendantsOfMany(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]Descendant, error) {
	out := map[uuid.UUID][]Descendant{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("DescendantsOfMany"), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ancestor uuid.UUID
		var s Descendant
		if err := rows.Scan(&ancestor, &s.ID, &s.Depth, &s.EffectiveStake, &s.AcquiredOn); err != nil {
			return nil, err
		}
		out[ancestor] = append(out[ancestor], s)
	}
	return out, rows.Err()
}

// Universe records whether an entity sits inside the v1 sources' coverage universe.
type Universe struct {
	DirectUS     bool
	USRegistrant bool
	USDescendant bool
}

// InUniverse reports whether a US federal source could have covered this entity at
// all. Direct membership makes an absence of incidents meaningful; inferred
// membership does not.
func (u Universe) InUniverse() bool { return u.Direct() || u.USDescendant }

// Direct reports membership we can stand behind: a US country code or a US
// registration identifier.
func (u Universe) Direct() bool { return u.DirectUS || u.USRegistrant }

// UniverseFlags loads coverage-universe flags for a batch of entities.
func (d *DB) UniverseFlags(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]Universe, error) {
	out := map[uuid.UUID]Universe{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("USUniverseFlags"), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var u Universe
		var direct *bool
		if err := rows.Scan(&id, &direct, &u.USRegistrant, &u.USDescendant); err != nil {
			return nil, err
		}
		u.DirectUS = direct != nil && *direct
		out[id] = u
	}
	return out, rows.Err()
}

// UltimateParentsOfMany resolves the top of the chain for many entities at once. The
// report assembles dozens of items, and one query per item is what pushes it past its
// latency budget.
func (d *DB) UltimateParentsOfMany(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]uuid.UUID, error) {
	out := map[uuid.UUID]uuid.UUID{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("UltimateParentsOfMany"), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, top uuid.UUID
		if err := rows.Scan(&id, &top); err != nil {
			return nil, err
		}
		out[id] = top
	}
	return out, rows.Err()
}
