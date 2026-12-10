package db

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Incident statuses (spec 4). Dismissed and overturned score zero but are still shown.
const (
	StatusAllegation  = "allegation"
	StatusCharged     = "charged"
	StatusSettled     = "settled"
	StatusAdjudicated = "adjudicated"
	StatusAdmitted    = "admitted"
	StatusDismissed   = "dismissed"
	StatusOverturned  = "overturned"
)

// Party match statuses. Only auto and confirmed count toward scores (5.3).
const (
	MatchAuto        = "auto"
	MatchNeedsReview = "needs_review"
	MatchConfirmed   = "confirmed"
	MatchRejected    = "rejected"
	MatchUnmatched   = "unmatched"
)

// Party match methods.
const (
	MethodIdentifier = "identifier"
	MethodExactAlias = "exact_alias"
	MethodFuzzy      = "fuzzy"
	MethodLLM        = "llm"
	MethodHuman      = "human"
)

// Party roles. A franchisee is linked to the brand but weighted down in roll-ups (5.3).
const (
	RoleRespondent      = "respondent"
	RoleDefendant       = "defendant"
	RoleFacility        = "facility"
	RoleCoDefendant     = "co_defendant"
	RoleSubsidiaryNamed = "subsidiary_named"
	RoleFranchisee      = "franchisee"
)

// Issue is a node of the issue taxonomy.
type Issue struct {
	Code        string  `json:"code"`
	Name        string  `json:"name"`
	ParentCode  *string `json:"parent_code,omitempty"`
	Description string  `json:"description"`
	Polarity    string  `json:"polarity"`
	Deprecated  bool    `json:"deprecated,omitempty"`
}

// UpsertIssue seeds one issue code.
func (d *DB) UpsertIssue(ctx context.Context, i Issue, sortOrder int) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertIssue"), i.Code, i.Name, i.ParentCode,
		i.Description, i.Polarity, sortOrder)
	return err
}

// ListIssues returns the taxonomy (GET /v1/issues).
func (d *DB) ListIssues(ctx context.Context) ([]Issue, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("ListIssues"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Issue{}
	for rows.Next() {
		var i Issue
		if err := rows.Scan(&i.Code, &i.Name, &i.ParentCode, &i.Description, &i.Polarity, &i.Deprecated); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// Incident is one sourced thing a company did.
type Incident struct {
	ID             uuid.UUID
	Title          string
	Summary        string
	Status         string
	Severity       int
	SeverityBasis  string
	OccurredFrom   *time.Time
	OccurredTo     *time.Time
	AnnouncedOn    time.Time
	PenaltyUSD     *float64
	AffectedCount  *int
	Agency         *string
	Jurisdiction   *string
	Country        *string
	Extraction     string
	LLMCallID      *int64
	Confidence     float64
	SourceVerified *bool
	Via            *string
	DedupeKey      string
	SourceID       int16
	SourceRecordID string
	SourceName     string

	Issues   []string
	Evidence []Evidence
	Parties  []Party
}

// Evidence links an incident to the record it came from. At least one row is required
// and the quote must be verified (spec 8.3).
type Evidence struct {
	IncidentID  uuid.UUID  `json:"-"`
	URL         string     `json:"url"`
	Publisher   *string    `json:"publisher,omitempty"`
	PublishedOn *time.Time `json:"published_on,omitempty"`
	ArchivedURL *string    `json:"archived_url,omitempty"`
	Quote       string     `json:"quote"`
	Verified    bool       `json:"quote_verified"`
	RawFileID   *int64     `json:"-"`
}

// Party is a named respondent on an incident and how it was matched.
type Party struct {
	IncidentID uuid.UUID  `json:"-"`
	RawName    string     `json:"raw_name"`
	Role       string     `json:"role"`
	EntityID   *uuid.UUID `json:"entity_id,omitempty"`
	Method     *string    `json:"match_method,omitempty"`
	Score      *float64   `json:"match_score,omitempty"`
	Status     string     `json:"match_status"`
}

// UpsertIncident stores an incident idempotently on (source, source_record_id).
func (d *DB) UpsertIncident(ctx context.Context, in Incident) (uuid.UUID, error) {
	sourceVerified := true
	if in.SourceVerified != nil {
		sourceVerified = *in.SourceVerified
	}
	var id uuid.UUID
	err := d.Pool.QueryRow(ctx, d.q.get("UpsertIncident"),
		in.Title, in.Summary, in.Status, in.Severity, in.SeverityBasis, in.OccurredFrom,
		in.OccurredTo, in.AnnouncedOn, in.PenaltyUSD, in.AffectedCount, in.Agency,
		in.Jurisdiction, in.Country, in.Extraction, in.LLMCallID, in.Confidence,
		in.DedupeKey, in.SourceID, in.SourceRecordID, sourceVerified, in.Via).Scan(&id)
	return id, err
}

// SetIncidentIssues makes the incident's issue set exactly the codes given, so a
// re-parse that drops an issue does not leave the old one behind.
func (d *DB) SetIncidentIssues(ctx context.Context, incidentID uuid.UUID, codes []string) error {
	for _, c := range codes {
		if _, err := d.Pool.Exec(ctx, d.q.get("UpsertIncidentIssue"), incidentID, c); err != nil {
			return err
		}
	}
	_, err := d.Pool.Exec(ctx, d.q.get("DeleteIncidentIssuesNotIn"), incidentID, codes)
	return err
}

// UpsertEvidence records where an incident came from.
func (d *DB) UpsertEvidence(ctx context.Context, e Evidence) (int64, error) {
	var id int64
	err := d.Pool.QueryRow(ctx, d.q.get("UpsertEvidence"), e.IncidentID, e.URL, e.Publisher,
		e.PublishedOn, e.ArchivedURL, e.Quote, e.Verified, e.RawFileID).Scan(&id)
	return id, err
}

// IncidentsWithoutEvidence must be zero before a release (acceptance criteria, 8.3).
func (d *DB) IncidentsWithoutEvidence(ctx context.Context) (int64, error) {
	var n int64
	err := d.Pool.QueryRow(ctx, d.q.get("IncidentsWithoutEvidence")).Scan(&n)
	return n, err
}

// UpsertParty records a named party. An existing confirmed or auto match is left
// alone: only the role is refreshed on an unmatched row.
func (d *DB) UpsertParty(ctx context.Context, p Party) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertParty"), p.IncidentID, p.RawName, p.Role,
		p.EntityID, p.Method, p.Score, p.Status)
	return err
}

// SetPartyMatch records the outcome of resolution for one party.
func (d *DB) SetPartyMatch(ctx context.Context, incidentID uuid.UUID, rawName string, entityID *uuid.UUID, method string, score *float64, status string) error {
	var m *string
	if method != "" {
		m = &method
	}
	_, err := d.Pool.Exec(ctx, d.q.get("SetPartyMatch"), incidentID, rawName, entityID, m, score, status)
	return err
}

// SetPartyMatchWithRole records resolution and updates the party role (for example
// when a reviewer marks a match as a franchisee).
func (d *DB) SetPartyMatchWithRole(ctx context.Context, incidentID uuid.UUID, rawName string, entityID *uuid.UUID, method string, score *float64, status, role string) error {
	var m *string
	if method != "" {
		m = &method
	}
	_, err := d.Pool.Exec(ctx, d.q.get("SetPartyMatchWithRole"), incidentID, rawName, entityID, m, score, status, role)
	return err
}

// PartiesToResolve returns unmatched parties for the resolver.
func (d *DB) PartiesToResolve(ctx context.Context, limit int) ([]Party, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("PartiesToResolve"), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanParties(rows)
}

// PartiesToResolveAfter returns the next keyset page of unmatched parties after
// (afterIncident, afterName), so a full pass advances past rows that remain
// unmatched instead of looping on the same first page.
func (d *DB) PartiesToResolveAfter(ctx context.Context, afterIncident uuid.UUID, afterName string, limit int) ([]Party, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("PartiesToResolveAfter"), afterIncident, afterName, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanParties(rows)
}

func scanParties(rows pgx.Rows) ([]Party, error) {
	var out []Party
	for rows.Next() {
		var p Party
		if err := rows.Scan(&p.IncidentID, &p.RawName, &p.Role); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PartyStatusCounts reports the resolution mix, printed by `ce resolve`.
func (d *DB) PartyStatusCounts(ctx context.Context) (map[string]int64, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("PartyStatusCounts"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var s string
		var n int64
		if err := rows.Scan(&s, &n); err != nil {
			return nil, err
		}
		out[s] = n
	}
	return out, rows.Err()
}

// SavePartyDecision stores a human decision so the same raw name is never asked twice.
func (d *DB) SavePartyDecision(ctx context.Context, norm string, entityID *uuid.UUID, rejected bool) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertPartyDecision"), norm, entityID, rejected)
	return err
}

// PartyDecision looks up a stored human decision for a normalized raw name.
func (d *DB) PartyDecision(ctx context.Context, norm string) (entityID *uuid.UUID, rejected bool, found bool, err error) {
	err = d.Pool.QueryRow(ctx, d.q.get("GetPartyDecision"), norm).Scan(&entityID, &rejected)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, false, nil
	}
	if err != nil {
		return nil, false, false, err
	}
	return entityID, rejected, true, nil
}

// IncidentFilter narrows GET /v1/entities/{id}/incidents.
type IncidentFilter struct {
	Issues []string
	Status *string
	Since  *time.Time
	Limit  int
	Cursor *IncidentCursor
}

// IncidentCursor is the keyset position for incident pagination.
type IncidentCursor struct {
	AnnouncedOn time.Time `json:"a"`
	ID          uuid.UUID `json:"i"`
}

// IncidentsForEntities loads incidents attached to any of the entities given, newest
// first, with their issues, evidence and parties filled in.
func (d *DB) IncidentsForEntities(ctx context.Context, entityIDs []uuid.UUID, f IncidentFilter) ([]Incident, error) {
	if len(entityIDs) == 0 {
		return []Incident{}, nil
	}
	if f.Limit <= 0 {
		f.Limit = 50
	}
	var issues []string
	if len(f.Issues) > 0 {
		issues = f.Issues
	}
	var curDate *time.Time
	var curID *uuid.UUID
	if f.Cursor != nil {
		curDate, curID = &f.Cursor.AnnouncedOn, &f.Cursor.ID
	}
	rows, err := d.Pool.Query(ctx, d.q.get("IncidentsForEntities"),
		entityIDs, issues, f.Status, f.Since, curDate, curID, f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Incident{}
	ids := []uuid.UUID{}
	seen := map[uuid.UUID]bool{}
	for rows.Next() {
		var in Incident
		var entityID *uuid.UUID
		var role string
		var sv bool
		if err := rows.Scan(&in.ID, &in.Title, &in.Summary, &in.Status, &in.Severity,
			&in.SeverityBasis, &in.OccurredFrom, &in.OccurredTo, &in.AnnouncedOn,
			&in.PenaltyUSD, &in.AffectedCount, &in.Agency, &in.Jurisdiction, &in.Country,
			&in.Extraction, &in.Confidence, &sv, &in.Via, &in.SourceName, &entityID, &role); err != nil {
			return nil, err
		}
		in.SourceVerified = &sv
		if seen[in.ID] {
			continue // the same incident can name several of the entities asked about
		}
		seen[in.ID] = true
		out = append(out, in)
		ids = append(ids, in.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return d.hydrateIncidents(ctx, out, ids)
}

func (d *DB) hydrateIncidents(ctx context.Context, list []Incident, ids []uuid.UUID) ([]Incident, error) {
	if len(ids) == 0 {
		return list, nil
	}
	byID := map[uuid.UUID]*Incident{}
	for i := range list {
		byID[list[i].ID] = &list[i]
	}

	issueRows, err := d.Pool.Query(ctx, d.q.get("IssuesForIncidents"), ids)
	if err != nil {
		return nil, err
	}
	for issueRows.Next() {
		var id uuid.UUID
		var code string
		if err := issueRows.Scan(&id, &code); err != nil {
			issueRows.Close()
			return nil, err
		}
		if in := byID[id]; in != nil {
			in.Issues = append(in.Issues, code)
		}
	}
	issueRows.Close()
	if err := issueRows.Err(); err != nil {
		return nil, err
	}

	evRows, err := d.Pool.Query(ctx, d.q.get("EvidenceForIncidents"), ids)
	if err != nil {
		return nil, err
	}
	for evRows.Next() {
		var e Evidence
		if err := evRows.Scan(&e.IncidentID, &e.URL, &e.Publisher, &e.PublishedOn,
			&e.ArchivedURL, &e.Quote, &e.Verified); err != nil {
			evRows.Close()
			return nil, err
		}
		if in := byID[e.IncidentID]; in != nil {
			in.Evidence = append(in.Evidence, e)
		}
	}
	evRows.Close()
	if err := evRows.Err(); err != nil {
		return nil, err
	}

	pRows, err := d.Pool.Query(ctx, d.q.get("PartiesForIncidents"), ids)
	if err != nil {
		return nil, err
	}
	defer pRows.Close()
	for pRows.Next() {
		var p Party
		if err := pRows.Scan(&p.IncidentID, &p.RawName, &p.Role, &p.EntityID, &p.Method,
			&p.Score, &p.Status); err != nil {
			return nil, err
		}
		if in := byID[p.IncidentID]; in != nil {
			in.Parties = append(in.Parties, p)
		}
	}
	return list, pRows.Err()
}

// ScoringInput is one (entity, incident, issue) row feeding the scoring engine.
type ScoringInput struct {
	EntityID       uuid.UUID
	IncidentID     uuid.UUID
	IssueCode      string
	Severity       int
	Status         string
	AnnouncedOn    time.Time
	Role           string
	PenaltyUSD     *float64
	SourceVerified bool
	Via            *string
}

// ScoringInputs loads every scored incident for the given entities (6.3).
func (d *DB) ScoringInputs(ctx context.Context, entityIDs []uuid.UUID) ([]ScoringInput, error) {
	if len(entityIDs) == 0 {
		return nil, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("ScoringInputs"), entityIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ScoringInput
	for rows.Next() {
		var s ScoringInput
		if err := rows.Scan(&s.EntityID, &s.IncidentID, &s.IssueCode, &s.Severity,
			&s.Status, &s.AnnouncedOn, &s.Role, &s.PenaltyUSD, &s.SourceVerified, &s.Via); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// EntityIssueKey identifies an (entity, issue) pair.
type EntityIssueKey struct {
	EntityID  uuid.UUID
	IssueCode string
}

// EvidenceCounts counts evidence rows per (entity, issue), which decides thin coverage.
func (d *DB) EvidenceCounts(ctx context.Context, entityIDs []uuid.UUID) (map[EntityIssueKey]int, error) {
	out := map[EntityIssueKey]int{}
	if len(entityIDs) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("EvidenceCountsByEntityIssue"), entityIDs)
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

// DedupePair is a candidate duplicate found by the dedupe pass (5.5).
type DedupePair struct {
	A, B               uuid.UUID
	PenaltyA, PenaltyB *float64
	SourceA, SourceB   int16
	AnnouncedA         time.Time
	AnnouncedB         time.Time
}

// DedupeCandidates finds incident pairs that may describe the same event.
func (d *DB) DedupeCandidates(ctx context.Context, windowDays int) ([]DedupePair, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("DedupeCandidates"), windowDays)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DedupePair
	for rows.Next() {
		var p DedupePair
		if err := rows.Scan(&p.A, &p.B, &p.PenaltyA, &p.PenaltyB, &p.SourceA, &p.SourceB,
			&p.AnnouncedA, &p.AnnouncedB); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// MergeIncidents folds `merged` into `survivor`, moving evidence across and adopting
// any numeric field the survivor lacks.
func (d *DB) MergeIncidents(ctx context.Context, survivor, merged uuid.UUID) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, d.q.get("AdoptNumericFields"), survivor, merged); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, d.q.get("MoveEvidence"), merged, survivor); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, d.q.get("MergeIncident"), merged, survivor); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// IncidentCountsByIssue feeds /v1/meta/coverage.
type IssueSourceCount struct {
	IssueCode string `json:"issue"`
	Source    string `json:"source"`
	Incidents int64  `json:"incidents"`
}

// IncidentCountsByIssue counts live incidents per issue and source.
func (d *DB) IncidentCountsByIssue(ctx context.Context) ([]IssueSourceCount, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("IncidentCountsByIssue"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []IssueSourceCount{}
	for rows.Next() {
		var c IssueSourceCount
		if err := rows.Scan(&c.IssueCode, &c.Source, &c.Incidents); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// TouchedEntities lists entities whose incidents came from one source, so a finished
// ingest can rescore only what it affected (5.7).
func (d *DB) TouchedEntities(ctx context.Context, sourceID int16) ([]uuid.UUID, error) {
	return d.uuidList(ctx, "TouchedEntities", sourceID)
}

// IncidentIssues is one incident's text and current issue codes.
type IncidentIssues struct {
	ID      uuid.UUID
	Title   string
	Summary string
	Issues  []string
}

// LLMIncidentsWithIssues lists model-extracted incidents with their issue codes, so
// the deterministic issue checks can be re-run over rows stored before they existed.
func (d *DB) LLMIncidentsWithIssues(ctx context.Context) ([]IncidentIssues, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("LLMIncidentsWithIssues"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IncidentIssues
	for rows.Next() {
		var r IncidentIssues
		if err := rows.Scan(&r.ID, &r.Title, &r.Summary, &r.Issues); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// EntitiesForIncidents returns the resolved entities named on the given incidents.
func (d *DB) EntitiesForIncidents(ctx context.Context, ids []uuid.UUID) ([]uuid.UUID, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return d.uuidList(ctx, "EntitiesForIncidents", ids)
}
