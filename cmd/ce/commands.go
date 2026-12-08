package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/sources"
	"github.com/ostenloo/corpoethics/internal/sources/registry"
)

func cmdMigrate(ctx context.Context, a *app, args []string) error {
	if err := db.Migrate(ctx, a.cfg.DatabaseURL); err != nil {
		return err
	}
	v, err := db.MigrationVersion(ctx, a.cfg.DatabaseURL)
	if err != nil {
		return err
	}
	fmt.Printf("schema is at version %d\n", v)
	return nil
}

func cmdSeed(ctx context.Context, a *app, args []string) error {
	if err := a.seeds.Apply(ctx, a.db); err != nil {
		return err
	}
	srcs, err := a.db.ListSources(ctx)
	if err != nil {
		return err
	}
	issues, err := a.db.ListIssues(ctx)
	if err != nil {
		return err
	}
	cats, err := a.db.ListCategories(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("seeded %d sources, %d issues, %d categories\n", len(srcs), len(issues), len(cats))
	return nil
}

func cmdSources(ctx context.Context, a *app, args []string) error {
	fmt.Println("adapters in this build:")
	fmt.Printf("  ownership: %s\n", strings.Join(registry.OwnershipNames(), ", "))
	fmt.Printf("  incidents: %s\n", strings.Join(registry.IncidentNames(), ", "))
	return nil
}

// cmdBootstrap runs the whole pipeline in the order spec 5.1 sets out, then prints
// the coverage report that section asks for.
func cmdBootstrap(ctx context.Context, a *app, args []string) error {
	started := time.Now()

	fmt.Println("== seeding ==")
	if err := a.seeds.Apply(ctx, a.db); err != nil {
		return err
	}

	only := map[string]bool{}
	if list, ok := flagValue(args, "sources"); ok {
		for _, n := range strings.Split(list, ",") {
			only[strings.TrimSpace(n)] = true
		}
	}

	// Ownership first: the incident sources need a graph to resolve their parties
	// against.
	fmt.Println("== ownership sources ==")
	for _, name := range registry.OwnershipNames() {
		if len(only) > 0 && !only[name] {
			continue
		}
		if err := a.runSource(ctx, name); err != nil {
			// One source failing must not abandon the bootstrap: the rest of the
			// graph is still worth building, and the run is recorded as failed.
			fmt.Printf("   %s failed: %v\n", name, err)
		}
	}

	fmt.Println("== consensus and closure ==")
	res, err := a.graphBuilder().Rebuild(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("   %d closure pairs, %d conflicts, %d cycles, %d queued for review\n",
		res.ClosureRows, res.Conflicts, res.Cycles, res.Queued)

	fmt.Println("== incident sources ==")
	for _, name := range registry.IncidentNames() {
		if len(only) > 0 && !only[name] {
			continue
		}
		if err := a.runSource(ctx, name); err != nil {
			fmt.Printf("   %s failed: %v\n", name, err)
		}
	}

	fmt.Println("== party resolution ==")
	if err := resolveAll(ctx, a); err != nil {
		return err
	}

	fmt.Println("== dedupe ==")
	dres, err := a.dedupeRunner().Run(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("   %d candidates, %d merged, %d queued for review\n",
		dres.Candidates, dres.Merged, dres.Queued)

	fmt.Println("== scoring ==")
	n, err := a.scoreRunner().RescoreAll(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("   scored %d entities\n", n)

	fmt.Printf("\n== coverage (bootstrap took %s) ==\n", time.Since(started).Round(time.Second))
	return cmdCoverage(ctx, a, nil)
}

func (a *app) runSource(ctx context.Context, name string) error {
	src, err := registry.Build(a.registryDeps(), name)
	if err != nil {
		return err
	}
	fmt.Printf("-- %s\n", name)
	stats, err := sources.NewRunner(a.db, a.log).Run(ctx, src)
	if err != nil {
		return err
	}
	fmt.Printf("   fetched %d files, loaded %d records, skipped %d, rejected %d (%s, %s)\n",
		stats.Fetched, stats.Loaded, stats.Skipped, stats.Rejected,
		stats.Status, stats.Duration.Round(time.Second))
	return nil
}

func cmdIngest(ctx context.Context, a *app, args []string) error {
	names := positional(args)
	if len(names) == 0 {
		return fmt.Errorf("usage: ce ingest <source>; have %v", registry.Names())
	}
	for _, name := range names {
		if err := a.runSource(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

// cmdBackfill ingests from the beginning by clearing the source's last success, so
// Fetch asks for everything rather than only what changed.
func cmdBackfill(ctx context.Context, a *app, args []string) error {
	names := positional(args)
	if len(names) == 0 {
		return fmt.Errorf("usage: ce backfill <source>")
	}
	for _, name := range names {
		id, err := a.db.SourceIDByName(ctx, name)
		if err != nil {
			return err
		}
		if _, err := a.db.Pool.Exec(ctx,
			"UPDATE sources SET last_success_at = NULL WHERE id = $1", id); err != nil {
			return err
		}
		fmt.Printf("cleared the last-success mark for %s; ingesting from the beginning\n", name)
		if err := a.runSource(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

func cmdResolve(ctx context.Context, a *app, args []string) error {
	if raw, ok := flagValue(args, "limit"); ok {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 {
			return fmt.Errorf("--limit must be a positive integer")
		}
		return resolveBatch(ctx, a, limit)
	}
	return resolveAll(ctx, a)
}

// resolveAll walks every unmatched party once using keyset pagination, reusing
// resolution results for repeated raw names within the run.
func resolveAll(ctx context.Context, a *app) error {
	const batch = 20000
	total := 0
	cache := map[string]resolve.Result{}
	var cursor db.Party
	hasCursor := false
	for {
		var (
			parties []db.Party
			err     error
		)
		if !hasCursor {
			parties, err = a.db.PartiesToResolve(ctx, batch)
		} else {
			parties, err = a.db.PartiesToResolveAfter(ctx, cursor.IncidentID, cursor.RawName, batch)
		}
		if err != nil {
			return err
		}
		if len(parties) == 0 {
			break
		}
		if err := resolveListCached(ctx, a, parties, cache); err != nil {
			return err
		}
		total += len(parties)
		cursor = parties[len(parties)-1]
		hasCursor = true
		if len(parties) < batch {
			break
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	counts, err := a.db.PartyStatusCounts(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("   resolved %d parties (%d unique names); now %v\n",
		total, len(cache), sortedCounts(counts))
	// The spec's precision target is for `auto` matches, and `ce eval` is what
	// measures it against the labelled sample (8.1).
	if counts[db.MatchNeedsReview] > 0 {
		fmt.Printf("   %d need a decision: run `ce review`\n", counts[db.MatchNeedsReview])
	}
	return nil
}

func resolveBatch(ctx context.Context, a *app, limit int) error {
	parties, err := a.db.PartiesToResolve(ctx, limit)
	if err != nil {
		return err
	}
	cache := map[string]resolve.Result{}
	if err := resolveListCached(ctx, a, parties, cache); err != nil {
		return err
	}
	fmt.Printf("   resolved %d parties (%d unique names)\n", len(parties), len(cache))
	return nil
}

func resolveListCached(ctx context.Context, a *app, parties []db.Party, cache map[string]resolve.Result) error {
	r := a.resolver()

	// Collect unique (role, rawName) pairs not yet cached so repeated respondents
	// across incidents hit Postgres once, and resolve them in parallel.
	type nameKey struct{ role, raw string }
	var missing []nameKey
	seenMissing := map[string]bool{}
	for _, p := range parties {
		k := p.Role + "\x00" + p.RawName
		if _, ok := cache[k]; ok || seenMissing[k] {
			continue
		}
		seenMissing[k] = true
		missing = append(missing, nameKey{role: p.Role, raw: p.RawName})
	}

	var mu sync.Mutex
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(8)
	for _, item := range missing {
		g.Go(func() error {
			res, err := r.ResolveParty(gctx, item.raw, item.role, resolve.Hints{})
			if err != nil {
				return fmt.Errorf("resolve %q: %w", item.raw, err)
			}
			mu.Lock()
			cache[item.role+"\x00"+item.raw] = res
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return err
	}

	ag, agctx := errgroup.WithContext(ctx)
	ag.SetLimit(8)
	for _, p := range parties {
		res := cache[p.Role+"\x00"+p.RawName]
		// A row that is already unmatched and stays unmatched needs no write.
		if res.Status == db.MatchUnmatched && res.Role == "" {
			continue
		}
		ag.Go(func() error {
			if err := r.ApplyResolved(agctx, p.IncidentID, p.RawName, p.Role, resolve.Hints{}, res); err != nil {
				return fmt.Errorf("apply %q: %w", p.RawName, err)
			}
			return nil
		})
	}
	return ag.Wait()
}

func cmdGraph(ctx context.Context, a *app, args []string) error {
	res, err := a.graphBuilder().Rebuild(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("%d closure pairs, %d conflicts, %d cycles, %d queued for review (%s)\n",
		res.ClosureRows, res.Conflicts, res.Cycles, res.Queued,
		res.Duration.Round(time.Millisecond))
	return nil
}

func cmdDedupe(ctx context.Context, a *app, args []string) error {
	res, err := a.dedupeRunner().Run(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("%d candidates, %d merged, %d queued for review (%s)\n",
		res.Candidates, res.Merged, res.Queued, res.Duration.Round(time.Millisecond))
	return nil
}

func cmdRescore(ctx context.Context, a *app, args []string) error {
	started := time.Now()
	n, err := a.scoreRunner().RescoreAll(ctx)
	if err != nil {
		return err
	}
	version, _ := a.db.ScoringVersionInUse(ctx)
	fmt.Printf("scored %d entities at version %s (%s)\n", n, version,
		time.Since(started).Round(time.Millisecond))
	return nil
}

// cmdCoverage prints what the system actually knows: the report spec 5.1 and 8.3 ask
// for, with no hard-coded target.
func cmdCoverage(ctx context.Context, a *app, args []string) error {
	entities, err := a.db.CountEntitiesByKind(ctx)
	if err != nil {
		return err
	}
	fmt.Println("entities by kind:")
	for _, kind := range sortedKeys(entities) {
		fmt.Printf("  %-12s %8d\n", kind, entities[kind])
	}

	edges, err := a.db.EdgeCountsBySource(ctx)
	if err != nil {
		return err
	}
	fmt.Println("ownership edges by source:")
	for _, name := range sortedKeys(edges) {
		fmt.Printf("  %-12s %8d\n", name, edges[name])
	}
	closure, err := a.db.ClosureSize(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("  %-12s %8d\n", "closure", closure)

	byIssue, err := a.db.IncidentCountsByIssue(ctx)
	if err != nil {
		return err
	}
	fmt.Println("incidents by issue and source:")
	for _, c := range byIssue {
		fmt.Printf("  %-32s %-10s %8d\n", c.IssueCode, c.Source, c.Incidents)
	}

	cov, err := a.db.CoverageByIssue(ctx)
	if err != nil {
		return err
	}
	fmt.Println("coverage by issue:")
	for _, c := range cov {
		fmt.Printf("  %-32s %-6s %8d\n", c.IssueCode, c.Coverage, c.Entities)
	}

	good, err := a.db.UltimateParentsWithGoodCoverage(ctx)
	if err != nil {
		return err
	}
	fmt.Println("ultimate parents with good coverage, by issue:")
	for _, issue := range sortedKeys(good) {
		fmt.Printf("  %-32s %8d\n", issue, good[issue])
	}

	parties, err := a.db.PartyStatusCounts(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("party matches: %v\n", sortedCounts(parties))

	review, err := a.db.CountOpenReviewByKind(ctx)
	if err != nil {
		return err
	}
	fmt.Printf("open review items: %v\n", sortedCounts(review))

	noEvidence, err := a.db.IncidentsWithoutEvidence(ctx)
	if err != nil {
		return err
	}
	// Every incident must link to the record it came from (8.3), so this is an
	// acceptance criterion rather than a statistic.
	if noEvidence > 0 {
		fmt.Printf("WARNING: %d incidents have no evidence row\n", noEvidence)
	} else {
		fmt.Println("every incident links to its source record")
	}

	srcs, err := a.db.ListSources(ctx)
	if err != nil {
		return err
	}
	fmt.Println("source freshness:")
	for _, s := range srcs {
		state := "fresh"
		switch {
		case !s.Enabled && s.Phase > 1:
			state = "phase " + strconv.Itoa(int(s.Phase))
		case !s.Enabled:
			state = "disabled"
		case s.LastSuccessAt == nil:
			state = "never run"
		case s.Stale:
			state = "STALE"
		}
		last := "-"
		if s.LastSuccessAt != nil {
			last = s.LastSuccessAt.Format(time.RFC3339)
		}
		fmt.Printf("  %-18s %-10s last success %s\n", s.Name, state, last)
	}
	return nil
}

// cmdExport writes a table out as CSV, for inspection and for the golden sets.
func cmdExport(ctx context.Context, a *app, args []string) error {
	names := positional(args)
	if len(names) == 0 {
		return fmt.Errorf("usage: ce export <%s> [--out FILE]",
			strings.Join(exportableTables(), "|"))
	}
	table := names[0]
	query, ok := exportQueries[table]
	if !ok {
		return fmt.Errorf("cannot export %q; try one of %v", table, exportableTables())
	}

	out := os.Stdout
	if path, ok := flagValue(args, "out"); ok {
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		defer f.Close()
		out = f
	}

	rows, err := a.db.Pool.Query(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()

	w := csv.NewWriter(out)
	defer w.Flush()

	header := make([]string, 0, len(rows.FieldDescriptions()))
	for _, fd := range rows.FieldDescriptions() {
		header = append(header, string(fd.Name))
	}
	if err := w.Write(header); err != nil {
		return err
	}
	n := 0
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return err
		}
		record := make([]string, len(vals))
		for i, v := range vals {
			if v == nil {
				continue
			}
			record[i] = fmt.Sprint(v)
		}
		if err := w.Write(record); err != nil {
			return err
		}
		n++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	w.Flush()
	if out != os.Stdout {
		fmt.Fprintf(os.Stderr, "wrote %d rows\n", n)
	}
	return nil
}

// exportQueries are the views worth exporting. They are fixed statements rather than
// an interpolated table name, so `ce export` cannot be turned into arbitrary SQL.
var exportQueries = map[string]string{
	"entities": `SELECT id, kind::text, name, wikidata_qid, country, revenue_usd,
		employees, is_public, industry_code FROM entities ORDER BY name`,
	"ownership": `SELECT c.child_id, ch.name AS child_name, c.parent_id, p.name AS parent_name,
		c.relation, c.stake_pct, c.valid_from, c.sources, c.chosen, c.conflict
		FROM ownership_consensus c
		JOIN entities ch ON ch.id = c.child_id
		JOIN entities p ON p.id = c.parent_id ORDER BY ch.name`,
	"incidents": `SELECT i.id, i.title, i.status::text, i.severity, i.severity_basis,
		i.announced_on, i.penalty_usd, i.agency, s.name AS source, i.source_record_id
		FROM incidents i JOIN sources s ON s.id = i.source_id
		WHERE i.merged_into IS NULL ORDER BY i.announced_on DESC`,
	"parties": `SELECT p.incident_id, p.raw_name, p.role, p.entity_id, e.name AS entity_name,
		p.match_method, p.match_score, p.match_status
		FROM incident_parties p LEFT JOIN entities e ON e.id = p.entity_id
		ORDER BY p.match_status, p.raw_name`,
	"scores": `SELECT s.entity_id, e.name, s.issue_code, s.own_score, s.rolled_score,
		s.normalized, s.display_score, s.incident_count, s.coverage, s.scoring_version
		FROM entity_issue_scores s JOIN entities e ON e.id = s.entity_id
		ORDER BY e.name, s.issue_code`,
	"review": `SELECT id, kind, subject, candidates, status, decision, created_at
		FROM review_queue ORDER BY id`,
	"unresolved": `SELECT norm, raw_example, seen_count, first_seen, last_seen
		FROM unresolved_inputs ORDER BY seen_count DESC`,
}

func exportableTables() []string {
	out := make([]string, 0, len(exportQueries))
	for k := range exportQueries {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedCounts(m map[string]int64) string {
	var parts []string
	for _, k := range sortedKeys(m) {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, " ")
}
