package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/sources/rollcall"
)

// cmdPolitics provides operator controls for spec v3 political positions and
// statement-to-roll-call review (`ce politics review|positions`).
func cmdPolitics(ctx context.Context, a *app, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: ce politics review | positions")
	}
	switch args[0] {
	case "review":
		return a.politicsReview(ctx)
	case "positions":
		return a.politicsPositions(ctx)
	default:
		return fmt.Errorf("unknown politics subcommand %q (want review or positions)", args[0])
	}
}

func (a *app) politicsReview(ctx context.Context) error {
	fmt.Printf("%-16s %-8s %4s %-6s %-28s %s\n", "ID", "AXIS", "DIR", "LEAN", "ROLL CALLS", "STATEMENT")
	fmt.Println(strings.Repeat("-", 110))
	for _, st := range a.seeds.QuizPolitics.Statements {
		var votes []string
		for _, v := range st.Votes {
			votes = append(votes, fmt.Sprintf("%d-%s-%d(%s)", v.Congress, v.Chamber[:1], v.Roll, v.YeaMeans[:1]))
		}
		dir := "+1"
		if st.AgreeDirection < 0 {
			dir = "-1"
		}
		fmt.Printf("%-16s %-8s %4s %-6s %-28s %s\n",
			st.ID, st.Axis, dir, st.Lean, strings.Join(votes, ","), st.Text)
	}
	return nil
}

func (a *app) politicsPositions(ctx context.Context) error {
	now := time.Now()
	cur := now.Year()
	if cur%2 != 0 {
		cur++
	}
	maxSD := rollcall.DefaultMaxSDFromEnv()
	var (
		rep rollcall.ThresholdReport
		err error
	)
	if len(a.seeds.QuizBills) > 0 {
		rep, err = rollcall.ComputeCompanyPositionsFromBills(ctx, a.db, a.seeds.QuizBills, cur-2, cur, maxSD, a.log)
	} else {
		rep, err = rollcall.ComputeCompanyPositions(ctx, a.db, a.seeds.QuizPolitics.Statements, cur-2, cur, maxSD, a.log)
	}
	if err != nil {
		return err
	}
	fmt.Printf("stored=%d  pass_sd10=%d  pass_sd15=%d  pass_sd20=%d  too_few_recipients=%d  (max_sd=%.1f)\n",
		rep.Stored, rep.PassSD10, rep.PassSD15, rep.PassSD20, rep.TooFewRecip, maxSD)
	return nil
}

// cmdFeatured rebuilds the cached GET /v1/featured_chains list (spec v3 Home).
func cmdFeatured(ctx context.Context, a *app, args []string) error {
	chains, err := rollcall.RebuildFeaturedChains(ctx, a.db, a.scoring.Rollup.MaxDepth, 10, "")
	if err != nil {
		return err
	}
	fmt.Printf("rebuilt %d featured ownership chains\n", len(chains))
	for i, c := range chains {
		var names []string
		for _, s := range c.Chain {
			names = append(names, s.Name)
		}
		fmt.Printf("  %2d. %s (%d parent incidents)\n", i+1, strings.Join(names, " -> "), c.IncidentCount)
	}
	return nil
}
