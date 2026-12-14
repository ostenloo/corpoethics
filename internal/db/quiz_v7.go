package db

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// QuizIssueAvailability is one row of quiz_issue_availability (spec v7 §2.1).
type QuizIssueAvailability struct {
	IssueCode        string    `json:"issue_code"`
	Available        bool      `json:"available"`
	Rank             int       `json:"rank"`
	WithAny          int       `json:"with_any"`
	DistinctScores   int       `json:"distinct_scores"`
	ConflictingShare float64   `json:"conflicting_share"`
	WeightedWithAny  float64   `json:"weighted_with_any"`
	ComputedAt       time.Time `json:"computed_at"`
}

// CompanyBillVote is one ultimate parent's precomputed PAC dollar split on a bill (spec v7 §4.3).
type CompanyBillVote struct {
	EntityID  uuid.UUID `json:"entity_id"`
	BillID    string    `json:"bill_id"`
	YeaUSD    float64   `json:"yea_usd"`
	NayUSD    float64   `json:"nay_usd"`
	CycleFrom int       `json:"cycle_from"`
	CycleTo   int       `json:"cycle_to"`
}

// IncidentCaseCheck is the DB verification result for a curated incident case (spec v7 §3.2).
type IncidentCaseCheck struct {
	Found             bool
	IncidentID        uuid.UUID
	Status            string
	AnnouncedOn       time.Time
	HasIssue          bool
	ResolvesToCompany bool
}

// MetricCaseCheck is the DB verification result for a curated metric case (spec v7 §3.2).
type MetricCaseCheck struct {
	Found             bool
	RatingID          int64
	Year              *int
	Value             *float64
	ResolvesToCompany bool
}

// SuggestedIncidentCase is one candidate row for `ce quiz cases suggest` (spec v7 §3.3).
type SuggestedIncidentCase struct {
	SourceName     string
	SourceRecordID string
	ParentSlug     string
	ParentName     string
	ReachCount     int
	Title          string
	Summary        string
	Status         string
	Severity       int
	AnnouncedOn    time.Time
	PenaltyUSD     *float64
	SourceURL      string
	ChainNames     []string
}

// SuggestedMetricCase is one candidate metric row for `ce quiz cases suggest` (spec v7 §3.3).
type SuggestedMetricCase struct {
	SourceName     string
	SourceRecordID string
	ParentSlug     string
	ParentName     string
	ReachCount     int
	Metric         string
	Value          float64
	Year           int
	Unit           string
	SourceURL      string
	ChainNames     []string
}

func (d *DB) UpsertQuizIssueAvailability(ctx context.Context, row QuizIssueAvailability) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertQuizIssueAvailability"),
		row.IssueCode, row.Available, row.Rank, row.WithAny, row.DistinctScores,
		row.ConflictingShare, row.WeightedWithAny)
	return err
}

func (d *DB) ListQuizIssueAvailability(ctx context.Context) ([]QuizIssueAvailability, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("ListQuizIssueAvailability"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []QuizIssueAvailability{}
	for rows.Next() {
		var r QuizIssueAvailability
		if err := rows.Scan(&r.IssueCode, &r.Available, &r.Rank, &r.WithAny,
			&r.DistinctScores, &r.ConflictingShare, &r.WeightedWithAny, &r.ComputedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) ClearCompanyBillVotes(ctx context.Context) error {
	_, err := d.Pool.Exec(ctx, d.q.get("ClearCompanyBillVotes"))
	return err
}

func (d *DB) UpsertCompanyBillVote(ctx context.Context, v CompanyBillVote) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertCompanyBillVote"),
		v.EntityID, v.BillID, v.YeaUSD, v.NayUSD, v.CycleFrom, v.CycleTo)
	return err
}

func (d *DB) CompanyBillVotesForEntities(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]CompanyBillVote, error) {
	out := map[uuid.UUID][]CompanyBillVote{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("CompanyBillVotesForEntities"), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var v CompanyBillVote
		if err := rows.Scan(&v.EntityID, &v.BillID, &v.YeaUSD, &v.NayUSD, &v.CycleFrom, &v.CycleTo); err != nil {
			return nil, err
		}
		out[v.EntityID] = append(out[v.EntityID], v)
	}
	return out, rows.Err()
}

func (d *DB) CheckIncidentCase(ctx context.Context, sourceName, sourceRecordID, issueCode, companySlug string) (IncidentCaseCheck, error) {
	var res IncidentCaseCheck
	err := d.Pool.QueryRow(ctx, d.q.get("CheckIncidentCase"),
		sourceName, sourceRecordID, issueCode, companySlug).Scan(
		&res.IncidentID, &res.Status, &res.AnnouncedOn, &res.HasIssue, &res.ResolvesToCompany,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	res.Found = true
	return res, nil
}

func (d *DB) CheckMetricCase(ctx context.Context, sourceName, sourceRecordID, issueCode, companySlug string) (MetricCaseCheck, error) {
	var res MetricCaseCheck
	err := d.Pool.QueryRow(ctx, d.q.get("CheckMetricCase"),
		sourceName, sourceRecordID, issueCode, companySlug).Scan(
		&res.RatingID, &res.Year, &res.Value, &res.ResolvesToCompany,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return res, nil
	}
	if err != nil {
		return res, err
	}
	res.Found = true
	return res, nil
}

// SuggestIncidentCases returns ranked candidate incidents for an issue (spec v7 §3.3).
func (d *DB) SuggestIncidentCases(ctx context.Context, issueCode string, limit int) ([]SuggestedIncidentCase, error) {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	_, _ = tx.Exec(ctx, "SET LOCAL max_parallel_workers_per_gather = 0")

	rows, err := tx.Query(ctx, d.q.get("SuggestIncidentCases"), issueCode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SuggestedIncidentCase
	for rows.Next() {
		var c SuggestedIncidentCase
		if err := rows.Scan(
			&c.SourceName, &c.SourceRecordID, &c.ParentSlug, &c.ParentName,
			&c.ReachCount, &c.Title, &c.Summary, &c.Status, &c.Severity,
			&c.AnnouncedOn, &c.PenaltyUSD, &c.SourceURL, &c.ChainNames,
		); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	statusRank := func(s string) int {
		switch s {
		case StatusAdjudicated:
			return 0
		case StatusAdmitted:
			return 1
		case StatusSettled:
			return 2
		default:
			return 3
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ReachCount != out[j].ReachCount {
			return out[i].ReachCount > out[j].ReachCount
		}
		if out[i].Severity != out[j].Severity {
			return out[i].Severity > out[j].Severity
		}
		if !out[i].AnnouncedOn.Equal(out[j].AnnouncedOn) {
			return out[i].AnnouncedOn.After(out[j].AnnouncedOn)
		}
		return statusRank(out[i].Status) < statusRank(out[j].Status)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// SuggestMetricCases returns ranked candidate metric rows for an issue (spec v7 §3.3).
func (d *DB) SuggestMetricCases(ctx context.Context, issueCode string, limit int) ([]SuggestedMetricCase, error) {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	_, _ = tx.Exec(ctx, "SET LOCAL max_parallel_workers_per_gather = 0")

	rows, err := tx.Query(ctx, d.q.get("SuggestMetricCases"), issueCode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SuggestedMetricCase
	for rows.Next() {
		var c SuggestedMetricCase
		if err := rows.Scan(
			&c.SourceName, &c.SourceRecordID, &c.ParentSlug, &c.ParentName,
			&c.ReachCount, &c.Metric, &c.Value, &c.Year, &c.Unit,
			&c.SourceURL, &c.ChainNames,
		); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ReachCount != out[j].ReachCount {
			return out[i].ReachCount > out[j].ReachCount
		}
		if out[i].Year != out[j].Year {
			return out[i].Year > out[j].Year
		}
		return out[i].ParentName < out[j].ParentName
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
