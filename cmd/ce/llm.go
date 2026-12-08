package main

import (
	"context"
	"fmt"
	"time"

	"github.com/ostenloo/corpoethics/internal/config"
)

// llmPausedKey is the flag `ce llm pause` and `ce llm resume` set. The worker reads
// it before taking an LLM job, so a running job finishes its current call and then
// stops (spec 5.8).
const llmPausedKey = "llm_paused"

// cmdLLM controls the phase-2 batch LLM queue.
//
// In v1 there is no LLM client to drive, so these subcommands manage the switch and
// report the window and budget the worker will honour once phase 2 lands. Nothing
// here links internal/llm.
func cmdLLM(ctx context.Context, a *app, args []string) error {
	sub := positional(args)
	if len(sub) == 0 {
		return fmt.Errorf("usage: ce llm pause|resume|status|estimate")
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
		fmt.Printf("queue:        %s\n", state)
		fmt.Printf("enabled:      %t\n", a.cfg.LLM.Enabled)
		fmt.Printf("model:        %s\n", orDash(a.cfg.LLM.Model))
		fmt.Printf("endpoint:     %s\n", orDash(a.cfg.LLM.BaseURL))
		fmt.Printf("concurrency:  %d\n", a.cfg.LLM.MaxConcurrency)
		fmt.Printf("window:       %s %s\n", a.cfg.LLM.Window, a.cfg.LLM.WindowTZ)
		if a.cfg.LLM.MaxTokensPerDay > 0 {
			fmt.Printf("daily budget: %d tokens\n", a.cfg.LLM.MaxTokensPerDay)
		} else {
			fmt.Println("daily budget: unlimited")
		}
		if !a.cfg.LLM.Enabled {
			fmt.Println("\nLLM extraction is phase 2 (spec 5.4, 5.8). v1 takes every incident " +
				"from a structured dataset, and the API never calls an LLM in any phase.")
		}
		if open, err := a.nextWindow(); err == nil {
			fmt.Printf("next window:  %s\n", open.Format(time.RFC1123))
		}
		return nil

	case "estimate":
		// `ce llm estimate <job>` prints expected tokens and hours before a large
		// run (5.8). Without a measured tokens-per-second there is nothing honest to
		// report, so it says so rather than inventing a number.
		job := "all"
		if len(sub) > 1 {
			job = sub[1]
		}
		fmt.Printf("job:          %s\n", job)
		fmt.Println("estimate:     unavailable in v1")
		fmt.Println("              No extraction has run, so there is no measured " +
			"tokens-per-second to extrapolate from. Phase 2 records throughput on " +
			"every llm_calls row and this command reads it back.")
		return nil

	default:
		return fmt.Errorf("unknown llm subcommand %q; want pause, resume, status or estimate", sub[0])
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
