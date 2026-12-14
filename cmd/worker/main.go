// Command worker runs the River workers and the periodic refresh schedules
// (spec 5.7).
//
// Phase 2's LLM jobs will run here, on their own queue, inside a nightly window
// (5.8). In v1 no LLM client is linked at all.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dedupe"
	"github.com/ostenloo/corpoethics/internal/graph"
	"github.com/ostenloo/corpoethics/internal/jobs"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
	"github.com/ostenloo/corpoethics/internal/sources"
	"github.com/ostenloo/corpoethics/internal/sources/registry"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "worker: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		level = slog.LevelInfo
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	scoring, err := score.LoadConfig(cfg.ScoringPath)
	if err != nil {
		return err
	}
	seeds, err := seed.Load(cfg.SeedDir)
	if err != nil {
		return err
	}
	store, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.Close()

	// River keeps its own tables; it migrates them itself.
	if err := migrateQueue(ctx, store, log); err != nil {
		return err
	}

	rawStore := sources.NewRawStore(store, cfg.RawDir, log, cfg.SECUserAgent)
	deps := jobs.Deps{
		DB:      store,
		Scoring: scoring,
		Seeds:   seeds,
		Registry: registry.Deps{
			DB: store, Store: rawStore, Cfg: scoring, Log: log,
		},
		Resolver: &resolve.Resolver{DB: store, Cfg: scoring, Seeds: seeds},
		Graph:    graph.New(store, log, scoring.Rollup.MaxDepth),
		Dedupe:   dedupe.New(store, scoring, log),
		Score: score.NewRunner(store, scoring, seeds.IssueSources(),
			seeds.IssueCodes(), log),
		Ingest: sources.NewRunner(store, log),
		Alerts: &jobs.AlertRunner{
			DB:                   store,
			WebhookURL:           cfg.AlertWebhookURL,
			DiskPath:             cfg.DiskAlertPath,
			HostedMaxUSDPerMonth: cfg.LLM.HostedMaxUSDPerMonth,
			Log:                  log,
		},
		Log: log,
	}

	workers := river.NewWorkers()
	jobs.Register(workers, deps)

	periodic, err := periodicJobs(ctx, store, log)
	if err != nil {
		return err
	}

	client, err := river.NewClient(riverpgxv5.New(store.Pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			jobs.QueueDefault: {MaxWorkers: 2},
			// LLM work is one at a time, and phase 2 only (5.8).
			jobs.QueueLLM: {MaxWorkers: maxInt(1, cfg.LLM.MaxConcurrency)},
		},
		Workers:      workers,
		PeriodicJobs: periodic,
		// A bulk ingest can run for hours, so the timeout is generous and the jobs
		// themselves are the thing that must stay interruptible.
		JobTimeout:    12 * time.Hour,
		MaxAttempts:   3,
		FetchCooldown: time.Second,
		Logger:        log,
	})
	if err != nil {
		return fmt.Errorf("river client: %w", err)
	}

	if err := client.Start(ctx); err != nil {
		return err
	}
	log.Info("worker started",
		"sources", registry.Names(), "scoring_version", scoring.Version,
		"llm_enabled", cfg.LLM.Enabled)

	<-ctx.Done()
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return client.Stop(shutdownCtx)
}

// migrateQueue brings River's own tables up to date.
func migrateQueue(ctx context.Context, store *db.DB, log *slog.Logger) error {
	migrator, err := rivermigrate.New(riverpgxv5.New(store.Pool), nil)
	if err != nil {
		return fmt.Errorf("river migrator: %w", err)
	}
	res, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	if err != nil {
		return fmt.Errorf("river migrate: %w", err)
	}
	if len(res.Versions) > 0 {
		log.Info("queue schema migrated", "versions", len(res.Versions))
	}
	return nil
}

// periodicJobs builds one schedule per source from its registered cron expression,
// plus the nightly graph rebuild, full rescore and staleness check (5.7).
func periodicJobs(ctx context.Context, store *db.DB, log *slog.Logger) ([]*river.PeriodicJob, error) {
	srcs, err := store.ListSources(ctx)
	if err != nil {
		return nil, err
	}

	var out []*river.PeriodicJob
	for _, src := range srcs {
		// A source that is not part of this phase or is updated manually has no schedule.
		if !src.Enabled {
			continue
		}
		if src.IsManual() {
			log.Info("manual source; skipped by scheduler", "source", src.Name)
			continue
		}
		if !hasAdapter(src.Name) {
			log.Info("source has no adapter in this build; not scheduled", "source", src.Name)
			continue
		}
		schedule, err := cronSchedule(src.ScheduleCron)
		if err != nil {
			return nil, fmt.Errorf("source %s: %w", src.Name, err)
		}
		name := src.Name
		out = append(out, river.NewPeriodicJob(schedule,
			func() (river.JobArgs, *river.InsertOpts) {
				return jobs.IngestArgs{Source: name}, &river.InsertOpts{Queue: jobs.QueueDefault}
			},
			&river.PeriodicJobOpts{},
		))
	}

	// Consensus and closure rebuild nightly; a full rescore follows it, so the
	// percentiles are computed against the finished graph.
	nightlyGraph, err := cronSchedule("0 2 * * *")
	if err != nil {
		return nil, err
	}
	out = append(out, river.NewPeriodicJob(nightlyGraph,
		func() (river.JobArgs, *river.InsertOpts) { return jobs.GraphArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: false}))

	nightlyScore, err := cronSchedule("30 2 * * *")
	if err != nil {
		return nil, err
	}
	out = append(out, river.NewPeriodicJob(nightlyScore,
		func() (river.JobArgs, *river.InsertOpts) { return jobs.RescoreArgs{}, nil },
		&river.PeriodicJobOpts{}))

	hourlyStaleness, err := cronSchedule("15 * * * *")
	if err != nil {
		return nil, err
	}
	out = append(out, river.NewPeriodicJob(hourlyStaleness,
		func() (river.JobArgs, *river.InsertOpts) { return jobs.StalenessArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true}))

	nightlyRetention, err := cronSchedule("0 4 * * *")
	if err != nil {
		return nil, err
	}
	out = append(out, river.NewPeriodicJob(nightlyRetention,
		func() (river.JobArgs, *river.InsertOpts) { return jobs.CleanupProfilesArgs{}, nil },
		&river.PeriodicJobOpts{}))

	nightlyPolitics, err := cronSchedule("0 3 * * *")
	if err != nil {
		return nil, err
	}
	out = append(out, river.NewPeriodicJob(nightlyPolitics,
		func() (river.JobArgs, *river.InsertOpts) { return jobs.PoliticsPositionsArgs{}, nil },
		&river.PeriodicJobOpts{}))

	nightlyFeatured, err := cronSchedule("15 3 * * *")
	if err != nil {
		return nil, err
	}
	out = append(out, river.NewPeriodicJob(nightlyFeatured,
		func() (river.JobArgs, *river.InsertOpts) { return jobs.FeaturedChainsArgs{}, nil },
		&river.PeriodicJobOpts{}))

	nightlyQuizGate, err := cronSchedule("30 3 * * *")
	if err != nil {
		return nil, err
	}
	out = append(out, river.NewPeriodicJob(nightlyQuizGate,
		func() (river.JobArgs, *river.InsertOpts) { return jobs.QuizGateArgs{}, nil },
		&river.PeriodicJobOpts{}))

	log.Info("periodic schedules installed", "count", len(out))
	return out, nil
}

func hasAdapter(name string) bool {
	for _, n := range registry.Names() {
		if n == name {
			return true
		}
	}
	return false
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
