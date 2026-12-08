package resolve_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dbtest"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
)

type env struct {
	t   *testing.T
	d   *db.DB
	r   *resolve.Resolver
	src int16
	ids map[string]uuid.UUID
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	d := dbtest.New(t)
	seeds, err := seed.Load("../../seed")
	if err != nil {
		t.Fatalf("seeds: %v", err)
	}
	if err := seeds.Apply(ctx, d); err != nil {
		t.Fatalf("apply seeds: %v", err)
	}
	cfg, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	src, err := d.SourceIDByName(ctx, "wikidata")
	if err != nil {
		t.Fatalf("source: %v", err)
	}
	return &env{t: t, d: d, src: src, ids: map[string]uuid.UUID{},
		r: &resolve.Resolver{DB: d, Cfg: cfg, Seeds: seeds}}
}

// entity creates an entity with an alias, and optionally a country and industry.
func (e *env) entity(name, kind, country, industry string, aliases ...string) uuid.UUID {
	e.t.Helper()
	ctx := context.Background()
	ent := db.Entity{Kind: db.Kind(kind), Name: name}
	if country != "" {
		ent.Country = &country
	}
	if industry != "" {
		ent.IndustryCode = &industry
	}
	id, err := e.d.InsertEntity(ctx, ent)
	if err != nil {
		e.t.Fatalf("insert %s: %v", name, err)
	}
	for _, a := range append([]string{name}, aliases...) {
		if err := e.d.UpsertAlias(ctx, id, a, resolve.Normalize(a), db.AliasLabel, e.src); err != nil {
			e.t.Fatalf("alias %s: %v", a, err)
		}
	}
	e.ids[name] = id
	return id
}

func TestIdentifierTierWinsOutright(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	walmart := e.entity("Walmart Inc.", "company", "US", "452")
	e.entity("Walmart Associates", "company", "US", "452") // a name that would also match
	if _, _, err := e.d.UpsertIdentifier(ctx, walmart, db.SchemeCIK, "0000104169", e.src); err != nil {
		t.Fatalf("identifier: %v", err)
	}

	res, err := e.r.ResolveParty(ctx, "WAL-MART ASSOCIATES INC", db.RoleRespondent,
		resolve.Hints{Identifiers: map[string]string{db.SchemeCIK: "0000104169"}})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Status != db.MatchAuto || res.Method != db.MethodIdentifier {
		t.Fatalf("status/method = %s/%s, want auto/identifier", res.Status, res.Method)
	}
	if res.EntityID == nil || *res.EntityID != walmart {
		t.Errorf("matched %v, want Walmart Inc.", res.EntityID)
	}
}

func TestExactAliasMatch(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	tyson := e.entity("Tyson Foods, Inc.", "company", "US", "311")

	res, err := e.r.ResolveParty(ctx, "TYSON FOODS INCORPORATED", db.RoleRespondent, resolve.Hints{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Status != db.MatchAuto || res.Method != db.MethodExactAlias {
		t.Fatalf("status/method = %s/%s, want auto/exact_alias", res.Status, res.Method)
	}
	if *res.EntityID != tyson {
		t.Errorf("matched %v, want Tyson", res.EntityID)
	}
}

func TestAmbiguousNameIsDisambiguatedByCountryAndIndustry(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	usBank := e.entity("Summit Group", "company", "US", "5221")
	e.entity("Summit Group", "company", "DE", "311")

	// The DOL record states a US bank: country and NAICS pick the right one.
	res, err := e.r.ResolveParty(ctx, "SUMMIT GROUP", db.RoleRespondent,
		resolve.Hints{Country: "US", NAICS: "522110"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Status != db.MatchAuto || *res.EntityID != usBank {
		t.Fatalf("status = %s entity = %v, want auto on the US bank", res.Status, res.EntityID)
	}

	// With no hints, the tie must go to review rather than a coin flip.
	res, err = e.r.ResolveParty(ctx, "SUMMIT GROUP", db.RoleRespondent, resolve.Hints{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Status != db.MatchNeedsReview {
		t.Errorf("status = %s, want needs_review for an unresolvable tie", res.Status)
	}
	if len(res.Candidates) != 2 {
		t.Errorf("candidates = %d, want both claimants stored for review", len(res.Candidates))
	}
}

func TestFuzzyMatchThresholds(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	adm := e.entity("Archer Daniels Midland", "company", "US", "311")
	e.entity("Pilgrims Pride", "company", "US", "311")

	// A plural typo on a long name scores 0.88 on pg_trgm: above the 0.85 auto bar,
	// with nothing else close, so it resolves without a human.
	res, err := e.r.ResolveParty(ctx, "ARCHER DANIELS MIDLANDS INC", db.RoleRespondent,
		resolve.Hints{Country: "US"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Status != db.MatchAuto || res.Method != db.MethodFuzzy || *res.EntityID != adm {
		t.Errorf("status/method/entity = %s/%s/%v, want auto/fuzzy/ADM", res.Status, res.Method, res.EntityID)
	}
	if res.Score == nil || *res.Score < 0.85 {
		t.Errorf("fuzzy score = %v, want >= 0.85", res.Score)
	}

	// A looser variant lands in the 0.60-0.85 review band: stored with candidates,
	// never auto-matched. Precision is what the auto bar is protecting.
	res, err = e.r.ResolveParty(ctx, "PILGRIM PRIDE", db.RoleRespondent, resolve.Hints{Country: "US"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Status != db.MatchNeedsReview {
		t.Errorf("status = %s, want needs_review for a 0.8 match", res.Status)
	}
	if len(res.Candidates) == 0 {
		t.Error("review band produced no candidates to show")
	}

	// Something far away is left unmatched: stored but not scored.
	res, err = e.r.ResolveParty(ctx, "ZZQQ HOLDINGS OF NOWHERE", db.RoleRespondent, resolve.Hints{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Status != db.MatchUnmatched {
		t.Errorf("status = %s, want unmatched", res.Status)
	}
	if res.EntityID != nil {
		t.Errorf("unmatched result still points at %v", res.EntityID)
	}
}

func TestFranchiseeIsNotTheBrand(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	subway := e.entity("Subway", "brand", "US", "7225")

	res, err := e.r.ResolveParty(ctx, "SHAH ENTERPRISES LLC DBA SUBWAY #1234",
		db.RoleRespondent, resolve.Hints{Country: "US"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.EntityID == nil || *res.EntityID != subway {
		t.Fatalf("matched %v, want the Subway brand", res.EntityID)
	}
	if res.Role != db.RoleFranchisee {
		t.Errorf("role = %q, want franchisee: the operator is not the brand owner", res.Role)
	}
	if res.Status != db.MatchAuto {
		t.Errorf("status = %s, want auto", res.Status)
	}
}

func TestStoredHumanDecisionIsReused(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.entity("Acme Holdings", "company", "US", "311")
	target := e.entity("Acme Foods", "company", "US", "311")

	raw := "ACME FOOD PROCESSING OF OHIO"
	if err := e.d.SavePartyDecision(ctx, resolve.Normalize(raw), &target, false); err != nil {
		t.Fatalf("save decision: %v", err)
	}
	res, err := e.r.ResolveParty(ctx, raw, db.RoleRespondent, resolve.Hints{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Status != db.MatchConfirmed || res.Method != db.MethodHuman || *res.EntityID != target {
		t.Errorf("got %s/%s/%v, want confirmed/human/Acme Foods", res.Status, res.Method, res.EntityID)
	}

	// A rejection is remembered too, so the name is never re-queued.
	raw2 := "NOT A COMPANY AT ALL"
	if err := e.d.SavePartyDecision(ctx, resolve.Normalize(raw2), nil, true); err != nil {
		t.Fatalf("save rejection: %v", err)
	}
	res, err = e.r.ResolveParty(ctx, raw2, db.RoleRespondent, resolve.Hints{})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if res.Status != db.MatchRejected {
		t.Errorf("status = %s, want rejected", res.Status)
	}
}

func TestApplyPartyQueuesReview(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.entity("Summit Group", "company", "US", "5221")
	e.entity("Summit Group", "company", "DE", "311")

	src := e.src
	incidentID, err := e.d.UpsertIncident(ctx, db.Incident{
		Title: "test", Summary: "test", Status: db.StatusSettled, Severity: 2,
		SeverityBasis: "test", AnnouncedOn: asOfDate(), Extraction: "structured",
		Confidence: 1, DedupeKey: "k", SourceID: src, SourceRecordID: "r1",
	})
	if err != nil {
		t.Fatalf("incident: %v", err)
	}

	res, err := e.r.ApplyParty(ctx, incidentID, "SUMMIT GROUP", db.RoleRespondent, resolve.Hints{})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if res.Status != db.MatchNeedsReview {
		t.Fatalf("status = %s, want needs_review", res.Status)
	}
	open, err := e.d.ListOpenReview(ctx, strp(db.ReviewPartyMatch), nil, 10)
	if err != nil {
		t.Fatalf("list review: %v", err)
	}
	if len(open) != 1 {
		t.Fatalf("open review items = %d, want 1", len(open))
	}
	if len(open[0].Candidates) == 0 {
		t.Error("review item has no stored candidates for `ce review` to show")
	}

	// The party row exists but must not count toward scores.
	counts, err := e.d.PartyStatusCounts(ctx)
	if err != nil {
		t.Fatalf("counts: %v", err)
	}
	if counts[db.MatchNeedsReview] != 1 {
		t.Errorf("needs_review parties = %d, want 1", counts[db.MatchNeedsReview])
	}
	inc, err := e.d.IncidentsForEntities(ctx, []uuid.UUID{e.ids["Summit Group"]}, db.IncidentFilter{})
	if err != nil {
		t.Fatalf("incidents: %v", err)
	}
	if len(inc) != 0 {
		t.Errorf("a needs_review match surfaced %d incidents; only auto and confirmed count", len(inc))
	}
}

func TestUserInputReturnsRankedCandidatesAndLogsMisses(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	kitkat := e.entity("Kit Kat", "brand", "CH", "311", "KitKat")

	got, err := e.r.ResolveUserInput(ctx, "kitkat", 5)
	if err != nil {
		t.Fatalf("resolve input: %v", err)
	}
	if len(got) == 0 || got[0].ID != kitkat {
		t.Fatalf("candidates = %+v, want Kit Kat first", got)
	}
	if got[0].Score < 1 {
		t.Errorf("exact alias confidence = %v, want 1", got[0].Score)
	}

	// Nothing plausible: the input is logged for `ce review aliases`.
	if _, err := e.r.ResolveUserInput(ctx, "zzzz unknown gadget", 5); err != nil {
		t.Fatalf("resolve unknown: %v", err)
	}
	unresolved, err := e.d.TopUnresolvedInputs(ctx, 10)
	if err != nil {
		t.Fatalf("unresolved: %v", err)
	}
	if len(unresolved) != 1 || unresolved[0].RawExample != "zzzz unknown gadget" {
		t.Errorf("unresolved inputs = %+v, want the unknown gadget logged", unresolved)
	}

	// Seeing it again increments the count rather than adding a row.
	if _, err := e.r.ResolveUserInput(ctx, "ZZZZ Unknown Gadget", 5); err != nil {
		t.Fatalf("resolve again: %v", err)
	}
	unresolved, _ = e.d.TopUnresolvedInputs(ctx, 10)
	if len(unresolved) != 1 || unresolved[0].SeenCount != 2 {
		t.Errorf("after a second sighting: %+v, want one row with seen_count 2", unresolved)
	}
}

func TestUserInputResolvesBarcode(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	id := e.entity("Nutella", "product", "IT", "311")
	if err := e.d.UpsertProductCode(ctx, "80135463", &id, strp("Nutella 400g"), e.src); err != nil {
		t.Fatalf("gtin: %v", err)
	}
	got, err := e.r.ResolveUserInput(ctx, "80135463", 5)
	if err != nil {
		t.Fatalf("resolve gtin: %v", err)
	}
	if len(got) != 1 || got[0].ID != id || got[0].Score != 1 {
		t.Errorf("barcode result = %+v, want an exact Nutella match", got)
	}
}

func TestGovernmentAndFundEntitiesNeverAutoMatchParties(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.entity("United States Postal Service", "government", "US", "")
	e.entity("Vanguard Group", "fund", "US", "")

	for _, name := range []string{"UNITED STATES POSTAL SERVICE", "VANGUARD GROUP"} {
		res, err := e.r.ResolveParty(ctx, name, db.RoleRespondent, resolve.Hints{})
		if err != nil {
			t.Fatalf("resolve %s: %v", name, err)
		}
		if res.Status == db.MatchAuto || res.Status == db.MatchConfirmed {
			t.Errorf("%s matched with status %s, want unmatched", name, res.Status)
		}
	}
}

func TestTickerAliasAndStandaloneBrandNeverAutoMatchCorporateParty(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	etf := e.entity("ProShares Trust II", "company", "US", "")
	if err := e.d.UpsertAlias(ctx, etf, "YCL", resolve.Normalize("YCL"), db.AliasTicker, e.src); err != nil {
		t.Fatalf("ticker alias: %v", err)
	}
	e.entity("Allen", "brand", "CA", "")

	res, err := e.r.ResolveParty(ctx, "YCL Corp.", db.RoleRespondent, resolve.Hints{})
	if err != nil {
		t.Fatalf("resolve YCL: %v", err)
	}
	if res.Status == db.MatchAuto {
		t.Errorf("YCL Corp. auto-matched ticker alias (got %v), want unmatched", res.EntityID)
	}

	res, err = e.r.ResolveParty(ctx, "THE ALLEN COMPANY", db.RoleRespondent, resolve.Hints{})
	if err != nil {
		t.Fatalf("resolve Allen: %v", err)
	}
	if res.Status == db.MatchAuto {
		t.Errorf("THE ALLEN COMPANY auto-matched standalone brand, want needs_review")
	}
}

func strp(s string) *string { return &s }

func asOfDate() time.Time {
	return time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
}
