package db

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Coverage verdicts (spec 6.4). No data is not clean: `none` means the API returns a
// null score rather than 100.
const (
	CoverageGood = "good"
	CoverageThin = "thin"
	CoverageNone = "none"
)

// Score bases (spec v2 §B.2).
const (
	BasisIncidents = "incidents"
	BasisMetric    = "metric"
	BasisRating    = "rating"
	BasisBlend     = "blend"
)

// Rating bases (spec v2 §B.2). Certifications (e.g. B Corp) never offset harms.
const (
	RatingBasisMetric        = "metric"
	RatingBasisRating        = "rating"
	RatingBasisCertification = "certification"
)

// IssueScore is a stored (entity, issue) score row.
type IssueScore struct {
	EntityID          uuid.UUID `json:"-"`
	IssueCode         string    `json:"issue"`
	OwnScore          *float64  `json:"own_raw,omitempty"`
	RolledScore       *float64  `json:"group_raw,omitempty"`
	Normalized        *float64  `json:"normalized,omitempty"`
	DisplayScore      *float64  `json:"score"`
	IncidentCount     int       `json:"incident_count"`
	EvidenceCount     int       `json:"evidence_count"`
	Coverage          string    `json:"coverage"`
	SizeUnknown       bool      `json:"size_unknown,omitempty"`
	Basis             string    `json:"basis,omitempty"`
	IncidentComponent *float64  `json:"incident_component,omitempty"`
	RatingComponent   *float64  `json:"rating_component,omitempty"`
	ComputedAt        time.Time `json:"-"`
	ScoringVersion    string    `json:"-"`
}

func defaultBasis(b string) string {
	if b == "" {
		return BasisIncidents
	}
	return b
}

// UpsertIssueScore stores one computed score row.
func (d *DB) UpsertIssueScore(ctx context.Context, s IssueScore) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertEntityIssueScore"), s.EntityID, s.IssueCode,
		s.OwnScore, s.RolledScore, s.Normalized, s.DisplayScore, s.IncidentCount,
		s.EvidenceCount, s.Coverage, s.SizeUnknown, defaultBasis(s.Basis),
		s.IncidentComponent, s.RatingComponent, s.ScoringVersion)
	return err
}

// UpsertIssueScores stores a batch of computed score rows in one transaction using
// pgx pipelining, avoiding one round trip per (entity, issue) row during rescoring.
func (d *DB) UpsertIssueScores(ctx context.Context, rows []IssueScore) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	sql := d.q.get("UpsertEntityIssueScore")
	var batch pgx.Batch
	for _, s := range rows {
		batch.Queue(sql, s.EntityID, s.IssueCode,
			s.OwnScore, s.RolledScore, s.Normalized, s.DisplayScore, s.IncidentCount,
			s.EvidenceCount, s.Coverage, s.SizeUnknown, defaultBasis(s.Basis),
			s.IncidentComponent, s.RatingComponent, s.ScoringVersion)
	}
	br := tx.SendBatch(ctx, &batch)
	for range rows {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return err
		}
	}
	if err := br.Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RecomputeDisplayScores converts normalized incident scores and metric ratings into
// 0-100 industry percentiles, blends them using the configured weights (v2 §B.2),
// and clears any score whose coverage is `none`.
func (d *DB) RecomputeDisplayScores(ctx context.Context, weights ...float64) error {
	incW, ratW := 0.6, 0.4
	if len(weights) == 2 {
		incW, ratW = weights[0], weights[1]
	}
	if _, err := d.Pool.Exec(ctx, d.q.get("RecomputeDisplayScores")); err != nil {
		return err
	}
	if _, err := d.Pool.Exec(ctx, d.q.get("RecomputeMetricComponents")); err != nil {
		return err
	}
	if _, err := d.Pool.Exec(ctx, d.q.get("BlendDisplayScores"), incW, ratW); err != nil {
		return err
	}
	_, err := d.Pool.Exec(ctx, d.q.get("ClearDisplayScoresWithoutCoverage"))
	return err
}

// ScoresForEntities loads stored scores for a set of entities.
func (d *DB) ScoresForEntities(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]IssueScore, error) {
	out := map[uuid.UUID][]IssueScore{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("ScoresForEntities"), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var s IssueScore
		if err := rows.Scan(&s.EntityID, &s.IssueCode, &s.OwnScore, &s.RolledScore,
			&s.Normalized, &s.DisplayScore, &s.IncidentCount, &s.EvidenceCount,
			&s.Coverage, &s.SizeUnknown, &s.Basis, &s.IncidentComponent, &s.RatingComponent,
			&s.ComputedAt, &s.ScoringVersion); err != nil {
			return nil, err
		}
		out[s.EntityID] = append(out[s.EntityID], s)
	}
	return out, rows.Err()
}

// NewestComputedAt is the `as_of` every API response carries: the newest computed_at
// among the data used (spec 7).
func (d *DB) NewestComputedAt(ctx context.Context, ids []uuid.UUID) (*time.Time, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var t *time.Time
	err := d.Pool.QueryRow(ctx, d.q.get("NewestComputedAt"), ids).Scan(&t)
	return t, err
}

// ScoringVersionInUse reports the version behind most stored scores.
func (d *DB) ScoringVersionInUse(ctx context.Context) (string, error) {
	var v string
	var n int64
	err := d.Pool.QueryRow(ctx, d.q.get("ScoringVersionInUse")).Scan(&v, &n)
	if err != nil {
		return "", err
	}
	return v, nil
}

// CoverageCount is one row of the coverage report.
type CoverageCount struct {
	IssueCode string `json:"issue"`
	Coverage  string `json:"coverage"`
	Entities  int64  `json:"entities"`
}

// CoverageByIssue counts entities per coverage verdict per issue.
func (d *DB) CoverageByIssue(ctx context.Context) ([]CoverageCount, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("CoverageByIssue"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CoverageCount{}
	for rows.Next() {
		var c CoverageCount
		if err := rows.Scan(&c.IssueCode, &c.Coverage, &c.Entities); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UltimateParentsWithGoodCoverage counts top-of-chain companies with good coverage
// per issue (acceptance criteria, 8.3).
func (d *DB) UltimateParentsWithGoodCoverage(ctx context.Context) (map[string]int64, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("UltimateParentsWithGoodCoverage"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var issue string
		var n int64
		if err := rows.Scan(&issue, &n); err != nil {
			return nil, err
		}
		out[issue] = n
	}
	return out, rows.Err()
}

// EntitiesWithScores lists every entity that has a score row, for a full rescore.
func (d *DB) EntitiesWithScores(ctx context.Context) ([]uuid.UUID, error) {
	return d.uuidList(ctx, "EntitiesWithScores")
}

// Political channels (spec 4, spec v6 §3).
const (
	ChannelPAC             = "pac_contrib"
	ChannelLobbying        = "lobbying"
	ChannelEmployee        = "employee_contrib"
	ChannelCorpSuperPAC    = "corp_superpac"
	ChannelLobbyistContrib = "lobbyist_contrib"
)

// PoliticalFlow is one aggregated political money row.
type PoliticalFlow struct {
	EntityID             uuid.UUID `json:"-"`
	Cycle                int       `json:"cycle"`
	Channel              string    `json:"channel"`
	Party                *string   `json:"recipient_party,omitempty"`
	IssueCode            *string   `json:"issue_code,omitempty"`
	RecipientCommitteeID *string   `json:"recipient_committee_id,omitempty"`
	AmountUSD            float64   `json:"amount_usd"`
}

// UpsertPoliticalFlow stores a PAC contribution or lobbying spend row.
func (d *DB) UpsertPoliticalFlow(ctx context.Context, f PoliticalFlow, sourceID int16, recordID string) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertPoliticalFlow"), f.EntityID, f.Cycle,
		f.Channel, f.Party, f.IssueCode, f.AmountUSD, sourceID, recordID, f.RecipientCommitteeID)
	return err
}

// PoliticalForEntities aggregates money flows by cycle, channel and party.
func (d *DB) PoliticalForEntities(ctx context.Context, ids []uuid.UUID, cycle *int) ([]PoliticalFlow, error) {
	if len(ids) == 0 {
		return []PoliticalFlow{}, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("PoliticalForEntities"), ids, cycle)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PoliticalFlow{}
	for rows.Next() {
		var f PoliticalFlow
		if err := rows.Scan(&f.EntityID, &f.Cycle, &f.Channel, &f.Party, &f.IssueCode, &f.AmountUSD); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Rating is a positive signal, benchmark rating, or size-normalized metric
// (spec 6.6, spec v2 §B.2). Certifications are never netted against harms.
type Rating struct {
	ID              int64     `json:"-"`
	EntityID        uuid.UUID `json:"-"`
	Source          string    `json:"source"`
	Metric          string    `json:"metric"`
	Value           *float64  `json:"value"`
	ScaleMin        *float64  `json:"scale_min,omitempty"`
	ScaleMax        *float64  `json:"scale_max,omitempty"`
	HigherIsBetter  bool      `json:"higher_is_better"`
	Year            *int      `json:"year,omitempty"`
	URL             *string   `json:"url,omitempty"`
	Basis           string    `json:"basis,omitempty"`
	IssueCode       *string   `json:"issue_code,omitempty"`
	NormalizedValue *float64  `json:"normalized_value,omitempty"`
	Unit            *string   `json:"unit,omitempty"`
}

func defaultRatingBasis(b string) string {
	if b == "" {
		return RatingBasisRating
	}
	return b
}

// UpsertRating stores a rating or metric row.
func (d *DB) UpsertRating(ctx context.Context, r Rating, sourceID int16, recordID string) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertRating"), r.EntityID, sourceID, r.Metric,
		r.Value, r.ScaleMin, r.ScaleMax, r.HigherIsBetter, r.Year, r.URL, recordID,
		defaultRatingBasis(r.Basis), r.IssueCode, r.NormalizedValue, r.Unit)
	return err
}

// UpdateRatingNormalizedValues writes size-normalized values for metric ratings
// (e.g. tonnes CO2e per $B revenue) before the industry percentile pass.
func (d *DB) UpdateRatingNormalizedValues(ctx context.Context, updates map[int64]float64) error {
	if len(updates) == 0 {
		return nil
	}
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	sql := d.q.get("UpdateRatingNormalizedValue")
	var batch pgx.Batch
	for id, val := range updates {
		batch.Queue(sql, id, val)
	}
	br := tx.SendBatch(ctx, &batch)
	for range updates {
		if _, err := br.Exec(); err != nil {
			_ = br.Close()
			return err
		}
	}
	if err := br.Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RatingsForEntities loads ratings and metrics for the given entities.
func (d *DB) RatingsForEntities(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]Rating, error) {
	out := map[uuid.UUID][]Rating{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("RatingsForEntities"), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Rating
		if err := rows.Scan(&r.ID, &r.EntityID, &r.Source, &r.Metric, &r.Value, &r.ScaleMin,
			&r.ScaleMax, &r.HigherIsBetter, &r.Year, &r.URL,
			&r.Basis, &r.IssueCode, &r.NormalizedValue, &r.Unit); err != nil {
			return nil, err
		}
		out[r.EntityID] = append(out[r.EntityID], r)
	}
	return out, rows.Err()
}
