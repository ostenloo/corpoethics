package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources/dol"
	"github.com/ostenloo/corpoethics/internal/sources/registry"
)

func cmdSources(ctx context.Context, a *app, args []string) error {
	pos := positional(args)
	if len(pos) > 0 && pos[0] == "progress" {
		return cmdSourcesProgress(ctx, a)
	}

	fmt.Println("adapters in this build:")
	fmt.Printf("  ownership: %s\n", strings.Join(registry.OwnershipNames(), ", "))
	fmt.Printf("  incidents: %s\n", strings.Join(registry.IncidentNames(), ", "))

	if a.cfg.DatabaseURL == "" {
		return nil
	}
	d, err := db.Open(ctx, a.cfg.DatabaseURL)
	if err != nil {
		return nil // non-fatal when just inspecting build adapters without DB
	}
	defer d.Close()

	srcs, err := d.ListSources(ctx)
	if err != nil {
		return err
	}
	notes, _ := os.ReadFile("docs/source-notes.md")
	var staleManual []db.Source
	for _, s := range srcs {
		if s.Enabled && s.IsManual() && s.Stale {
			staleManual = append(staleManual, s)
		}
	}
	if len(staleManual) > 0 {
		fmt.Println("\nstale manual sources (re-export needed):")
		for _, s := range staleManual {
			age := "never imported"
			if s.NewestRawAt != nil {
				age = fmt.Sprintf("newest raw file %s (%s ago, max %s)",
					s.NewestRawAt.Format("2006-01-02"),
					time.Since(*s.NewestRawAt).Round(time.Hour),
					s.MaxStaleness)
			}
			fmt.Printf("  - %s: %s\n", s.Name, age)
			if steps := extractExportSteps(string(notes), s.Name); steps != "" {
				for _, line := range strings.Split(steps, "\n") {
					fmt.Printf("      %s\n", line)
				}
			}
		}
	}
	return nil
}

func cmdSourcesProgress(ctx context.Context, a *app) error {
	d, err := db.Open(ctx, a.cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer d.Close()

	walks, err := dol.ListWalkProgress(ctx, d)
	if err != nil {
		return err
	}
	if len(walks) == 0 {
		fmt.Println("no resumable walks recorded yet")
		return nil
	}
	fmt.Printf("%-24s %10s %10s %8s %12s  %s\n",
		"dataset", "offset", "est_total", "pct", "rows/day", "est_completion")
	now := time.Now().UTC()
	for _, w := range walks {
		pct := "-"
		if w.EstimatedTotal > 0 {
			pct = fmt.Sprintf("%.1f%%", 100*float64(w.Offset)/float64(w.EstimatedTotal))
		}
		rate := "-"
		eta := "-"
		if w.Offset == 0 {
			eta = "complete / idle"
		} else if w.RowsPerDay > 0 && w.EstimatedTotal > w.Offset {
			rate = fmt.Sprintf("%.0f", w.RowsPerDay)
			daysLeft := float64(w.EstimatedTotal-w.Offset) / w.RowsPerDay
			etaDate := now.Add(time.Duration(daysLeft * 24 * float64(time.Hour)))
			eta = fmt.Sprintf("%s (~%.1f days)", etaDate.Format("2006-01-02"), daysLeft)
		}
		fmt.Printf("%-24s %10d %10d %8s %12s  %s\n",
			w.Dataset, w.Offset, w.EstimatedTotal, pct, rate, eta)
	}
	return nil
}

// extractExportSteps finds the section in docs/source-notes.md for a manual source
// and returns a compact summary of its export instructions.
func extractExportSteps(markdown, sourceName string) string {
	if markdown == "" {
		return ""
	}
	lines := strings.Split(markdown, "\n")
	want := strings.ToLower(sourceName)
	alt := strings.ReplaceAll(want, "_", " ")
	inSection := false
	var out []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ") {
			if inSection {
				break
			}
			low := strings.ToLower(trimmed)
			if strings.Contains(low, want) || strings.Contains(low, alt) {
				inSection = true
			}
			continue
		}
		if !inSection {
			continue
		}
		if trimmed == "" {
			continue
		}
		low := strings.ToLower(trimmed)
		if strings.Contains(low, "export") || strings.Contains(low, "csv") ||
			strings.Contains(low, "download") || strings.Contains(low, "portal") ||
			strings.Contains(low, "_path") || strings.Contains(low, "_url") {
			out = append(out, trimmed)
			if len(out) >= 4 {
				break
			}
		}
	}
	return strings.Join(out, "\n")
}
