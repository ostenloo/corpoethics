package db_test

import (
	"context"
	"sort"
	"testing"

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
