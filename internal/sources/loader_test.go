package sources_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dbtest"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// TestQIDRefHonoursCreateIfMissing is the regression test for an edge endpoint
// conjuring an entity. Wikidata's ownership properties point at plenty of things that
// are not businesses, and creating a company row for each inflated the graph to 1.3M
// entities and 23.9M closure pairs, which slowed every later stage.
func TestQIDRefHonoursCreateIfMissing(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	cfg, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sourceID, err := d.UpsertSource(ctx, db.Source{
		Name: "wikidata", LicenseID: "CC0-1.0", Attribution: "Wikidata", HomepageURL: "https://wikidata.org",
		ScheduleCron: "0 3 * * 0", MaxStaleness: 240 * 3600 * 1e9, Phase: 1, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	loader := sources.NewLoader(d, cfg, sourceID, "wikidata",
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	// A reference that may create: this is the entity harvest's path.
	known, err := loader.Resolve(ctx, tx, sources.EntityRef{
		QID: "Q95", Name: "Alphabet Inc.", Kind: db.KindCompany, CreateIfMissing: true,
	})
	if err != nil {
		t.Fatalf("harvest ref should create: %v", err)
	}

	// The same reference again resolves to the same row rather than a second one.
	again, err := loader.Resolve(ctx, tx, sources.EntityRef{
		QID: "Q95", Kind: db.KindCompany, CreateIfMissing: false,
	})
	if err != nil {
		t.Fatalf("existing QID should resolve without creating: %v", err)
	}
	if again != known {
		t.Errorf("same QID resolved to two entities: %v then %v", known, again)
	}

	// A reference that may not create, for a QID the harvest never saw: rejected, and
	// no entity row left behind.
	_, err = loader.Resolve(ctx, tx, sources.EntityRef{
		QID: "Q180160", Name: "Some Post Office", Kind: db.KindCompany, CreateIfMissing: false,
	})
	if !errors.Is(err, sources.ErrUnknownEntity) {
		t.Fatalf("unknown QID error = %v, want ErrUnknownEntity", err)
	}
	var n int
	if err := tx.QueryRow(ctx,
		"SELECT count(*) FROM entities WHERE wikidata_qid = $1", "Q180160").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d entities were created for a rejected reference, want 0", n)
	}
}

// TestEdgeRecordDoesNotInventEndpoints covers the same guarantee through the record
// path an adapter actually uses.
func TestEdgeRecordDoesNotInventEndpoints(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	cfg, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sourceID, err := d.UpsertSource(ctx, db.Source{
		Name: "wikidata", LicenseID: "CC0-1.0", Attribution: "Wikidata", HomepageURL: "https://wikidata.org",
		ScheduleCron: "0 3 * * 0", MaxStaleness: 240 * 3600 * 1e9, Phase: 1, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	loader := sources.NewLoader(d, cfg, sourceID, "wikidata",
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	// Only the child exists.
	if _, err := loader.Resolve(ctx, tx, sources.EntityRef{
		QID: "Q312", Name: "Apple Inc.", Kind: db.KindCompany, CreateIfMissing: true,
	}); err != nil {
		t.Fatal(err)
	}

	err = loader.Load(ctx, tx, sources.EdgeRecord{
		ID:       "P749|Q312|Q9999999",
		Child:    sources.EntityRef{QID: "Q312", CreateIfMissing: false},
		Parent:   sources.EntityRef{QID: "Q9999999", Name: "A Weather Station", CreateIfMissing: false},
		Relation: db.RelSubsidiary,
	})
	if !errors.Is(err, sources.ErrUnknownEntity) {
		t.Fatalf("edge with an unknown parent: err = %v, want ErrUnknownEntity", err)
	}
	var edges int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM ownership_edges").Scan(&edges); err != nil {
		t.Fatal(err)
	}
	if edges != 0 {
		t.Errorf("%d edges stored despite a rejected endpoint, want 0", edges)
	}
}

// TestIdentifierRefFallsBackToName covers the first-run case for every source whose
// key nothing else registers: an FEC committee id, an LDA client id. Before this, an
// unregistered identifier was reported unknown without the name ever being tried, so
// every corporate PAC was rejected on the first run and could never attach.
func TestIdentifierRefFallsBackToName(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	cfg, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sourceID, err := d.UpsertSource(ctx, db.Source{
		Name: "fec", LicenseID: "public-domain", Attribution: "FEC", HomepageURL: "https://fec.gov",
		ScheduleCron: "0 8 3 * *", MaxStaleness: 45 * 24 * 3600 * 1e9, Phase: 1, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	loader := sources.NewLoader(d, cfg, sourceID, "fec",
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	// A company the ownership sources already created, with its label alias.
	company, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: "BOEING CO"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertAlias(ctx, company, "BOEING CO", "boeing", db.AliasLabel, sourceID); err != nil {
		t.Fatal(err)
	}

	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	ref := sources.EntityRef{
		Scheme: db.SchemeFECCommittee, Value: "C00142711",
		Name: "Boeing Co", Kind: db.KindCompany, CreateIfMissing: false,
	}
	got, err := loader.Resolve(ctx, tx, ref)
	if err != nil {
		t.Fatalf("resolve by name fallback: %v", err)
	}
	if got != company {
		t.Errorf("resolved to %v, want the existing BOEING CO %v", got, company)
	}

	// The identifier is claimed on the way out, so later runs resolve deterministically.
	var owner string
	if err := tx.QueryRow(ctx,
		"SELECT entity_id::text FROM entity_identifiers WHERE scheme=$1 AND value=$2",
		db.SchemeFECCommittee, "C00142711").Scan(&owner); err != nil {
		t.Fatalf("the committee id was not claimed: %v", err)
	}
	if owner != company.String() {
		t.Errorf("committee id claimed by %s, want %s", owner, company)
	}

	// A name that matches nothing is still rejected, and creates nothing.
	_, err = loader.Resolve(ctx, tx, sources.EntityRef{
		Scheme: db.SchemeFECCommittee, Value: "C09999999",
		Name: "Nonexistent Holdings Of Nowhere", Kind: db.KindCompany, CreateIfMissing: false,
	})
	if err == nil {
		t.Error("a PAC matching no company should be rejected")
	}
	var n int
	if err := tx.QueryRow(ctx,
		"SELECT count(*) FROM entities WHERE name = $1", "Nonexistent Holdings Of Nowhere").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d entities invented for an unmatched PAC, want 0", n)
	}
}

// TestResolveDisambiguatesCompanyFromBrandAndCountry verifies that lookup-only
// company references (such as FEC corporate PACs) do not fail as ambiguous when
// a same-named brand or foreign subsidiary also exists, and collapse regional
// subsidiaries that share one ultimate parent.
func TestResolveDisambiguatesCompanyFromBrandAndCountry(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	cfg, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sourceID, err := d.UpsertSource(ctx, db.Source{
		Name: "fec", LicenseID: "public-domain", Attribution: "FEC", HomepageURL: "https://fec.gov",
		ScheduleCron: "0 8 3 * *", MaxStaleness: 45 * 24 * 3600 * 1e9, Phase: 1, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	loader := sources.NewLoader(d, cfg, sourceID, "fec",
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	us, it := "US", "IT"
	// Case 1: Company + same-named brand ("Gap Inc." + "GAP").
	gapCo, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: "Gap Inc.", Country: &us})
	if err != nil {
		t.Fatal(err)
	}
	gapBrand, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindBrand, Name: "GAP"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertAlias(ctx, gapCo, "Gap Inc.", "gap", db.AliasLabel, sourceID); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertAlias(ctx, gapBrand, "GAP", "gap", db.AliasLabel, sourceID); err != nil {
		t.Fatal(err)
	}

	// Case 2: US company + foreign company with same normalized alias.
	disneyUS, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: "The Walt Disney Company", Country: &us})
	if err != nil {
		t.Fatal(err)
	}
	disneyIT, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: "Walt Disney", Country: &it})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertAlias(ctx, disneyUS, "The Walt Disney Company", "walt disney", db.AliasLabel, sourceID); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertAlias(ctx, disneyIT, "Walt Disney", "walt disney", db.AliasLabel, sourceID); err != nil {
		t.Fatal(err)
	}

	// Case 3: Two US subsidiaries sharing one ultimate parent.
	parent, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: "Wal-Mart Stores Inc", Country: &us})
	if err != nil {
		t.Fatal(err)
	}
	subEast, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: "Wal-Mart Stores East, LP", Country: &us})
	if err != nil {
		t.Fatal(err)
	}
	subTexas, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: "Wal-Mart Stores Texas, LLC", Country: &us})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertAlias(ctx, subEast, "Walmart", "walmart", db.AliasLabel, sourceID); err != nil {
		t.Fatal(err)
	}
	if err := d.UpsertAlias(ctx, subTexas, "Walmart", "walmart", db.AliasLabel, sourceID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Pool.Exec(ctx, `
		INSERT INTO ownership_closure (ancestor_id, descendant_id, depth, path, effective_stake)
		VALUES ($1::uuid, $2::uuid, 1, ARRAY[$1::uuid, $2::uuid], 1.0),
		       ($1::uuid, $3::uuid, 1, ARRAY[$1::uuid, $3::uuid], 1.0)
	`, parent, subEast, subTexas); err != nil {
		t.Fatal(err)
	}

	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)

	gotGap, err := loader.Resolve(ctx, tx, sources.EntityRef{
		Scheme: db.SchemeFECCommittee, Value: "C00257246",
		Name: "GAP INC.", Kind: db.KindCompany, Country: "US", CreateIfMissing: false,
	})
	if err != nil {
		t.Fatalf("resolve Gap Inc.: %v", err)
	}
	if gotGap != gapCo {
		t.Errorf("Gap resolved to %v, want %v", gotGap, gapCo)
	}

	gotDisney, err := loader.Resolve(ctx, tx, sources.EntityRef{
		Scheme: db.SchemeFECCommittee, Value: "C00197749",
		Name: "THE WALT DISNEY COMPANY", Kind: db.KindCompany, Country: "US", CreateIfMissing: false,
	})
	if err != nil {
		t.Fatalf("resolve Disney: %v", err)
	}
	if gotDisney != disneyUS {
		t.Errorf("Disney resolved to %v, want %v", gotDisney, disneyUS)
	}

	gotWalmart, err := loader.Resolve(ctx, tx, sources.EntityRef{
		Scheme: db.SchemeFECCommittee, Value: "C00093054",
		Name: "WALMART INC.", Kind: db.KindCompany, Country: "US", CreateIfMissing: false,
	})
	if err != nil {
		t.Fatalf("resolve Walmart: %v", err)
	}
	if gotWalmart != parent {
		t.Errorf("Walmart resolved to %v, want ultimate parent %v", gotWalmart, parent)
	}
}
