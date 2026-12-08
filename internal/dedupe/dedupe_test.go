package dedupe_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dbtest"
	"github.com/ostenloo/corpoethics/internal/dedupe"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
)

type env struct {
	t      *testing.T
	d      *db.DB
	runner *dedupe.Runner
	entity uuid.UUID
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	d := dbtest.New(t)
	seeds, err := seed.Load("../../seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := seeds.Apply(ctx, d); err != nil {
		t.Fatal(err)
	}
	cfg, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	entity, err := d.InsertEntity(ctx, db.Entity{Kind: db.KindCompany, Name: "Shared Co"})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, d: d, entity: entity,
		runner: dedupe.New(d, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))}
}

// incident creates an incident from one source, attached to the shared entity.
func (e *env) incident(sourceName, recordID, issue string, penalty *float64, announced time.Time) uuid.UUID {
	e.t.Helper()
	ctx := context.Background()
	sourceID, err := e.d.SourceIDByName(ctx, sourceName)
	if err != nil {
		e.t.Fatal(err)
	}
	id, err := e.d.UpsertIncident(ctx, db.Incident{
		Title: recordID, Summary: "test", Status: db.StatusSettled, Severity: 3,
		SeverityBasis: "test", AnnouncedOn: announced, PenaltyUSD: penalty,
		Extraction: "structured", Confidence: 1, DedupeKey: "k",
		SourceID: sourceID, SourceRecordID: recordID,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.d.SetIncidentIssues(ctx, id, []string{issue}); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.d.UpsertEvidence(ctx, db.Evidence{
		IncidentID: id, URL: "https://example.gov/" + recordID,
		Quote: "record " + recordID, Verified: true,
	}); err != nil {
		e.t.Fatal(err)
	}
	if err := e.d.UpsertParty(ctx, db.Party{
		IncidentID: id, RawName: "Shared Co", Role: db.RoleRespondent, Status: db.MatchUnmatched,
	}); err != nil {
		e.t.Fatal(err)
	}
	if err := e.d.SetPartyMatch(ctx, id, "Shared Co", &e.entity,
		db.MethodIdentifier, nil, db.MatchAuto); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func usd(v float64) *float64 { return &v }

var day = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

// The spec's own example: an EPA case and a registry entry for the same criminal
// pollution plea, with matching penalties, merge into one incident.
func TestMatchingPenaltiesMergeAutomatically(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	epa := e.incident("echo", "epa-1", "env.pollution", usd(1_000_000), day)
	registry := e.incident("cpr", "cpr-1", "env.pollution", usd(1_020_000), day.AddDate(0, 0, 10))

	res, err := e.runner.Run(ctx)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Candidates == 0 {
		t.Fatal("no candidate pairs found")
	}
	if res.Merged != 1 {
		t.Fatalf("merged %d pairs, want 1 (penalties are within 2%%)", res.Merged)
	}

	// The survivor is the earlier announcement, and it keeps both evidence rows.
	incidents, err := e.d.IncidentsForEntities(ctx, []uuid.UUID{e.entity}, db.IncidentFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(incidents) != 1 {
		t.Fatalf("entity shows %d incidents after the merge, want 1", len(incidents))
	}
	if incidents[0].ID != epa {
		t.Errorf("survivor = %v, want the earlier EPA case %v", incidents[0].ID, epa)
	}
	if len(incidents[0].Evidence) != 2 {
		t.Errorf("survivor has %d evidence rows, want both sources' records kept", len(incidents[0].Evidence))
	}
	_ = registry
}

func TestDifferentPenaltiesGoToReview(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.incident("echo", "epa-2", "env.pollution", usd(1_000_000), day)
	e.incident("cpr", "cpr-2", "env.pollution", usd(9_500_000), day.AddDate(0, 0, 5))

	res, err := e.runner.Run(ctx)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Merged != 0 {
		t.Errorf("merged %d pairs; penalties differ by far more than the tolerance", res.Merged)
	}
	if res.Queued != 1 {
		t.Errorf("queued %d items, want 1", res.Queued)
	}
	// Both incidents still count until a human decides.
	incidents, err := e.d.IncidentsForEntities(ctx, []uuid.UUID{e.entity}, db.IncidentFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(incidents) != 2 {
		t.Errorf("entity shows %d incidents, want both pending a decision", len(incidents))
	}
}

func TestOutsideTheWindowIsNotACandidate(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.incident("echo", "epa-3", "env.pollution", usd(500_000), day)
	e.incident("cpr", "cpr-3", "env.pollution", usd(500_000), day.AddDate(0, 0, 120))

	res, err := e.runner.Run(ctx)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Candidates != 0 {
		t.Errorf("found %d candidates 120 days apart; the window is 60 days", res.Candidates)
	}
}

func TestDifferentIssuesAreNotCandidates(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.incident("echo", "epa-4", "env.pollution", usd(500_000), day)
	e.incident("osha", "osha-4", "labor.worker_safety", usd(500_000), day)

	res, err := e.runner.Run(ctx)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Candidates != 0 {
		t.Errorf("a pollution case and a safety citation were paired (%d candidates)", res.Candidates)
	}
}

func TestMissingPenaltiesNeverMergeSilently(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.incident("echo", "epa-5", "env.pollution", nil, day)
	e.incident("cpr", "cpr-5", "env.pollution", nil, day.AddDate(0, 0, 3))

	res, err := e.runner.Run(ctx)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Merged != 0 {
		t.Error("two incidents with no stated penalty were merged on no evidence")
	}
	if res.Queued != 1 {
		t.Errorf("queued %d, want the pair sent to review", res.Queued)
	}
}

func TestSameSourceIsNeverDeduped(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	// Two genuinely separate EPA cases against the same company in the same month
	// are two incidents, not one record reported twice.
	e.incident("echo", "epa-6a", "env.pollution", usd(250_000), day)
	e.incident("echo", "epa-6b", "env.pollution", usd(250_000), day.AddDate(0, 0, 2))

	res, err := e.runner.Run(ctx)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Candidates != 0 || res.Merged != 0 {
		t.Errorf("two cases from the same source were treated as duplicates (%d candidates, %d merged)",
			res.Candidates, res.Merged)
	}
}
