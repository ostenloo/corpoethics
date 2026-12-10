package db_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dbtest"
)

// TestEveryQueryParses sends every statement in queries/*.sql to Postgres for
// parsing. It catches a typo or a stale column name in any query the test suite
// does not otherwise exercise, which is cheaper than finding it in an ingest at 2am.
func TestEveryQueryParses(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	conn, err := d.Pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer conn.Release()

	names := d.QueryNames()
	sort.Strings(names)
	if len(names) < 50 {
		t.Fatalf("only %d queries loaded; the embedded SQL is probably not being read", len(names))
	}
	for _, name := range names {
		sql := d.SQL(name)
		if _, err := conn.Conn().Prepare(ctx, "check_"+name, sql); err != nil {
			t.Errorf("query %s does not parse: %v", name, err)
		}
	}
	t.Logf("%d queries parsed", len(names))
}

// TestSettingsRoundTrip covers the operational flag store behind `ce llm pause`.
func TestSettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	var got bool
	found, err := d.GetSetting(ctx, "llm_paused", &got)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if found {
		t.Fatal("llm_paused should be absent on a fresh database")
	}
	if err := d.SetSetting(ctx, "llm_paused", true); err != nil {
		t.Fatalf("set: %v", err)
	}
	if found, err = d.GetSetting(ctx, "llm_paused", &got); err != nil || !found || !got {
		t.Fatalf("after set: found=%v value=%v err=%v", found, got, err)
	}
}

// TestReviewQueueDeduplicates proves the same open item is not queued twice, so a
// nightly rebuild does not pile up identical conflicts.
func TestReviewQueueDeduplicates(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	subject := map[string]string{"child": "abc", "kind": "conflict"}
	id1, created1, err := d.EnqueueReview(ctx, db.ReviewOwnershipConflict, subject, nil)
	if err != nil || !created1 {
		t.Fatalf("first enqueue: id=%d created=%v err=%v", id1, created1, err)
	}
	_, created2, err := d.EnqueueReview(ctx, db.ReviewOwnershipConflict, subject, nil)
	if err != nil {
		t.Fatalf("second enqueue: %v", err)
	}
	if created2 {
		t.Error("identical open review item was queued twice")
	}

	if err := d.DecideReview(ctx, id1, "resolved", map[string]string{"choice": "sec"}); err != nil {
		t.Fatalf("decide: %v", err)
	}
	// Once resolved, the same subject may legitimately come back.
	_, created3, err := d.EnqueueReview(ctx, db.ReviewOwnershipConflict, subject, nil)
	if err != nil || !created3 {
		t.Fatalf("re-enqueue after resolution: created=%v err=%v", created3, err)
	}
	open, err := d.ListOpenReview(ctx, nil, nil, 10)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(open) != 1 {
		t.Errorf("open items = %d, want 1", len(open))
	}
}

func TestEntitySlugs(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	cases := []struct {
		name string
		want string
	}{
		{"Walmart", "walmart"},
		{"McDonald's", "mcdonalds"},
		{"Ben & Jerry's", "ben-and-jerrys"},
		{"Nestlé", "nestle"},
		{"Acme 2", "acme-2"},
		{"Acme", "acme"},
		{"Acme", "acme-3"}, // skips acme-2 which is already taken
	}
	for _, tc := range cases {
		id, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: tc.name})
		if err != nil {
			t.Fatalf("insert %q: %v", tc.name, err)
		}
		got, err := d.GetEntity(ctx, id)
		if err != nil {
			t.Fatalf("get %q: %v", tc.name, err)
		}
		if got.Slug != tc.want {
			t.Errorf("slug(%q) = %q, want %q", tc.name, got.Slug, tc.want)
		}
		bySlug, err := d.GetEntityBySlug(ctx, tc.want)
		if err != nil || bySlug.ID != id {
			t.Errorf("GetEntityBySlug(%q) = (%v, %v), want %v", tc.want, bySlug.ID, err, id)
		}
		idBySlug, err := d.EntityIDBySlug(ctx, tc.want)
		if err != nil || idBySlug != id {
			t.Errorf("EntityIDBySlug(%q) = (%v, %v), want %v", tc.want, idBySlug, err, id)
		}
	}

	// Non-ASCII / punctuation-only names fall back cleanly to entity-<uuid prefix>.
	symID, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: "株式会社"})
	if err != nil {
		t.Fatalf("insert non-ascii: %v", err)
	}
	symEnt, err := d.GetEntity(ctx, symID)
	if err != nil {
		t.Fatalf("get non-ascii: %v", err)
	}
	wantSym := "entity-" + symID.String()[:8]
	if symEnt.Slug != wantSym {
		t.Errorf("non-ascii slug = %q, want %q", symEnt.Slug, wantSym)
	}
}

// TestCategoryEntitiesBrowsesTagsNotNames covers the browse path behind the quiz's
// category pills. It used to run a name search for the category's label, so browsing
// "Retail" returned any company with "Retail" in its name - SEC Exhibit 21
// subsidiaries like "BT Retail" - instead of entities actually tagged as retail.
func TestCategoryEntitiesBrowsesTagsNotNames(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	// entity_categories.source_id is a real FK, so the tags need a source behind them.
	src, err := d.UpsertSource(ctx, db.Source{
		Name: "off", LicenseID: "ODbL-1.0", Attribution: "Open Food Facts",
		HomepageURL: "https://openfoodfacts.org", ScheduleCron: "0 5 * * 0",
		MaxStaleness: 30 * 24 * time.Hour, Authority: 10, Phase: 1, Enabled: true,
	})
	if err != nil {
		t.Fatalf("upsert source: %v", err)
	}

	if err := d.UpsertCategory(ctx, db.Category{Code: "retail", Name: "Retail"}); err != nil {
		t.Fatalf("upsert parent category: %v", err)
	}
	parent := "retail"
	if err := d.UpsertCategory(ctx, db.Category{
		Code: "retail.grocery", Name: "Grocery", ParentCode: &parent,
	}); err != nil {
		t.Fatalf("upsert child category: %v", err)
	}

	// Tagged as retail, and the kind of entity a shopper would recognise.
	tagged, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindBrand, Name: "Greenfield Market"})
	if err != nil {
		t.Fatalf("insert tagged: %v", err)
	}
	// Tagged only via the child category, which must still be reachable from the parent.
	viaChild, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindBrand, Name: "Harbour Foods"})
	if err != nil {
		t.Fatalf("insert child-tagged: %v", err)
	}
	// Untagged, but its name contains the category label. The old name-search browse
	// returned exactly this sort of row; the tag-based browse must not.
	if _, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: "BT Retail"}); err != nil {
		t.Fatalf("insert decoy: %v", err)
	}

	if err := d.UpsertEntityCategory(ctx, tagged, "retail", src); err != nil {
		t.Fatalf("tag entity: %v", err)
	}
	if err := d.UpsertEntityCategory(ctx, viaChild, "retail.grocery", src); err != nil {
		t.Fatalf("tag child entity: %v", err)
	}

	got, err := d.CategoryEntities(ctx, "retail", 10)
	if err != nil {
		t.Fatalf("CategoryEntities: %v", err)
	}
	names := map[string]bool{}
	for _, c := range got {
		names[c.Name] = true
	}
	if !names["Greenfield Market"] {
		t.Errorf("directly tagged entity missing; got %v", names)
	}
	if !names["Harbour Foods"] {
		t.Errorf("entity tagged via child category missing; got %v", names)
	}
	if names["BT Retail"] {
		t.Errorf("untagged name match leaked into category browse; got %v", names)
	}

	// A category with nothing tagged to it browses empty rather than falling back.
	empty, err := d.CategoryEntities(ctx, "retail.grocery", 10)
	if err != nil {
		t.Fatalf("CategoryEntities(child): %v", err)
	}
	if len(empty) != 1 || empty[0].Name != "Harbour Foods" {
		t.Errorf("child category = %v, want just Harbour Foods", empty)
	}

	// ListCategories reports the counts the client uses to hide dead-end categories.
	cats, err := d.ListCategories(ctx)
	if err != nil {
		t.Fatalf("ListCategories: %v", err)
	}
	counts := map[string]int64{}
	for _, c := range cats {
		counts[c.Code] = c.EntityCount
	}
	if counts["retail"] != 2 {
		t.Errorf("retail entity_count = %d, want 2", counts["retail"])
	}
	if counts["retail.grocery"] != 1 {
		t.Errorf("retail.grocery entity_count = %d, want 1", counts["retail.grocery"])
	}
}
