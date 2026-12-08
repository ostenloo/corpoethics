// Package narrative builds the written analysis that opens a report (spec v2 §D).
//
// Every sentence is a fixed template filled from the report payload, so the text is
// instant, reproducible, and cannot assert anything the numbers do not. There is no
// LLM here and there is not meant to be: the narrative is returned by the API, and
// the API never calls a model.
package narrative

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config is the parsed config/narrative.yaml.
type Config struct {
	Version        string            `yaml:"version"`
	ValueTypes     map[string]string `yaml:"value_types"`
	BalancedType   string            `yaml:"balanced_type"`
	DominanceRatio float64           `yaml:"dominance_ratio"`
	Bands          struct {
		Aligned   Band `yaml:"aligned"`
		Mixed     Band `yaml:"mixed"`
		OutOfStep Band `yaml:"out_of_step"`
	} `yaml:"bands"`
	MinCoverageShare            float64           `yaml:"min_coverage_share"`
	InsufficientBand            string            `yaml:"insufficient_band"`
	StatusPhrases               map[string]string `yaml:"status_phrases"`
	MaxWords                    int               `yaml:"max_words"`
	GapScoreBelow               float64           `yaml:"gap_score_below"`
	MinProductsForConcentration int               `yaml:"min_products_for_concentration"`
	MinSwapGain                 float64           `yaml:"min_swap_gain"`
}

// Band is one alignment band.
type Band struct {
	MinScore float64 `yaml:"min_score"`
	Label    string  `yaml:"label"`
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
	if c.Version == "" {
		return fmt.Errorf("version is required: it is returned as narrative_version")
	}
	// Every issue group in the taxonomy needs a value-type name, or a user whose
	// top group is missing here gets an empty profile type.
	for _, group := range []string{"labor", "env", "consumer", "gov", "hr", "animals"} {
		if c.ValueTypes[group] == "" {
			return fmt.Errorf("value_types is missing the %q group", group)
		}
	}
	if c.BalancedType == "" {
		return fmt.Errorf("balanced_type is required")
	}
	if c.DominanceRatio <= 1 {
		return fmt.Errorf("dominance_ratio must be greater than 1")
	}
	if c.Bands.Aligned.Label == "" || c.Bands.Mixed.Label == "" || c.Bands.OutOfStep.Label == "" {
		return fmt.Errorf("every band needs a label")
	}
	if c.Bands.Aligned.MinScore <= c.Bands.Mixed.MinScore {
		return fmt.Errorf("the aligned band must start above the mixed band")
	}
	if c.InsufficientBand == "" {
		return fmt.Errorf("insufficient_band is required")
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
	return nil
}

// StatusPhrase renders an incident status as the fixed words the report uses.
// A status with no phrase falls back to the status itself rather than being dropped,
// so a new enum value degrades to something literal instead of silently vanishing.
func (c *Config) StatusPhrase(status string) string {
	if p, ok := c.StatusPhrases[status]; ok {
		return p
	}
	return status
}
