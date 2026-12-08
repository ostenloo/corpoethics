package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Review item kinds (spec 5.2, 5.3, 5.5; spec v2 E.2, A).
const (
	ReviewPartyMatch        = "party_match"
	ReviewOwnershipConflict = "ownership_conflict"
	ReviewOwnershipCycle    = "ownership_cycle"
	ReviewDedupe            = "dedupe"
	ReviewIdentifierClash   = "identifier_clash"
	ReviewFeedback          = "feedback"
	ReviewExtraction        = "extraction"
)

// ReviewItem is one thing a human has to decide.
type ReviewItem struct {
	ID         int64           `json:"id"`
	Kind       string          `json:"kind"`
	Subject    json.RawMessage `json:"subject"`
	Candidates json.RawMessage `json:"candidates,omitempty"`
	Status     string          `json:"status"`
	Decision   json.RawMessage `json:"decision,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
	DecidedAt  *time.Time      `json:"decided_at,omitempty"`
}

// EnqueueReview adds an item unless an identical open one already exists. It returns
// false when the item was already queued.
func (d *DB) EnqueueReview(ctx context.Context, kind string, subject, candidates any) (int64, bool, error) {
	subjectJSON, err := json.Marshal(subject)
	if err != nil {
		return 0, false, err
	}
	var candJSON []byte
	if candidates != nil {
		if candJSON, err = json.Marshal(candidates); err != nil {
			return 0, false, err
		}
	}
	var id int64
	err = d.Pool.QueryRow(ctx, d.q.get("EnqueueReview"), kind, subjectJSON, candJSON).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil // already open
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// ListOpenReview pages the open queue, optionally filtered by kind.
func (d *DB) ListOpenReview(ctx context.Context, kind *string, after *int64, limit int) ([]ReviewItem, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("ListOpenReview"), kind, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ReviewItem{}
	for rows.Next() {
		it := ReviewItem{Status: "open"}
		if err := rows.Scan(&it.ID, &it.Kind, &it.Subject, &it.Candidates, &it.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// GetReviewItem loads one queue item.
func (d *DB) GetReviewItem(ctx context.Context, id int64) (ReviewItem, error) {
	var it ReviewItem
	err := d.Pool.QueryRow(ctx, d.q.get("GetReviewItem"), id).Scan(&it.ID, &it.Kind,
		&it.Subject, &it.Candidates, &it.Status, &it.Decision, &it.CreatedAt, &it.DecidedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return it, ErrNotFound
	}
	return it, err
}

// DecideReview records a decision. Every decision is stored and reused (5.3).
func (d *DB) DecideReview(ctx context.Context, id int64, status string, decision any) error {
	raw, err := json.Marshal(decision)
	if err != nil {
		return err
	}
	_, err = d.Pool.Exec(ctx, d.q.get("DecideReview"), id, status, raw)
	return err
}

// CountOpenReviewByKind summarises the backlog.
func (d *DB) CountOpenReviewByKind(ctx context.Context) (map[string]int64, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("CountOpenReviewByKind"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var k string
		var n int64
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// CountDecidedReviewSince counts how many items a reviewer has decided since the
// given time (e.g. last hour, shown in the admin review UI).
func (d *DB) CountDecidedReviewSince(ctx context.Context, since time.Time) (int64, error) {
	var n int64
	err := d.Pool.QueryRow(ctx, d.q.get("CountDecidedReviewSince"), since).Scan(&n)
	return n, err
}
