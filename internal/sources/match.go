package sources

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
)

// Fuzzy fallback thresholds for lookup-only references (EntityRef.AllowFuzzy).
// They are deliberately strict: a wrong attribution puts one company's political
// money on another, which is worse than leaving the money unattributed.
const (
	// fuzzyMinScore is the lowest trigram similarity considered at all.
	fuzzyMinScore = 0.80
	// fuzzyStrongScore is accepted when no rival is within fuzzyStrongMargin
	// (or every close rival rolls up to the same ultimate parent).
	fuzzyStrongScore  = 0.85
	fuzzyStrongMargin = 0.06
	// Between fuzzyMinScore and fuzzyStrongScore, only a public company with no
	// rival within fuzzyPublicMargin is accepted.
	fuzzyPublicMargin = 0.08
	// fuzzyMinNormLen keeps short acronyms ("HDR", "CRH") out of fuzzy matching:
	// at three letters a trigram score says nothing.
	fuzzyMinNormLen = 5
	// fuzzyLimit is how many fuzzy candidates are read per name.
	fuzzyLimit = 10
)

// usStateCodes are the suffixes SEC EDGAR appends to a conformed company name to
// tell same-named registrants apart ("VALERO ENERGY CORP/TX", "HORMEL FOODS CORP
// /DE/"). They survive normalization as a trailing word.
var usStateCodes = strings.Fields(`al ak az ar ca co ct de dc fl ga hi id il in ia ks ky
	la me md ma mi mn ms mo mt ne nv nh nj nm ny nc nd oh ok or pa pr ri sc sd tn tx ut
	vt va wa wv wi wy`)

// secLegalBeforeState are the legal forms EDGAR keeps in front of the state code
// ("corp tx", "co inc de"); Normalize cannot strip them because they are no longer
// the last word.
var secLegalBeforeState = []string{"", "inc", "corp", "co", "ltd", "company", "corporation", "co inc", "plc", "lp", "llc"}

// refNames is the reference's names in order, deduplicated by normalized form.
func refNames(ref EntityRef) []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range append([]string{ref.Name}, ref.AltNames...) {
		norm := resolve.Normalize(n)
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, n)
	}
	return out
}

// aliasCand is one entity holding a matching alias.
type aliasCand struct {
	id      uuid.UUID
	kind    string
	country string
}

// nameTier is one way of looking a normalized name up among exact aliases.
type nameTier struct {
	label string
	query string // named query sharing ExactAliasCandidates' projection
	arg   any
}

// resolveByName resolves a reference by its names. For each candidate name in turn
// it tries the exact normalized alias and, for lookup-only references, two looser
// exact forms: the space-collapsed alias ("exxon mobil" = "exxonmobil") and the SEC
// conformed name with its state suffix ("valero energy" = "valero energy corp tx").
// Each tier applies the same kind, country and parent/public disambiguation. Only if
// every name fails does a lookup-only reference with AllowFuzzy try a strict trigram
// match; only a reference that may create ever creates, and only under ref.Name.
func (l *Loader) resolveByName(ctx context.Context, tx pgx.Tx, ref EntityRef, kind db.Kind) (uuid.UUID, error) {
	names := refNames(ref)
	if len(names) == 0 {
		return uuid.Nil, fmt.Errorf("%w: empty name", ErrUnknownEntity)
	}

	var ambiguous error
	for i, name := range names {
		norm := resolve.Normalize(name)
		tiers := []nameTier{{"exact", "ExactAliasCandidates", norm}}
		if !ref.CreateIfMissing {
			if collapsed := strings.ReplaceAll(norm, " ", ""); len(collapsed) >= 4 {
				tiers = append(tiers, nameTier{"collapsed", "CollapsedAliasCandidates", collapsed})
			}
			if ref.Country == "" || strings.EqualFold(ref.Country, "US") {
				tiers = append(tiers, nameTier{"sec_state_suffix", "ExactAliasCandidatesAny", secStateVariants(norm)})
			}
		}
		for _, tier := range tiers {
			cands, err := l.aliasCandidates(ctx, tx, tier.query, tier.arg)
			if err != nil {
				return uuid.Nil, err
			}
			id, n, err := pickAliasCandidate(ctx, tx, ref, cands)
			if err != nil {
				return uuid.Nil, err
			}
			if n == 1 {
				if i > 0 || tier.label != "exact" {
					l.logMatch("entity matched by alternate name", ref, name, tier.label, id, "", 1)
				}
				return id, nil
			}
			if n > 1 {
				if ambiguous == nil {
					ambiguous = fmt.Errorf("%w: %q matches %d entities", ErrAmbiguousEntity, name, n)
				}
				break // a looser tier of the same name cannot do better
			}
		}
	}

	if ref.AllowFuzzy && !ref.CreateIfMissing {
		id, ok, err := l.resolveFuzzy(ctx, tx, ref, kind, names)
		if err != nil {
			return uuid.Nil, err
		}
		if ok {
			return id, nil
		}
	}

	switch {
	case ambiguous != nil:
		return uuid.Nil, ambiguous
	case !ref.CreateIfMissing:
		return uuid.Nil, fmt.Errorf("%w: %q", ErrUnknownEntity, ref.Name)
	}
	name := nameOr(ref.Name, names[0])
	id, err := l.insertEntity(ctx, tx, kind, name)
	if err != nil {
		return uuid.Nil, err
	}
	if err := l.insertAlias(ctx, tx, id, name, db.AliasLabel); err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// secStateVariants lists the EDGAR conformed-name forms of a normalized name.
func secStateVariants(norm string) []string {
	out := make([]string, 0, len(usStateCodes)*len(secLegalBeforeState))
	for _, legal := range secLegalBeforeState {
		prefix := norm + " "
		if legal != "" {
			prefix += legal + " "
		}
		for _, st := range usStateCodes {
			out = append(out, prefix+st)
		}
	}
	return out
}

// aliasCandidates runs one of the exact-alias queries, which share a projection.
func (l *Loader) aliasCandidates(ctx context.Context, tx pgx.Tx, query string, arg any) ([]aliasCand, error) {
	rows, err := tx.Query(ctx, l.DB.SQL(query), arg)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cands []aliasCand
	for rows.Next() {
		var id uuid.UUID
		var slug, k, name, aliasType string
		var country, industry *string
		if err := rows.Scan(&id, &slug, &k, &name, &country, &industry, &aliasType); err != nil {
			return nil, err
		}
		var cc string
		if country != nil {
			cc = *country
		}
		cands = append(cands, aliasCand{id: id, kind: k, country: cc})
	}
	return cands, rows.Err()
}

// pickAliasCandidate narrows exact-alias candidates the way every name tier does and
// reports how many remain: 1 with its id, 0, or more than 1 (ambiguous).
func pickAliasCandidate(ctx context.Context, tx pgx.Tx, ref EntityRef, cands []aliasCand) (uuid.UUID, int, error) {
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
		resolved, ok, err := resolveAmbiguousByParentOrPublic(ctx, tx, ids)
		if err != nil {
			return uuid.Nil, 0, err
		}
		if ok {
			return resolved, 1, nil
		}
	}
	if len(cands) == 1 {
		return cands[0].id, 1, nil
	}
	return uuid.Nil, len(cands), nil
}

// fuzzyCand is one trigram match of the requested kind.
type fuzzyCand struct {
	id      uuid.UUID
	name    string
	country string
	public  bool
	score   float64
}

// resolveFuzzy is the last resort for a lookup-only reference: a trigram match on
// each candidate name of at least five characters, restricted to the requested kind
// and preferring the requested country. A match is accepted only when it is both
// strong and unambiguous:
//
//   - score >= 0.85 and no rival within 0.06, or every close rival rolls up to the
//     same ultimate parent (which is then returned, as for exact matches); or
//   - score >= 0.80, a public company, and no rival within 0.08.
//
// A candidate outside the preferred country that scores at least as well counts as a
// rival, so the country preference never hides a better match.
func (l *Loader) resolveFuzzy(ctx context.Context, tx pgx.Tx, ref EntityRef, kind db.Kind, names []string) (uuid.UUID, bool, error) {
	for _, name := range names {
		norm := resolve.Normalize(name)
		if len([]rune(norm)) < fuzzyMinNormLen {
			continue
		}
		cands, err := l.fuzzyCandidates(ctx, tx, norm, kind)
		if err != nil {
			return uuid.Nil, false, err
		}
		if len(cands) == 0 {
			continue
		}
		id, best, ok, err := pickFuzzy(ctx, tx, ref, cands)
		if err != nil {
			return uuid.Nil, false, err
		}
		if ok {
			l.logMatch("entity matched by fuzzy name", ref, name, "fuzzy", id, best.name, best.score)
			return id, true, nil
		}
	}
	return uuid.Nil, false, nil
}

func (l *Loader) fuzzyCandidates(ctx context.Context, tx pgx.Tx, norm string, kind db.Kind) ([]fuzzyCand, error) {
	rows, err := tx.Query(ctx, l.DB.SQL("FuzzyAliasCandidatesByKind"), norm, fuzzyMinScore, string(kind), fuzzyLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []fuzzyCand
	for rows.Next() {
		var c fuzzyCand
		var country *string
		if err := rows.Scan(&c.id, &c.name, &country, &c.public, &c.score); err != nil {
			return nil, err
		}
		if country != nil {
			c.country = *country
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// pickFuzzy applies the acceptance rules documented on resolveFuzzy.
// It returns the accepted id and the best candidate it was chosen through.
func pickFuzzy(ctx context.Context, tx pgx.Tx, ref EntityRef, cands []fuzzyCand) (uuid.UUID, fuzzyCand, bool, error) {
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].score > cands[j].score })

	preferred, others := cands, []fuzzyCand(nil)
	if ref.Country != "" {
		var in, out []fuzzyCand
		for _, c := range cands {
			if strings.EqualFold(c.country, ref.Country) {
				in = append(in, c)
			} else {
				out = append(out, c)
			}
		}
		if len(in) > 0 {
			preferred, others = in, out
		}
	}
	best := preferred[0]

	// Rivals: preferred candidates close behind, plus any out-of-country candidate
	// that scores at least as well as the best preferred one.
	rivalsWithin := func(margin float64) []fuzzyCand {
		var r []fuzzyCand
		for _, c := range preferred[1:] {
			if c.score >= best.score-margin {
				r = append(r, c)
			}
		}
		for _, c := range others {
			if c.score >= best.score {
				r = append(r, c)
			}
		}
		return r
	}

	if best.score >= fuzzyStrongScore {
		rivals := rivalsWithin(fuzzyStrongMargin)
		if len(rivals) == 0 {
			return best.id, best, true, nil
		}
		ids := []uuid.UUID{best.id}
		for _, r := range rivals {
			ids = append(ids, r.id)
		}
		facts, err := candidateFacts(ctx, tx, ids)
		if err != nil {
			return uuid.Nil, fuzzyCand{}, false, err
		}
		ultimates := map[uuid.UUID]bool{}
		for _, id := range ids {
			if f, ok := facts[id]; ok {
				ultimates[f.ultimate] = true
			} else {
				ultimates[id] = true
			}
		}
		if len(ultimates) == 1 {
			for ult := range ultimates {
				return ult, best, true, nil
			}
		}
	}

	if best.score >= fuzzyMinScore && best.public && len(rivalsWithin(fuzzyPublicMargin)) == 0 {
		return best.id, best, true, nil
	}
	return uuid.Nil, fuzzyCand{}, false, nil
}

// logMatch records a match made by anything other than the primary name's exact
// alias, so attributions can be audited after a run.
func (l *Loader) logMatch(msg string, ref EntityRef, name, tier string, id uuid.UUID, entityName string, score float64) {
	if l.Log == nil {
		return
	}
	l.Log.Info(msg, "source", l.SourceName, "scheme", ref.Scheme, "value", ref.Value,
		"ref_name", ref.Name, "matched_name", name, "tier", tier,
		"entity_id", id, "entity_name", entityName, "score", fmt.Sprintf("%.3f", score))
}
