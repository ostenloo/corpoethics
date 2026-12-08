package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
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
func cmdExtract(ctx context.Context, a *app, args []string) error {
	pos := positional(args)
	if len(pos) == 0 {
		return fmt.Errorf("usage: ce extract fetch <agency_pr|wikipedia> | ce extract run [--source S] [--limit N] [--local]")
	}
	switch pos[0] {
	case "fetch":
		if len(pos) < 2 {
			return fmt.Errorf("usage: ce extract fetch <agency_pr|wikipedia> [--limit N] [--pages Title1,Title2]")
		}
		return a.cmdExtractFetch(ctx, pos[1], args[2:])
	case "run":
		return a.cmdExtractRun(ctx, args[1:])
	default:
		return fmt.Errorf("unknown extract subcommand %q (want fetch or run)", pos[0])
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
			// Select top companies by revenue (spec v2 §A.3).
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
	if ignoreWindow {
		llmCfg.Window = "00:00-23:59"
	}
	if useLocal {
		// Override incident_extract to local profile for this CLI run (e.g. qwen3.8-27b).
		tc := tasks.Tasks["incident_extract"]
		tc.Profile = db.LLMProfileLocal
		tasks.Tasks["incident_extract"] = tc
	}
	router := llm.NewRouter(llmCfg, tasks, prices, a.db)

	docs, err := a.db.ListPendingTextDocuments(ctx, sourceFilter, limit)
	if err != nil {
		return err
	}
	if len(docs) == 0 {
		fmt.Println("extract run: no pending text_documents")
		return nil
	}

	validIssues := map[string]bool{}
	issueCodes := a.seeds.IssueCodes()
	for _, c := range issueCodes {
		if !strings.HasPrefix(c, "politics.") {
			validIssues[c] = true
		}
	}
	schemaIssues := make([]string, 0, len(validIssues))
	for c := range validIssues {
		schemaIssues = append(schemaIssues, c)
	}
	schema := extract.ExtractJSONSchema(schemaIssues)

	if !useLocal {
		// Hosted path: batch-only submission (strictly blocked when cap == $0).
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

	// Local path: run sequentially against local vLLM, verify every quote, check Wikipedia citations, load.
	tc, _, err := router.TaskRoute("incident_extract")
	if err != nil {
		return err
	}
	httpClient := &http.Client{Timeout: 15 * time.Second}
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

	started := time.Now()
	var docsDone, stored, droppedQuotes, reviewFlagged int
	for _, doc := range docs {
		if ctx.Err() != nil {
			break
		}
		call, err := router.CallLocal(ctx, "incident_extract", extract.SystemPromptExtract, formatDocPrompt(doc), schema)
		if err != nil {
			a.log.Warn("local extraction failed", "doc_id", doc.ID, "err", err)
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
			return err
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
	fmt.Printf("extract run (local): %d docs in %s -> stored=%d dropped=%d high_sev_flagged=%d\n",
		docsDone, time.Since(started).Round(time.Millisecond), stored, droppedQuotes, reviewFlagged)
	return nil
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
