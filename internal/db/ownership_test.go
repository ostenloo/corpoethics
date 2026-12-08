package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dbtest"
)

// graph builds the fixture used by the ownership tests: a real chain, a source
// conflict, an ownership cycle, an asset manager and a minority holder.
type graph struct {
	d                  *db.DB
	sec, wikidata, off int16
	run                int64
	ids                map[string]uuid.UUID
}

func newGraph(t *testing.T) *graph {
	t.Helper()
	ctx := context.Background()
	d := dbtest.New(t)
	g := &graph{d: d, ids: map[string]uuid.UUID{}}

	var err error
	g.sec, err = d.UpsertSource(ctx, db.Source{
		Name: "sec", LicenseID: "public-domain", Attribution: "SEC", HomepageURL: "https://sec.gov",
		ScheduleCron: "0 4 1 1,4,7,10 *", MaxStaleness: 120 * 24 * time.Hour, Authority: 40, Phase: 1, Enabled: true,
	})
	must(t, err)
	g.wikidata, err = d.UpsertSource(ctx, db.Source{
		Name: "wikidata", LicenseID: "CC0-1.0", Attribution: "Wikidata", HomepageURL: "https://wikidata.org",
		ScheduleCron: "0 3 * * 0", MaxStaleness: 10 * 24 * time.Hour, Authority: 20, Phase: 1, Enabled: true,
	})
	must(t, err)
	g.off, err = d.UpsertSource(ctx, db.Source{
		Name: "off", LicenseID: "ODbL-1.0", Attribution: "Open Food Facts", HomepageURL: "https://openfoodfacts.org",
		ScheduleCron: "0 5 1 * *", MaxStaleness: 45 * 24 * time.Hour, Authority: 10, Phase: 1, Enabled: true,
	})
	must(t, err)

	g.run, err = d.StartRun(ctx, g.wikidata)
	must(t, err)

	for name, kind := range map[string]db.Kind{
		"Nestle":      db.KindCompany,
		"Nestle USA":  db.KindCompany,
		"Kit Kat":     db.KindBrand,
		"Vanguard":    db.KindFund,
		"Pension Co":  db.KindCompany,
		"Disputed Co": db.KindCompany,
		"Claim A":     db.KindCompany,
		"Claim B":     db.KindCompany,
		"Loop X":      db.KindCompany,
		"Loop Y":      db.KindCompany,
	} {
		id, err := g.d.InsertEntity(ctx, db.Entity{Kind: kind, Name: name})
		must(t, err)
		g.ids[name] = id
	}
	return g
}

func (g *graph) edge(t *testing.T, child, parent string, relation string, source int16, stake *float64, from *time.Time) {
	t.Helper()
	_, err := g.d.UpsertOwnershipEdge(context.Background(), db.OwnershipEdge{
		ChildID: g.ids[child], ParentID: g.ids[parent], Relation: relation,
		StakePct: stake, ValidFrom: from, SourceID: source,
		SourceRecordID: child + "|" + parent,
	})
	must(t, err)
}

func (g *graph) build(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	must(t, g.d.RefreshConsensus(ctx))
	if _, err := g.d.RebuildClosure(ctx, 12); err != nil {
		t.Fatalf("rebuild closure: %v", err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("setup: %v", err)
	}
}

func date(s string) *time.Time {
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return &d
}

func f(v float64) *float64 { return &v }

func TestClosureWalksControllingChain(t *testing.T) {
	ctx := context.Background()
	g := newGraph(t)
	g.edge(t, "Nestle USA", "Nestle", db.RelSubsidiary, g.sec, nil, date("2000-01-01"))
	g.edge(t, "Kit Kat", "Nestle USA", db.RelBrandOf, g.wikidata, nil, date("2010-06-01"))
	g.build(t)

	desc, err := g.d.DescendantsOf(ctx, g.ids["Nestle"])
	must(t, err)
	got := map[uuid.UUID]db.Descendant{}
	for _, d := range desc {
		got[d.ID] = d
	}
	if len(got) != 2 {
		t.Fatalf("Nestle should control 2 entities, got %d", len(got))
	}
	kitkat, ok := got[g.ids["Kit Kat"]]
	if !ok {
		t.Fatal("Kit Kat is not in Nestle's closure")
	}
	if kitkat.Depth != 2 {
		t.Errorf("Kit Kat depth = %d, want 2", kitkat.Depth)
	}
	// acquired_on is the latest start along the path: control of Kit Kat began in 2010.
	if kitkat.AcquiredOn == nil || kitkat.AcquiredOn.Format("2006-01-02") != "2010-06-01" {
		t.Errorf("Kit Kat acquired_on = %v, want 2010-06-01", kitkat.AcquiredOn)
	}

	top, err := g.d.UltimateParent(ctx, g.ids["Kit Kat"])
	must(t, err)
	if top != g.ids["Nestle"] {
		t.Errorf("ultimate parent of Kit Kat = %v, want Nestle", top)
	}

	chain, err := g.d.Lineage(ctx, g.ids["Kit Kat"], 12)
	must(t, err)
	if len(chain) != 2 || chain[0].Name != "Nestle USA" || chain[1].Name != "Nestle" {
		t.Fatalf("lineage = %+v, want [Nestle USA, Nestle]", chain)
	}
	if chain[0].Relation != db.RelBrandOf {
		t.Errorf("first rung relation = %q, want brand_of", chain[0].Relation)
	}
	if len(chain[0].Sources) != 1 || chain[0].Sources[0] != "wikidata" {
		t.Errorf("first rung sources = %v, want [wikidata]", chain[0].Sources)
	}
}

func TestAssetManagersAreNeverAncestors(t *testing.T) {
	ctx := context.Background()
	g := newGraph(t)
	// An index fund holding a controlling-looking stake must still be excluded (5.2).
	g.edge(t, "Nestle", "Vanguard", db.RelStake, g.wikidata, f(80), date("2015-01-01"))
	g.edge(t, "Nestle USA", "Nestle", db.RelSubsidiary, g.sec, nil, date("2000-01-01"))
	g.build(t)

	desc, err := g.d.DescendantsOf(ctx, g.ids["Vanguard"])
	must(t, err)
	if len(desc) != 0 {
		t.Errorf("fund has %d descendants, want 0", len(desc))
	}
	top, err := g.d.UltimateParent(ctx, g.ids["Nestle USA"])
	must(t, err)
	if top != g.ids["Nestle"] {
		t.Errorf("ultimate parent = %v, want Nestle (not the fund)", top)
	}
}

func TestMinorityStakesAreShownButNotWalked(t *testing.T) {
	ctx := context.Background()
	g := newGraph(t)
	g.edge(t, "Nestle USA", "Pension Co", db.RelStake, g.wikidata, f(30), date("2018-01-01"))
	g.build(t)

	desc, err := g.d.DescendantsOf(ctx, g.ids["Pension Co"])
	must(t, err)
	if len(desc) != 0 {
		t.Errorf("minority holder has %d descendants, want 0", len(desc))
	}
	minority, err := g.d.MinorityOwners(ctx, g.ids["Nestle USA"])
	must(t, err)
	if len(minority) != 1 || minority[0].Name != "Pension Co" {
		t.Fatalf("minority owners = %+v, want [Pension Co]", minority)
	}
	if minority[0].StakePct == nil || *minority[0].StakePct != 30 {
		t.Errorf("minority stake = %v, want 30", minority[0].StakePct)
	}
}

func TestConflictingParentsPickHigherAuthorityAndFlag(t *testing.T) {
	ctx := context.Background()
	g := newGraph(t)
	// SEC EX-21 says Claim A; stale Wikidata still says Claim B (5.2).
	g.edge(t, "Disputed Co", "Claim A", db.RelSubsidiary, g.sec, nil, date("2024-03-01"))
	g.edge(t, "Disputed Co", "Claim B", db.RelSubsidiary, g.wikidata, nil, date("2016-01-01"))
	g.build(t)

	conflicts, err := g.d.ConflictChildren(ctx)
	must(t, err)
	if len(conflicts) != 1 || conflicts[0] != g.ids["Disputed Co"] {
		t.Fatalf("conflict children = %v, want [Disputed Co]", conflicts)
	}
	top, err := g.d.UltimateParent(ctx, g.ids["Disputed Co"])
	must(t, err)
	if top != g.ids["Claim A"] {
		t.Errorf("ultimate parent = %v, want Claim A (SEC outranks Wikidata)", top)
	}
	// The losing edge is still stored and still visible.
	rows, err := g.d.Pool.Query(ctx, g.d.SQL("ConsensusForChild"), g.ids["Disputed Co"])
	must(t, err)
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
	}
	if n != 2 {
		t.Errorf("consensus rows for Disputed Co = %d, want 2 (both claims kept)", n)
	}
}

func TestCycleIsBrokenAndReported(t *testing.T) {
	ctx := context.Background()
	g := newGraph(t)
	g.edge(t, "Loop X", "Loop Y", db.RelSubsidiary, g.wikidata, nil, date("2019-01-01"))
	g.edge(t, "Loop Y", "Loop X", db.RelSubsidiary, g.wikidata, nil, date("2020-01-01"))
	g.build(t) // must terminate rather than recurse to the depth cap forever

	cycles, err := g.d.CycleChildren(ctx)
	must(t, err)
	if len(cycles) == 0 {
		t.Fatal("cycle was not reported for review")
	}
	// Each node reaches the other, but never itself.
	desc, err := g.d.DescendantsOf(ctx, g.ids["Loop X"])
	must(t, err)
	for _, dd := range desc {
		if dd.ID == g.ids["Loop X"] {
			t.Error("Loop X is its own descendant")
		}
	}
}

func TestClosureRebuildIsIdempotent(t *testing.T) {
	ctx := context.Background()
	g := newGraph(t)
	g.edge(t, "Nestle USA", "Nestle", db.RelSubsidiary, g.sec, nil, date("2000-01-01"))
	g.edge(t, "Kit Kat", "Nestle USA", db.RelBrandOf, g.wikidata, nil, date("2010-06-01"))
	g.build(t)
	first, err := g.d.ClosureSize(ctx)
	must(t, err)
	g.build(t)
	second, err := g.d.ClosureSize(ctx)
	must(t, err)
	if first != second {
		t.Errorf("closure size changed on rebuild: %d then %d", first, second)
	}
}

func TestEffectiveStakeMultipliesAlongPath(t *testing.T) {
	ctx := context.Background()
	g := newGraph(t)
	g.edge(t, "Nestle USA", "Nestle", db.RelStake, g.sec, f(80), date("2000-01-01"))
	g.edge(t, "Kit Kat", "Nestle USA", db.RelStake, g.wikidata, f(75), date("2010-06-01"))
	g.build(t)

	desc, err := g.d.DescendantsOf(ctx, g.ids["Nestle"])
	must(t, err)
	for _, dd := range desc {
		if dd.ID != g.ids["Kit Kat"] {
			continue
		}
		if dd.EffectiveStake == nil || *dd.EffectiveStake < 0.59 || *dd.EffectiveStake > 0.61 {
			t.Errorf("effective stake = %v, want 0.60", dd.EffectiveStake)
		}
		return
	}
	t.Fatal("Kit Kat missing from closure")
}

func TestLineageDeduplicatesRelationsAndCompetingParents(t *testing.T) {
	ctx := context.Background()
	g := newGraph(t)
	// Same parent linked under both subsidiary and product_of must appear once,
	// and a competing single-edge parent at the same authority must not interleave
	// into a bogus multi-hop chain while still setting conflict = true.
	g.edge(t, "Kit Kat", "Nestle", db.RelSubsidiary, g.wikidata, nil, date("2000-01-01"))
	g.edge(t, "Kit Kat", "Nestle", db.RelProductOf, g.wikidata, nil, date("2000-01-01"))
	g.edge(t, "Kit Kat", "Claim B", db.RelSubsidiary, g.wikidata, nil, date("2000-01-01"))
	// Explicit minority stake from the same source suppresses a stake-less edge.
	g.edge(t, "Nestle", "Pension Co", db.RelStake, g.wikidata, f(16.6), date("2018-01-01"))
	g.edge(t, "Nestle", "Pension Co", db.RelSubsidiary, g.wikidata, nil, date("2018-01-01"))
	g.build(t)

	chain, err := g.d.Lineage(ctx, g.ids["Kit Kat"], 12)
	must(t, err)
	if len(chain) != 1 || chain[0].Name != "Nestle" {
		t.Fatalf("lineage = %+v, want single rung [Nestle]", chain)
	}
	if !chain[0].Conflict {
		t.Error("expected conflict = true when competing parent exists at same authority")
	}
	desc, err := g.d.DescendantsOf(ctx, g.ids["Pension Co"])
	must(t, err)
	if len(desc) != 0 {
		t.Errorf("minority holder Pension Co has %d descendants, want 0", len(desc))
	}
}
