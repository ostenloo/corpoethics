package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
)

func cmdCoverageConsumer(ctx context.Context, a *app, args []string) error {
	if !hasFlag(args, "no-refresh") {
		if err := a.db.RefreshConsumerParents(ctx); err != nil {
			return err
		}
	}
	rep, err := a.db.ConsumerCoverageReport(ctx)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	table := formatConsumerCoverageTable(rep)
	fmt.Print(table)

	outPath, ok := flagValue(args, "out")
	if !ok {
		outPath = filepath.Join("docs", fmt.Sprintf("coverage-consumer-%s.md", now.Format("2006-01-02")))
	}
	md := formatConsumerCoverageMarkdown(rep, now)
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(outPath, []byte(md), 0o644); err != nil {
		return err
	}
	fmt.Printf("\nwrote %s\n", outPath)
	return nil
}

func formatIQR(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.1f", *v)
}

func formatConsumerCoverageTable(rep *db.ConsumerCoverage) string {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "consumer-reachable ultimate parents: %d (total reach: %d)\n\n", rep.Parents, rep.TotalReach)
	fmt.Fprintf(&buf, "%-32s %7s %8s %7s %8s %6s %6s %8s %8s  %s\n",
		"issue", "parents", "inc_10y", "metric", "with_any", "scores", "iqr", "wt_any", "conflict", "sources")
	for _, r := range rep.Issues {
		fmt.Fprintf(&buf, "%-32s %7d %8d %7d %8d %6d %6s %7.1f%% %8d  %s\n",
			r.IssueCode, r.Parents, r.WithIncident10y, r.WithMetric, r.WithAny,
			r.DistinctScores, formatIQR(r.ScoreIQR), r.WeightedWithAny*100,
			r.ConflictingChainRecords, db.FormatConsumerSources(r.Sources))
	}
	fmt.Fprintf(&buf, "\npolitics (PAC positions): 0 axes = %d, 1 axis = %d, 2 axes = %d\n",
		rep.Politics.PACAxes0, rep.Politics.PACAxes1, rep.Politics.PACAxes2)
	if rep.Politics.EmployeeAxes1 > 0 || rep.Politics.EmployeeAxes2 > 0 {
		fmt.Fprintf(&buf, "politics (employee positions): 0 axes = %d, 1 axis = %d, 2 axes = %d\n",
			rep.Politics.EmployeeAxes0, rep.Politics.EmployeeAxes1, rep.Politics.EmployeeAxes2)
	}
	return buf.String()
}

func formatConsumerCoverageMarkdown(rep *db.ConsumerCoverage, date time.Time) string {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "# Consumer coverage report (%s)\n\n", date.Format("2006-01-02"))
	fmt.Fprintf(&buf, "Consumer-reachable ultimate parents: **%d** (total reach: **%d**).\n\n", rep.Parents, rep.TotalReach)
	fmt.Fprintf(&buf, "| issue | parents | with_incident_10y | with_metric | with_any | distinct_scores | score_iqr | weighted_with_any | conflicting_chain_records | sources |\n")
	fmt.Fprintf(&buf, "| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | --- |\n")
	for _, r := range rep.Issues {
		fmt.Fprintf(&buf, "| `%s` | %d | %d | %d | %d | %d | %s | %.1f%% | %d | %s |\n",
			r.IssueCode, r.Parents, r.WithIncident10y, r.WithMetric, r.WithAny,
			r.DistinctScores, formatIQR(r.ScoreIQR), r.WeightedWithAny*100,
			r.ConflictingChainRecords, db.FormatConsumerSources(r.Sources))
	}
	fmt.Fprintf(&buf, "\n## Politics\n\n")
	fmt.Fprintf(&buf, "- PAC positions: 0 axes = %d, 1 axis = %d, 2 axes = %d\n",
		rep.Politics.PACAxes0, rep.Politics.PACAxes1, rep.Politics.PACAxes2)
	if rep.Politics.EmployeeAxes1 > 0 || rep.Politics.EmployeeAxes2 > 0 {
		fmt.Fprintf(&buf, "- Employee-giving positions: 0 axes = %d, 1 axis = %d, 2 axes = %d\n",
			rep.Politics.EmployeeAxes0, rep.Politics.EmployeeAxes1, rep.Politics.EmployeeAxes2)
	}
	return buf.String()
}
