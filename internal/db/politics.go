package db

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// RollCall is one recorded congressional roll-call vote.
type RollCall struct {
	Congress int        `json:"congress"`
	Chamber  string     `json:"chamber"`
	Roll     int        `json:"roll"`
	Date     *time.Time `json:"date,omitempty"`
	Question string     `json:"question"`
}

// Political position bases (spec v6 §3.1).
const (
	PoliticsBasisPAC      = "pac"
	PoliticsBasisEmployee = "employee"
)

// CompanyPoliticalPosition is one ultimate parent's computed position on one axis.
type CompanyPoliticalPosition struct {
	EntityID        uuid.UUID `json:"entity_id"`
	Axis            string    `json:"axis"`
	Basis           string    `json:"basis,omitempty"`
	Position        float64   `json:"position"`
	PositionSD      float64   `json:"position_sd"`
	RecipientsCount int       `json:"recipients_count"`
	DollarsMapped   float64   `json:"dollars_mapped"`
	CycleFrom       int       `json:"cycle_from"`
	CycleTo         int       `json:"cycle_to"`
	ComputedAt      time.Time `json:"computed_at"`
}

// ParentLawmakerFlow is total PAC dollars from an ultimate parent to one lawmaker.
type ParentLawmakerFlow struct {
	ParentID   uuid.UUID
	BioguideID string
	TotalUSD   float64
}

// FeaturedChainCandidate is a candidate brand for GET /v1/featured_chains.
type FeaturedChainCandidate struct {
	BrandID       uuid.UUID
	BrandSlug     string
	BrandName     string
	ParentID      uuid.UUID
	ParentSlug    string
	ParentName    string
	Depth         int
	ParentBrands  int
	IncidentCount int
}

// FeaturedChainStep is one rung in GET /v1/featured_chains.
type FeaturedChainStep struct {
	EntityID uuid.UUID `json:"entity_id"`
	Slug     string    `json:"slug,omitempty"`
	Name     string    `json:"name"`
	Role     string    `json:"role"`
	Link     string    `json:"link,omitempty"`
}

// FeaturedChain is one entry served by GET /v1/featured_chains.
type FeaturedChain struct {
	BrandID       uuid.UUID           `json:"brand_id"`
	BrandSlug     string              `json:"brand_slug,omitempty"`
	BrandName     string              `json:"brand_name"`
	ParentID      uuid.UUID           `json:"parent_id"`
	ParentSlug    string              `json:"parent_slug,omitempty"`
	ParentName    string              `json:"parent_name"`
	IncidentCount int                 `json:"incident_count"`
	Chain         []FeaturedChainStep `json:"chain"`
}

func (d *DB) UpsertRollCall(ctx context.Context, rc RollCall) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertRollCall"),
		rc.Congress, rc.Chamber, rc.Roll, rc.Date, rc.Question)
	return err
}

func (d *DB) UpsertMemberVote(ctx context.Context, congress int, chamber string, roll int, bioguideID, vote string) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertMemberVote"),
		congress, chamber, roll, bioguideID, vote)
	return err
}

func (d *DB) UpsertLegislatorFEC(ctx context.Context, bioguideID, fecCandidateID string) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertLegislatorFEC"), bioguideID, fecCandidateID)
	return err
}

func (d *DB) UpsertPACCandidateFlow(ctx context.Context, entityID uuid.UUID, cycle int, fecCandidateID string, amountUSD float64, sourceID int16) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertPACCandidateFlow"),
		entityID, cycle, fecCandidateID, amountUSD, sourceID)
	return err
}

func (d *DB) UpsertEmployeeCandidateFlow(ctx context.Context, entityID uuid.UUID, cycle int, fecCandidateID string, amountUSD float64, contributors int, sourceID int16) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertEmployeeCandidateFlow"),
		entityID, cycle, fecCandidateID, amountUSD, contributors, sourceID)
	return err
}

func (d *DB) UpsertCompanyPoliticalPosition(ctx context.Context, p CompanyPoliticalPosition) error {
	basis := p.Basis
	if basis == "" {
		basis = PoliticsBasisPAC
	}
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertCompanyPoliticalPosition"),
		p.EntityID, p.Axis, basis, p.Position, p.PositionSD, p.RecipientsCount,
		p.DollarsMapped, p.CycleFrom, p.CycleTo)
	return err
}

func (d *DB) ClearCompanyPoliticalPositions(ctx context.Context) error {
	_, err := d.Pool.Exec(ctx, d.q.get("ClearCompanyPoliticalPositions"))
	return err
}

// CompanyPoliticalPositionsForEntities returns positions keyed by entity_id -> axis.
func (d *DB) CompanyPoliticalPositionsForEntities(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]map[string]CompanyPoliticalPosition, error) {
	out := map[uuid.UUID]map[string]CompanyPoliticalPosition{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("CompanyPoliticalPositionsForEntities"), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p CompanyPoliticalPosition
		if err := rows.Scan(&p.EntityID, &p.Axis, &p.Basis, &p.Position, &p.PositionSD,
			&p.RecipientsCount, &p.DollarsMapped, &p.CycleFrom, &p.CycleTo, &p.ComputedAt); err != nil {
			return nil, err
		}
		if out[p.EntityID] == nil {
			out[p.EntityID] = map[string]CompanyPoliticalPosition{}
		}
		out[p.EntityID][p.Axis] = p
	}
	return out, rows.Err()
}

// MappedCompany is one company placed on both political axes, for the public map.
type MappedCompany struct {
	EntityID      uuid.UUID `json:"entity_id"`
	Slug          string    `json:"slug"`
	Name          string    `json:"name"`
	Kind          string    `json:"kind"`
	Economy       float64   `json:"economy"`
	Choices       float64   `json:"choices"`
	EconomySD     float64   `json:"economy_sd"`
	ChoicesSD     float64   `json:"choices_sd"`
	Recipients    int       `json:"recipients"`
	DollarsMapped float64   `json:"dollars_mapped"`
	CycleFrom     int       `json:"cycle_from"`
	CycleTo       int       `json:"cycle_to"`
}

// AllCompanyPoliticalPositions returns every company placed on both axes. This backs
// the public alignment map, which is not tied to anyone's quiz: a reader arriving from
// a company page wants to see where that company sits among all of them, not among the
// handful of items in some saved report.
func (d *DB) AllCompanyPoliticalPositions(ctx context.Context) ([]MappedCompany, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("AllCompanyPoliticalPositions"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MappedCompany{}
	for rows.Next() {
		var c MappedCompany
		if err := rows.Scan(&c.EntityID, &c.Slug, &c.Name, &c.Kind,
			&c.Economy, &c.Choices, &c.EconomySD, &c.ChoicesSD,
			&c.Recipients, &c.DollarsMapped, &c.CycleFrom, &c.CycleTo); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) PACCandidateFlowsByParent(ctx context.Context, cycleFrom, cycleTo int) ([]ParentLawmakerFlow, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("PACCandidateFlowsByParent"), cycleFrom, cycleTo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ParentLawmakerFlow
	for rows.Next() {
		var f ParentLawmakerFlow
		if err := rows.Scan(&f.ParentID, &f.BioguideID, &f.TotalUSD); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (d *DB) EmployeeCandidateFlowsByParent(ctx context.Context, cycleFrom, cycleTo int) ([]ParentLawmakerFlow, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("EmployeeCandidateFlowsByParent"), cycleFrom, cycleTo)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ParentLawmakerFlow
	for rows.Next() {
		var f ParentLawmakerFlow
		if err := rows.Scan(&f.ParentID, &f.BioguideID, &f.TotalUSD); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (d *DB) MemberVotesForRollCall(ctx context.Context, congress int, chamber string, roll int) (map[string]string, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("MemberVotesForRollCall"), congress, chamber, roll)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var bg, v string
		if err := rows.Scan(&bg, &v); err != nil {
			return nil, err
		}
		out[bg] = v
	}
	return out, rows.Err()
}

func (d *DB) ListRollCalls(ctx context.Context) ([]RollCall, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("ListRollCalls"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RollCall
	for rows.Next() {
		var rc RollCall
		if err := rows.Scan(&rc.Congress, &rc.Chamber, &rc.Roll, &rc.Date, &rc.Question); err != nil {
			return nil, err
		}
		out = append(out, rc)
	}
	return out, rows.Err()
}

func (d *DB) RollCallVoteCounts(ctx context.Context, congress int, chamber string, roll int) (map[string]int, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("RollCallVoteCounts"), congress, chamber, roll)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var v string
		var c int
		if err := rows.Scan(&v, &c); err != nil {
			return nil, err
		}
		out[v] = c
	}
	return out, rows.Err()
}

func (d *DB) GoodCoverageIssueCodes(ctx context.Context) (map[string]bool, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("GoodCoverageIssueCodes"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var code string
		if err := rows.Scan(&code); err != nil {
			return nil, err
		}
		out[code] = true
	}
	return out, rows.Err()
}

func (d *DB) CandidateFeaturedBrands(ctx context.Context, limit int) ([]FeaturedChainCandidate, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("CandidateFeaturedBrands"), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FeaturedChainCandidate
	for rows.Next() {
		var c FeaturedChainCandidate
		if err := rows.Scan(&c.BrandID, &c.BrandSlug, &c.BrandName, &c.ParentID, &c.ParentSlug, &c.ParentName,
			&c.Depth, &c.ParentBrands, &c.IncidentCount); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
