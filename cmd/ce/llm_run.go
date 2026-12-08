package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/extract"
	"github.com/ostenloo/corpoethics/internal/llm"
	"github.com/ostenloo/corpoethics/internal/resolve"
)

// cmdLLMRun executes one local LLM cleanup task against the live DB using the
// configured local OpenAI-compatible server (e.g. qwen3.8-27b on fedora).
//
// Usage: ce llm run <party_tiebreak|dedupe_same_event|ex21_fallback|alias_map> [--limit N] [--ignore-window]
func (a *app) cmdLLMRun(ctx context.Context, args []string) error {
	pos := positional(args)
	if len(pos) == 0 {
		return fmt.Errorf("usage: ce llm run <party_tiebreak|dedupe_same_event|ex21_fallback|alias_map> [--limit N] [--ignore-window]")
	}
	task := pos[0]
	limit := 100
	if raw, ok := flagValue(args, "limit"); ok {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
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
	llmCfg.Enabled = true // explicit operator CLI invocation
	if ignoreWindow {
		llmCfg.Window = "00:00-23:59"
	}
	router := llm.NewRouter(llmCfg, tasks, prices, a.db)

	switch task {
	case "party_tiebreak":
		return a.runPartyTiebreak(ctx, router, limit)
	case "dedupe_same_event":
		return a.runDedupeSameEvent(ctx, router, limit)
	case "ex21_fallback":
		path, _ := flagValue(args, "file")
		if path == "" {
			path = "docs/ex21-unparsed.csv"
		}
		return a.runEX21Fallback(ctx, router, path, limit)
	case "alias_map":
		return a.runAliasMap(ctx, router, limit)
	default:
		return fmt.Errorf("unknown local llm task %q (want party_tiebreak, dedupe_same_event, ex21_fallback, alias_map)", task)
	}
}

func (a *app) runPartyTiebreak(ctx context.Context, router *llm.Router, limit int) error {
	kind := db.ReviewPartyMatch
	items, err := a.db.ListOpenReview(ctx, &kind, nil, limit)
	if err != nil {
		return err
	}
	started := time.Now()
	var confirmed, skipped, errorsCount int
	// Remember decisions per normalized raw name within the same batch so identical
	// party strings only incur one LLM call.
	type normDec struct {
		id  *uuid.UUID
		set bool
	}
	memo := map[string]normDec{}

	for _, item := range items {
		if ctx.Err() != nil {
			break
		}
		var subject partySubject
		if err := json.Unmarshal(item.Subject, &subject); err != nil {
			skipped++
			continue
		}
		var dbCands []db.Candidate
		if err := json.Unmarshal(item.Candidates, &dbCands); err != nil || len(dbCands) == 0 {
			skipped++
			continue
		}

		norm := normOf(subject)
		var picked *uuid.UUID
		if prev, ok := memo[norm]; ok && prev.set {
			picked = prev.id
		} else {
			cands := make([]extract.CandidateEntity, 0, len(dbCands))
			scoreByID := map[uuid.UUID]float64{}
			for _, c := range dbCands {
				country := ""
				if c.Country != nil {
					country = *c.Country
				}
				cands = append(cands, extract.CandidateEntity{
					ID: c.ID, Name: c.Name, Country: country, Score: c.Score,
				})
				scoreByID[c.ID] = c.Score
			}
			id, err := extract.PartyTiebreak(ctx, router, subject.RawName, "", subject.Country, cands)
			if err != nil {
				a.log.Warn("party_tiebreak failed", "item", item.ID, "raw", subject.RawName, "err", err)
				errorsCount++
				continue
			}
			// Guard against weak trigram false positives (spec v2 §A.1: checked against trigram score).
			if id != nil && scoreByID[*id] < 0.60 {
				id = nil
			}
			picked = id
			memo[norm] = normDec{id: picked, set: true}
		}

		if picked != nil {
			sc := 0.85
			if err := a.db.SetPartyMatch(ctx, subject.IncidentID, subject.RawName,
				picked, db.MethodLLM, &sc, db.MatchAuto); err != nil {
				errorsCount++
				continue
			}
			_ = a.db.SavePartyDecision(ctx, norm, picked, false)
			_ = a.db.DecideReview(ctx, item.ID, "resolved", map[string]any{
				"action": "llm_confirm", "entity_id": *picked, "model": router.Cfg.LocalModel,
			})
			confirmed++
		} else {
			// Leave unmatched/uncertain items skipped rather than fabricating a match.
			_ = a.db.DecideReview(ctx, item.ID, "skipped", map[string]any{
				"action": "llm_no_match", "model": router.Cfg.LocalModel,
			})
			skipped++
		}
	}
	fmt.Printf("party_tiebreak: processed %d items (%d unique) in %s -> confirmed=%d skipped=%d errors=%d\n",
		len(items), len(memo), time.Since(started).Round(time.Millisecond), confirmed, skipped, errorsCount)
	return nil
}

func (a *app) runDedupeSameEvent(ctx context.Context, router *llm.Router, limit int) error {
	kind := db.ReviewDedupe
	items, err := a.db.ListOpenReview(ctx, &kind, nil, limit)
	if err != nil {
		return err
	}
	started := time.Now()
	var merged, kept, errorsCount int

	loadBrief := func(id uuid.UUID) (string, error) {
		var title, summary, status string
		var announced time.Time
		var agency *string
		var penalty *float64
		err := a.db.Pool.QueryRow(ctx,
			`SELECT title, summary, status::text, announced_on, agency, penalty_usd FROM incidents WHERE id = $1`, id,
		).Scan(&title, &summary, &status, &announced, &agency, &penalty)
		if err != nil {
			return "", err
		}
		ag := ""
		if agency != nil {
			ag = *agency
		}
		pen := "none"
		if penalty != nil {
			pen = fmt.Sprintf("$%.0f", *penalty)
		}
		return fmt.Sprintf("Date: %s | Agency: %s | Status: %s | Penalty: %s | Title: %s | Summary: %s",
			announced.Format("2006-01-02"), ag, status, pen, title, summary), nil
	}

	for _, item := range items {
		if ctx.Err() != nil {
			break
		}
		var subject struct {
			A uuid.UUID `json:"incident_a"`
			B uuid.UUID `json:"incident_b"`
		}
		if err := json.Unmarshal(item.Subject, &subject); err != nil {
			errorsCount++
			continue
		}
		sumA, errA := loadBrief(subject.A)
		sumB, errB := loadBrief(subject.B)
		if errA != nil || errB != nil {
			errorsCount++
			continue
		}
		same, err := extract.DedupeSameEvent(ctx, router, sumA, sumB)
		if err != nil {
			a.log.Warn("dedupe_same_event failed", "item", item.ID, "err", err)
			errorsCount++
			continue
		}
		if same {
			if err := a.db.MergeIncidents(ctx, subject.A, subject.B); err != nil {
				errorsCount++
				continue
			}
			_ = a.db.DecideReview(ctx, item.ID, "resolved", map[string]any{
				"action": "llm_merge", "survivor": subject.A, "model": router.Cfg.LocalModel,
			})
			merged++
		} else {
			_ = a.db.DecideReview(ctx, item.ID, "resolved", map[string]any{
				"action": "llm_keep_both", "model": router.Cfg.LocalModel,
			})
			kept++
		}
	}
	fmt.Printf("dedupe_same_event: processed %d items in %s -> merged=%d kept_both=%d errors=%d\n",
		len(items), time.Since(started).Round(time.Millisecond), merged, kept, errorsCount)
	return nil
}

func (a *app) runEX21Fallback(ctx context.Context, router *llm.Router, csvPath string, limit int) error {
	fh, err := os.Open(csvPath)
	if err != nil {
		return fmt.Errorf("open %s: %w", csvPath, err)
	}
	defer fh.Close()
	r := csv.NewReader(fh)
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return err
	}
	if len(rows) <= 1 {
		fmt.Println("ex21_fallback: no unparsed exhibits found")
		return nil
	}
	processed, totalSubs := 0, 0
	for _, row := range rows[1:] {
		if processed >= limit || ctx.Err() != nil {
			break
		}
		if len(row) < 3 {
			continue
		}
		cik, name, path := strings.TrimSpace(row[0]), strings.TrimSpace(row[1]), strings.TrimSpace(row[2])
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		plain := extract.StripHTML(string(raw))
		if len(plain) > 24000 {
			plain = plain[:24000]
		}
		subs, err := extract.EX21Fallback(ctx, router, plain)
		if err != nil {
			a.log.Warn("ex21_fallback failed", "cik", cik, "name", name, "err", err)
			continue
		}
		processed++
		totalSubs += len(subs)
		fmt.Printf("  CIK %s (%s): %d verified subsidiaries\n", cik, name, len(subs))
	}
	fmt.Printf("ex21_fallback: processed %d exhibits -> %d verbatim-verified subsidiaries\n", processed, totalSubs)
	return nil
}

func (a *app) runAliasMap(ctx context.Context, router *llm.Router, limit int) error {
	inputs, err := a.db.TopUnresolvedInputs(ctx, limit)
	if err != nil {
		return err
	}
	wikidataID, err := a.db.SourceIDByName(ctx, "wikidata")
	if err != nil {
		return err
	}
	var mapped, skipped int
	for _, u := range inputs {
		if ctx.Err() != nil {
			break
		}
		norm := resolve.Normalize(u.RawExample)
		dbCands, err := a.db.FuzzyAliasCandidates(ctx, norm, 0.3, 5)
		if err != nil || len(dbCands) == 0 {
			skipped++
			continue
		}
		cands := make([]extract.CandidateEntity, 0, len(dbCands))
		for _, c := range dbCands {
			cands = append(cands, extract.CandidateEntity{ID: c.ID, Name: c.Name, Score: c.Score})
		}
		id, err := extract.AliasMap(ctx, router, u.RawExample, cands)
		if err != nil || id == nil {
			skipped++
			continue
		}
		if err := a.db.UpsertAlias(ctx, *id, u.RawExample, norm, db.AliasManual, wikidataID); err != nil {
			skipped++
			continue
		}
		_ = a.db.ResolveUnresolvedInput(ctx, u.Norm)
		mapped++
	}
	fmt.Printf("alias_map: processed %d unresolved inputs -> mapped=%d skipped=%d\n", len(inputs), mapped, skipped)
	return nil
}
