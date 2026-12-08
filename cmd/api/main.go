// Command api serves the Corpoethics HTTP API (spec 7).
//
// The API never calls an LLM, in any phase. internal/llm is not imported here, and
// TestAPIDoesNotLinkTheLLMClient enforces it (spec 5.8).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/ostenloo/corpoethics/internal/api"
	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/narrative"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "api: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if cfg.MigrateOnStart {
		log.Info("migrating schema")
		if err := db.Migrate(ctx, cfg.DatabaseURL); err != nil {
			return err
		}
	}

	scoring, err := score.LoadConfig(cfg.ScoringPath)
	if err != nil {
		return err
	}
	narrativeCfg, err := narrative.LoadConfig(cfg.NarrativePath)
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

	if err := cfg.RequireAdminToken(); err != nil {
		// Admin routes fail closed rather than the process refusing to start: the
		// public API is still useful without them.
		log.Warn("admin routes are disabled", "reason", err)
	}

	server := api.New(api.Options{
		DB: store, Config: cfg, Scoring: scoring, Seeds: seeds,
		Narrative: narrativeCfg, Log: log,
		Enqueue: enqueueThroughQueue(store, log),
	})

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errs := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", srv.Addr, "scoring_version", scoring.Version)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errs <- err
		}
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}
