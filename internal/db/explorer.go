package db

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// GroupIncidentFilter narrows the explorer's incident list.
type GroupIncidentFilter struct {
	Issues []string
	Status *string
	Since  *time.Time
	Year   *int   // optional calendar year (1-9999); narrows GroupIncidents only
	Sort   string // "newest" (default) or "penalty"
	Limit  int
	Offset int
}

// YearDateBounds returns the inclusive UTC date range [Jan 1, Dec 31] for a year.
func YearDateBounds(year int) (time.Time, time.Time) {
	return time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC),
		time.Date(year, time.December, 31, 0, 0, 0, 0, time.UTC)
}

// GroupIncident is an incident plus the group company it happened at.
type GroupIncident struct {
	Incident
	GroupEntityID   uuid.UUID
	GroupEntitySlug string
	GroupEntityName string
}

// GroupIncidents pages incidents attached to any of the given entities in the order
// the explorer asks for, with issues, evidence and parties filled in.
func (d *DB) GroupIncidents(ctx context.Context, entityIDs []uuid.UUID, f GroupIncidentFilter) ([]GroupIncident, error) {
	if len(entityIDs) == 0 {
		return []GroupIncident{}, nil
	}
	if f.Limit <= 0 {
		f.Limit = 20
	}
	var issues []string
	if len(f.Issues) > 0 {
		issues = f.Issues
	}
	var yearFrom, yearTo *time.Time
	if f.Year != nil {
		from, to := YearDateBounds(*f.Year)
		yearFrom, yearTo = &from, &to
	}
	rows, err := d.Pool.Query(ctx, d.q.get("GroupIncidents"),
		entityIDs, issues, f.Status, f.Since, f.Sort, f.Limit, f.Offset, yearFrom, yearTo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Incident
	var groups []GroupIncident
	ids := []uuid.UUID{}
	for rows.Next() {
		var in Incident
		var g GroupIncident
		var sv bool
		if err := rows.Scan(&in.ID, &in.Title, &in.Summary, &in.Status, &in.Severity,
			&in.SeverityBasis, &in.OccurredFrom, &in.OccurredTo, &in.AnnouncedOn,
			&in.PenaltyUSD, &in.AffectedCount, &in.Agency, &in.Jurisdiction, &in.Country,
			&in.Extraction, &in.Confidence, &sv, &in.Via, &in.SourceName,
			&g.GroupEntityID, &g.GroupEntitySlug, &g.GroupEntityName); err != nil {
			return nil, err
		}
		in.SourceVerified = &sv
		list = append(list, in)
		groups = append(groups, g)
		ids = append(ids, in.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	list, err = d.hydrateIncidents(ctx, list, ids)
	if err != nil {
		return nil, err
	}
	out := make([]GroupIncident, len(list))
	for i := range list {
		out[i] = groups[i]
		out[i].Incident = list[i]
	}
	return out, nil
}

// YearCount is the number of incidents announced in one year.
type YearCount struct {
	Year  int `json:"year"`
	Count int `json:"count"`
}

// GroupIncidentYearCounts counts incidents per year for the same filters as
// GroupIncidents (ignoring Year, Sort, Limit and Offset), newest year first.
func (d *DB) GroupIncidentYearCounts(ctx context.Context, entityIDs []uuid.UUID, f GroupIncidentFilter) ([]YearCount, error) {
	out := []YearCount{}
	if len(entityIDs) == 0 {
		return out, nil
	}
	var issues []string
	if len(f.Issues) > 0 {
		issues = f.Issues
	}
	rows, err := d.Pool.Query(ctx, d.q.get("GroupIncidentYearCounts"), entityIDs, issues, f.Status, f.Since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var y YearCount
		if err := rows.Scan(&y.Year, &y.Count); err != nil {
			return nil, err
		}
		out = append(out, y)
	}
	return out, rows.Err()
}

// IssueYearCount is the number of incidents under one issue in one year.
type IssueYearCount struct {
	Issue string
	Year  int
	Count int
}

// GroupIssueYearCounts counts incidents per (issue, year) for an entity set.
func (d *DB) GroupIssueYearCounts(ctx context.Context, entityIDs []uuid.UUID) ([]IssueYearCount, error) {
	var out []IssueYearCount
	if len(entityIDs) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("GroupIssueYearCounts"), entityIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c IssueYearCount
		if err := rows.Scan(&c.Issue, &c.Year, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GroupEntityIssueCounts counts incidents since a date per (entity, issue).
func (d *DB) GroupEntityIssueCounts(ctx context.Context, entityIDs []uuid.UUID, since time.Time) (map[EntityIssueKey]int, error) {
	out := map[EntityIssueKey]int{}
	if len(entityIDs) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("GroupEntityIssueCounts"), entityIDs, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k EntityIssueKey
		var n int
		if err := rows.Scan(&k.EntityID, &k.IssueCode, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// GroupEntityIncidentCounts counts incidents since a date per entity.
func (d *DB) GroupEntityIncidentCounts(ctx context.Context, entityIDs []uuid.UUID, since time.Time) (map[uuid.UUID]int, error) {
	out := map[uuid.UUID]int{}
	if len(entityIDs) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("GroupEntityIncidentCounts"), entityIDs, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// GroupPenaltyTotal sums penalties on record across an entity set and counts the
// incidents that carried one.
func (d *DB) GroupPenaltyTotal(ctx context.Context, entityIDs []uuid.UUID) (float64, int, error) {
	if len(entityIDs) == 0 {
		return 0, 0, nil
	}
	var total float64
	var n int
	err := d.Pool.QueryRow(ctx, d.q.get("GroupPenaltyTotal"), entityIDs).Scan(&total, &n)
	return total, n, err
}

// GroupMember is one controlled descendant of an entity.
type GroupMember struct {
	ID           uuid.UUID
	Slug         string
	Name         string
	Kind         string
	Description  *string
	IndustryCode *string
	Depth        int
	AcquiredOn   *time.Time
	ParentID     *uuid.UUID
}

// GroupMembers lists every controlled descendant of an entity with its direct parent.
func (d *DB) GroupMembers(ctx context.Context, id uuid.UUID) ([]GroupMember, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("GroupMembers"), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GroupMember
	for rows.Next() {
		var m GroupMember
		if err := rows.Scan(&m.ID, &m.Slug, &m.Name, &m.Kind, &m.Description, &m.IndustryCode,
			&m.Depth, &m.AcquiredOn, &m.ParentID); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// BrandCounts counts brands under each of the given entities, at any depth.
func (d *DB) BrandCounts(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]int, error) {
	out := map[uuid.UUID]int{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("BrandCounts"), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// LatestSourceRun is when the last successful source run finished, the page's
// "data updated" date.
func (d *DB) LatestSourceRun(ctx context.Context) (*time.Time, error) {
	var t *time.Time
	err := d.Pool.QueryRow(ctx, d.q.get("LatestSourceRun")).Scan(&t)
	return t, err
}
