// Package score turns incidents into deterministic, explainable scores (spec 6).
//
// Every constant comes from config/scoring.yaml and is stored alongside the scores
// it produced, so a score can always be reproduced from its version.
package score

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Config is the parsed config/scoring.yaml.
type Config struct {
	Version         string             `yaml:"version"`
	SeverityPoints  map[int]float64    `yaml:"severity_points"`
	SeverityRules   SeverityRules      `yaml:"severity_rules"`
	StatusMult      map[string]float64 `yaml:"status_multipliers"`
	HalfLifeYears   float64            `yaml:"half_life_years"`
	Rollup          Rollup             `yaml:"rollup"`
	SizeNorm        SizeNorm           `yaml:"size_normalization"`
	Coverage        CoverageRules      `yaml:"coverage"`
	Blend           BlendRules         `yaml:"blend"`
	Personalization Personalization    `yaml:"personalization"`
	Alternatives    AlternativeRules   `yaml:"alternatives"`
	Resolution      ResolutionRules    `yaml:"resolution"`
	Dedupe          DedupeRules        `yaml:"dedupe"`
	EvalBars        EvalBars           `yaml:"eval_bars"`
}

// SeverityRules holds the thresholds the rubric reads (6.2).
type SeverityRules struct {
	Level5 struct {
		Deaths             bool    `yaml:"deaths"`
		CriminalConviction bool    `yaml:"criminal_conviction"`
		PenaltyUSDMin      float64 `yaml:"penalty_usd_min"`
		ForcedOrChildLabor bool    `yaml:"forced_or_child_labor"`
		AffectedCountMin   int     `yaml:"affected_count_min"`
	} `yaml:"level_5"`
	Level4 struct {
		PenaltyUSDMin       float64 `yaml:"penalty_usd_min"`
		PenaltyUSDMax       float64 `yaml:"penalty_usd_max"`
		OSHAWillfulOrRepeat bool    `yaml:"osha_willful_or_repeat"`
		SeriousInjuries     bool    `yaml:"serious_injuries"`
		AffectedCountMin    int     `yaml:"affected_count_min"`
		AffectedCountMax    int     `yaml:"affected_count_max"`
	} `yaml:"level_4"`
	Level3 struct {
		PenaltyUSDMin         float64 `yaml:"penalty_usd_min"`
		PenaltyUSDMax         float64 `yaml:"penalty_usd_max"`
		OSHASeriousPenaltyMin float64 `yaml:"osha_serious_penalty_min"`
		AffectedCountMin      int     `yaml:"affected_count_min"`
		AffectedCountMax      int     `yaml:"affected_count_max"`
	} `yaml:"level_3"`
	Level2 struct {
		PenaltyUSDMin float64 `yaml:"penalty_usd_min"`
		PenaltyUSDMax float64 `yaml:"penalty_usd_max"`
	} `yaml:"level_2"`
}

// Rollup holds the weights applied when points climb the ownership chain (6.3).
type Rollup struct {
	Controlled     float64 `yaml:"controlled"`
	Franchise      float64 `yaml:"franchise"`
	PreAcquisition float64 `yaml:"pre_acquisition"`
	MaxDepth       int     `yaml:"max_depth"`
}

// SizeNorm holds the size-normalization inputs (6.3).
type SizeNorm struct {
	EmployeesPerBillion float64 `yaml:"employees_per_billion"`
	MinDivisor          float64 `yaml:"min_divisor"`
}

// CoverageRules decides good / thin / none (6.4).
type CoverageRules struct {
	ThinMaxEvidence int `yaml:"thin_max_evidence"`
}

// BlendRules weights incidents against metrics or ratings (spec v2 §B.2).
type BlendRules struct {
	IncidentWeight float64 `yaml:"incident_weight"`
	RatingWeight   float64 `yaml:"rating_weight"`
}

// Personalization holds the per-user scoring inputs (6.7).
type Personalization struct {
	DealbreakerMinSeverity int                `yaml:"dealbreaker_min_severity"`
	DealbreakerStatuses    []string           `yaml:"dealbreaker_statuses"`
	UsageWeights           map[string]float64 `yaml:"usage_weights"`
}

// AlternativeRules gates which substitutes are offered (6.8).
type AlternativeRules struct {
	MinCoverageShare float64 `yaml:"min_coverage_share"`
	MinScoreGain     float64 `yaml:"min_score_gain"`
	Limit            int     `yaml:"limit"`
}

// ResolutionRules holds the party-resolution thresholds (5.3).
type ResolutionRules struct {
	FuzzyAutoMin     float64 `yaml:"fuzzy_auto_min"`
	FuzzyReviewMin   float64 `yaml:"fuzzy_review_min"`
	ReviewCandidates int     `yaml:"review_candidates"`
	PrefilterMin     float64 `yaml:"prefilter_min"`
	UserInputMin     float64 `yaml:"user_input_min"`
}

// DedupeRules holds the merge window and tolerance (5.5).
type DedupeRules struct {
	WindowDays       int     `yaml:"window_days"`
	PenaltyTolerance float64 `yaml:"penalty_tolerance"`
}

// EvalBars are the pass marks `ce eval` enforces (8.1).
type EvalBars struct {
	OwnershipExact           float64 `yaml:"ownership_exact"`
	OwnershipConflictFlagged float64 `yaml:"ownership_conflict_flagged"`
	PartyPrecision           float64 `yaml:"party_precision"`
}

// LoadConfig reads and validates config/scoring.yaml.
func LoadConfig(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read scoring config: %w", err)
	}
	var c Config
	dec := yaml.Unmarshal
	if err := dec(raw, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func (c *Config) validate() error {
	if c.Version == "" {
		return fmt.Errorf("version is required: scores are stored against it")
	}
	for s := 1; s <= 5; s++ {
		if _, ok := c.SeverityPoints[s]; !ok {
			return fmt.Errorf("severity_points is missing level %d", s)
		}
	}
	for _, st := range []string{"adjudicated", "admitted", "settled", "charged",
		"allegation", "dismissed", "overturned"} {
		if _, ok := c.StatusMult[st]; !ok {
			return fmt.Errorf("status_multipliers is missing %q", st)
		}
	}
	if c.HalfLifeYears <= 0 {
		return fmt.Errorf("half_life_years must be positive")
	}
	if c.Rollup.MaxDepth <= 0 {
		return fmt.Errorf("rollup.max_depth must be positive")
	}
	if c.SizeNorm.MinDivisor <= 0 {
		return fmt.Errorf("size_normalization.min_divisor must be positive")
	}
	if c.Resolution.FuzzyAutoMin <= c.Resolution.FuzzyReviewMin {
		return fmt.Errorf("resolution.fuzzy_auto_min must exceed fuzzy_review_min")
	}
	if c.Blend.IncidentWeight == 0 && c.Blend.RatingWeight == 0 {
		c.Blend.IncidentWeight = 0.6
		c.Blend.RatingWeight = 0.4
	}
	if c.Blend.IncidentWeight < 0 || c.Blend.RatingWeight < 0 ||
		c.Blend.IncidentWeight+c.Blend.RatingWeight < 0.99 ||
		c.Blend.IncidentWeight+c.Blend.RatingWeight > 1.01 {
		return fmt.Errorf("blend weights must be non-negative and sum to 1")
	}
	return nil
}
