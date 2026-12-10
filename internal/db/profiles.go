package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PoliticalPosition holds a user's computed position on the two axes (-100..100).
// Nil on an axis means fewer than 2 non-skipped answers on that axis.
type PoliticalPosition struct {
	Economy *float64 `json:"economy"`
	Choices *float64 `json:"choices"`
}

// Profile holds a user's quiz answers, issue weights, products, and edit-key hash.
type Profile struct {
	ID                uuid.UUID          `json:"id"`
	CreatedAt         time.Time          `json:"created_at"`
	UpdatedAt         time.Time          `json:"updated_at"`
	IssueWeights      map[string]float64 `json:"issue_weights"`
	PoliticalPrefs    *PoliticalPrefs    `json:"political_prefs,omitempty"`
	Dealbreakers      []string           `json:"dealbreakers,omitempty"`
	Mode              *string            `json:"mode,omitempty"`
	Length            *string            `json:"length,omitempty"`
	ValuesAnswers     map[string]int     `json:"values_answers,omitempty"`
	PoliticsAnswers   map[string]any     `json:"politics_answers,omitempty"`
	PoliticalPosition *PoliticalPosition `json:"political_position,omitempty"`
	FitPoliticsWeight float64            `json:"fit_politics_weight"`
	EditTokenHash     []byte             `json:"-"`
	Items             []ProfileItem      `json:"items,omitempty"`
}

// PoliticalPrefs records which parties, if any, the user objects to funding (legacy v1/v2).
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

// ProfilePatch carries optional updates for PATCH /v1/profiles/{id}.
type ProfilePatch struct {
	IssueWeights      map[string]float64
	PoliticalPrefs    *PoliticalPrefs
	Dealbreakers      []string
	Mode              *string
	Length            *string
	ValuesAnswers     map[string]int
	PoliticsAnswers   map[string]any
	PoliticalPosition *PoliticalPosition
	FitPoliticsWeight *float64
}

// InsertProfile creates a profile.
func (d *DB) InsertProfile(ctx context.Context, p Profile) (Profile, error) {
	if p.IssueWeights == nil {
		p.IssueWeights = map[string]float64{}
	}
	weights, err := json.Marshal(p.IssueWeights)
	if err != nil {
		return p, err
	}
	var prefs, valAns, polAns, polPos []byte
	if p.PoliticalPrefs != nil {
		if prefs, err = json.Marshal(p.PoliticalPrefs); err != nil {
			return p, err
		}
	}
	if p.ValuesAnswers != nil {
		if valAns, err = json.Marshal(p.ValuesAnswers); err != nil {
			return p, err
		}
	}
	if p.PoliticsAnswers != nil {
		if polAns, err = json.Marshal(p.PoliticsAnswers); err != nil {
			return p, err
		}
	}
	if p.PoliticalPosition != nil {
		if polPos, err = json.Marshal(p.PoliticalPosition); err != nil {
			return p, err
		}
	}
	if p.Dealbreakers == nil {
		p.Dealbreakers = []string{}
	}
	if p.FitPoliticsWeight == 0 && p.Mode != nil && *p.Mode == "both" {
		p.FitPoliticsWeight = 0.5
	}
	err = d.Pool.QueryRow(ctx, d.q.get("InsertProfile"),
		weights, prefs, p.Dealbreakers,
		p.Mode, p.Length, valAns, polAns, polPos,
		p.FitPoliticsWeight, p.EditTokenHash,
	).Scan(&p.ID, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

// GetProfile loads a profile and its items.
func (d *DB) GetProfile(ctx context.Context, id uuid.UUID) (Profile, error) {
	var p Profile
	var weights, prefs, valAns, polAns, polPos []byte
	err := d.Pool.QueryRow(ctx, d.q.get("GetProfile"), id).
		Scan(&p.ID, &p.CreatedAt, &p.UpdatedAt, &weights, &prefs, &p.Dealbreakers,
			&p.Mode, &p.Length, &valAns, &polAns, &polPos,
			&p.FitPoliticsWeight, &p.EditTokenHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	if err != nil {
		return p, err
	}
	if len(weights) > 0 {
		if err := json.Unmarshal(weights, &p.IssueWeights); err != nil {
			return p, err
		}
	}
	if p.IssueWeights == nil {
		p.IssueWeights = map[string]float64{}
	}
	if len(prefs) > 0 {
		var pp PoliticalPrefs
		if err := json.Unmarshal(prefs, &pp); err != nil {
			return p, err
		}
		p.PoliticalPrefs = &pp
	}
	if len(valAns) > 0 {
		if err := json.Unmarshal(valAns, &p.ValuesAnswers); err != nil {
			return p, err
		}
	}
	if len(polAns) > 0 {
		if err := json.Unmarshal(polAns, &p.PoliticsAnswers); err != nil {
			return p, err
		}
	}
	if len(polPos) > 0 {
		var pos PoliticalPosition
		if err := json.Unmarshal(polPos, &pos); err != nil {
			return p, err
		}
		p.PoliticalPosition = &pos
	}
	items, err := d.ListProfileItems(ctx, id)
	if err != nil {
		return p, err
	}
	p.Items = items
	return p, nil
}

// UpdateProfile patches legacy v1/v2 fields (kept for existing callers).
func (d *DB) UpdateProfile(ctx context.Context, id uuid.UUID, weights map[string]float64, prefs *PoliticalPrefs, dealbreakers []string) error {
	return d.PatchProfile(ctx, id, ProfilePatch{
		IssueWeights:   weights,
		PoliticalPrefs: prefs,
		Dealbreakers:   dealbreakers,
	})
}

// PatchProfile updates any non-nil subset of fields on a profile.
func (d *DB) PatchProfile(ctx context.Context, id uuid.UUID, patch ProfilePatch) error {
	var w, pp, va, pa, ppos []byte
	var err error
	if patch.IssueWeights != nil {
		if w, err = json.Marshal(patch.IssueWeights); err != nil {
			return err
		}
	}
	if patch.PoliticalPrefs != nil {
		if pp, err = json.Marshal(patch.PoliticalPrefs); err != nil {
			return err
		}
	}
	if patch.ValuesAnswers != nil {
		if va, err = json.Marshal(patch.ValuesAnswers); err != nil {
			return err
		}
	}
	if patch.PoliticsAnswers != nil {
		if pa, err = json.Marshal(patch.PoliticsAnswers); err != nil {
			return err
		}
	}
	if patch.PoliticalPosition != nil {
		if ppos, err = json.Marshal(patch.PoliticalPosition); err != nil {
			return err
		}
	}
	_, err = d.Pool.Exec(ctx, d.q.get("UpdateProfile"),
		id, w, pp, patch.Dealbreakers,
		patch.Mode, patch.Length, va, pa, ppos, patch.FitPoliticsWeight)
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

// DeleteAllProfileItems removes every product from a profile (used when replacing items on edit).
func (d *DB) DeleteAllProfileItems(ctx context.Context, profileID uuid.UUID) error {
	_, err := d.Pool.Exec(ctx, d.q.get("DeleteAllProfileItems"), profileID)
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
