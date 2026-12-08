package db

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Feedback is a public error report filed against an entity, incident, or report
// (spec v2 E.2).
type Feedback struct {
	ID         int64     `json:"id"`
	TargetKind string    `json:"target_kind"`
	TargetID   uuid.UUID `json:"target_id"`
	Reason     string    `json:"reason"`
	Message    string    `json:"message"`
	Email      *string   `json:"email,omitempty"`
	IPHash     string    `json:"-"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
}

// Correction is a reviewed override layered on top of source data so re-ingest
// never erases a human fix (spec v2 E.2).
type Correction struct {
	ID         int64           `json:"id"`
	TargetKind string          `json:"target_kind"`
	TargetID   uuid.UUID       `json:"target_id"`
	Field      string          `json:"field"`
	OldValue   json.RawMessage `json:"old_value,omitempty"`
	NewValue   json.RawMessage `json:"new_value"`
	Reason     string          `json:"reason"`
	DecidedAt  time.Time       `json:"decided_at"`
}

// InsertFeedback stores a public error report.
func (d *DB) InsertFeedback(ctx context.Context, f Feedback) (Feedback, error) {
	f.Status = "open"
	err := d.Pool.QueryRow(ctx, d.q.get("InsertFeedback"),
		f.TargetKind, f.TargetID, f.Reason, f.Message, f.Email, f.IPHash).
		Scan(&f.ID, &f.CreatedAt)
	return f, err
}

// CountFeedbackByIPSince counts reports from one hashed IP since the given time,
// used to enforce the 5-per-IP-per-day rate limit.
func (d *DB) CountFeedbackByIPSince(ctx context.Context, ipHash string, since time.Time) (int64, error) {
	var n int64
	err := d.Pool.QueryRow(ctx, d.q.get("CountFeedbackByIPSince"), ipHash, since).Scan(&n)
	return n, err
}

// UpdateFeedbackStatus records whether a report was accepted or rejected.
func (d *DB) UpdateFeedbackStatus(ctx context.Context, id int64, status string) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpdateFeedbackStatus"), id, status)
	return err
}

// InsertCorrection stores a human correction.
func (d *DB) InsertCorrection(ctx context.Context, c Correction) (Correction, error) {
	err := d.Pool.QueryRow(ctx, d.q.get("InsertCorrection"),
		c.TargetKind, c.TargetID, c.Field, c.OldValue, c.NewValue, c.Reason).
		Scan(&c.ID, &c.DecidedAt)
	return c, err
}

// ListCorrections returns recent corrections, optionally filtered by target.
func (d *DB) ListCorrections(ctx context.Context, targetKind *string, targetID *uuid.UUID, limit int) ([]Correction, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("ListCorrections"), targetKind, targetID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Correction{}
	for rows.Next() {
		var c Correction
		if err := rows.Scan(&c.ID, &c.TargetKind, &c.TargetID, &c.Field, &c.OldValue, &c.NewValue, &c.Reason, &c.DecidedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CorrectionsForTargets loads corrections for a set of entities or incidents,
// ordered oldest-first so applying them in order leaves the latest value winning.
func (d *DB) CorrectionsForTargets(ctx context.Context, targetKind string, ids []uuid.UUID) (map[uuid.UUID][]Correction, error) {
	out := map[uuid.UUID][]Correction{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("CorrectionsForTargets"), targetKind, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Correction
		if err := rows.Scan(&c.ID, &c.TargetKind, &c.TargetID, &c.Field, &c.OldValue, &c.NewValue, &c.Reason, &c.DecidedAt); err != nil {
			return nil, err
		}
		out[c.TargetID] = append(out[c.TargetID], c)
	}
	return out, rows.Err()
}
