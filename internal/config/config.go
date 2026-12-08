// Package config parses process configuration from the environment and loads the
// versioned scoring constants from config/scoring.yaml.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config is the process-wide configuration shared by cmd/api, cmd/worker and cmd/ce.
type Config struct {
	DatabaseURL    string
	Port           int
	RawDir         string
	SeedDir        string
	ScoringPath    string
	NarrativePath  string
	MigrationsDir  string
	AdminToken     string
	MigrateOnStart bool
	RateLimitRPM   int
	LogLevel       string

	// Source credentials and politeness headers.
	SECUserAgent string
	FECAPIKey    string

	// Operational alerting (spec v2 E.3).
	AlertWebhookURL string
	DiskAlertPath   string

	// Phase 2. The API never calls an LLM in any phase; these are read by the worker
	// and the CLI only (spec 5.8).
	LLM LLMConfig
}

// LLMConfig holds the phase-2 batch LLM settings. LLMEnabled is false by default.
type LLMConfig struct {
	Enabled              bool
	BaseURL              string // legacy alias for LocalBaseURL
	Model                string // legacy alias for LocalModel
	APIKey               string
	LocalBaseURL         string
	LocalModel           string
	HostedBaseURL        string
	HostedModel          string
	HostedCheckModel     string // optional second model for severity >= 4 check (spec v2 §A.1)
	HostedAPIKey         string
	TasksPath            string
	PricesPath           string
	MaxConcurrency       int
	Window               string // "01:00-07:00"
	WindowTZ             string
	MaxTokensPerDay      int
	HostedMaxUSDPerMonth float64
}

// Load reads configuration from the environment, applying v1 defaults.
func Load() (*Config, error) {
	c := &Config{
		DatabaseURL:     env("DATABASE_URL", ""),
		Port:            envInt("PORT", 8080),
		RawDir:          env("RAW_DIR", "data/raw"),
		SeedDir:         env("SEED_DIR", "seed"),
		ScoringPath:     env("SCORING_CONFIG", "config/scoring.yaml"),
		NarrativePath:   env("NARRATIVE_CONFIG", "config/narrative.yaml"),
		MigrationsDir:   env("MIGRATIONS_DIR", "migrations"),
		AdminToken:      env("ADMIN_TOKEN", ""),
		MigrateOnStart:  envBool("MIGRATE_ON_START", false),
		RateLimitRPM:    envInt("RATE_LIMIT_RPM", 60),
		LogLevel:        env("LOG_LEVEL", "info"),
		SECUserAgent:    env("SEC_USER_AGENT", ""),
		FECAPIKey:       env("FEC_API_KEY", ""),
		AlertWebhookURL: env("ALERT_WEBHOOK_URL", ""),
		DiskAlertPath:   env("DISK_ALERT_PATH", "/"),
		LLM: LLMConfig{
			Enabled:              envBool("LLM_ENABLED", false),
			BaseURL:              env("LLM_LOCAL_BASE_URL", env("LLM_BASE_URL", "")),
			Model:                env("LLM_LOCAL_MODEL", env("LLM_MODEL", "")),
			APIKey:               env("LLM_API_KEY", ""),
			LocalBaseURL:         env("LLM_LOCAL_BASE_URL", env("LLM_BASE_URL", "http://127.0.0.1:8000/v1")),
			LocalModel:           env("LLM_LOCAL_MODEL", env("LLM_MODEL", "")),
			HostedBaseURL:        env("LLM_HOSTED_BASE_URL", ""),
			HostedModel:          env("LLM_HOSTED_MODEL", ""),
			HostedCheckModel:     env("LLM_HOSTED_CHECK_MODEL", ""),
			HostedAPIKey:         env("LLM_HOSTED_API_KEY", ""),
			TasksPath:            env("LLM_TASKS_CONFIG", "config/llm_tasks.yaml"),
			PricesPath:           env("LLM_PRICES_CONFIG", "config/llm_prices.yaml"),
			MaxConcurrency:       envInt("LLM_MAX_CONCURRENCY", 1),
			Window:               env("LLM_WINDOW", "01:00-07:00"),
			WindowTZ:             env("LLM_WINDOW_TZ", "America/Chicago"),
			MaxTokensPerDay:      envInt("LLM_MAX_TOKENS_PER_DAY", 0),
			HostedMaxUSDPerMonth: envFloat("LLM_HOSTED_MAX_USD_PER_MONTH", 0),
		},
	}
	if c.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	return c, nil
}

// RequireAdminToken fails closed: admin routes are unusable without a token.
func (c *Config) RequireAdminToken() error {
	if strings.TrimSpace(c.AdminToken) == "" {
		return fmt.Errorf("ADMIN_TOKEN is required to serve /v1/admin routes")
	}
	return nil
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envBool(key string, def bool) bool {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if b, err := strconv.ParseBool(v); err == nil {
			return b
		}
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return def
}

// ParseWindow splits an "HH:MM-HH:MM" window into two clock offsets from midnight.
func ParseWindow(w string) (start, end time.Duration, err error) {
	parts := strings.Split(w, "-")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("window %q is not HH:MM-HH:MM", w)
	}
	for i, p := range parts {
		var h, m int
		if _, err := fmt.Sscanf(strings.TrimSpace(p), "%d:%d", &h, &m); err != nil {
			return 0, 0, fmt.Errorf("window %q: %w", w, err)
		}
		d := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute
		if i == 0 {
			start = d
		} else {
			end = d
		}
	}
	return start, end, nil
}
