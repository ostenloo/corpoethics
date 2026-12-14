// Command ce is the Corpoethics operator CLI: bootstrap, ingest, resolve, rescore,
// review, eval and export (spec 2).
//
// Phase 2's `ce llm` subcommands will drive the batch LLM queue. In v1 they only
// read and write the pause flag, and no LLM client is linked.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"

	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dedupe"
	"github.com/ostenloo/corpoethics/internal/graph"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
	"github.com/ostenloo/corpoethics/internal/sources"
	"github.com/ostenloo/corpoethics/internal/sources/registry"
)

// app carries everything the subcommands share.
type app struct {
	cfg     *config.Config
	db      *db.DB
	scoring *score.Config
	seeds   *seed.Seeds
	store   *sources.RawStore
	log     *slog.Logger
}

// command is one subcommand.
type command struct {
	Name  string
	Usage string
	Help  string
	// NeedsDB is false for commands that only read local files.
	NeedsDB bool
	Run     func(ctx context.Context, a *app, args []string) error
}

func commands() []command {
	return []command{
		{"migrate", "ce migrate", "Bring the database schema up to date.", false, cmdMigrate},
		{"seed", "ce seed", "Load seed/*.yaml: sources, issues and categories.", true, cmdSeed},
		{"bootstrap", "ce bootstrap [--sources a,b]", "Run the whole pipeline in order and print a coverage report.", true, cmdBootstrap},
		{"ingest", "ce ingest <source>", "Fetch, parse and upsert one source.", true, cmdIngest},
		{"backfill", "ce backfill <source>", "Ingest one source from the beginning, ignoring the last run.", true, cmdBackfill},
		{"resolve", "ce resolve [--limit N]", "Attach unmatched incident parties to entities.", true, cmdResolve},
		{"graph", "ce graph", "Rebuild ownership consensus and the closure table.", true, cmdGraph},
		{"dedupe", "ce dedupe", "Merge incidents that describe the same event.", true, cmdDedupe},
		{"rescore", "ce rescore [--all]", "Recompute scores.", true, cmdRescore},
		{"reclassify", "ce reclassify [--apply]", "Re-check issue codes on model-extracted incidents; --apply writes and rescores.", true, cmdReclassify},
		{"review", "ce review [--kind K] | ce review aliases", "Work the review queue.", true, cmdReview},
		{"coverage", "ce coverage [consumer]", "Print what the system knows, by issue and source (or consumer-parent density).", true, cmdCoverage},
		{"eval", "ce eval [--set S]", "Run the hand-labelled evaluation sets; non-zero below the bar.", true, cmdEval},
		{"export", "ce export <table> [--out FILE]", "Export a table as CSV.", true, cmdExport},
		{"llm", "ce llm pause|resume|status|estimate|run <task>", "Control and run phase-2 LLM jobs.", true, cmdLLM},
		{"extract", "ce extract fetch|run ...", "Fetch text sources (agency_pr, wikipedia) and extract verified incidents.", true, cmdExtract},
		{"politics", "ce politics review|positions", "Review political statements or recompute company political positions.", true, cmdPolitics},
		{"quiz", "ce quiz gate|cases ...", "Run the v7 quiz issue gate, check curated cases, or suggest candidate cases.", true, cmdQuiz},
		{"featured", "ce featured", "Rebuild the cached home-page featured ownership chains.", true, cmdFeatured},
		{"sources", "ce sources [progress]", "List adapters, stale manual sources, or resumable walk progress.", false, cmdSources},
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "ce: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	args := os.Args[1:]
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		usage()
		return nil
	}

	name := args[0]
	var cmd *command
	for _, c := range commands() {
		if c.Name == name {
			cmd = &c
			break
		}
	}
	if cmd == nil {
		usage()
		return fmt.Errorf("unknown command %q", name)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		level = slog.LevelInfo
	}
	// The CLI logs for a person at a terminal, so text rather than JSON.
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	a := &app{cfg: cfg, log: log}

	if cmd.NeedsDB {
		a.scoring, err = score.LoadConfig(cfg.ScoringPath)
		if err != nil {
			return err
		}
		a.seeds, err = seed.Load(cfg.SeedDir)
		if err != nil {
			return err
		}
		a.db, err = db.Open(ctx, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		defer a.db.Close()
		a.store = sources.NewRawStore(a.db, cfg.RawDir, log, cfg.SECUserAgent)
	}

	return cmd.Run(ctx, a, args[1:])
}

func usage() {
	fmt.Fprintf(os.Stderr, "ce - Corpoethics operator CLI\n\nUsage:\n")
	cmds := commands()
	sort.Slice(cmds, func(i, j int) bool { return cmds[i].Name < cmds[j].Name })
	for _, c := range cmds {
		fmt.Fprintf(os.Stderr, "  %-44s %s\n", c.Usage, c.Help)
	}
	fmt.Fprintf(os.Stderr, "\nEnvironment: DATABASE_URL is required. "+
		"See docs/source-notes.md for per-source credentials.\n")
}

// registryDeps builds the adapter dependencies.
func (a *app) registryDeps() registry.Deps {
	return registry.Deps{DB: a.db, Store: a.store, Cfg: a.scoring, Log: a.log}
}

func (a *app) resolver() *resolve.Resolver {
	return &resolve.Resolver{DB: a.db, Cfg: a.scoring, Seeds: a.seeds}
}

func (a *app) graphBuilder() *graph.Builder {
	return graph.New(a.db, a.log, a.scoring.Rollup.MaxDepth)
}

func (a *app) dedupeRunner() *dedupe.Runner {
	return dedupe.New(a.db, a.scoring, a.log)
}

func (a *app) scoreRunner() *score.Runner {
	return score.NewRunner(a.db, a.scoring, a.seeds.IssueSources(),
		a.seeds.IssueCodes(), a.log)
}

// flagValue reads "--name value" and "--name=value" out of an argument list.
func flagValue(args []string, name string) (string, bool) {
	for i, arg := range args {
		if arg == "--"+name && i+1 < len(args) {
			return args[i+1], true
		}
		if strings.HasPrefix(arg, "--"+name+"=") {
			return strings.TrimPrefix(arg, "--"+name+"="), true
		}
	}
	return "", false
}

func hasFlag(args []string, name string) bool {
	for _, arg := range args {
		if arg == "--"+name {
			return true
		}
	}
	return false
}

// positional returns the arguments that are not flags.
func positional(args []string) []string {
	var out []string
	skip := false
	for _, arg := range args {
		if skip {
			skip = false
			continue
		}
		if strings.HasPrefix(arg, "--") {
			if !strings.Contains(arg, "=") {
				skip = true
			}
			continue
		}
		out = append(out, arg)
	}
	return out
}
