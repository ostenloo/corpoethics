package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Profile holds a user's issue weights and products. The UUID is an unguessable
// capability link: there is no auth in v1 (spec 7).
type Profile struct {
	ID             uuid.UUID          `json:"id"`
	CreatedAt      time.Time          `json:"created_at"`
	UpdatedAt      time.Time          `json:"updated_at"`
	IssueWeights   map[string]float64 `json:"issue_weights"`
	PoliticalPrefs *PoliticalPrefs    `json:"political_prefs,omitempty"`
	Dealbreakers   []string           `json:"dealbreakers"`
	Items          []ProfileItem      `json:"items,omitempty"`
}

// PoliticalPrefs records which parties, if any, the user objects to funding. With
// none set, politics is shown as facts only and given no score (6.7).
type PoliticalPrefs struct {
	OpposeParties []string `json:"oppose_parties"`
}

// ProfileItem is one product or brand the user named.
type ProfileItem struct {
	RawInput   string     `json:"raw_input"`
	EntityID   *uuid.UUID `json:"entity_id"`
	Confidence *float64   `json:"resolve_confidence,omitempty"`
	Usage      *string    `json:"usage,omitempty"`
}

// InsertProfile creates a profile.
func (d *DB) InsertProfile(ctx context.Context, p Profile) (Profile, error) {
	weights, err := json.Marshal(p.IssueWeights)
	if err != nil {
		return p, err
	}
	var prefs []byte
	if p.PoliticalPrefs != nil {
		if prefs, err = json.Marshal(p.PoliticalPrefs); err != nil {
			return p, err
		}
	}
	if p.Dealbreakers == nil {
		p.Dealbreakers = []string{}
	}
	err = d.Pool.QueryRow(ctx, d.q.get("InsertProfile"), weights, prefs, p.Dealbreakers).
		Scan(&p.ID, &p.CreatedAt)
	p.UpdatedAt = p.CreatedAt
	return p, err
}

// GetProfile loads a profile and its items.
func (d *DB) GetProfile(ctx context.Context, id uuid.UUID) (Profile, error) {
	var p Profile
	var weights, prefs []byte
	err := d.Pool.QueryRow(ctx, d.q.get("GetProfile"), id).
		Scan(&p.ID, &p.CreatedAt, &p.UpdatedAt, &weights, &prefs, &p.Dealbreakers)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if err := json.Unmarshal(weights, &p.IssueWeights); err != nil {
		return p, err
	}
	if len(prefs) > 0 {
		var pp PoliticalPrefs
		if err := json.Unmarshal(prefs, &pp); err != nil {
			return p, err
		}
		p.PoliticalPrefs = &pp
	}
	items, err := d.ListProfileItems(ctx, id)
	if err != nil {
		return p, err
	}
	p.Items = items
	return p, nil
}

// UpdateProfile patches weights, political preferences or dealbreakers. A nil field
// is left unchanged.
func (d *DB) UpdateProfile(ctx context.Context, id uuid.UUID, weights map[string]float64, prefs *PoliticalPrefs, dealbreakers []string) error {
	var w, pp []byte
	var err error
	if weights != nil {
		if w, err = json.Marshal(weights); err != nil {
			return err
		}
	}
	if prefs != nil {
		if pp, err = json.Marshal(prefs); err != nil {
			return err
		}
	}
	_, err = d.Pool.Exec(ctx, d.q.get("UpdateProfile"), id, w, pp, dealbreakers)
	return err
}

// DeleteProfile is a hard delete (DELETE /v1/profiles/{id}).
func (d *DB) DeleteProfile(ctx context.Context, id uuid.UUID) (bool, error) {
	tag, err := d.Pool.Exec(ctx, d.q.get("DeleteProfile"), id)
	return tag.RowsAffected() > 0, err
}

// UpsertProfileItem adds or confirms one product.
func (d *DB) UpsertProfileItem(ctx context.Context, profileID uuid.UUID, it ProfileItem) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertProfileItem"), profileID, it.RawInput,
		it.EntityID, it.Confidence, it.Usage)
	return err
}

// ListProfileItems returns a profile's products.
func (d *DB) ListProfileItems(ctx context.Context, profileID uuid.UUID) ([]ProfileItem, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("ListProfileItems"), profileID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProfileItem{}
	for rows.Next() {
		var it ProfileItem
		if err := rows.Scan(&it.RawInput, &it.EntityID, &it.Confidence, &it.Usage); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// DeleteProfileItem removes one product from a profile.
func (d *DB) DeleteProfileItem(ctx context.Context, profileID uuid.UUID, rawInput string) error {
	_, err := d.Pool.Exec(ctx, d.q.get("DeleteProfileItem"), profileID, rawInput)
	return err
}

// RecordUnresolvedInput logs an input no candidate matched, for `ce review aliases`
// (5.6).
func (d *DB) RecordUnresolvedInput(ctx context.Context, norm, rawExample string) error {
	if norm == "" {
		return nil
	}
	_, err := d.Pool.Exec(ctx, d.q.get("RecordUnresolvedInput"), norm, rawExample)
	return err
}

// UnresolvedInput is one unmatched user input and how often it has been seen.
type UnresolvedInput struct {
	Norm       string    `json:"norm"`
	RawExample string    `json:"raw_example"`
	SeenCount  int       `json:"seen_count"`
	FirstSeen  time.Time `json:"first_seen"`
	LastSeen   time.Time `json:"last_seen"`
}

// TopUnresolvedInputs lists the most-seen unmatched inputs.
func (d *DB) TopUnresolvedInputs(ctx context.Context, limit int) ([]UnresolvedInput, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("TopUnresolvedInputs"), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UnresolvedInput{}
	for rows.Next() {
		var u UnresolvedInput
		if err := rows.Scan(&u.Norm, &u.RawExample, &u.SeenCount, &u.FirstSeen, &u.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ResolveUnresolvedInput clears an input once it has been attached to an entity.
func (d *DB) ResolveUnresolvedInput(ctx context.Context, norm string) error {
	_, err := d.Pool.Exec(ctx, d.q.get("DeleteUnresolvedInput"), norm)
	return err
}

// TouchProfileLastViewed stamps last_viewed_at when a profile or report is read,
// resetting the 12-month retention clock (spec v2 E.4).
func (d *DB) TouchProfileLastViewed(ctx context.Context, id uuid.UUID) error {
	_, err := d.Pool.Exec(ctx, d.q.get("TouchProfileLastViewed"), id)
	return err
}

// DeleteStaleProfiles removes profiles that have not been opened since olderThan.
func (d *DB) DeleteStaleProfiles(ctx context.Context, olderThan time.Time) (int64, error) {
	tag, err := d.Pool.Exec(ctx, d.q.get("DeleteStaleProfiles"), olderThan)
	return tag.RowsAffected(), err
}
