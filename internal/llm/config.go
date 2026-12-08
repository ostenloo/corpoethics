// Package llm implements the hybrid batch LLM client, task router, spend cap, and
// local-window scheduler (spec v2 §A.1, §A.2).
//
// cmd/api MUST NEVER import this package (enforced by cmd/api/no_llm_test.go).
package llm

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// TaskConfig defines how one named task is routed and budgeted.
type TaskConfig struct {
	Profile              string `yaml:"profile"` // "hosted" | "local"
	Model                string `yaml:"model"`   // optional override; defaults to profile model
	PromptVersion        string `yaml:"prompt_version"`
	MaxOutputTokens      int    `yaml:"max_output_tokens"`
	ExpectedOutputTokens int    `yaml:"expected_output_tokens"`
	Description          string `yaml:"description"`
}

// TasksConfig is the contents of config/llm_tasks.yaml.
type TasksConfig struct {
	Tasks map[string]TaskConfig `yaml:"tasks"`
}

// ModelPrice holds batch-API USD per million tokens for one model.
type ModelPrice struct {
	InputUSDPerMTok  float64 `yaml:"input_usd_per_mtok"`
	OutputUSDPerMTok float64 `yaml:"output_usd_per_mtok"`
}

// PricesConfig is the contents of config/llm_prices.yaml.
type PricesConfig struct {
	Default ModelPrice            `yaml:"default"`
	Models  map[string]ModelPrice `yaml:"models"`
}

// LoadTasks reads config/llm_tasks.yaml.
func LoadTasks(path string) (*TasksConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read llm tasks config: %w", err)
	}
	var cfg TasksConfig
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	for name, t := range cfg.Tasks {
		if t.Profile != "hosted" && t.Profile != "local" {
			return nil, fmt.Errorf("task %s: invalid profile %q (want hosted|local)", name, t.Profile)
		}
		if t.PromptVersion == "" {
			return nil, fmt.Errorf("task %s: prompt_version is required", name)
		}
	}
	return &cfg, nil
}

// LoadPrices reads config/llm_prices.yaml.
func LoadPrices(path string) (*PricesConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read llm prices config: %w", err)
	}
	var cfg PricesConfig
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &cfg, nil
}

// PriceFor returns the batch pricing for a model name (exact or prefix match, else default).
func (p *PricesConfig) PriceFor(model string) ModelPrice {
	if p == nil {
		return ModelPrice{InputUSDPerMTok: 1.5, OutputUSDPerMTok: 6.0}
	}
	m := strings.TrimSpace(strings.ToLower(model))
	if pr, ok := p.Models[m]; ok {
		return pr
	}
	for k, pr := range p.Models {
		if strings.HasPrefix(m, strings.ToLower(k)) {
			return pr
		}
	}
	return p.Default
}

// ComputeCost calculates USD cost from token counts at batch API rates.
func (p *PricesConfig) ComputeCost(model string, tokensIn, tokensOut int) float64 {
	pr := p.PriceFor(model)
	return (float64(tokensIn)/1_000_000.0)*pr.InputUSDPerMTok +
		(float64(tokensOut)/1_000_000.0)*pr.OutputUSDPerMTok
}

// EstimateTokens approximates token count (~4 UTF-8 chars per token) for pre-run cost estimates.
func EstimateTokens(text string) int {
	n := (len(text) + 3) / 4
	if n < 1 && len(text) > 0 {
		return 1
	}
	return n
}
