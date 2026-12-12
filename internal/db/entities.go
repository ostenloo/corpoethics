package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Kind is an entity_kind value.
type Kind string

// Entity kinds. Funds are held for identification only: they are never ancestors
// in the ownership closure (spec 5.2).
const (
	KindCompany    Kind = "company"
	KindBrand      Kind = "brand"
	KindProduct    Kind = "product"
	KindFund       Kind = "fund"
	KindGovernment Kind = "government"
	KindPerson     Kind = "person"
)

// Entity is a company, brand or product.
type Entity struct {
	ID            uuid.UUID
	Slug          string
	Kind          Kind
	Name          string
	WikidataQID   *string
	Country       *string
	Website       *string
	Description   *string
	RevenueUSD    *float64
	RevenueYear   *int
	Employees     *int
	EmployeesYear *int
	IsPublic      *bool
	DissolvedOn   *time.Time
	IndustryCode  *string
	UpdatedAt     time.Time
}

// UpsertEntityByQID inserts or refreshes the entity carrying a Wikidata QID. Facts
// are merged rather than overwritten, so a later source with fewer fields does not
// erase what an earlier one supplied.
func (d *DB) UpsertEntityByQID(ctx context.Context, e Entity) (uuid.UUID, error) {
	var id uuid.UUID
	err := d.Pool.QueryRow(ctx, d.q.get("UpsertEntityByQID"),
		string(e.Kind), e.Name, e.WikidataQID, e.Country, e.Website, e.Description,
		e.RevenueUSD, e.RevenueYear, e.Employees, e.EmployeesYear, e.IsPublic,
		e.DissolvedOn, e.IndustryCode,
	).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("upsert entity %s: %w", e.Name, err)
	}
	return id, nil
}

// InsertEntity creates an entity that has no Wikidata QID (an EX-21 subsidiary, an
// Open Food Facts brand owner).
func (d *DB) InsertEntity(ctx context.Context, e Entity) (uuid.UUID, error) {
	var id uuid.UUID
	err := d.Pool.QueryRow(ctx, d.q.get("InsertEntity"),
		string(e.Kind), e.Name, e.Country, e.Website, e.Description, e.RevenueUSD,
		e.RevenueYear, e.Employees, e.EmployeesYear, e.IsPublic, e.DissolvedOn,
		e.IndustryCode,
	).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert entity %s: %w", e.Name, err)
	}
	return id, nil
}

// UpdateEntityFacts merges newly learned facts onto an existing entity.
func (d *DB) UpdateEntityFacts(ctx context.Context, e Entity) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpdateEntityFacts"), e.ID, e.Country, e.Website,
		e.Description, e.RevenueUSD, e.RevenueYear, e.Employees, e.EmployeesYear,
		e.IsPublic, e.IndustryCode)
	return err
}

func scanEntity(row pgx.Row) (Entity, error) {
	var e Entity
	var kind string
	err := row.Scan(&e.ID, &e.Slug, &kind, &e.Name, &e.WikidataQID, &e.Country, &e.Website,
		&e.Description, &e.RevenueUSD, &e.RevenueYear, &e.Employees, &e.EmployeesYear,
		&e.IsPublic, &e.DissolvedOn, &e.IndustryCode, &e.UpdatedAt)
	e.Kind = Kind(kind)
	return e, err
}

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// GetEntity loads one entity.
func (d *DB) GetEntity(ctx context.Context, id uuid.UUID) (Entity, error) {
	e, err := scanEntity(d.Pool.QueryRow(ctx, d.q.get("GetEntity"), id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Entity{}, ErrNotFound
	}
	return e, err
}

// GetEntityBySlug loads one entity by its URL slug.
func (d *DB) GetEntityBySlug(ctx context.Context, slug string) (Entity, error) {
	e, err := scanEntity(d.Pool.QueryRow(ctx, d.q.get("GetEntityBySlug"), slug))
	if errors.Is(err, pgx.ErrNoRows) {
		return Entity{}, ErrNotFound
	}
	return e, err
}

// EntityIDBySlug resolves a URL slug to its entity UUID.
func (d *DB) EntityIDBySlug(ctx context.Context, slug string) (uuid.UUID, error) {
	var id uuid.UUID
	err := d.Pool.QueryRow(ctx, d.q.get("EntityIDBySlug"), slug).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

// GetEntities loads many entities in one round trip.
func (d *DB) GetEntities(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]Entity, error) {
	out := map[uuid.UUID]Entity{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.Pool.Query(ctx, d.q.get("GetEntities"), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEntity(rows)
		if err != nil {
			return nil, err
		}
		out[e.ID] = e
	}
	return out, rows.Err()
}

// Identifier schemes used as deterministic join keys (spec 4).
const (
	SchemeWikidata       = "wikidata"
	SchemeCIK            = "cik"
	SchemeLEI            = "lei"
	SchemeTicker         = "ticker"
	SchemeOpenCorporates = "opencorporates"
	SchemeFECCommittee   = "fec_committee"
	SchemeLDAClient      = "lda_client"
	SchemeOFFOwner       = "off_owner"
	SchemeGS1Prefix      = "gs1_prefix"
	SchemeDUNS           = "duns"
)

// UpsertIdentifier claims a deterministic key for an entity. A key already claimed
// by a different entity is left alone and reported, so the caller can send the
// collision to review rather than silently repoint it.
func (d *DB) UpsertIdentifier(ctx context.Context, entityID uuid.UUID, scheme, value string, sourceID int16) (claimed bool, owner uuid.UUID, err error) {
	var got uuid.UUID
	err = d.Pool.QueryRow(ctx, d.q.get("UpsertIdentifier"), entityID, scheme, value, sourceID).Scan(&got)
	switch {
	case err == nil:
		return true, got, nil
	case errors.Is(err, pgx.ErrNoRows):
		// Already present: find out whose it is.
		existing, lookupErr := d.EntityByIdentifier(ctx, scheme, value)
		if lookupErr != nil {
			return false, uuid.Nil, lookupErr
		}
		return existing == entityID, existing, nil
	default:
		return false, uuid.Nil, err
	}
}

// EntityByIdentifier resolves a deterministic key (resolution tier 1).
func (d *DB) EntityByIdentifier(ctx context.Context, scheme, value string) (uuid.UUID, error) {
	var id uuid.UUID
	err := d.Pool.QueryRow(ctx, d.q.get("EntityByIdentifier"), scheme, value).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	return id, err
}

// IdentifiersForEntity lists an entity's keys for its API card.
func (d *DB) IdentifiersForEntity(ctx context.Context, id uuid.UUID) (map[string][]string, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("IdentifiersForEntity"), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var scheme, value string
		if err := rows.Scan(&scheme, &value); err != nil {
			return nil, err
		}
		out[scheme] = append(out[scheme], value)
	}
	return out, rows.Err()
}

// Alias types (spec 4).
const (
	AliasLabel      = "label"
	AliasAlias      = "alias"
	AliasOfficial   = "official"
	AliasFormer     = "former"
	AliasDBA        = "dba"
	AliasEX21       = "ex21"
	AliasGLEIFLegal = "gleif_legal"
	AliasTicker     = "ticker"
	AliasManual     = "manual"
)

// UpsertAlias records a name for an entity under the normalized matching key.
func (d *DB) UpsertAlias(ctx context.Context, entityID uuid.UUID, alias, norm, aliasType string, sourceID int16) error {
	if norm == "" {
		return nil // nothing matchable
	}
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertAlias"), entityID, alias, norm, aliasType, sourceID)
	return err
}

// AliasesForEntity returns every recorded alias string for an entity.
func (d *DB) AliasesForEntity(ctx context.Context, entityID uuid.UUID) ([]string, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("AliasesForEntity"), entityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Candidate is a possible entity for a raw name, with the score that produced it.
type Candidate struct {
	ID           uuid.UUID `json:"entity_id"`
	Slug         string    `json:"slug,omitempty"`
	Kind         Kind      `json:"kind"`
	Name         string    `json:"name"`
	Country      *string   `json:"country,omitempty"`
	IndustryCode *string   `json:"industry_code,omitempty"`
	Score        float64   `json:"match_confidence"`
	AliasType    string    `json:"alias_type,omitempty"`
}

// ExactAliasCandidates returns every entity holding this exact normalized alias
// (resolution tier 2).
func (d *DB) ExactAliasCandidates(ctx context.Context, norm string) ([]Candidate, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("ExactAliasCandidates"), norm)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Candidate
	for rows.Next() {
		c := Candidate{Score: 1}
		var kind string
		if err := rows.Scan(&c.ID, &c.Slug, &kind, &c.Name, &c.Country, &c.IndustryCode, &c.AliasType); err != nil {
			return nil, err
		}
		c.Kind = Kind(kind)
		out = append(out, c)
	}
	return out, rows.Err()
}

// FuzzyAliasCandidates returns trigram matches at or above minScore
// (resolution tier 3).
func (d *DB) FuzzyAliasCandidates(ctx context.Context, norm string, minScore float64, limit int) ([]Candidate, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("FuzzyAliasCandidates"), norm, minScore, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Candidate
	for rows.Next() {
		var c Candidate
		var kind string
		if err := rows.Scan(&c.ID, &c.Slug, &kind, &c.Name, &c.Country, &c.IndustryCode, &c.Score); err != nil {
			return nil, err
		}
		c.Kind = Kind(kind)
		out = append(out, c)
	}
	return out, rows.Err()
}

// SearchEntities powers /v1/search and user product input.
func (d *DB) SearchEntities(ctx context.Context, norm string, kind *string, limit int) ([]Candidate, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("SearchEntities"), norm, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Candidate{}
	for rows.Next() {
		var c Candidate
		var k string
		var score float32
		if err := rows.Scan(&c.ID, &c.Slug, &k, &c.Name, &c.Country, &score); err != nil {
			return nil, err
		}
		c.Kind, c.Score = Kind(k), float64(score)
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertProductCode maps a GTIN to its product or brand entity.
func (d *DB) UpsertProductCode(ctx context.Context, gtin string, entityID *uuid.UUID, name *string, sourceID int16) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertProductCode"), gtin, entityID, name, sourceID)
	return err
}

// ProductCode is a barcode lookup result.
type ProductCode struct {
	GTIN       string
	Name       *string
	EntityID   *uuid.UUID
	EntitySlug *string
	EntityKind *string
	EntityName *string
}

// ProductByGTIN resolves a barcode (GET /v1/products/gtin/{gtin}).
func (d *DB) ProductByGTIN(ctx context.Context, gtin string) (ProductCode, error) {
	var p ProductCode
	err := d.Pool.QueryRow(ctx, d.q.get("ProductByGTIN"), gtin).
		Scan(&p.GTIN, &p.Name, &p.EntityID, &p.EntitySlug, &p.EntityKind, &p.EntityName)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// Category is a node of the consumer category tree.
type Category struct {
	Code       string  `json:"code"`
	Name       string  `json:"name"`
	ParentCode *string `json:"parent_code,omitempty"`
	// ParentName is filled in by CategoriesForEntity only, for callers that need to
	// name the shelf a set of sibling categories shares. It stays out of the JSON:
	// the tree endpoint already carries every name, keyed by code.
	ParentName *string `json:"-"`
	// EntityCount counts scorable entities in this category or its children. A
	// category with none is a dead end to browse, so the client can hide it.
	EntityCount int64 `json:"entity_count"`
}

// UpsertCategory seeds one category.
func (d *DB) UpsertCategory(ctx context.Context, c Category) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertCategory"), c.Code, c.Name, c.ParentCode)
	return err
}

// ListCategories returns the whole tree (GET /v1/categories).
func (d *DB) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("ListCategories"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.Code, &c.Name, &c.ParentCode, &c.EntityCount); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CategoryEntities browses the entities tagged with a category or its children,
// ranked so recognisable consumer brands come before holding companies. The quiz
// previously browsed by running a name search for the category label, which
// surfaced SEC Exhibit 21 subsidiaries that merely had the word in their name.
func (d *DB) CategoryEntities(ctx context.Context, code string, limit int) ([]Candidate, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("CategoryEntities"), code, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Candidate{}
	for rows.Next() {
		c := Candidate{}
		var kind string
		if err := rows.Scan(&c.ID, &c.Slug, &kind, &c.Name, &c.Country, &c.Score); err != nil {
			return nil, err
		}
		c.Kind = Kind(kind)
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertEntityCategory tags an entity with a consumer category.
func (d *DB) UpsertEntityCategory(ctx context.Context, entityID uuid.UUID, code string, sourceID int16) error {
	_, err := d.Pool.Exec(ctx, d.q.get("UpsertEntityCategory"), entityID, code, sourceID)
	return err
}

// CategoriesForEntity lists an entity's category tags.
func (d *DB) CategoriesForEntity(ctx context.Context, id uuid.UUID) ([]Category, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("CategoriesForEntity"), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Category{}
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.Code, &c.Name, &c.ParentCode, &c.ParentName); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// EntitiesInCategories is the candidate pool for alternatives (6.8).
func (d *DB) EntitiesInCategories(ctx context.Context, codes []string) ([]uuid.UUID, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("EntitiesInCategories"), codes)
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

// CountEntitiesByKind is printed by `ce bootstrap` (5.1).
func (d *DB) CountEntitiesByKind(ctx context.Context) (map[string]int64, error) {
	rows, err := d.Pool.Query(ctx, d.q.get("CountEntitiesByKind"))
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

// AllScorableEntities lists every entity that can carry a score (companies, brands
// and products). Funds, people and governments are identified but never scored.
func (d *DB) AllScorableEntities(ctx context.Context) ([]uuid.UUID, error) {
	return d.uuidList(ctx, "AllScorableEntities")
}
