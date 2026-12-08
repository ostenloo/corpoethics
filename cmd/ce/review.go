package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
)

// cmdReview is the terminal UI over the review queue (spec 5.3). It shows the
// candidates and takes a keypress to confirm, reject or skip. Every decision is
// stored and reused for the same raw name.
func cmdReview(ctx context.Context, a *app, args []string) error {
	if sub := positional(args); len(sub) > 0 && sub[0] == "aliases" {
		return reviewAliases(ctx, a, args)
	}

	var kind *string
	if k, ok := flagValue(args, "kind"); ok {
		kind = &k
	}

	counts, err := a.db.CountOpenReviewByKind(ctx)
	if err != nil {
		return err
	}
	if len(counts) == 0 {
		fmt.Println("the review queue is empty")
		return nil
	}
	fmt.Printf("open items: %s\n\n", sortedCounts(counts))

	in := bufio.NewScanner(os.Stdin)
	decided := 0

	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		items, err := a.db.ListOpenReview(ctx, kind, nil, 1)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			fmt.Printf("\nnothing left to review; decided %d item(s)\n", decided)
			return nil
		}
		item := items[0]

		done, err := a.reviewOne(ctx, in, item)
		if err != nil {
			return err
		}
		if !done {
			fmt.Printf("\nstopped; decided %d item(s)\n", decided)
			return nil
		}
		decided++
	}
}

// reviewOne shows one item and applies the decision. It returns false when the
// operator asks to quit.
func (a *app) reviewOne(ctx context.Context, in *bufio.Scanner, item db.ReviewItem) (bool, error) {
	fmt.Printf("── #%d  %s ──────────────────────────────\n", item.ID, item.Kind)

	switch item.Kind {
	case db.ReviewPartyMatch:
		return a.reviewPartyMatch(ctx, in, item)
	case db.ReviewOwnershipConflict, db.ReviewOwnershipCycle:
		return a.reviewOwnership(ctx, in, item)
	case db.ReviewDedupe:
		return a.reviewDedupe(ctx, in, item)
	default:
		fmt.Printf("subject: %s\n", prettyJSON(item.Subject))
		if len(item.Candidates) > 0 {
			fmt.Printf("candidates: %s\n", prettyJSON(item.Candidates))
		}
		return a.promptSkipOrResolve(ctx, in, item)
	}
}

// partySubject is what the resolver stores for a party-match item.
type partySubject struct {
	IncidentID uuid.UUID `json:"incident_id"`
	RawName    string    `json:"raw_name"`
	Norm       string    `json:"norm"`
	Role       string    `json:"role"`
	Country    string    `json:"country"`
	NAICS      string    `json:"naics"`
}

func (a *app) reviewPartyMatch(ctx context.Context, in *bufio.Scanner, item db.ReviewItem) (bool, error) {
	var subject partySubject
	if err := json.Unmarshal(item.Subject, &subject); err != nil {
		return true, a.db.DecideReview(ctx, item.ID, "skipped",
			map[string]string{"note": "unreadable subject"})
	}
	var candidates []db.Candidate
	if len(item.Candidates) > 0 {
		if err := json.Unmarshal(item.Candidates, &candidates); err != nil {
			a.log.Warn("unreadable candidates", "item", item.ID, "err", err)
		}
	}

	fmt.Printf("raw name: %s\n", subject.RawName)
	fmt.Printf("normalized: %s\n", subject.Norm)
	if subject.Country != "" || subject.NAICS != "" {
		fmt.Printf("record says: country=%s naics=%s\n", subject.Country, subject.NAICS)
	}
	if len(candidates) == 0 {
		fmt.Println("no candidates were stored")
	}
	for i, c := range candidates {
		country, industry := "-", "-"
		if c.Country != nil {
			country = *c.Country
		}
		if c.IndustryCode != nil {
			industry = *c.IndustryCode
		}
		fmt.Printf("  [%d] %-44s %-8s %-6s %-6s %.2f\n", i+1,
			truncate(c.Name, 44), c.Kind, country, industry, c.Score)
	}
	fmt.Print("confirm [1-9] · reject [r] · skip [s] · quit [q]: ")

	choice, ok := readLine(in)
	if !ok || choice == "q" {
		return false, nil
	}

	switch {
	case choice == "s" || choice == "":
		return true, a.db.DecideReview(ctx, item.ID, "skipped", map[string]string{"action": "skip"})
	case choice == "r":
		if err := a.db.SetPartyMatch(ctx, subject.IncidentID, subject.RawName, nil,
			db.MethodHuman, nil, db.MatchRejected); err != nil {
			return true, err
		}
		// The rejection is remembered, so this name is never queued again (5.3).
		if err := a.db.SavePartyDecision(ctx, normOf(subject), nil, true); err != nil {
			return true, err
		}
		return true, a.db.DecideReview(ctx, item.ID, "resolved", map[string]string{"action": "reject"})
	default:
		n, err := strconv.Atoi(choice)
		if err != nil || n < 1 || n > len(candidates) {
			fmt.Println("  (not a candidate number; skipping)")
			return true, a.db.DecideReview(ctx, item.ID, "skipped",
				map[string]string{"action": "skip", "note": "invalid input"})
		}
		chosen := candidates[n-1]
		one := 1.0
		if err := a.db.SetPartyMatch(ctx, subject.IncidentID, subject.RawName,
			&chosen.ID, db.MethodHuman, &one, db.MatchConfirmed); err != nil {
			return true, err
		}
		if err := a.db.SavePartyDecision(ctx, normOf(subject), &chosen.ID, false); err != nil {
			return true, err
		}
		fmt.Printf("  confirmed: %s\n", chosen.Name)
		return true, a.db.DecideReview(ctx, item.ID, "resolved",
			map[string]any{"action": "confirm", "entity_id": chosen.ID})
	}
}

func normOf(s partySubject) string {
	if s.Norm != "" {
		return s.Norm
	}
	return resolve.Normalize(s.RawName)
}

func (a *app) reviewOwnership(ctx context.Context, in *bufio.Scanner, item db.ReviewItem) (bool, error) {
	var subject struct {
		EntityID uuid.UUID `json:"entity_id"`
		Name     string    `json:"name"`
		Kind     string    `json:"kind"`
	}
	_ = json.Unmarshal(item.Subject, &subject)
	fmt.Printf("entity: %s (%s)\n", subject.Name, subject.Kind)
	fmt.Println("competing claims:")
	fmt.Println(prettyJSON(item.Candidates))
	fmt.Println("The consensus view already uses the highest-authority claim.")
	fmt.Println("Fix the underlying source if it is wrong; this item only records that you looked.")
	return a.promptSkipOrResolve(ctx, in, item)
}

func (a *app) reviewDedupe(ctx context.Context, in *bufio.Scanner, item db.ReviewItem) (bool, error) {
	var subject struct {
		A uuid.UUID `json:"incident_a"`
		B uuid.UUID `json:"incident_b"`
	}
	if err := json.Unmarshal(item.Subject, &subject); err != nil {
		return true, a.db.DecideReview(ctx, item.ID, "skipped",
			map[string]string{"note": "unreadable subject"})
	}
	// The queued item already carries both sides' penalties and dates, which is what
	// the decision turns on.
	fmt.Printf("  [1] %s\n  [2] %s\n", subject.A, subject.B)
	fmt.Printf("subject: %s\n", prettyJSON(item.Subject))
	fmt.Printf("details: %s\n", prettyJSON(item.Candidates))
	fmt.Print("merge 1<-2 [1] · merge 2<-1 [2] · keep both [k] · skip [s] · quit [q]: ")

	choice, ok := readLine(in)
	if !ok || choice == "q" {
		return false, nil
	}
	switch choice {
	case "1":
		if err := a.db.MergeIncidents(ctx, subject.A, subject.B); err != nil {
			return true, err
		}
		return true, a.db.DecideReview(ctx, item.ID, "resolved",
			map[string]any{"action": "merge", "survivor": subject.A})
	case "2":
		if err := a.db.MergeIncidents(ctx, subject.B, subject.A); err != nil {
			return true, err
		}
		return true, a.db.DecideReview(ctx, item.ID, "resolved",
			map[string]any{"action": "merge", "survivor": subject.B})
	case "k":
		return true, a.db.DecideReview(ctx, item.ID, "resolved",
			map[string]string{"action": "keep_both"})
	default:
		return true, a.db.DecideReview(ctx, item.ID, "skipped", map[string]string{"action": "skip"})
	}
}

func (a *app) promptSkipOrResolve(ctx context.Context, in *bufio.Scanner, item db.ReviewItem) (bool, error) {
	fmt.Print("mark reviewed [y] · skip [s] · quit [q]: ")
	choice, ok := readLine(in)
	if !ok || choice == "q" {
		return false, nil
	}
	if choice == "y" {
		return true, a.db.DecideReview(ctx, item.ID, "resolved", map[string]string{"action": "acknowledged"})
	}
	return true, a.db.DecideReview(ctx, item.ID, "skipped", map[string]string{"action": "skip"})
}

// reviewAliases lists the most-seen unresolved user inputs so they can be attached to
// an entity by hand, which adds an alias with alias_type 'manual' (spec 5.6).
func reviewAliases(ctx context.Context, a *app, args []string) error {
	limit := 25
	if raw, ok := flagValue(args, "limit"); ok {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	inputs, err := a.db.TopUnresolvedInputs(ctx, limit)
	if err != nil {
		return err
	}
	if len(inputs) == 0 {
		fmt.Println("no unresolved inputs")
		return nil
	}

	in := bufio.NewScanner(os.Stdin)
	wikidataID, err := a.db.SourceIDByName(ctx, "wikidata")
	if err != nil {
		return err
	}

	for _, u := range inputs {
		if err := ctx.Err(); err != nil {
			return nil
		}
		fmt.Printf("── %q  (seen %d times, last %s) ──\n", u.RawExample, u.SeenCount,
			u.LastSeen.Format("2006-01-02"))

		candidates, err := a.db.SearchEntities(ctx, u.Norm, nil, 9)
		if err != nil {
			return err
		}
		for i, c := range candidates {
			fmt.Printf("  [%d] %-50s %-8s %.2f\n", i+1, truncate(c.Name, 50), c.Kind, c.Score)
		}
		if len(candidates) == 0 {
			fmt.Println("  (nothing close in the graph)")
		}
		fmt.Print("attach [1-9] · drop [d] · skip [s] · quit [q]: ")

		choice, ok := readLine(in)
		if !ok || choice == "q" {
			return nil
		}
		switch {
		case choice == "d":
			if err := a.db.ResolveUnresolvedInput(ctx, u.Norm); err != nil {
				return err
			}
		case choice == "s" || choice == "":
			continue
		default:
			n, err := strconv.Atoi(choice)
			if err != nil || n < 1 || n > len(candidates) {
				fmt.Println("  (not a candidate number; skipping)")
				continue
			}
			chosen := candidates[n-1]
			// A manual alias is what makes this input resolve next time.
			if err := a.db.UpsertAlias(ctx, chosen.ID, u.RawExample, u.Norm,
				db.AliasManual, wikidataID); err != nil {
				return err
			}
			if err := a.db.ResolveUnresolvedInput(ctx, u.Norm); err != nil {
				return err
			}
			fmt.Printf("  attached %q to %s\n", u.RawExample, chosen.Name)
		}
	}
	return nil
}

func readLine(in *bufio.Scanner) (string, bool) {
	if !in.Scan() {
		return "", false
	}
	return strings.ToLower(strings.TrimSpace(in.Text())), true
}

func prettyJSON(raw []byte) string {
	if len(raw) == 0 {
		return "(none)"
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	out, err := json.MarshalIndent(v, "  ", "  ")
	if err != nil {
		return string(raw)
	}
	return "  " + string(out)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
