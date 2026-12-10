package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/extract"
)

// cmdReclassify re-runs the deterministic issue checks (extract.ReconcileIssues) over
// model-extracted incidents already in the database. It prints every change; with
// --apply it writes them and rescores the entities involved and their ancestors.
func cmdReclassify(ctx context.Context, a *app, args []string) error {
	apply := hasFlag(args, "apply")
	rows, err := a.db.LLMIncidentsWithIssues(ctx)
	if err != nil {
		return err
	}
	var changed []uuid.UUID
	for _, r := range rows {
		next := extract.ReconcileIssues(r.Title, r.Summary, r.Issues)
		if slices.Equal(sorted(next), sorted(r.Issues)) {
			continue
		}
		fmt.Printf("%s  %-70.70s  %v -> %v\n", r.ID, r.Title, r.Issues, next)
		changed = append(changed, r.ID)
		if apply {
			if err := a.db.SetIncidentIssues(ctx, r.ID, next); err != nil {
				return fmt.Errorf("incident %s: %w", r.ID, err)
			}
		}
	}
	fmt.Printf("%d of %d model-extracted incidents need different issues\n", len(changed), len(rows))
	if !apply || len(changed) == 0 {
		if !apply && len(changed) > 0 {
			fmt.Println("dry run: pass --apply to write these changes and rescore")
		}
		return nil
	}
	entities, err := a.db.EntitiesForIncidents(ctx, changed)
	if err != nil {
		return err
	}
	ancestors, err := a.db.AncestorsOfMany(ctx, entities)
	if err != nil {
		return err
	}
	ids := entities
	for _, id := range ancestors {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	n, err := a.scoreRunner().Rescore(ctx, ids)
	if err != nil {
		return err
	}
	fmt.Printf("rescored %d entities\n", n)
	return nil
}

func sorted(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return c
}
