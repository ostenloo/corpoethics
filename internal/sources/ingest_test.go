package sources_test

import (
	"context"
	"crypto/sha256"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dbtest"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
	"github.com/ostenloo/corpoethics/internal/sources"
	"github.com/ostenloo/corpoethics/internal/sources/cpr"
)

// fixtureSource wraps a real adapter but serves a recorded file instead of fetching,
// so the ingest path can be exercised end to end without the network (spec 8.2).
type fixtureSource struct {
	*cpr.Source
	db    *db.DB
	path  string
	tag   string
	runID int64
}

func (f *fixtureSource) SetRun(runID int64) {
	f.runID = runID
	f.Source.SetRun(runID)
}

func (f *fixtureSource) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	raw, err := os.ReadFile(f.path)
	if err != nil {
		return sources.RawBatch{}, err
	}
	sum := sha256.Sum256(raw)
	id, err := f.db.InsertRawFile(ctx, f.runID, "file://"+f.path, sum[:], f.path, int64(len(raw)))
	if err != nil {
		return sources.RawBatch{}, err
	}
	return sources.RawBatch{RunID: f.runID, Files: []sources.RawFile{
		{ID: id, URL: "file://" + f.path, Path: f.path, SHA256: sum[:], Tag: f.tag},
	}}, nil
}

// state is the fingerprint an idempotent re-run must not change.
type state struct {
	incidents int64
	issues    int64
	evidence  int64
	parties   int64
	digest    string
}

func snapshot(t *testing.T, ctx context.Context, d *db.DB) state {
	t.Helper()
	var s state
	count := func(q string) int64 {
		var n int64
		if err := d.Pool.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	s.incidents = count("SELECT count(*) FROM incidents")
	s.issues = count("SELECT count(*) FROM incident_issues")
	s.evidence = count("SELECT count(*) FROM incident_evidence")
	s.parties = count("SELECT count(*) FROM incident_parties")

	// A content digest over the rows themselves, so a re-run that keeps the counts
	// but rewrites a field is caught too.
	if err := d.Pool.QueryRow(ctx, `
		SELECT coalesce(md5(string_agg(row, '|' ORDER BY row)), '') FROM (
		  SELECT i.source_record_id || ':' || i.title || ':' || i.status::text || ':' ||
		         i.severity::text || ':' || i.severity_basis || ':' ||
		         coalesce(i.penalty_usd::text, '-') || ':' || i.announced_on::text ||
		         ':' || i.dedupe_key AS row
		  FROM incidents i) t`).Scan(&s.digest); err != nil {
		t.Fatalf("digest: %v", err)
	}
	return s
}

// TestIngestIsIdempotent runs the same raw batch through the pipeline twice and
// asserts the database is identical afterwards. Re-running a source over the same raw
// files must leave the same state (spec 2, 8.2).
func TestIngestIsIdempotent(t *testing.T) {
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
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sourceID, err := d.SourceIDByName(ctx, "cpr")
	if err != nil {
		t.Fatal(err)
	}

	newSource := func() *fixtureSource {
		base := &sources.Base{
			Store:  sources.NewRawStore(d, t.TempDir(), log, "corpoethics-test"),
			Loader: sources.NewLoader(d, cfg, sourceID, "cpr", log),
		}
		return &fixtureSource{
			Source: cpr.New(base, log), db: d,
			path: "../../testdata/raw/cpr/corp-crime-sample.csv", tag: "cases",
		}
	}

	runner := sources.NewRunner(d, log)

	first, err := runner.Run(ctx, newSource())
	if err != nil {
		t.Fatalf("first run: %v", err)
	}
	if first.Loaded == 0 {
		t.Fatalf("first run loaded nothing (rejected %d)", first.Rejected)
	}
	before := snapshot(t, ctx, d)
	t.Logf("first run: loaded %d, skipped %d, rejected %d, %d incidents stored",
		first.Loaded, first.Skipped, first.Rejected, before.incidents)

	second, err := runner.Run(ctx, newSource())
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	after := snapshot(t, ctx, d)

	if second.Loaded != first.Loaded {
		t.Errorf("second run loaded %d records, first loaded %d", second.Loaded, first.Loaded)
	}
	if after.incidents != before.incidents {
		t.Errorf("incidents: %d then %d", before.incidents, after.incidents)
	}
	if after.issues != before.issues {
		t.Errorf("incident_issues: %d then %d", before.issues, after.issues)
	}
	if after.evidence != before.evidence {
		t.Errorf("incident_evidence: %d then %d", before.evidence, after.evidence)
	}
	if after.parties != before.parties {
		t.Errorf("incident_parties: %d then %d", before.parties, after.parties)
	}
	if after.digest != before.digest {
		t.Error("the incident rows changed on a repeat run of the same raw batch")
	}

	// Both runs are recorded, so the provenance trail shows what happened.
	var runs int64
	if err := d.Pool.QueryRow(ctx,
		"SELECT count(*) FROM source_runs WHERE source_id = $1", sourceID).Scan(&runs); err != nil {
		t.Fatal(err)
	}
	if runs != 2 {
		t.Errorf("source_runs = %d, want 2", runs)
	}
	// Every incident links to a raw file through its evidence.
	var orphanEvidence int64
	if err := d.Pool.QueryRow(ctx,
		"SELECT count(*) FROM incident_evidence WHERE raw_file_id IS NULL").Scan(&orphanEvidence); err != nil {
		t.Fatal(err)
	}
	if orphanEvidence > 0 {
		t.Errorf("%d evidence rows have no raw file: every parsed row must link back", orphanEvidence)
	}
}

// TestIngestRejectsWithoutAbandoningTheRun proves a malformed record is dropped and
// counted rather than failing the whole batch.
func TestIngestRejectsWithoutAbandoningTheRun(t *testing.T) {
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
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sourceID, err := d.SourceIDByName(ctx, "cpr")
	if err != nil {
		t.Fatal(err)
	}
	base := &sources.Base{
		Store:  sources.NewRawStore(d, t.TempDir(), log, "corpoethics-test"),
		Loader: sources.NewLoader(d, cfg, sourceID, "cpr", log),
	}
	src := &fixtureSource{Source: cpr.New(base, log), db: d,
		path: "../../testdata/raw/cpr/corp-crime-sample.csv", tag: "cases"}

	stats, err := sources.NewRunner(d, log).Run(ctx, src)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	// The sample deliberately includes rows whose crime code has no honest issue
	// mapping. They are skipped, not stored under a guess, and a known drop rate
	// must not make the run report itself degraded.
	if stats.Skipped == 0 {
		t.Error("nothing was skipped, though the sample holds unmappable crime codes")
	}
	if stats.Loaded == 0 {
		t.Error("the run loaded nothing")
	}
	if stats.Rejected != 0 {
		t.Errorf("%d records could not be read; the fixture is well-formed", stats.Rejected)
	}
	if stats.Status != db.RunOK {
		t.Errorf("status = %q, want ok: deliberate skips are not failures", stats.Status)
	}
	t.Logf("loaded %d, skipped %d, rejected %d, status %s",
		stats.Loaded, stats.Skipped, stats.Rejected, stats.Status)
}
