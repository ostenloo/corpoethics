// Package narrative builds the written summary bullets that open a report (spec v3).
//
// Every bullet is a fixed template filled from the report payload, so the text is
// instant, reproducible, and cannot assert anything the numbers do not. There is no
// LLM here and there is not meant to be.
package narrative

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config is the parsed config/narrative.yaml (version 3).
type Config struct {
	Version                     int               `yaml:"version"`
	StatusPhrases               map[string]string `yaml:"status_phrases"`
	MaxWords                    int               `yaml:"max_words"`
	GapScoreBelow               float64           `yaml:"gap_score_below"`
	MinProductsForConcentration int               `yaml:"min_products_for_concentration"`
	MinSwapGain                 int               `yaml:"min_swap_gain"`
}

// LoadConfig reads and validates config/narrative.yaml.
func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read narrative config: %w", err)
	}
	var c Config
	if err := yaml.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func (c *Config) validate() error {
	if c.Version <= 0 {
		return fmt.Errorf("version is required: it is returned as narrative_version")
	}
	for _, status := range []string{"settled", "admitted", "adjudicated", "charged",
		"allegation", "dismissed", "overturned"} {
		if c.StatusPhrases[status] == "" {
			return fmt.Errorf("status_phrases is missing %q", status)
		}
	}
	if c.MaxWords < 20 {
		return fmt.Errorf("max_words must be at least 20")
	}
	if c.MinSwapGain <= 0 {
		c.MinSwapGain = 5
	}
	if c.GapScoreBelow <= 0 {
		c.GapScoreBelow = 50
	}
	if c.MinProductsForConcentration <= 0 {
		c.MinProductsForConcentration = 3
	}
	return nil
}

// StatusPhrase renders an incident status as the fixed words used on incident chips.
func (c *Config) StatusPhrase(status string) string {
	if p, ok := c.StatusPhrases[status]; ok {
		return p
	}
	return status
}
