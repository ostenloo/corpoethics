package main

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/llm"
)

// llmPausedKey is the flag `ce llm pause` and `ce llm resume` set. The worker reads
// it before taking an LLM job, so a running job finishes its current call and then
// stops (spec 5.8).
const llmPausedKey = "llm_paused"

// cmdLLM controls the hybrid batch LLM pipeline (spec v2 §A.1, §A.2).
// Note: cmd/ce may link internal/llm; cmd/api NEVER does (cmd/api/no_llm_test.go).
func cmdLLM(ctx context.Context, a *app, args []string) error {
	sub := positional(args)
	if len(sub) == 0 {
		return fmt.Errorf("usage: ce llm pause|resume|status|estimate|run <task> [--limit N]")
	}

	switch sub[0] {
	case "pause":
		if err := a.db.SetSetting(ctx, llmPausedKey, true); err != nil {
			return err
		}
		fmt.Println("LLM queue paused; running jobs will finish their current call and stop")
		return nil

	case "resume":
		if err := a.db.SetSetting(ctx, llmPausedKey, false); err != nil {
			return err
		}
		fmt.Println("LLM queue resumed")
		return nil

	case "status":
		var paused bool
		found, err := a.db.GetSetting(ctx, llmPausedKey, &paused)
		if err != nil {
			return err
		}
		state := "running"
		if paused {
			state = "paused"
		}
		if !found {
			state = "running (no flag set)"
		}
		hostedSpend, _ := a.db.HostedSpendMonth(ctx)
		localTokens, _ := a.db.LocalTokensToday(ctx)
		pendingDocs, _ := a.db.PendingTextDocumentCount(ctx)

		fmt.Printf("queue:          %s\n", state)
		fmt.Printf("enabled:        %t\n", a.cfg.LLM.Enabled)
		fmt.Printf("pending docs:   %d\n", pendingDocs)
		fmt.Printf("hosted model:   %s (endpoint: %s)\n", orDash(a.cfg.LLM.HostedModel), orDash(a.cfg.LLM.HostedBaseURL))
		fmt.Printf("hosted spend:   $%.4f / $%.2f this month (batch-only)\n", hostedSpend, a.cfg.LLM.HostedMaxUSDPerMonth)
		fmt.Printf("local model:    %s (endpoint: %s)\n", orDash(a.cfg.LLM.LocalModel), orDash(a.cfg.LLM.LocalBaseURL))
		fmt.Printf("local window:   %s %s (concurrency %d)\n", a.cfg.LLM.Window, a.cfg.LLM.WindowTZ, a.cfg.LLM.MaxConcurrency)
		if a.cfg.LLM.MaxTokensPerDay > 0 {
			fmt.Printf("local today:    %d / %d tokens\n", localTokens, a.cfg.LLM.MaxTokensPerDay)
		} else {
			fmt.Printf("local today:    %d tokens (daily budget: unlimited)\n", localTokens)
		}
		if open, err := a.nextWindow(); err == nil {
			fmt.Printf("next window:    %s\n", open.Format(time.RFC1123))
		}
		return nil

	case "estimate":
		task := "incident_extract"
		if len(sub) > 1 {
			task = sub[1]
		}
		limit := 500
		if raw, ok := flagValue(args, "limit"); ok {
			if n, err := strconv.Atoi(raw); err == nil && n > 0 {
				limit = n
			}
		}
		tasks, err := llm.LoadTasks(a.cfg.LLM.TasksPath)
		if err != nil {
			return err
		}
		prices, err := llm.LoadPrices(a.cfg.LLM.PricesPath)
		if err != nil {
			return err
		}
		router := llm.NewRouter(a.cfg.LLM, tasks, prices, a.db)

		docs, err := a.db.ListPendingTextDocuments(ctx, "", limit)
		if err != nil {
			return err
		}
		inputs := make([]string, 0, len(docs))
		for _, d := range docs {
			inputs = append(inputs, d.Title+"\n"+d.Body)
		}
		est, err := router.Estimate(ctx, task, inputs, 0)
		if err != nil {
			return err
		}
		fmt.Printf("task:            %s (%s)\n", est.Task, est.Profile)
		fmt.Printf("model:           %s (prompt %s)\n", orDash(est.Model), est.PromptVersion)
		fmt.Printf("pending items:   %d (limit %d)\n", est.ItemCount, limit)
		fmt.Printf("input tokens:    %d\n", est.InputTokens)
		fmt.Printf("expected output: %d\n", est.ExpectedOutputTokens)
		if est.Profile == "hosted" {
			fmt.Printf("estimated cost:  $%.4f (batch API)\n", est.EstimatedUSD)
			fmt.Printf("month spend/cap: $%.4f / $%.2f (within cap: %t)\n",
				est.CurrentMonthSpendUSD, est.MonthlyCapUSD, est.WithinCap)
			if !est.WithinCap {
				fmt.Println("note:            blocked by LLM_HOSTED_MAX_USD_PER_MONTH; raise the cap before running with --yes")
			}
		} else {
			if est.EstimatedHours != nil {
				fmt.Printf("estimated time:  %.2f hours\n", *est.EstimatedHours)
			} else {
				fmt.Println("estimated time:  unknown (no local tokens/sec benchmark recorded yet)")
			}
		}
		return nil

	case "run":
		return a.cmdLLMRun(ctx, args[1:])

	default:
		return fmt.Errorf("unknown llm subcommand %q; want pause, resume, status, estimate or run", sub[0])
	}
}

// nextWindow reports when the configured LLM window next opens, in its own timezone.
func (a *app) nextWindow() (time.Time, error) {
	start, _, err := config.ParseWindow(a.cfg.LLM.Window)
	if err != nil {
		return time.Time{}, err
	}
	loc, err := time.LoadLocation(a.cfg.LLM.WindowTZ)
	if err != nil {
		loc = time.UTC
	}
	now := time.Now().In(loc)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	open := midnight.Add(start)
	if !open.After(now) {
		open = open.AddDate(0, 0, 1)
	}
	return open, nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
