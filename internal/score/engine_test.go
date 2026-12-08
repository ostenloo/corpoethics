package score_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dbtest"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
)

// asOf fixes the clock so points are reproducible.
var asOf = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

type fixture struct {
	t      *testing.T
	d      *db.DB
	runner *score.Runner
	osha   int16
	run    int64
	ids    map[string]uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	d := dbtest.New(t)

	seeds, err := seed.Load("../../seed")
	if err != nil {
		t.Fatalf("load seeds: %v", err)
	}
	if err := seeds.Apply(ctx, d); err != nil {
		t.Fatalf("apply seeds: %v", err)
	}
	cfg := load(t)

	f := &fixture{t: t, d: d, ids: map[string]uuid.UUID{}}
	f.runner = score.NewRunner(d, cfg, seeds.IssueSources(), seeds.IssueCodes(),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	f.runner.Now = func() time.Time { return asOf }

	if f.osha, err = d.SourceIDByName(ctx, "osha"); err != nil {
		t.Fatalf("osha source: %v", err)
	}
	if f.run, err = d.StartRun(ctx, f.osha); err != nil {
		t.Fatalf("start run: %v", err)
	}
	// Mark the sources that these fixtures exercise as having completed a run so
	// coverage sees them as active. TestNeverRunSourceReturnsCoverageNone verifies
	// the opposite case (a source that has never succeeded).
	f.markSucceeded("osha", "whd", "echo")
	return f
}

func (f *fixture) markSucceeded(names ...string) {
	f.t.Helper()
	ctx := context.Background()
	for _, name := range names {
		id, err := f.d.SourceIDByName(ctx, name)
		if err != nil {
			f.t.Fatalf("source %s: %v", name, err)
		}
		runID, err := f.d.StartRun(ctx, id)
		if err != nil {
			f.t.Fatalf("start run %s: %v", name, err)
		}
		if err := f.d.FinishRun(ctx, runID, id, db.RunOK, 1, 1, 0, 0, nil); err != nil {
			f.t.Fatalf("finish run %s: %v", name, err)
		}
	}
}

func (f *fixture) entity(name string, kind db.Kind, country string, revenue *float64) uuid.UUID {
	f.t.Helper()
	e := db.Entity{Kind: kind, Name: name, RevenueUSD: revenue}
	if country != "" {
		e.Country = &country
	}
	id, err := f.d.InsertEntity(context.Background(), e)
	if err != nil {
		f.t.Fatalf("insert entity %s: %v", name, err)
	}
	f.ids[name] = id
	return id
}

// incident creates an OSHA-shaped incident and attaches a resolved party.
func (f *fixture) incident(entity, issue, status string, severity int, announced time.Time, role string) uuid.UUID {
	f.t.Helper()
	ctx := context.Background()
	recordID := entity + "|" + issue + "|" + announced.Format("2006-01-02") + "|" + role
	id, err := f.d.UpsertIncident(ctx, db.Incident{
		Title: "Inspection of " + entity, Summary: "Cited for violations.",
		Status: status, Severity: severity, SeverityBasis: "test",
		AnnouncedOn: announced, Extraction: "structured", Confidence: 1,
		DedupeKey: recordID, SourceID: f.osha, SourceRecordID: recordID,
		Agency: strptr("OSHA"),
	})
	if err != nil {
		f.t.Fatalf("upsert incident: %v", err)
	}
	if err := f.d.SetIncidentIssues(ctx, id, []string{issue}); err != nil {
		f.t.Fatalf("set issues: %v", err)
	}
	if _, err := f.d.UpsertEvidence(ctx, db.Evidence{
		IncidentID: id, URL: "https://enforcedata.dol.gov/record/" + recordID,
		Quote: "inspection " + recordID, Verified: true,
	}); err != nil {
		f.t.Fatalf("evidence: %v", err)
	}
	if err := f.d.UpsertParty(ctx, db.Party{
		IncidentID: id, RawName: entity, Role: role, Status: db.MatchUnmatched,
	}); err != nil {
		f.t.Fatalf("party: %v", err)
	}
	eid := f.ids[entity]
	if err := f.d.SetPartyMatch(ctx, id, entity, &eid, db.MethodIdentifier, nil, db.MatchAuto); err != nil {
		f.t.Fatalf("party match: %v", err)
	}
	return id
}

func (f *fixture) edge(child, parent string, acquired time.Time) {
	f.t.Helper()
	sec, err := f.d.SourceIDByName(context.Background(), "sec")
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.d.UpsertOwnershipEdge(context.Background(), db.OwnershipEdge{
		ChildID: f.ids[child], ParentID: f.ids[parent], Relation: db.RelSubsidiary,
		ValidFrom: &acquired, SourceID: sec, SourceRecordID: child + "|" + parent,
	}); err != nil {
		f.t.Fatalf("edge: %v", err)
	}
}

func (f *fixture) build() {
	f.t.Helper()
	ctx := context.Background()
	if err := f.d.RefreshConsensus(ctx); err != nil {
		f.t.Fatalf("refresh consensus: %v", err)
	}
	if _, err := f.d.RebuildClosure(ctx, 12); err != nil {
		f.t.Fatalf("rebuild closure: %v", err)
	}
}

func (f *fixture) scores(name string) map[string]db.IssueScore {
	f.t.Helper()
	all, err := f.d.ScoresForEntities(context.Background(), []uuid.UUID{f.ids[name]})
	if err != nil {
		f.t.Fatalf("load scores: %v", err)
	}
	out := map[string]db.IssueScore{}
	for _, s := range all[f.ids[name]] {
		out[s.IssueCode] = s
	}
	return out
}

func TestScoresRollUpTheOwnershipChain(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.entity("Parent", db.KindCompany, "US", usd(100e9))
	f.entity("Sub", db.KindCompany, "US", usd(10e9))
	f.edge("Sub", "Parent", asOf.AddDate(-6, 0, 0)) // acquired six years ago
	f.build()

	// One settled severity-4 incident today: 27 * 0.8 * 1 = 21.6 points.
	f.incident("Sub", "labor.worker_safety", db.StatusSettled, 4, asOf, db.RoleRespondent)

	if _, err := f.runner.Rescore(ctx, []uuid.UUID{f.ids["Parent"], f.ids["Sub"]}); err != nil {
		t.Fatalf("rescore: %v", err)
	}

	sub := f.scores("Sub")["labor.worker_safety"]
	if sub.OwnScore == nil || abs(*sub.OwnScore-21.6) > 0.1 {
		t.Errorf("Sub own score = %v, want 21.6", sub.OwnScore)
	}
	if sub.IncidentCount != 1 {
		t.Errorf("Sub incident count = %d, want 1", sub.IncidentCount)
	}

	parent := f.scores("Parent")["labor.worker_safety"]
	if parent.OwnScore == nil || *parent.OwnScore != 0 {
		t.Errorf("Parent own score = %v, want 0: the incident is the subsidiary's", parent.OwnScore)
	}
	if parent.RolledScore == nil || abs(*parent.RolledScore-21.6) > 0.1 {
		t.Errorf("Parent rolled score = %v, want 21.6", parent.RolledScore)
	}
	// Size normalization: 21.6 / sqrt(100) = 2.16.
	if parent.Normalized == nil || abs(*parent.Normalized-2.16) > 0.01 {
		t.Errorf("Parent normalized = %v, want 2.16", parent.Normalized)
	}
	if parent.IncidentCount != 1 {
		t.Errorf("Parent incident count = %d, want 1 (counted through the chain)", parent.IncidentCount)
	}
}

func TestIncidentsBeforeAcquisitionAreDiscounted(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.entity("Parent", db.KindCompany, "US", usd(1e9))
	f.entity("Sub", db.KindCompany, "US", usd(1e9))
	f.edge("Sub", "Parent", time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC))
	f.build()

	// Same incident shape, one before the acquisition and one after.
	before := time.Date(2015, 6, 1, 0, 0, 0, 0, time.UTC)
	after := time.Date(2023, 6, 1, 0, 0, 0, 0, time.UTC)
	f.incident("Sub", "labor.worker_safety", db.StatusAdjudicated, 3, before, db.RoleRespondent)
	f.incident("Sub", "labor.worker_safety", db.StatusAdjudicated, 3, after, db.RoleRespondent)

	if _, err := f.runner.Rescore(ctx, []uuid.UUID{f.ids["Parent"], f.ids["Sub"]}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	cfg := load(t)
	ptsBefore := cfg.Points(3, db.StatusAdjudicated, before, asOf)
	ptsAfter := cfg.Points(3, db.StatusAdjudicated, after, asOf)

	sub := f.scores("Sub")["labor.worker_safety"]
	if sub.OwnScore == nil || abs(*sub.OwnScore-(ptsBefore+ptsAfter)) > 0.01 {
		t.Errorf("Sub own = %v, want %v (full weight for its own history)", sub.OwnScore, ptsBefore+ptsAfter)
	}

	// The parent carries the post-acquisition incident in full and the earlier one
	// at the pre-acquisition weight of 0.25.
	want := ptsAfter + 0.25*ptsBefore
	parent := f.scores("Parent")["labor.worker_safety"]
	if parent.RolledScore == nil || abs(*parent.RolledScore-want) > 0.01 {
		t.Errorf("Parent rolled = %v, want %v", parent.RolledScore, want)
	}
}

func TestFranchiseeIncidentsAreDiscounted(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.entity("Brand", db.KindBrand, "US", usd(1e9))
	f.entity("Store", db.KindCompany, "US", usd(1e9))
	f.edge("Store", "Brand", time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC))
	f.build()
	f.incident("Store", "labor.wage_theft", db.StatusAdjudicated, 2, asOf, db.RoleFranchisee)

	if _, err := f.runner.Rescore(ctx, []uuid.UUID{f.ids["Brand"]}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	// 3 points at severity 2, adjudicated, today -> 3; franchise weight 0.25 -> 0.75.
	brand := f.scores("Brand")["labor.wage_theft"]
	if brand.RolledScore == nil || abs(*brand.RolledScore-0.75) > 0.01 {
		t.Errorf("Brand rolled = %v, want 0.75 (franchisee weighted at 0.25)", brand.RolledScore)
	}
}

func TestUncoveredIssuesReturnNullNotClean(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.entity("Clean Co", db.KindCompany, "US", usd(5e9))
	f.build()
	if _, err := f.runner.Rescore(ctx, []uuid.UUID{f.ids["Clean Co"]}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	rows := f.scores("Clean Co")

	// An issue no v1 source covers must be null with coverage "none" (6.4).
	for _, issue := range []string{"consumer.privacy_data", "animals.welfare", "hr.supply_chain_abuse"} {
		s, ok := rows[issue]
		if !ok {
			t.Fatalf("%s has no score row; every issue in the taxonomy needs one", issue)
		}
		if s.Coverage != db.CoverageNone {
			t.Errorf("%s coverage = %q, want none", issue, s.Coverage)
		}
		if s.DisplayScore != nil {
			t.Errorf("%s score = %v, want null (never 100)", issue, *s.DisplayScore)
		}
	}
	// An issue a v1 source does cover, for a US company with nothing found, is a
	// real clean score.
	safety := rows["labor.worker_safety"]
	if safety.Coverage != db.CoverageGood {
		t.Errorf("labor.worker_safety coverage = %q, want good for a US company", safety.Coverage)
	}
	if safety.DisplayScore == nil {
		t.Error("labor.worker_safety has no display score for a covered, incident-free company")
	}
}

func TestForeignEntityOutsideTheSourceUniverseHasNoCoverage(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	// A German company with no US operations and no US enforcement record: the v1
	// sources never looked at it, so silence is not a clean score.
	f.entity("Auslandsfirma", db.KindCompany, "DE", usd(20e9))
	f.build()
	if _, err := f.runner.Rescore(ctx, []uuid.UUID{f.ids["Auslandsfirma"]}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	s := f.scores("Auslandsfirma")["labor.worker_safety"]
	if s.Coverage != db.CoverageNone {
		t.Errorf("coverage = %q, want none for an entity outside every v1 source's universe", s.Coverage)
	}
	if s.DisplayScore != nil {
		t.Errorf("score = %v, want null", *s.DisplayScore)
	}
}

func TestSizeUnknownIsFlagged(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.entity("No Financials", db.KindCompany, "US", nil)
	f.build()
	f.incident("No Financials", "labor.worker_safety", db.StatusSettled, 3, asOf, db.RoleRespondent)
	if _, err := f.runner.Rescore(ctx, []uuid.UUID{f.ids["No Financials"]}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	s := f.scores("No Financials")["labor.worker_safety"]
	if !s.SizeUnknown {
		t.Error("size_unknown was not flagged for an entity with neither revenue nor employees")
	}
	// With no size, the divisor is 1: normalized equals the rolled score.
	if s.Normalized == nil || s.RolledScore == nil || abs(*s.Normalized-*s.RolledScore) > 1e-9 {
		t.Errorf("normalized = %v, rolled = %v; want equal when size is unknown", s.Normalized, s.RolledScore)
	}
}

func TestDisplayScoreRanksWithinIndustry(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	// Three same-size US companies, same industry, different amounts of harm.
	for _, name := range []string{"Worst", "Middle", "Best"} {
		f.entity(name, db.KindCompany, "US", usd(10e9))
	}
	f.build()
	f.incident("Worst", "labor.worker_safety", db.StatusAdjudicated, 5, asOf, db.RoleRespondent)
	f.incident("Middle", "labor.worker_safety", db.StatusAdjudicated, 3, asOf, db.RoleRespondent)

	ids := []uuid.UUID{f.ids["Worst"], f.ids["Middle"], f.ids["Best"]}
	if _, err := f.runner.Rescore(ctx, ids); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	worst := f.scores("Worst")["labor.worker_safety"]
	middle := f.scores("Middle")["labor.worker_safety"]
	best := f.scores("Best")["labor.worker_safety"]
	for name, s := range map[string]db.IssueScore{"Worst": worst, "Middle": middle, "Best": best} {
		if s.DisplayScore == nil {
			t.Fatalf("%s has no display score", name)
		}
	}
	// Higher is cleaner.
	if !(*best.DisplayScore > *middle.DisplayScore && *middle.DisplayScore > *worst.DisplayScore) {
		t.Errorf("display scores not ordered: best=%v middle=%v worst=%v",
			*best.DisplayScore, *middle.DisplayScore, *worst.DisplayScore)
	}
	if *best.DisplayScore != 100 {
		t.Errorf("cleanest company display score = %v, want 100", *best.DisplayScore)
	}
	if *worst.DisplayScore != 0 {
		t.Errorf("dirtiest company display score = %v, want 0", *worst.DisplayScore)
	}
}

func TestRescoreIsDeterministic(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.entity("Repeat Co", db.KindCompany, "US", usd(3e9))
	f.build()
	f.incident("Repeat Co", "env.pollution", db.StatusSettled, 4, asOf, db.RoleRespondent)

	if _, err := f.runner.Rescore(ctx, []uuid.UUID{f.ids["Repeat Co"]}); err != nil {
		t.Fatalf("first rescore: %v", err)
	}
	first := f.scores("Repeat Co")["env.pollution"]
	if _, err := f.runner.Rescore(ctx, []uuid.UUID{f.ids["Repeat Co"]}); err != nil {
		t.Fatalf("second rescore: %v", err)
	}
	second := f.scores("Repeat Co")["env.pollution"]

	if *first.RolledScore != *second.RolledScore || *first.DisplayScore != *second.DisplayScore {
		t.Errorf("rescore changed the result: %v/%v then %v/%v",
			*first.RolledScore, *first.DisplayScore, *second.RolledScore, *second.DisplayScore)
	}
	if first.ScoringVersion != load(t).Version {
		t.Errorf("stored scoring_version = %q, want %q", first.ScoringVersion, load(t).Version)
	}
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func TestFranchiseeIncidentIsDiscountedOnTheBrandItself(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	// A franchise operator's citation that resolved straight to the brand: the brand
	// did not run the store, so the incident is attached but weighted down (5.3).
	f.entity("Sandwich Brand", db.KindBrand, "US", usd(2e9))
	f.build()
	f.incident("Sandwich Brand", "labor.wage_theft", db.StatusAdjudicated, 2, asOf, db.RoleFranchisee)
	if _, err := f.runner.Rescore(ctx, []uuid.UUID{f.ids["Sandwich Brand"]}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	s := f.scores("Sandwich Brand")["labor.wage_theft"]
	if s.OwnScore == nil || abs(*s.OwnScore-0.75) > 0.01 {
		t.Errorf("own score = %v, want 0.75 (3 points at the 0.25 franchise weight)", s.OwnScore)
	}
}

func TestNeverRunSourceReturnsCoverageNone(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	// Clear whd's last_success_at to simulate a registered v1 source that has never
	// completed a run (for example, blocked on an API key).
	if _, err := f.d.Pool.Exec(ctx, "UPDATE sources SET last_success_at = NULL WHERE name = 'whd'"); err != nil {
		t.Fatalf("clear whd last_success_at: %v", err)
	}
	f.entity("Unchecked US Co", db.KindCompany, "US", usd(5e9))
	f.build()
	if _, err := f.runner.Rescore(ctx, []uuid.UUID{f.ids["Unchecked US Co"]}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	rows := f.scores("Unchecked US Co")

	// whd has never succeeded, so wage_theft and forced_child_labor must be "none"
	// with a null display score — never a clean 100 (spec 6.4).
	for _, issue := range []string{"labor.wage_theft", "labor.forced_child_labor"} {
		s := rows[issue]
		if s.Coverage != db.CoverageNone {
			t.Errorf("%s coverage = %q, want none when whd has never succeeded", issue, s.Coverage)
		}
		if s.DisplayScore != nil {
			t.Errorf("%s display_score = %v, want null", issue, *s.DisplayScore)
		}
	}
	// osha DID succeed, so worker_safety stays covered.
	safety := rows["labor.worker_safety"]
	if safety.Coverage != db.CoverageGood {
		t.Errorf("labor.worker_safety coverage = %q, want good", safety.Coverage)
	}
}

func f64(v float64) *float64 { return &v }
func iptr(v int) *int        { return &v }

func TestRatingOnlyScoresThinWithRatingBasis(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	id := f.entity("Rated Co", db.KindCompany, "US", usd(5e9))
	f.build()

	wikirateID, err := f.d.SourceIDByName(ctx, "wikirate")
	if err != nil {
		t.Fatalf("wikirate source: %v", err)
	}
	if err := f.d.UpsertRating(ctx, db.Rating{
		EntityID:       id,
		Metric:         "supply_chain_benchmark",
		Value:          f64(70),
		ScaleMin:       f64(0),
		ScaleMax:       f64(100),
		HigherIsBetter: true,
		Year:           iptr(2025),
		Basis:          db.RatingBasisRating,
		IssueCode:      strptr("hr.supply_chain_abuse"),
	}, wikirateID, "wr:1"); err != nil {
		t.Fatalf("upsert rating: %v", err)
	}

	if _, err := f.runner.Rescore(ctx, []uuid.UUID{id}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	s := f.scores("Rated Co")["hr.supply_chain_abuse"]
	if s.Coverage != db.CoverageThin {
		t.Errorf("coverage = %q, want thin", s.Coverage)
	}
	if s.Basis != db.BasisRating {
		t.Errorf("basis = %q, want rating", s.Basis)
	}
	if s.DisplayScore == nil || *s.DisplayScore != 70 {
		t.Errorf("display_score = %v, want 70", s.DisplayScore)
	}
	if s.RatingComponent == nil || *s.RatingComponent != 70 {
		t.Errorf("rating_component = %v, want 70", s.RatingComponent)
	}
}

func TestMetricOnlyRanksBySizeNormalizedIndustryPercentile(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	heavy := f.entity("Heavy Emitter", db.KindCompany, "US", usd(1e9))
	light := f.entity("Light Emitter", db.KindCompany, "US", usd(10e9))
	none := f.entity("Software Co", db.KindCompany, "US", usd(5e9))
	f.build()

	ghgrpID, err := f.d.SourceIDByName(ctx, "ghgrp")
	if err != nil {
		t.Fatalf("ghgrp source: %v", err)
	}
	// Heavy: 500k tCO2e / $1B = 500k per $B. Light: 100k tCO2e / $10B = 10k per $B.
	for _, tc := range []struct {
		id     uuid.UUID
		tonnes float64
		rec    string
	}{
		{heavy, 500_000, "ghgrp:2023:heavy"},
		{light, 100_000, "ghgrp:2023:light"},
	} {
		if err := f.d.UpsertRating(ctx, db.Rating{
			EntityID:       tc.id,
			Metric:         "ghgrp_co2e_tonnes",
			Value:          f64(tc.tonnes),
			HigherIsBetter: false,
			Year:           iptr(2023),
			Basis:          db.RatingBasisMetric,
			IssueCode:      strptr("env.climate"),
			Unit:           strptr("tCO2e"),
		}, ghgrpID, tc.rec); err != nil {
			t.Fatalf("upsert metric: %v", err)
		}
	}

	if _, err := f.runner.Rescore(ctx, []uuid.UUID{heavy, light, none}); err != nil {
		t.Fatalf("rescore: %v", err)
	}

	h := f.scores("Heavy Emitter")["env.climate"]
	l := f.scores("Light Emitter")["env.climate"]
	n := f.scores("Software Co")["env.climate"]

	if h.Coverage != db.CoverageThin || h.Basis != db.BasisMetric {
		t.Errorf("heavy coverage/basis = %q/%q, want thin/metric", h.Coverage, h.Basis)
	}
	if l.Coverage != db.CoverageThin || l.Basis != db.BasisMetric {
		t.Errorf("light coverage/basis = %q/%q, want thin/metric", l.Coverage, l.Basis)
	}
	if h.DisplayScore == nil || l.DisplayScore == nil || *l.DisplayScore <= *h.DisplayScore {
		t.Errorf("expected light emitter (%v) to score higher than heavy emitter (%v)", l.DisplayScore, h.DisplayScore)
	}
	if *l.DisplayScore != 100 || *h.DisplayScore != 0 {
		t.Errorf("display scores = light %v, heavy %v; want 100 and 0", *l.DisplayScore, *h.DisplayScore)
	}
	// Non-reporter must stay coverage: none and null score (never fake clean 100).
	if n.Coverage != db.CoverageNone || n.DisplayScore != nil {
		t.Errorf("non-reporter climate = coverage %q score %v, want none/nil", n.Coverage, n.DisplayScore)
	}
}

func TestIncidentAndRatingBlend6040(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	dirty := f.entity("Dirty Blend Co", db.KindCompany, "US", usd(1e9))
	clean := f.entity("Clean Peer Co", db.KindCompany, "US", usd(1e9))
	f.build()

	// Dirty has an env.pollution incident (worst in peer group -> incident_component = 0)
	// AND a rating of 80/100 on env.pollution -> blend = round(0.6*0 + 0.4*80) = 32.
	f.incident("Dirty Blend Co", "env.pollution", db.StatusAdjudicated, 5, asOf, db.RoleRespondent)

	wikirateID, err := f.d.SourceIDByName(ctx, "wikirate")
	if err != nil {
		t.Fatalf("wikirate source: %v", err)
	}
	if err := f.d.UpsertRating(ctx, db.Rating{
		EntityID:       dirty,
		Metric:         "env_disclosure_score",
		Value:          f64(80),
		ScaleMin:       f64(0),
		ScaleMax:       f64(100),
		HigherIsBetter: true,
		Year:           iptr(2025),
		Basis:          db.RatingBasisRating,
		IssueCode:      strptr("env.pollution"),
	}, wikirateID, "wr:blend"); err != nil {
		t.Fatalf("upsert rating: %v", err)
	}

	if _, err := f.runner.Rescore(ctx, []uuid.UUID{dirty, clean}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	s := f.scores("Dirty Blend Co")["env.pollution"]
	if s.Basis != db.BasisBlend {
		t.Errorf("basis = %q, want blend", s.Basis)
	}
	if s.IncidentComponent == nil || *s.IncidentComponent != 0 {
		t.Errorf("incident_component = %v, want 0", s.IncidentComponent)
	}
	if s.RatingComponent == nil || *s.RatingComponent != 80 {
		t.Errorf("rating_component = %v, want 80", s.RatingComponent)
	}
	if s.DisplayScore == nil || *s.DisplayScore != 32 {
		t.Errorf("display_score = %v, want 32 (0.6*0 + 0.4*80)", s.DisplayScore)
	}
}

func TestCertificationNeverOffsetsHarms(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	bad := f.entity("BCorp Violator", db.KindCompany, "US", usd(1e9))
	peer := f.entity("Clean Peer", db.KindCompany, "US", usd(1e9))
	f.build()

	f.incident("BCorp Violator", "labor.worker_safety", db.StatusAdjudicated, 5, asOf, db.RoleRespondent)

	bcorpID, err := f.d.SourceIDByName(ctx, "bcorp")
	if err != nil {
		t.Fatalf("bcorp source: %v", err)
	}
	if err := f.d.UpsertRating(ctx, db.Rating{
		EntityID:       bad,
		Metric:         "b_corp_certified",
		Value:          f64(1),
		ScaleMin:       f64(0),
		ScaleMax:       f64(1),
		HigherIsBetter: true,
		Year:           iptr(2026),
		Basis:          db.RatingBasisCertification,
		IssueCode:      strptr("labor.worker_safety"),
	}, bcorpID, "bcorp:1"); err != nil {
		t.Fatalf("upsert certification: %v", err)
	}

	if _, err := f.runner.Rescore(ctx, []uuid.UUID{bad, peer}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	s := f.scores("BCorp Violator")["labor.worker_safety"]
	if s.Basis != db.BasisIncidents {
		t.Errorf("basis = %q, want incidents (certifications never blend)", s.Basis)
	}
	if s.RatingComponent != nil {
		t.Errorf("rating_component = %v, want nil for certification", s.RatingComponent)
	}
	if s.DisplayScore == nil || *s.DisplayScore != 0 {
		t.Errorf("display_score = %v, want 0 (certification must never offset harms)", s.DisplayScore)
	}
}

func TestUnverifiedWikipediaIncidentScoresHalf(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	verifiedID := f.entity("Verified Wiki Co", db.KindCompany, "US", usd(1e9))
	unverifiedID := f.entity("Unverified Wiki Co", db.KindCompany, "US", usd(1e9))
	f.build()

	wikiSrc, err := f.d.SourceIDByName(ctx, "wikipedia")
	if err != nil {
		t.Fatalf("wikipedia source: %v", err)
	}
	addWiki := func(entName string, entID uuid.UUID, recID string, verified bool) {
		v := verified
		via := "wikipedia"
		incID, err := f.d.UpsertIncident(ctx, db.Incident{
			Title: "Wiki case " + recID, Summary: "Extracted from Wikipedia.",
			Status: db.StatusAdjudicated, Severity: 3, SeverityBasis: "test",
			AnnouncedOn: asOf, Extraction: "llm", Confidence: 0.9,
			SourceVerified: &v, Via: &via,
			DedupeKey: recID, SourceID: wikiSrc, SourceRecordID: recID,
		})
		if err != nil {
			t.Fatalf("upsert wiki incident: %v", err)
		}
		if err := f.d.SetIncidentIssues(ctx, incID, []string{"env.pollution"}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.d.UpsertEvidence(ctx, db.Evidence{
			IncidentID: incID, URL: "https://en.wikipedia.org/wiki/" + recID,
			Quote: "Verbatim quote from Wikipedia article about " + entName, Verified: true,
		}); err != nil {
			t.Fatal(err)
		}
		if err := f.d.UpsertParty(ctx, db.Party{
			IncidentID: incID, RawName: entName, Role: db.RoleRespondent, Status: db.MatchUnmatched,
		}); err != nil {
			t.Fatal(err)
		}
		if err := f.d.SetPartyMatch(ctx, incID, entName, &entID, db.MethodIdentifier, nil, db.MatchAuto); err != nil {
			t.Fatal(err)
		}
	}

	addWiki("Verified Wiki Co", verifiedID, "wiki:verified", true)
	addWiki("Unverified Wiki Co", unverifiedID, "wiki:unverified", false)

	if _, err := f.runner.Rescore(ctx, []uuid.UUID{verifiedID, unverifiedID}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	vScore := f.scores("Verified Wiki Co")["env.pollution"]
	uScore := f.scores("Unverified Wiki Co")["env.pollution"]
	if vScore.OwnScore == nil || uScore.OwnScore == nil {
		t.Fatalf("missing own scores: v=%v u=%v", vScore.OwnScore, uScore.OwnScore)
	}
	// Severity 3 adjudicated today = 9 points; unverified Wikipedia = 0.5x = 4.5 points.
	if abs(*vScore.OwnScore-9.0) > 0.01 || abs(*uScore.OwnScore-4.5) > 0.01 {
		t.Errorf("own scores: verified=%v (want 9.0), unverified=%v (want 4.5)", *vScore.OwnScore, *uScore.OwnScore)
	}
}

func TestIncidentOnUncoveredIssueScoresThin(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	breached := f.entity("Breached Tech Co", db.KindCompany, "US", usd(5e9))
	quiet := f.entity("Quiet Tech Co", db.KindCompany, "US", usd(5e9))
	f.build()

	// consumer.privacy_data has no universal active source, so Quiet Tech Co must stay
	// coverage: none / nil score, while Breached Tech Co (with a real incident) gets thin.
	f.incident("Breached Tech Co", "consumer.privacy_data", db.StatusSettled, 4, asOf, db.RoleRespondent)

	if _, err := f.runner.Rescore(ctx, []uuid.UUID{breached, quiet}); err != nil {
		t.Fatalf("rescore: %v", err)
	}
	b := f.scores("Breached Tech Co")["consumer.privacy_data"]
	q := f.scores("Quiet Tech Co")["consumer.privacy_data"]
	if b.Coverage != db.CoverageThin || b.DisplayScore == nil {
		t.Errorf("breached privacy = coverage %q score %v, want thin + non-nil", b.Coverage, b.DisplayScore)
	}
	if q.Coverage != db.CoverageNone || q.DisplayScore != nil {
		t.Errorf("quiet privacy = coverage %q score %v, want none + nil", q.Coverage, q.DisplayScore)
	}
}
