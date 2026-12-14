package resolve

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
)

// Resolver turns a raw party name into an entity, in tiers, stopping at the first
// confident hit (spec 5.3). Only `auto` and `confirmed` matches count toward scores.
type Resolver struct {
	DB    *db.DB
	Cfg   *score.Config
	Seeds *seed.Seeds
}

// Hints are the extra fields a source record carries, used to break ties.
type Hints struct {
	Identifiers map[string]string // scheme -> value, e.g. {"cik": "0000104169"}
	Country     string            // ISO-2, when the record states one
	NAICS       string
}

// Result is the outcome of resolving one raw name.
type Result struct {
	EntityID   *uuid.UUID
	Method     string
	Score      *float64
	Status     string
	Role       string // set when the franchise rule overrode the record's role
	Candidates []db.Candidate
}

// ResolveParty runs the resolution tiers for an incident party.
//
// Tier order: a stored human decision, then deterministic identifiers, then an exact
// normalized alias, then trigram similarity. A name that trades under a brand it does
// not own is attributed to the brand with the franchisee role instead.
func (r *Resolver) ResolveParty(ctx context.Context, rawName, role string, h Hints) (Result, error) {
	norm := Normalize(rawName)
	if norm == "" {
		return Result{Status: db.MatchUnmatched}, nil
	}

	// A decision Austin already made for this name wins over every tier, and is
	// reused for every future record naming it (5.3).
	if entityID, rejected, found, err := r.DB.PartyDecision(ctx, norm); err != nil {
		return Result{}, err
	} else if found {
		if rejected {
			return Result{Status: db.MatchRejected, Method: db.MethodHuman}, nil
		}
		one := 1.0
		return Result{EntityID: entityID, Method: db.MethodHuman, Score: &one,
			Status: db.MatchConfirmed}, nil
	}

	// Tier 1: deterministic identifiers.
	for scheme, value := range h.Identifiers {
		if value == "" {
			continue
		}
		id, err := r.DB.EntityByIdentifier(ctx, scheme, value)
		if err == nil {
			one := 1.0
			return Result{EntityID: &id, Method: db.MethodIdentifier, Score: &one,
				Status: db.MatchAuto}, nil
		}
		if err != db.ErrNotFound {
			return Result{}, err
		}
	}

	// The franchise rule: "SHAH ENTERPRISES LLC DBA SUBWAY #1234" is not Subway.
	// The incident is linked to the brand with the franchisee role, which scoring
	// weights down, rather than being charged to the brand owner in full (5.3).
	if brand, ok := FranchiseBrand(rawName); ok {
		if res, err := r.matchName(ctx, brand, h, true); err != nil {
			return Result{}, err
		} else if res.Status == db.MatchAuto {
			res.Role = db.RoleFranchisee
			return res, nil
		}
	}

	return r.matchName(ctx, rawName, h, false)
}

// matchName runs the alias tiers for one name. When allowBrands is false (normal
// corporate respondent resolution), only `company` entities can auto-match: a hit
// against a standalone grocery/consumer brand (e.g. OFF "Allen" or "Ks") is routed
// to review rather than auto-attributed to a legal defendant.
func (r *Resolver) matchName(ctx context.Context, name string, h Hints, allowBrands bool) (Result, error) {
	norm := Normalize(name)
	if norm == "" {
		return Result{Status: db.MatchUnmatched}, nil
	}

	// Tier 2: exact normalized alias.
	exact, err := r.DB.ExactAliasCandidates(ctx, norm)
	if err != nil {
		return Result{}, err
	}
	if !allowBrands && len(exact) > 0 {
		companies := onlyCompanies(exact)
		if len(companies) == 0 {
			return Result{Status: db.MatchNeedsReview, Method: db.MethodExactAlias,
				Candidates: trim(exact, r.Cfg.Resolution.ReviewCandidates)}, nil
		}
		exact = companies
	}
	switch len(exact) {
	case 1:
		one := 1.0
		return Result{EntityID: &exact[0].ID, Method: db.MethodExactAlias, Score: &one,
			Status: db.MatchAuto}, nil
	case 0:
		// fall through to fuzzy
	default:
		// Several entities share the name: disambiguate on country and industry.
		narrowed := r.compatible(exact, h)
		if len(narrowed) == 1 {
			one := 1.0
			return Result{EntityID: &narrowed[0].ID, Method: db.MethodExactAlias, Score: &one,
				Status: db.MatchAuto}, nil
		}
		// If every compatible candidate belongs to the exact same corporate family
		// (e.g. Apple Inc. + its subsidiaries Apple AB, Apple GmbH, APPLE ApS),
		// there is no cross-company ambiguity — resolve to their common ultimate parent.
		if len(narrowed) > 1 {
			if rootID, ok := r.commonUltimateParent(ctx, narrowed); ok {
				one := 1.0
				return Result{EntityID: &rootID, Method: db.MethodExactAlias, Score: &one,
					Status: db.MatchAuto}, nil
			}
		}
		return Result{Status: db.MatchNeedsReview, Method: db.MethodExactAlias,
			Candidates: trim(exact, r.Cfg.Resolution.ReviewCandidates)}, nil
	}

	// Tier 3: trigram similarity.
	fuzzy, err := r.DB.FuzzyAliasCandidates(ctx, norm,
		r.Cfg.Resolution.FuzzyReviewMin, r.Cfg.Resolution.ReviewCandidates)
	if err != nil {
		return Result{}, err
	}
	if len(fuzzy) == 0 {
		return Result{Status: db.MatchUnmatched}, nil
	}
	if !allowBrands {
		companies := onlyCompanies(fuzzy)
		if len(companies) == 0 {
			return Result{Status: db.MatchNeedsReview, Method: db.MethodFuzzy,
				Candidates: trim(fuzzy, r.Cfg.Resolution.ReviewCandidates)}, nil
		}
		fuzzy = companies
	}
	best := fuzzy[0]
	if best.Score >= r.Cfg.Resolution.FuzzyAutoMin && len(r.compatible([]db.Candidate{best}, h)) == 1 {
		// A clear winner is only automatic when nothing else is nearly as close.
		if len(fuzzy) == 1 || fuzzy[1].Score < r.Cfg.Resolution.FuzzyAutoMin {
			s := best.Score
			return Result{EntityID: &best.ID, Method: db.MethodFuzzy, Score: &s,
				Status: db.MatchAuto}, nil
		}
	}
	return Result{Status: db.MatchNeedsReview, Method: db.MethodFuzzy,
		Candidates: trim(fuzzy, r.Cfg.Resolution.ReviewCandidates)}, nil
}

func onlyCompanies(candidates []db.Candidate) []db.Candidate {
	out := make([]db.Candidate, 0, len(candidates))
	for _, c := range candidates {
		if c.Kind == db.KindCompany {
			out = append(out, c)
		}
	}
	return out
}

// commonUltimateParent returns the shared ultimate parent ID when every candidate
// in a multi-way exact-alias tie belongs to the exact same corporate group.
func (r *Resolver) commonUltimateParent(ctx context.Context, candidates []db.Candidate) (uuid.UUID, bool) {
	if len(candidates) < 2 {
		return uuid.Nil, false
	}
	ids := make([]uuid.UUID, len(candidates))
	for i, c := range candidates {
		ids[i] = c.ID
	}
	roots, err := r.DB.UltimateParentsOfMany(ctx, ids)
	if err != nil {
		return uuid.Nil, false
	}
	var common uuid.UUID
	for _, id := range ids {
		root, ok := roots[id]
		if !ok || root == uuid.Nil {
			root = id
		}
		if common == uuid.Nil {
			common = root
		} else if root != common {
			return uuid.Nil, false
		}
	}
	return common, common != uuid.Nil
}

// compatible filters candidates whose country or industry contradicts the record.
// A candidate with no country or industry recorded is kept: an unknown is not a
// contradiction.
func (r *Resolver) compatible(candidates []db.Candidate, h Hints) []db.Candidate {
	out := make([]db.Candidate, 0, len(candidates))
	for _, c := range candidates {
		if h.Country != "" && c.Country != nil && !strings.EqualFold(*c.Country, h.Country) {
			continue
		}
		if !r.industryCompatible(c, h) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// industryCompatible compares the record's NAICS sector with the candidate's stored
// industry through seed/naics_map.yaml.
func (r *Resolver) industryCompatible(c db.Candidate, h Hints) bool {
	if h.NAICS == "" || c.IndustryCode == nil || *c.IndustryCode == "" || r.Seeds == nil {
		return true
	}
	recordKey, _, ok := r.Seeds.IndustryForNAICS(h.NAICS)
	if !ok {
		return true
	}
	candidateKey, _, ok := r.Seeds.IndustryForNAICS(*c.IndustryCode)
	if !ok {
		return true
	}
	// Same NAICS sector (first two digits) is close enough: sub-sector boundaries
	// are not reliable enough to reject a match on.
	return recordKey[:2] == candidateKey[:2]
}

func trim(c []db.Candidate, n int) []db.Candidate {
	if len(c) > n {
		return c[:n]
	}
	return c
}

// ApplyParty resolves a party and writes the outcome, queueing a review item when
// the match needs a human (5.3).
func (r *Resolver) ApplyParty(ctx context.Context, incidentID uuid.UUID, rawName, role string, h Hints) (Result, error) {
	res, err := r.ResolveParty(ctx, rawName, role, h)
	if err != nil {
		return res, err
	}
	if err := r.ApplyResolved(ctx, incidentID, rawName, role, h, res); err != nil {
		return res, err
	}
	return res, nil
}

// ApplyResolved persists a precomputed resolution result. Batch callers can reuse
// ResolveParty across incidents that share a raw_name and pass the cached result here.
func (r *Resolver) ApplyResolved(ctx context.Context, incidentID uuid.UUID, rawName, role string, h Hints, res Result) error {
	finalRole := role
	if res.Role != "" {
		finalRole = res.Role
	}
	if err := r.DB.UpsertParty(ctx, db.Party{
		IncidentID: incidentID, RawName: rawName, Role: finalRole, Status: db.MatchUnmatched,
	}); err != nil {
		return err
	}
	if err := r.DB.SetPartyMatch(ctx, incidentID, rawName, res.EntityID, res.Method,
		res.Score, res.Status); err != nil {
		return err
	}
	if res.Status == db.MatchNeedsReview {
		subject := map[string]any{
			"incident_id": incidentID, "raw_name": rawName, "norm": Normalize(rawName),
			"role": finalRole, "country": h.Country, "naics": h.NAICS,
		}
		if _, _, err := r.DB.EnqueueReview(ctx, db.ReviewPartyMatch, subject, res.Candidates); err != nil {
			return fmt.Errorf("queue party review: %w", err)
		}
	}
	return nil
}

// ResolveUserInput ranks candidates for a product or brand the user typed. The API
// always returns ranked candidates and the client confirms; the system never guesses
// silently (5.6).
func (r *Resolver) ResolveUserInput(ctx context.Context, raw string, limit int) ([]db.Candidate, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	// A barcode resolves exactly, before any name matching.
	if gtin := digitsOnly(raw); len(gtin) >= 8 && len(gtin) <= 14 && gtin == raw {
		if p, err := r.DB.ProductByGTIN(ctx, gtin); err == nil && p.EntityID != nil {
			return []db.Candidate{{
				ID: *p.EntityID, Kind: db.Kind(deref(p.EntityKind)),
				Name: deref(p.EntityName), Score: 1,
			}}, nil
		} else if err != nil && err != db.ErrNotFound {
			return nil, err
		}
	}

	norm := Normalize(raw)
	if norm == "" {
		return nil, nil
	}
	candidates, err := r.DB.SearchEntities(ctx, norm, nil, limit)
	if err != nil {
		return nil, err
	}
	// Nothing plausible: log the input so `ce review aliases` can map it by hand.
	if len(candidates) == 0 || candidates[0].Score < r.Cfg.Resolution.UserInputMin {
		if err := r.DB.RecordUnresolvedInput(ctx, norm, raw); err != nil {
			return nil, err
		}
	}
	return candidates, nil
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
