// Package quiz implements the spec v7 issue availability gate, curated case
// verification/rotation, and v4 values weight derivation.
package quiz

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config holds config/quiz.yaml (spec v7 §2.1 & §6.2).
type Config struct {
	ValuesGate ValuesGateConfig       `yaml:"values_gate"`
	Lengths    map[string]LengthLimit `yaml:"lengths"`
	Report     ReportFlags            `yaml:"report"`
}

// ValuesGateConfig sets the thresholds for an issue to appear in the Values quiz.
type ValuesGateConfig struct {
	MinParentsWithAny        int     `yaml:"min_parents_with_any"`
	MinDistinctScores        int     `yaml:"min_distinct_scores"`
	MaxConflictingChainShare float64 `yaml:"max_conflicting_chain_share"`
	IncludeMetricOnlyIssues  bool    `yaml:"include_metric_only_issues"`
	RequireCaseCard          bool    `yaml:"require_case_card"`
}

// LengthLimit bounds the number of issues for short / medium / long quizzes.
type LengthLimit struct {
	MaxIssues int `yaml:"max_issues"`
}

// ReportFlags holds feature flags for report assembly.
type ReportFlags struct {
	EnableAlternatives bool `yaml:"enable_alternatives"`
}

// DefaultConfig returns the spec v7 §2.1 default thresholds.
func DefaultConfig() *Config {
	return &Config{
		ValuesGate: ValuesGateConfig{
			MinParentsWithAny:        100,
			MinDistinctScores:        15,
			MaxConflictingChainShare: 0.15,
			IncludeMetricOnlyIssues:  true,
			RequireCaseCard:          true,
		},
		Lengths: map[string]LengthLimit{
			"short":  {MaxIssues: 5},
			"medium": {MaxIssues: 8},
			"long":   {MaxIssues: 12},
		},
		Report: ReportFlags{
			EnableAlternatives: false,
		},
	}
}

// LoadConfig reads config/quiz.yaml, falling back to DefaultConfig if path is empty.
func LoadConfig(path string) (*Config, error) {
	if path == "" {
		return DefaultConfig(), nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read quiz config %s: %w", path, err)
	}
	cfg := DefaultConfig()
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("parse quiz config %s: %w", path, err)
	}
	return cfg, nil
}

// ListsForRank returns which quiz lengths ("short", "medium", "long") include an
// available issue at the given 1-based rank.
func (c *Config) ListsForRank(rank int) []string {
	if rank <= 0 {
		return nil
	}
	var out []string
	for _, name := range []string{"short", "medium", "long"} {
		lim := c.Lengths[name].MaxIssues
		if lim > 0 && rank <= lim {
			out = append(out, name)
		}
	}
	return out
}
