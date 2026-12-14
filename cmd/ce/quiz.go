package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/quiz"
)

func cmdQuiz(ctx context.Context, a *app, args []string) error {
	pos := positional(args)
	if len(pos) == 0 {
		return fmt.Errorf("usage: ce quiz gate [--dry-run] | ce quiz cases check | ce quiz cases suggest --issue <code> [--limit 20]")
	}
	switch pos[0] {
	case "gate":
		return cmdQuizGate(ctx, a, args)
	case "cases":
		if len(pos) < 2 {
			return fmt.Errorf("usage: ce quiz cases check | ce quiz cases suggest --issue <code> [--limit 20]")
		}
		switch pos[1] {
		case "check":
			return cmdQuizCasesCheck(ctx, a)
		case "suggest":
			return cmdQuizCasesSuggest(ctx, a, args)
		default:
			return fmt.Errorf("unknown quiz cases subcommand %q", pos[1])
		}
	default:
		return fmt.Errorf("unknown quiz subcommand %q", pos[0])
	}
}

func cmdQuizGate(ctx context.Context, a *app, args []string) error {
	dryRun := hasFlag(args, "dry-run")
	qcfg, err := quiz.LoadConfig("config/quiz.yaml")
	if err != nil {
		return err
	}
	decisions, err := quiz.RunGate(ctx, a.db, a.seeds, qcfg, dryRun)
	if err != nil {
		return err
	}
	fmt.Printf("%-32s %5s %4s %7s %6s %8s %5s  %s\n",
		"issue", "avail", "rank", "with_any", "scores", "conflict", "cases", "reason")
	availCount := 0
	for _, d := range decisions {
		if d.Available {
			availCount++
		}
		fmt.Printf("%-32s %5v %4d %7d %6d %7.1f%% %5d  %s\n",
			d.IssueCode, d.Available, d.Rank, d.WithAny, d.DistinctScores,
			d.ConflictingShare*100, d.ActiveCases, d.Reason)
	}
	if dryRun {
		fmt.Printf("\ndry-run: %d of %d issues would be available (not written)\n", availCount, len(decisions))
	} else {
		fmt.Printf("\nwrote quiz_issue_availability: %d of %d issues available\n", availCount, len(decisions))
	}
	return nil
}

func cmdQuizCasesCheck(ctx context.Context, a *app) error {
	checks, err := quiz.CheckCases(ctx, a.db, a.seeds.QuizCases, time.Now().UTC())
	if err != nil {
		return err
	}
	if len(checks) == 0 {
		fmt.Println("seed/quiz_cases.yaml has 0 cases")
		return nil
	}
	active, inactive := 0, 0
	for _, ch := range checks {
		if ch.Active {
			active++
			fmt.Printf("ACTIVE   %-28s %-28s (%s)\n", ch.Case.ID, ch.Case.IssueCode, ch.Case.CompanyEntitySlug)
		} else {
			inactive++
			fmt.Printf("INACTIVE %-28s %-28s reason: %s\n", ch.Case.ID, ch.Case.IssueCode, ch.Reason)
		}
	}
	fmt.Printf("\nchecked %d cases: %d active, %d inactive\n", len(checks), active, inactive)
	return nil
}

func cmdQuizCasesSuggest(ctx context.Context, a *app, args []string) error {
	issueCode, ok := flagValue(args, "issue")
	if !ok || strings.TrimSpace(issueCode) == "" {
		return fmt.Errorf("usage: ce quiz cases suggest --issue <code> [--limit 20]")
	}
	limit := 20
	if raw, ok := flagValue(args, "limit"); ok {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}

	inc, err := a.db.SuggestIncidentCases(ctx, issueCode, limit)
	if err != nil {
		return err
	}
	fmt.Printf("=== Incident candidates for %s (%d) ===\n", issueCode, len(inc))
	for _, c := range inc {
		pen := ""
		if c.PenaltyUSD != nil && *c.PenaltyUSD > 0 {
			pen = fmt.Sprintf(" penalty=$%.0f", *c.PenaltyUSD)
		}
		fmt.Printf("- [%s] %s (%s) reach=%d sev=%d status=%s date=%s%s\n",
			c.SourceName, c.ParentName, c.ParentSlug, c.ReachCount, c.Severity,
			c.Status, c.AnnouncedOn.Format("2006-01-02"), pen)
		fmt.Printf("    record_id: %s\n", c.SourceRecordID)
		fmt.Printf("    title:     %s\n", c.Title)
		fmt.Printf("    path:      %s\n", strings.Join(c.ChainNames, " -> "))
		fmt.Printf("    url:       %s\n", c.SourceURL)
	}

	met, err := a.db.SuggestMetricCases(ctx, issueCode, limit)
	if err != nil {
		return err
	}
	if len(met) > 0 {
		fmt.Printf("\n=== Metric candidates for %s (%d) ===\n", issueCode, len(met))
		for _, m := range met {
			fmt.Printf("- [%s] %s (%s) reach=%d metric=%s value=%.4g %s year=%d\n",
				m.SourceName, m.ParentName, m.ParentSlug, m.ReachCount, m.Metric, m.Value, m.Unit, m.Year)
			fmt.Printf("    record_id: %s\n", m.SourceRecordID)
			fmt.Printf("    path:      %s\n", strings.Join(m.ChainNames, " -> "))
			fmt.Printf("    url:       %s\n", m.SourceURL)
		}
	}
	return nil
}
