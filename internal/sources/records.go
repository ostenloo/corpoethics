package sources

import (
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
)

// EntityRecord is a company, brand or product with the names and keys that identify
// it. Identity is resolved through Ref, so a source never needs to know the UUID.
type EntityRecord struct {
	ID         string
	Ref        EntityRef
	Kind       db.Kind
	Name       string
	Aliases    []Alias
	Keys       map[string]string // identifier scheme -> value
	Facts      EntityFacts
	Categories []string
	GTINs      []GTIN
}

// RecordID implements Record.
func (r EntityRecord) RecordID() string { return r.ID }

// EntityRef says how to find or create the entity a record is about. Exactly one
// field is used, in this order: QID, then an identifier, then the name.
type EntityRef struct {
	QID     string
	Scheme  string
	Value   string
	Name    string
	Kind    db.Kind
	Country string // optional ISO-2 country hint (e.g. "US" for FEC)

	// AltNames are further names for the same entity, tried in order after Name
	// when Name matches nothing (e.g. an FEC PAC's registered name after its
	// connected organisation). An entity is only ever created under Name.
	AltNames []string
	// AllowFuzzy lets a lookup-only reference (CreateIfMissing false) fall back to
	// a strict trigram match when no name matches exactly. It is ignored for
	// references that may create.
	AllowFuzzy bool

	CreateIfMissing bool
}

// Alias is one name for an entity.
type Alias struct {
	Name string
	Type string // db.AliasLabel, db.AliasEX21, ...
}

// EntityFacts are the merged attributes of an entity. A nil field leaves whatever is
// already stored alone.
type EntityFacts struct {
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
}

// GTIN is a barcode mapped to a product or brand.
type GTIN struct {
	Code string
	Name string
}

// EdgeRecord is one sourced ownership claim.
type EdgeRecord struct {
	ID        string
	Child     EntityRef
	Parent    EntityRef
	Relation  string
	StakePct  *float64
	ValidFrom *time.Time
	ValidTo   *time.Time
	RawFileID *int64
}

// RecordID implements Record.
func (r EdgeRecord) RecordID() string { return r.ID }

// IncidentRecord is one sourced thing a company did, with the facts the severity
// rubric reads and at least one piece of evidence.
type IncidentRecord struct {
	ID             string
	Title          string
	Summary        string
	Status         string
	Facts          score.Facts
	Issues         []string
	OccurredFrom   *time.Time
	OccurredTo     *time.Time
	AnnouncedOn    time.Time
	Agency         string
	Jurisdiction   string
	Country        string
	Confidence     float64
	Extraction     string // defaults to "structured"
	LLMCallID      *int64
	SourceVerified *bool // defaults to true
	Via            string
	DedupeKey      string
	Parties        []PartyRecord
	Evidence       []db.Evidence
	RawFileID      *int64
}

// RecordID implements Record.
func (r IncidentRecord) RecordID() string { return r.ID }

// PartyRecord is a named party on an incident, plus the hints that help resolve it.
type PartyRecord struct {
	RawName string
	Role    string
	Country string
	NAICS   string
	Keys    map[string]string
}

// PoliticalRecord is one PAC contribution, lobbying spend, employee giving, or
// corporate super PAC row.
type PoliticalRecord struct {
	ID                   string
	Entity               EntityRef
	Cycle                int
	Channel              string
	Party                *string
	IssueCode            *string
	RecipientCommitteeID *string
	AmountUSD            float64
}

// RecordID implements Record.
func (r PoliticalRecord) RecordID() string { return r.ID }

// PACCandidateFlowRecord is one corporate PAC -> congressional candidate aggregate
// used to compute company political positions from roll-call votes (spec v3).
type PACCandidateFlowRecord struct {
	ID             string
	Entity         EntityRef
	Cycle          int
	FECCandidateID string
	AmountUSD      float64
}

// RecordID implements Record.
func (r PACCandidateFlowRecord) RecordID() string { return r.ID }

// EmployeeCandidateFlowRecord is one employer -> congressional candidate aggregate
// from individual contributions, used for the employee political position basis (spec v6 §3.1).
type EmployeeCandidateFlowRecord struct {
	ID             string
	Entity         EntityRef
	Cycle          int
	FECCandidateID string
	AmountUSD      float64
	Contributors   int
}

// RecordID implements Record.
func (r EmployeeCandidateFlowRecord) RecordID() string { return r.ID }

// RollCallRecord is one congressional roll-call vote metadata row (spec v3).
type RollCallRecord struct {
	ID       string
	Congress int
	Chamber  string
	Roll     int
	Date     *time.Time
	Question string
}

// RecordID implements Record.
func (r RollCallRecord) RecordID() string { return r.ID }

// MemberVoteRecord is one lawmaker's vote on a congressional roll call (spec v3).
type MemberVoteRecord struct {
	ID         string
	Congress   int
	Chamber    string
	Roll       int
	BioguideID string
	Vote       string // yea | nay | present | not_voting
}

// RecordID implements Record.
func (r MemberVoteRecord) RecordID() string { return r.ID }

// LegislatorFECRecord maps a lawmaker bioguide_id to an FEC candidate ID (spec v3).
type LegislatorFECRecord struct {
	ID             string
	BioguideID     string
	FECCandidateID string
}

// RecordID implements Record.
func (r LegislatorFECRecord) RecordID() string { return r.ID }

// RatingRecord is a positive signal, benchmark rating, or size-normalized metric
// (spec 6.6, spec v2 §B.2). Certifications never offset harms.
type RatingRecord struct {
	ID              string
	Entity          EntityRef
	Metric          string
	Value           *float64
	ScaleMin        *float64
	ScaleMax        *float64
	HigherIsBetter  bool
	Year            *int
	URL             *string
	Basis           string  // "metric" | "rating" | "certification"
	IssueCode       *string // target issue for scoring (nil for certifications)
	NormalizedValue *float64
	Unit            *string
}

// RecordID implements Record.
func (r RatingRecord) RecordID() string { return r.ID }

// ReviewRecord asks for a human decision without touching the data itself.
type ReviewRecord struct {
	ID         string
	Kind       string
	Subject    any
	Candidates any
}

// RecordID implements Record.
func (r ReviewRecord) RecordID() string { return r.ID }

// resolvedEntity is the outcome of resolving an EntityRef.
type resolvedEntity struct {
	id     uuid.UUID
	create bool
}
