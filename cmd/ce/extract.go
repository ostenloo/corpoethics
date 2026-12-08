package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/extract"
	"github.com/ostenloo/corpoethics/internal/llm"
	"github.com/ostenloo/corpoethics/internal/sources"
	"github.com/ostenloo/corpoethics/internal/sources/agencypr"
	"github.com/ostenloo/corpoethics/internal/sources/wikipedia"
)

// cmdExtract fetches unstructured text documents (agency_pr, wikipedia) and runs the
// quote-verified extraction pipeline (spec v2 §A.3, §A.4).
//
// Usage:
//
//	ce extract fetch <agency_pr|wikipedia> [--limit N] [--pages A,B]
//	ce extract run [--source S] [--limit N] [--local] [--ignore-window]
//	ce extract wiki-all [--limit N] [--batch N] [--rescore-every N] [--ignore-window] [--checkpoint FILE]
func cmdExtract(ctx context.Context, a *app, args []string) error {
	pos := positional(args)
	if len(pos) == 0 {
		return fmt.Errorf("usage: ce extract fetch <agency_pr|wikipedia> | ce extract run | ce extract wiki-all")
	}
	switch pos[0] {
	case "fetch":
		if len(pos) < 2 {
			return fmt.Errorf("usage: ce extract fetch <agency_pr|wikipedia> [--limit N] [--pages Title1,Title2]")
		}
		return a.cmdExtractFetch(ctx, pos[1], args[2:])
	case "run":
		return a.cmdExtractRun(ctx, args[1:])
	case "wiki-all":
		return a.cmdExtractWikiAll(ctx, args[1:])
	default:
		return fmt.Errorf("unknown extract subcommand %q (want fetch, run, or wiki-all)", pos[0])
	}
}

func (a *app) cmdExtractFetch(ctx context.Context, src string, args []string) error {
	limit := 25
	if raw, ok := flagValue(args, "limit"); ok {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	sourceID, err := a.db.SourceIDByName(ctx, src)
	if err != nil {
		return err
	}
	runID, err := a.db.StartRun(ctx, sourceID)
	if err != nil {
		return err
	}

	switch src {
	case "agency_pr":
		fetcher := agencypr.NewFetcher(a.db, a.store)
		queued, skippedCPR, err := fetcher.FetchAll(ctx, runID, time.Time{})
		if err != nil {
			_ = a.db.FinishRun(ctx, runID, sourceID, db.RunFailed, 0, queued, skippedCPR, 0, err)
			return err
		}
		_ = a.db.FinishRun(ctx, runID, sourceID, db.RunOK, len(fetcher.Feeds), queued, skippedCPR, 0, nil)
		fmt.Printf("agency_pr fetch: queued %d text documents (%d CPR duplicates skipped)\n", queued, skippedCPR)
		return nil

	case "wikipedia":
		fetcher := wikipedia.NewFetcher(a.db, a.store)
		type target struct {
			Title    string
			EntityID *uuid.UUID
		}
		var targets []target
		if rawPages, ok := flagValue(args, "pages"); ok && strings.TrimSpace(rawPages) != "" {
			for _, p := range strings.Split(rawPages, ",") {
				if p = strings.TrimSpace(p); p != "" {
					targets = append(targets, target{Title: p})
				}
			}
		} else {
			rows, err := a.db.Pool.Query(ctx,
				`SELECT id, name FROM entities WHERE kind = 'company' AND revenue_usd IS NOT NULL ORDER BY revenue_usd DESC LIMIT $1`, limit)
			if err != nil {
				return err
			}
			for rows.Next() {
				var id uuid.UUID
				var name string
				if err := rows.Scan(&id, &name); err == nil {
					idCopy := id
					targets = append(targets, target{Title: name, EntityID: &idCopy})
				}
			}
			rows.Close()
		}

		queued, failed := 0, 0
		for _, t := range targets {
			if ctx.Err() != nil {
				break
			}
			n, err := fetcher.FetchPage(ctx, runID, t.Title, t.EntityID)
			if err != nil {
				a.log.Warn("wikipedia fetch skipped", "page", t.Title, "err", err)
				failed++
				continue
			}
			queued += n
		}
		_ = a.db.FinishRun(ctx, runID, sourceID, db.RunOK, len(targets), queued, 0, failed, nil)
		fmt.Printf("wikipedia fetch: checked %d pages -> queued %d controversy sections (%d unavailable)\n",
			len(targets), queued, failed)
		return nil

	default:
		return fmt.Errorf("unsupported text source %q (want agency_pr or wikipedia)", src)
	}
}

type wikiTarget struct {
	EntityID uuid.UUID
	QID      string
	Name     string
}

// cmdExtractWikiAll runs a comprehensive, resumable Wikipedia harvest + local LLM
// extraction wave across all companies & brands with a Wikidata QID, prioritized by:
//  1. entities referenced in user profiles
//  2. revenue_usd DESC
//  3. employees DESC
//  4. existing enforcement incidents
//  5. consumer brands, then remaining companies
//
// Resolves exact English Wikipedia sitelinks in batches of 50 (skipping entities with
// no enwiki article), discovers standalone "Criticism of X" / "X controversies" pages,
// chunks long sections, extracts with local Qwen, and periodically resolves + rescores
// so incidents go live continuously.
func (a *app) cmdExtractWikiAll(ctx context.Context, args []string) error {
	limit := 0 // 0 = all companies & brands with a Wikidata QID
	if raw, ok := flagValue(args, "limit"); ok {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			limit = n
		}
	}
	batchSize := 100
	if raw, ok := flagValue(args, "batch"); ok {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			batchSize = n
		}
	}
	rescoreEvery := 500
	if raw, ok := flagValue(args, "rescore-every"); ok {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			rescoreEvery = n
		}
	}
	checkpointPath, ok := flagValue(args, "checkpoint")
	if !ok || strings.TrimSpace(checkpointPath) == "" {
		checkpointPath = filepath.Join(a.cfg.RawDir, "wikipedia", "checked_qids.txt")
	}
	ignoreWindow := hasFlag(args, "ignore-window")

	checked := loadCheckpoint(checkpointPath)
	fmt.Printf("wiki-all: starting comprehensive crawl (already checkpointed: %d QIDs, batch=%d, rescore_every=%d, limit=%d)\n",
		len(checked), batchSize, rescoreEvery, limit)

	targets, err := a.loadPrioritizedWikiTargets(ctx, limit, checked)
	if err != nil {
		return err
	}
	fmt.Printf("wiki-all: %d unchecked entities queued\n", len(targets))
	if len(targets) == 0 {
		return nil
	}

	router, validIssues, schema, err := a.buildLocalExtractor(ignoreWindow)
	if err != nil {
		return err
	}
	wikiSrcID, err := a.db.SourceIDByName(ctx, "wikipedia")
	if err != nil {
		return err
	}
	runID, err := a.db.StartRun(ctx, wikiSrcID)
	if err != nil {
		return err
	}
	fetcher := wikipedia.NewFetcher(a.db, a.store)

	started := time.Now()
	var (
		totalChecked   int
		totalEnwiki    int
		totalCritPages int
		totalSections  int
		totalStored    int
		totalDropped   int
		sinceRescore   int
		storedSince    int
	)

	for i := 0; i < len(targets); i += batchSize {
		if ctx.Err() != nil {
			break
		}
		end := i + batchSize
		if end > len(targets) {
			end = len(targets)
		}
		wave := targets[i:end]
		qids := make([]string, len(wave))
		for j, t := range wave {
			qids[j] = t.QID
		}

		titlesByQID, err := fetcher.ResolveEnwikiTitles(ctx, qids)
		if err != nil {
			a.log.Warn("wbgetentities wave error", "wave", i/batchSize+1, "err", err)
			continue
		}

		// Collect unique enwiki titles in this wave to check standalone Criticism pages in bulk.
		var mainTitles []string
		ownerByTitle := map[string]wikiTarget{}
		for _, t := range wave {
			if title := titlesByQID[t.QID]; title != "" {
				mainTitles = append(mainTitles, title)
				ownerByTitle[title] = t
			}
		}
		critByMain, _ := fetcher.FindCriticismPages(ctx, mainTitles)

		waveSections := 0
		waveCrit := 0
		seenPage := map[string]bool{}
		for _, t := range wave {
			if ctx.Err() != nil {
				break
			}
			title := titlesByQID[t.QID]
			if title == "" {
				continue
			}
			if !seenPage[title] {
				seenPage[title] = true
				eid := t.EntityID
				n, err := fetcher.FetchPageMode(ctx, runID, title, &eid, false)
				if err != nil {
					a.log.Warn("wikipedia page fetch failed", "title", title, "err", err)
				} else {
					waveSections += n
				}
			}
			for _, critTitle := range critByMain[title] {
				if seenPage[critTitle] {
					continue
				}
				seenPage[critTitle] = true
				waveCrit++
				eid := t.EntityID
				n, err := fetcher.FetchPageMode(ctx, runID, critTitle, &eid, true)
				if err != nil {
					a.log.Warn("wikipedia criticism page fetch failed", "title", critTitle, "err", err)
				} else {
					waveSections += n
				}
			}
		}

		// Extract all pending wikipedia sections immediately with local Qwen.
		docsDone, stored, dropped, _ := a.extractPendingLocal(ctx, router, validIssues, schema, "wikipedia", 500)

		// Checkpoint every QID in this completed wave so restarts skip them cleanly.
		_ = appendCheckpoint(checkpointPath, qids)

		totalChecked += len(wave)
		totalEnwiki += len(mainTitles)
		totalCritPages += waveCrit
		totalSections += waveSections
		totalStored += stored
		totalDropped += dropped
		sinceRescore += len(wave)
		storedSince += stored

		fmt.Printf("[wave %d] checked=%d/%d enwiki=%d(+%d crit) sections=%d extracted_docs=%d stored=%d(total=%d) dropped=%d elapsed=%s\n",
			i/batchSize+1, totalChecked, len(targets), len(mainTitles), waveCrit, waveSections, docsDone, stored, totalStored, totalDropped,
			time.Since(started).Round(time.Second))

		if rescoreEvery > 0 && sinceRescore >= rescoreEvery && storedSince > 0 {
			fmt.Printf("wiki-all: syncing live scores (%d new incidents since last rescore)...\n", storedSince)
			if err := resolveAll(ctx, a); err != nil {
				a.log.Warn("periodic resolve failed", "err", err)
			}
			if _, err := a.dedupeRunner().Run(ctx); err != nil {
				a.log.Warn("periodic dedupe failed", "err", err)
			}
			if n, err := a.scoreRunner().RescoreAll(ctx); err != nil {
				a.log.Warn("periodic rescore failed", "err", err)
			} else {
				fmt.Printf("wiki-all: rescored %d entities live\n", n)
			}
			sinceRescore = 0
			storedSince = 0
		}
	}

	// Final resolve + dedupe + rescore if any new incidents arrived in the trailing waves.
	if storedSince > 0 && ctx.Err() == nil {
		fmt.Printf("wiki-all: final resolve + dedupe + rescore (%d new incidents)...\n", storedSince)
		_ = resolveAll(ctx, a)
		_, _ = a.dedupeRunner().Run(ctx)
		if n, err := a.scoreRunner().RescoreAll(ctx); err == nil {
			fmt.Printf("wiki-all: final rescore updated %d entities\n", n)
		}
	}

	_ = a.db.FinishRun(ctx, runID, wikiSrcID, db.RunOK, totalEnwiki+totalCritPages, totalStored, 0, totalDropped, nil)
	fmt.Printf("wiki-all complete: checked=%d enwiki=%d criticism_pages=%d sections=%d stored=%d dropped=%d duration=%s\n",
		totalChecked, totalEnwiki, totalCritPages, totalSections, totalStored, totalDropped, time.Since(started).Round(time.Second))
	return nil
}

func (a *app) loadPrioritizedWikiTargets(ctx context.Context, limit int, checked map[string]bool) ([]wikiTarget, error) {
	q := `
SELECT e.id, e.wikidata_qid, e.name
FROM entities e
LEFT JOIN (SELECT DISTINCT entity_id FROM profile_items WHERE entity_id IS NOT NULL) pi ON pi.entity_id = e.id
LEFT JOIN (SELECT DISTINCT entity_id FROM incident_parties WHERE match_status IN ('auto','confirmed') AND entity_id IS NOT NULL) ip ON ip.entity_id = e.id
WHERE e.kind IN ('company', 'brand')
  AND e.wikidata_qid IS NOT NULL
ORDER BY
  (pi.entity_id IS NOT NULL) DESC,
  (e.revenue_usd IS NOT NULL) DESC,
  e.revenue_usd DESC NULLS LAST,
  (e.employees IS NOT NULL) DESC,
  e.employees DESC NULLS LAST,
  (ip.entity_id IS NOT NULL) DESC,
  (e.kind = 'brand') DESC,
  e.id
`
	rows, err := a.db.Pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []wikiTarget
	for rows.Next() {
		var t wikiTarget
		if err := rows.Scan(&t.EntityID, &t.QID, &t.Name); err != nil {
			return nil, err
		}
		if checked[t.QID] {
			continue
		}
		out = append(out, t)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, rows.Err()
}

func loadCheckpoint(path string) map[string]bool {
	out := map[string]bool{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if q := strings.TrimSpace(sc.Text()); q != "" {
			out[q] = true
		}
	}
	return out
}

func appendCheckpoint(path string, qids []string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	for _, q := range qids {
		if _, err := fmt.Fprintln(f, q); err != nil {
			return err
		}
	}
	return nil
}

func (a *app) buildLocalExtractor(ignoreWindow bool) (*llm.Router, map[string]bool, map[string]any, error) {
	tasks, err := llm.LoadTasks(a.cfg.LLM.TasksPath)
	if err != nil {
		return nil, nil, nil, err
	}
	prices, err := llm.LoadPrices(a.cfg.LLM.PricesPath)
	if err != nil {
		return nil, nil, nil, err
	}
	llmCfg := a.cfg.LLM
	llmCfg.Enabled = true
	if ignoreWindow {
		llmCfg.Window = "00:00-23:59"
	}
	tc := tasks.Tasks["incident_extract"]
	tc.Profile = db.LLMProfileLocal
	tasks.Tasks["incident_extract"] = tc
	router := llm.NewRouter(llmCfg, tasks, prices, a.db)

	validIssues := map[string]bool{}
	for _, c := range a.seeds.IssueCodes() {
		if !strings.HasPrefix(c, "politics.") {
			validIssues[c] = true
		}
	}
	schemaIssues := make([]string, 0, len(validIssues))
	for c := range validIssues {
		schemaIssues = append(schemaIssues, c)
	}
	return router, validIssues, extract.ExtractJSONSchema(schemaIssues), nil
}

func (a *app) cmdExtractRun(ctx context.Context, args []string) error {
	sourceFilter, _ := flagValue(args, "source")
	limit := 50
	if raw, ok := flagValue(args, "limit"); ok {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	useLocal := hasFlag(args, "local")
	ignoreWindow := hasFlag(args, "ignore-window")

	if !useLocal {
		tasks, err := llm.LoadTasks(a.cfg.LLM.TasksPath)
		if err != nil {
			return err
		}
		prices, err := llm.LoadPrices(a.cfg.LLM.PricesPath)
		if err != nil {
			return err
		}
		llmCfg := a.cfg.LLM
		llmCfg.Enabled = true
		router := llm.NewRouter(llmCfg, tasks, prices, a.db)

		docs, err := a.db.ListPendingTextDocuments(ctx, sourceFilter, limit)
		if err != nil {
			return err
		}
		if len(docs) == 0 {
			fmt.Println("extract run: no pending text_documents")
			return nil
		}
		var schemaIssues []string
		for _, c := range a.seeds.IssueCodes() {
			if !strings.HasPrefix(c, "politics.") {
				schemaIssues = append(schemaIssues, c)
			}
		}
		schema := extract.ExtractJSONSchema(schemaIssues)
		var items []llm.HostedItem
		for _, d := range docs {
			items = append(items, llm.HostedItem{
				CustomID:     fmt.Sprintf("doc-%d", d.ID),
				SystemPrompt: extract.SystemPromptExtract,
				UserPrompt:   formatDocPrompt(d),
				JSONSchema:   schema,
			})
		}
		cached, st, err := router.SubmitHostedBatch(ctx, "incident_extract", items)
		if err != nil {
			return err
		}
		fmt.Printf("hosted batch: %d cache hits", len(cached))
		if st != nil {
			fmt.Printf(", submitted batch %s (%s)\n", st.ID, st.Status)
		} else {
			fmt.Println(" (all cached)")
		}
		return nil
	}

	router, validIssues, schema, err := a.buildLocalExtractor(ignoreWindow)
	if err != nil {
		return err
	}
	started := time.Now()
	docsDone, stored, droppedQuotes, reviewFlagged := a.extractPendingLocal(ctx, router, validIssues, schema, sourceFilter, limit)
	fmt.Printf("extract run (local): %d docs in %s -> stored=%d dropped=%d high_sev_flagged=%d\n",
		docsDone, time.Since(started).Round(time.Millisecond), stored, droppedQuotes, reviewFlagged)
	return nil
}

func (a *app) extractPendingLocal(
	ctx context.Context,
	router *llm.Router,
	validIssues map[string]bool,
	schema map[string]any,
	sourceFilter string,
	limit int,
) (docsDone, stored, droppedQuotes, reviewFlagged int) {
	docs, err := a.db.ListPendingTextDocuments(ctx, sourceFilter, limit)
	if err != nil || len(docs) == 0 {
		return 0, 0, 0, 0
	}
	tc, _, err := router.TaskRoute("incident_extract")
	if err != nil {
		return 0, 0, 0, 0
	}
	httpClient := &http.Client{Timeout: 10 * time.Second}
	loaders := map[string]*sources.Loader{}
	getLoader := func(srcName string) (*sources.Loader, error) {
		if l, ok := loaders[srcName]; ok {
			return l, nil
		}
		sid, err := a.db.SourceIDByName(ctx, srcName)
		if err != nil {
			return nil, err
		}
		l := sources.NewLoader(a.db, a.scoring, sid, srcName, a.log)
		loaders[srcName] = l
		return l, nil
	}

	for _, doc := range docs {
		if ctx.Err() != nil {
			break
		}
		call, err := router.CallLocal(ctx, "incident_extract", extract.SystemPromptExtract, formatDocPrompt(doc), schema)
		if err != nil {
			a.log.Warn("local extraction failed", "doc_id", doc.ID, "err", err)
			_ = a.db.MarkTextDocumentStatus(ctx, doc.ID, db.DocFailed, &tc.PromptVersion)
			continue
		}
		callID := call.ID
		valid, rejected, err := extract.ValidateAndConvert(doc, call.Output, a.scoring, validIssues, &callID)
		if err != nil {
			a.log.Warn("extraction parse failed", "doc_id", doc.ID, "err", err)
			_ = a.db.MarkTextDocumentStatus(ctx, doc.ID, db.DocFailed, &tc.PromptVersion)
			continue
		}
		droppedQuotes += len(rejected)

		loader, err := getLoader(doc.Source)
		if err != nil {
			return docsDone, stored, droppedQuotes, reviewFlagged
		}
		for _, v := range valid {
			rec := v.Record
			// Spec v2 §A.4: Wikipedia cited-source verification + Wayback fallback on dead links.
			if doc.Source == "wikipedia" && len(v.CitedURLs) > 0 {
				verified, archived := verifyCitation(ctx, httpClient, v.CitedURLs[0], rec)
				rec.SourceVerified = &verified
				if archived != "" && len(rec.Evidence) > 0 {
					rec.Evidence[0].ArchivedURL = &archived
				}
			}
			if v.NeedsSecondPass {
				reviewFlagged++
			}
			tx, err := a.db.Pool.Begin(ctx)
			if err != nil {
				a.log.Warn("begin tx failed", "doc_id", doc.ID, "err", err)
				continue
			}
			if err := loader.Load(ctx, tx, rec); err != nil {
				_ = tx.Rollback(ctx)
				a.log.Warn("load extracted incident failed", "doc_id", doc.ID, "err", err)
				continue
			}
			if err := tx.Commit(ctx); err != nil {
				a.log.Warn("commit extracted incident failed", "doc_id", doc.ID, "err", err)
				continue
			}
			stored++
		}
		_ = a.db.MarkTextDocumentStatus(ctx, doc.ID, db.DocExtracted, &tc.PromptVersion)
		docsDone++
	}
	return docsDone, stored, droppedQuotes, reviewFlagged
}

func formatDocPrompt(d db.TextDocument) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Title: %s\n", d.Title)
	if d.SectionHeading != "" {
		fmt.Fprintf(&b, "Section: %s\n", d.SectionHeading)
	}
	fmt.Fprintf(&b, "URL: %s\n", d.URL)
	if d.PublishedOn != nil {
		fmt.Fprintf(&b, "Published: %s\n", d.PublishedOn.Format("2006-01-02"))
	}
	body := d.Body
	if len(body) > 12000 {
		body = body[:12000]
	}
	fmt.Fprintf(&b, "\nText:\n%s\n", body)
	if len(d.Refs) > 0 {
		b.WriteString("\nReferences:\n")
		for _, r := range d.Refs {
			fmt.Fprintf(&b, "[%d] %s\n", r.RefNum, r.URL)
		}
	}
	return b.String()
}

func verifyCitation(ctx context.Context, client *http.Client, citedURL string, rec sources.IncidentRecord) (verified bool, archivedURL string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, citedURL, nil)
	if err != nil {
		return false, ""
	}
	req.Header.Set("User-Agent", "corpoethics/2.0 (citation verification)")
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode >= 400 {
		if resp != nil {
			resp.Body.Close()
		}
		if arch, err := extract.WaybackLookup(ctx, client, citedURL); err == nil {
			return false, arch
		}
		return false, ""
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	plain := extract.StripHTML(string(raw))
	names := make([]string, 0, len(rec.Parties))
	for _, p := range rec.Parties {
		names = append(names, p.RawName)
	}
	return extract.VerifyCitedPage(plain, names, rec.AnnouncedOn, rec.Facts.PenaltyUSD, rec.Facts.AffectedCount), ""
}
