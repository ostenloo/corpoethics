package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/score"
)

// Loader writes records to the database inside the caller's transaction. Every
// adapter embeds one, so all sources share the same upsert SQL, the same severity
// rubric and the same idempotency keys.
//
// Reads and writes both go through the transaction, so a record that creates an
// entity and then references it sees its own work.
type Loader struct {
	DB         *db.DB
	Cfg        *score.Config
	SourceID   int16
	SourceName string
	Log        *slog.Logger

	// cache maps an entity reference to its id for the duration of a run. Bulk
	// sources name the same parent thousands of times.
	cache map[string]uuid.UUID
}

// NewLoader builds a loader for one source.
func NewLoader(d *db.DB, cfg *score.Config, sourceID int16, sourceName string, log *slog.Logger) *Loader {
	return &Loader{DB: d, Cfg: cfg, SourceID: sourceID, SourceName: sourceName,
		Log: log, cache: map[string]uuid.UUID{}}
}

// ErrAmbiguousEntity means a reference matched several entities, so the record was
// skipped rather than attached to a guess.
var ErrAmbiguousEntity = errors.New("entity reference is ambiguous")

// ErrUnknownEntity means a reference matched nothing and the record did not ask for
// the entity to be created.
var ErrUnknownEntity = errors.New("entity reference matched nothing")

// ErrSkip marks a record a source deliberately declined to emit: a row whose crime
// code has no honest home in the taxonomy, a compliance action that established no
// findings, an inspection that found nothing. It is a judgement the adapter made, not
// a failure, so the run counts it separately and its rate never makes a run partial.
var ErrSkip = errors.New("record skipped by the source")

// Skip returns an ErrSkip carrying the reason, for an adapter to hand back from Parse.
func Skip(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrSkip, fmt.Sprintf(format, args...))
}

// Load dispatches one record to the right writer.
func (l *Loader) Load(ctx context.Context, tx pgx.Tx, rec Record) error {
	switch r := rec.(type) {
	case EntityRecord:
		return l.loadEntity(ctx, tx, r)
	case EdgeRecord:
		return l.loadEdge(ctx, tx, r)
	case IncidentRecord:
		return l.loadIncident(ctx, tx, r)
	case PoliticalRecord:
		return l.loadPolitical(ctx, tx, r)
	case PACCandidateFlowRecord:
		return l.loadPACCandidateFlow(ctx, tx, r)
	case RollCallRecord:
		return l.loadRollCall(ctx, tx, r)
	case MemberVoteRecord:
		return l.loadMemberVote(ctx, tx, r)
	case LegislatorFECRecord:
		return l.loadLegislatorFEC(ctx, tx, r)
	case RatingRecord:
		return l.loadRating(ctx, tx, r)
	case ReviewRecord:
		return l.loadReview(ctx, tx, r)
	default:
		return fmt.Errorf("loader: unknown record type %T", rec)
	}
}

// ResetCache clears the per-run entity cache.
func (l *Loader) ResetCache() { l.cache = map[string]uuid.UUID{} }

func refKey(r EntityRef) string {
	switch {
	case r.QID != "":
		return "qid:" + r.QID
	case r.Scheme != "" && r.Value != "":
		return r.Scheme + ":" + r.Value
	default:
		return "name:" + string(r.Kind) + ":" + resolve.Normalize(r.Name)
	}
}

// Resolve finds or creates the entity a reference points at.
func (l *Loader) Resolve(ctx context.Context, tx pgx.Tx, ref EntityRef) (uuid.UUID, error) {
	key := refKey(ref)
	if id, ok := l.cache[key]; ok {
		return id, nil
	}
	id, err := l.resolveUncached(ctx, tx, ref)
	if err != nil {
		return uuid.Nil, err
	}
	l.cache[key] = id
	return id, nil
}

func (l *Loader) resolveUncached(ctx context.Context, tx pgx.Tx, ref EntityRef) (uuid.UUID, error) {
	kind := ref.Kind
	if kind == "" {
		kind = db.KindCompany
	}

	// A Wikidata QID is a stable identity of its own. CreateIfMissing is honoured
	// here as it is for every other reference kind: an edge whose endpoint is not
	// already a known entity must not conjure one. Wikidata's ownership properties
	// point at plenty of things that are not businesses — post offices, weather
	// stations, museum pieces — and creating a company row for each of them inflates
	// the graph and slows every later stage.
	if ref.QID != "" {
		if !ref.CreateIfMissing {
			var id uuid.UUID
			err := tx.QueryRow(ctx, l.DB.SQL("EntityByQID"), ref.QID).Scan(&id)
			if err == nil {
				return id, nil
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return uuid.Nil, err
			}
			return uuid.Nil, fmt.Errorf("%w: wikidata=%s", ErrUnknownEntity, ref.QID)
		}
		var id uuid.UUID
		err := tx.QueryRow(ctx, l.DB.SQL("UpsertEntityByQID"), string(kind), nameOr(ref.Name, ref.QID),
			ref.QID, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil).Scan(&id)
		if err != nil {
			return uuid.Nil, fmt.Errorf("resolve qid %s: %w", ref.QID, err)
		}
		return id, nil
	}

	// A deterministic identifier.
	if ref.Scheme != "" && ref.Value != "" {
		var id uuid.UUID
		err := tx.QueryRow(ctx, l.DB.SQL("EntityByIdentifier"), ref.Scheme, ref.Value).Scan(&id)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, err
		}

		// The identifier is not registered yet. An identifier becomes deterministic
		// only after something attaches it once, so a reference that also carries a
		// name falls through to the name path and claims the identifier on the way
		// out. Without this an FEC committee id — which nothing else ever
		// registers — could never match on a first run, and every PAC was rejected.
		if ref.Name != "" {
			byName := ref
			byName.Scheme, byName.Value = "", ""
			if id, nameErr := l.resolveUncached(ctx, tx, byName); nameErr == nil {
				if _, err := tx.Exec(ctx, l.DB.SQL("UpsertIdentifier"),
					id, ref.Scheme, ref.Value, l.SourceID); err != nil {
					return uuid.Nil, err
				}
				return id, nil
			} else if !ref.CreateIfMissing {
				// Report why the name failed: "ambiguous" and "no such entity" lead
				// to different fixes.
				return uuid.Nil, fmt.Errorf("%s=%s not registered and %w",
					ref.Scheme, ref.Value, nameErr)
			}
		}
		if !ref.CreateIfMissing {
			return uuid.Nil, fmt.Errorf("%w: %s=%s", ErrUnknownEntity, ref.Scheme, ref.Value)
		}
		id, err = l.insertEntity(ctx, tx, kind, nameOr(ref.Name, ref.Value))
		if err != nil {
			return uuid.Nil, err
		}
		if _, err := tx.Exec(ctx, l.DB.SQL("UpsertIdentifier"), id, ref.Scheme, ref.Value, l.SourceID); err != nil {
			return uuid.Nil, err
		}
		if err := l.insertAlias(ctx, tx, id, nameOr(ref.Name, ref.Value), db.AliasLabel); err != nil {
			return uuid.Nil, err
		}
		return id, nil
	}

	// By name, through the exact normalized alias.
	norm := resolve.Normalize(ref.Name)
	if norm == "" {
		return uuid.Nil, fmt.Errorf("%w: empty name", ErrUnknownEntity)
	}
	rows, err := tx.Query(ctx, l.DB.SQL("ExactAliasCandidates"), norm)
	if err != nil {
		return uuid.Nil, err
	}
	type aliasCand struct {
		id      uuid.UUID
		kind    string
		country string
	}
	var cands []aliasCand
	for rows.Next() {
		var id uuid.UUID
		var k, name, aliasType string
		var country, industry *string
		if err := rows.Scan(&id, &k, &name, &country, &industry, &aliasType); err != nil {
			rows.Close()
			return uuid.Nil, err
		}
		var cc string
		if country != nil {
			cc = *country
		}
		cands = append(cands, aliasCand{id: id, kind: k, country: cc})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return uuid.Nil, err
	}

	// Narrow to the requested kind (e.g. a corporate PAC must resolve to a
	// company, never collide with a same-named consumer brand).
	if ref.Kind != "" && len(cands) > 0 {
		var byKind []aliasCand
		for _, c := range cands {
			if c.kind == string(ref.Kind) {
				byKind = append(byKind, c)
			}
		}
		cands = byKind
	}

	// If multiple entities still match and the caller gave a country hint (e.g.
	// US for federal FEC PACs), prefer candidates in that country.
	if len(cands) > 1 && ref.Country != "" {
		var byCountry []aliasCand
		for _, c := range cands {
			if strings.EqualFold(c.country, ref.Country) {
				byCountry = append(byCountry, c)
			}
		}
		if len(byCountry) > 0 {
			cands = byCountry
		}
	}

	// If multiple companies still match a lookup-only reference, resolve cleanly
	// when they all share one ultimate parent (e.g. regional subsidiaries) or
	// when exactly one candidate is a public company.
	if len(cands) > 1 && !ref.CreateIfMissing {
		ids := make([]uuid.UUID, len(cands))
		for i, c := range cands {
			ids[i] = c.id
		}
		if resolved, ok, err := resolveAmbiguousByParentOrPublic(ctx, tx, ids); err != nil {
			return uuid.Nil, err
		} else if ok {
			return resolved, nil
		}
	}

	switch {
	case len(cands) == 1:
		return cands[0].id, nil
	case len(cands) > 1:
		return uuid.Nil, fmt.Errorf("%w: %q matches %d entities", ErrAmbiguousEntity, ref.Name, len(cands))
	case !ref.CreateIfMissing:
		return uuid.Nil, fmt.Errorf("%w: %q", ErrUnknownEntity, ref.Name)
	}
	id, err := l.insertEntity(ctx, tx, kind, ref.Name)
	if err != nil {
		return uuid.Nil, err
	}
	if err := l.insertAlias(ctx, tx, id, ref.Name, db.AliasLabel); err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// resolveAmbiguousByParentOrPublic disambiguates multiple same-name company
// candidates when either (a) every candidate rolls up to the same ultimate
// controlling parent in ownership_closure, or (b) exactly one candidate is a
// public company.
func resolveAmbiguousByParentOrPublic(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) (uuid.UUID, bool, error) {
	rows, err := tx.Query(ctx, `
		SELECT e.id,
		       COALESCE(e.is_public, false) AS is_public,
		       COALESCE((
		           SELECT oc.ancestor_id
		           FROM ownership_closure oc
		           WHERE oc.descendant_id = e.id AND oc.depth > 0
		           ORDER BY oc.depth DESC
		           LIMIT 1
		       ), e.id) AS ultimate_id
		FROM entities e
		WHERE e.id = ANY($1)
	`, ids)
	if err != nil {
		return uuid.Nil, false, err
	}
	defer rows.Close()

	ultimates := map[uuid.UUID]bool{}
	var publicIDs []uuid.UUID
	for rows.Next() {
		var id, ult uuid.UUID
		var isPub bool
		if err := rows.Scan(&id, &isPub, &ult); err != nil {
			return uuid.Nil, false, err
		}
		ultimates[ult] = true
		if isPub {
			publicIDs = append(publicIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		return uuid.Nil, false, err
	}
	if len(ultimates) == 1 {
		for ult := range ultimates {
			return ult, true, nil
		}
	}
	if len(publicIDs) == 1 {
		return publicIDs[0], true, nil
	}
	return uuid.Nil, false, nil
}

func (l *Loader) insertEntity(ctx context.Context, tx pgx.Tx, kind db.Kind, name string) (uuid.UUID, error) {
	name = CleanUTF8(name)
	var id uuid.UUID
	err := tx.QueryRow(ctx, l.DB.SQL("InsertEntity"), string(kind), name,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil).Scan(&id)
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert entity %q: %w", name, err)
	}
	return id, nil
}

func (l *Loader) insertAlias(ctx context.Context, tx pgx.Tx, id uuid.UUID, alias, aliasType string) error {
	alias = CleanUTF8(alias)
	norm := resolve.Normalize(alias)
	if norm == "" {
		return nil
	}
	_, err := tx.Exec(ctx, l.DB.SQL("UpsertAlias"), id, alias, norm, aliasType, l.SourceID)
	return err
}

func (l *Loader) loadEntity(ctx context.Context, tx pgx.Tx, r EntityRecord) error {
	ref := r.Ref
	if ref.Name == "" {
		ref.Name = r.Name
	}
	if ref.Kind == "" {
		ref.Kind = r.Kind
	}
	ref.CreateIfMissing = true
	id, err := l.Resolve(ctx, tx, ref)
	if err != nil {
		return err
	}

	f := r.Facts
	if _, err := tx.Exec(ctx, l.DB.SQL("UpdateEntityFacts"), id, f.Country, f.Website,
		f.Description, f.RevenueUSD, f.RevenueYear, f.Employees, f.EmployeesYear,
		f.IsPublic, f.IndustryCode); err != nil {
		return fmt.Errorf("update facts for %q: %w", r.Name, err)
	}
	if err := l.insertAlias(ctx, tx, id, r.Name, db.AliasLabel); err != nil {
		return err
	}
	for _, a := range r.Aliases {
		if err := l.insertAlias(ctx, tx, id, a.Name, a.Type); err != nil {
			return err
		}
	}
	for scheme, value := range r.Keys {
		if value == "" {
			continue
		}
		// A key already claimed by another entity is a real conflict: leave it with
		// its owner and ask for a human decision rather than repointing it.
		var owner uuid.UUID
		err := tx.QueryRow(ctx, l.DB.SQL("UpsertIdentifier"), id, scheme, value, l.SourceID).Scan(&owner)
		if errors.Is(err, pgx.ErrNoRows) {
			if err := tx.QueryRow(ctx, l.DB.SQL("EntityByIdentifier"), scheme, value).Scan(&owner); err != nil {
				return err
			}
			if owner != id {
				if err := l.enqueueReview(ctx, tx, db.ReviewIdentifierClash, map[string]any{
					"scheme": scheme, "value": value, "claimed_by": owner,
					"also_claimed_by": id, "source": l.SourceName,
				}, nil); err != nil {
					return err
				}
			}
			continue
		}
		if err != nil {
			return fmt.Errorf("claim %s=%s: %w", scheme, value, err)
		}
	}
	for _, c := range r.Categories {
		if _, err := tx.Exec(ctx, l.DB.SQL("UpsertEntityCategory"), id, c, l.SourceID); err != nil {
			return fmt.Errorf("tag %q with %s: %w", r.Name, c, err)
		}
	}
	for _, g := range r.GTINs {
		if g.Code == "" {
			continue
		}
		var name *string
		if g.Name != "" {
			name = &g.Name
		}
		if _, err := tx.Exec(ctx, l.DB.SQL("UpsertProductCode"), g.Code, id, name, l.SourceID); err != nil {
			return fmt.Errorf("map gtin %s: %w", g.Code, err)
		}
	}
	return nil
}

func (l *Loader) loadEdge(ctx context.Context, tx pgx.Tx, r EdgeRecord) error {
	child, err := l.Resolve(ctx, tx, r.Child)
	if err != nil {
		return fmt.Errorf("edge %s child: %w", r.ID, err)
	}
	parent, err := l.Resolve(ctx, tx, r.Parent)
	if err != nil {
		return fmt.Errorf("edge %s parent: %w", r.ID, err)
	}
	if child == parent {
		return nil // a source naming a company as its own parent is noise, not data
	}
	var id int64
	err = tx.QueryRow(ctx, l.DB.SQL("UpsertOwnershipEdge"), child, parent, r.Relation,
		r.StakePct, r.ValidFrom, r.ValidTo, l.SourceID, r.ID, r.RawFileID).Scan(&id)
	if err != nil {
		return fmt.Errorf("upsert edge %s: %w", r.ID, err)
	}
	return nil
}

func (l *Loader) loadIncident(ctx context.Context, tx pgx.Tx, r IncidentRecord) error {
	if len(r.Evidence) == 0 {
		return fmt.Errorf("incident %s has no evidence; every incident must link to its record", r.ID)
	}
	if len(r.Issues) == 0 {
		return fmt.Errorf("incident %s has no issue codes", r.ID)
	}

	// Severity comes from the rubric, computed from the record's own fields, so every
	// source scores alike and severity_basis says which rule fired (6.2).
	severity, basis := l.Cfg.Severity(r.Facts)

	dedupeKey := r.DedupeKey
	if dedupeKey == "" {
		dedupeKey = l.SourceName + "|" + r.ID
	}
	confidence := r.Confidence
	if confidence == 0 {
		confidence = 1 // a structured record is as certain as its source
	}

	extraction := r.Extraction
	if extraction == "" {
		extraction = "structured"
	}
	sourceVerified := true
	if r.SourceVerified != nil {
		sourceVerified = *r.SourceVerified
	}

	var id uuid.UUID
	err := tx.QueryRow(ctx, l.DB.SQL("UpsertIncident"),
		CleanUTF8(r.Title), CleanUTF8(r.Summary), r.Status, severity, basis, r.OccurredFrom, r.OccurredTo,
		r.AnnouncedOn, r.Facts.PenaltyUSD, r.Facts.AffectedCount,
		nullIfEmpty(CleanUTF8(r.Agency)), nullIfEmpty(CleanUTF8(r.Jurisdiction)), nullIfEmpty(CleanUTF8(r.Country)),
		extraction, r.LLMCallID, confidence, CleanUTF8(dedupeKey), l.SourceID, CleanUTF8(r.ID),
		sourceVerified, nullIfEmpty(CleanUTF8(r.Via))).Scan(&id)
	if err != nil {
		return fmt.Errorf("upsert incident %s: %w", r.ID, err)
	}

	for _, code := range r.Issues {
		if _, err := tx.Exec(ctx, l.DB.SQL("UpsertIncidentIssue"), id, code); err != nil {
			return fmt.Errorf("incident %s issue %s: %w", r.ID, code, err)
		}
	}
	if _, err := tx.Exec(ctx, l.DB.SQL("DeleteIncidentIssuesNotIn"), id, r.Issues); err != nil {
		return err
	}
	for _, e := range r.Evidence {
		if e.RawFileID == nil {
			e.RawFileID = r.RawFileID
		}
		var evID int64
		if err := tx.QueryRow(ctx, l.DB.SQL("UpsertEvidence"), id, CleanUTF8(e.URL), cleanPtr(e.Publisher),
			e.PublishedOn, cleanPtr(e.ArchivedURL), CleanUTF8(e.Quote), e.Verified, e.RawFileID).Scan(&evID); err != nil {
			return fmt.Errorf("incident %s evidence: %w", r.ID, err)
		}
	}

	// Parties land unmatched; the resolve stage attaches them to entities (5.3).
	for _, p := range r.Parties {
		rawName := CleanUTF8(p.RawName)
		if rawName == "" {
			continue
		}
		role := p.Role
		if role == "" {
			role = db.RoleRespondent
		}
		if _, err := tx.Exec(ctx, l.DB.SQL("UpsertParty"), id, rawName, role,
			nil, nil, nil, db.MatchUnmatched); err != nil {
			return fmt.Errorf("incident %s party %q: %w", r.ID, rawName, err)
		}
	}
	return nil
}

func (l *Loader) loadPolitical(ctx context.Context, tx pgx.Tx, r PoliticalRecord) error {
	entity, err := l.Resolve(ctx, tx, r.Entity)
	if err != nil {
		return fmt.Errorf("political %s: %w", r.ID, err)
	}
	_, err = tx.Exec(ctx, l.DB.SQL("UpsertPoliticalFlow"), entity, r.Cycle, r.Channel,
		r.Party, r.IssueCode, r.AmountUSD, l.SourceID, r.ID)
	return err
}

func (l *Loader) loadPACCandidateFlow(ctx context.Context, tx pgx.Tx, r PACCandidateFlowRecord) error {
	entity, err := l.Resolve(ctx, tx, r.Entity)
	if err != nil {
		return fmt.Errorf("pac candidate %s: %w", r.ID, err)
	}
	_, err = tx.Exec(ctx, l.DB.SQL("UpsertPACCandidateFlow"), entity, r.Cycle,
		r.FECCandidateID, r.AmountUSD, l.SourceID)
	return err
}

func (l *Loader) loadRollCall(ctx context.Context, tx pgx.Tx, r RollCallRecord) error {
	_, err := tx.Exec(ctx, l.DB.SQL("UpsertRollCall"),
		r.Congress, r.Chamber, r.Roll, r.Date, CleanUTF8(r.Question))
	return err
}

func (l *Loader) loadMemberVote(ctx context.Context, tx pgx.Tx, r MemberVoteRecord) error {
	_, err := tx.Exec(ctx, l.DB.SQL("UpsertMemberVote"),
		r.Congress, r.Chamber, r.Roll, r.BioguideID, r.Vote)
	return err
}

func (l *Loader) loadLegislatorFEC(ctx context.Context, tx pgx.Tx, r LegislatorFECRecord) error {
	_, err := tx.Exec(ctx, l.DB.SQL("UpsertLegislatorFEC"),
		r.BioguideID, r.FECCandidateID)
	return err
}

func (l *Loader) loadRating(ctx context.Context, tx pgx.Tx, r RatingRecord) error {
	entity, err := l.Resolve(ctx, tx, r.Entity)
	if err != nil {
		return fmt.Errorf("rating %s: %w", r.ID, err)
	}
	basis := r.Basis
	if basis == "" {
		basis = db.RatingBasisRating
	}
	_, err = tx.Exec(ctx, l.DB.SQL("UpsertRating"), entity, l.SourceID, r.Metric, r.Value,
		r.ScaleMin, r.ScaleMax, r.HigherIsBetter, r.Year, r.URL, r.ID,
		basis, r.IssueCode, r.NormalizedValue, r.Unit)
	return err
}

func (l *Loader) loadReview(ctx context.Context, tx pgx.Tx, r ReviewRecord) error {
	return l.enqueueReview(ctx, tx, r.Kind, r.Subject, r.Candidates)
}

func (l *Loader) enqueueReview(ctx context.Context, tx pgx.Tx, kind string, subject, candidates any) error {
	subjectJSON, err := json.Marshal(subject)
	if err != nil {
		return err
	}
	var candJSON []byte
	if candidates != nil {
		if candJSON, err = json.Marshal(candidates); err != nil {
			return err
		}
	}
	var id int64
	err = tx.QueryRow(ctx, l.DB.SQL("EnqueueReview"), kind, subjectJSON, candJSON).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // already queued
	}
	return err
}

func nameOr(name, fallback string) string {
	if name != "" {
		return name
	}
	return fallback
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func cleanPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := CleanUTF8(*s)
	return &v
}
