// Package seed loads the YAML in seed/ into the database: the issue taxonomy, the
// source registry, the consumer category tree and the NAICS crosswalk (spec 5.1).
package seed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ostenloo/corpoethics/internal/db"
)

// Seeds is everything in seed/.
type Seeds struct {
	Issues         []IssueGroup
	Sources        []SourceSeed
	Categories     []CategorySeed
	NAICS          map[string]NAICSEntry
	QuizValues     []QuizValueQuestion
	QuizPolitics   QuizPoliticsSeed
	QuizPoliticsV3 QuizPoliticsSeed
	QuizIssues     []QuizIssueCopy
	QuizCases      []QuizCase
	QuizBills      []QuizBill
}

// IssueGroup is a top-level issue group and its issues.
type IssueGroup struct {
	Code        string      `yaml:"code"`
	Name        string      `yaml:"name"`
	Description string      `yaml:"description"`
	Polarity    string      `yaml:"polarity"`
	Issues      []IssueSeed `yaml:"issues"`
}

// IssueSeed is one issue code. V1Sources records which v1 structured sources cover
// it; an empty list means the issue returns coverage "none" in v1 (6.1, 6.4).
type IssueSeed struct {
	Code        string   `yaml:"code"`
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	V1Sources   []string `yaml:"v1_sources"`
}

// SourceSeed is one row of the source registry.
type SourceSeed struct {
	Name         string `yaml:"name"`
	LicenseID    string `yaml:"license_id"`
	Attribution  string `yaml:"attribution"`
	HomepageURL  string `yaml:"homepage_url"`
	Schedule     string `yaml:"schedule"`
	ScheduleCron string `yaml:"schedule_cron"`
	MaxStaleness string `yaml:"max_staleness"`
	Authority    int16  `yaml:"ownership_authority"`
	Phase        int16  `yaml:"phase"`
	Enabled      *bool  `yaml:"enabled"`
}

// CategorySeed is a consumer category and its children.
type CategorySeed struct {
	Code     string         `yaml:"code"`
	Name     string         `yaml:"name"`
	Children []CategorySeed `yaml:"children"`
}

// NAICSEntry maps a NAICS prefix to compatible Wikidata industry QIDs, used to
// disambiguate same-name entities during party resolution (5.3).
type NAICSEntry struct {
	Name     string   `yaml:"name"`
	Wikidata []string `yaml:"wikidata"`
}

// Load reads every seed file from dir.
func Load(dir string) (*Seeds, error) {
	s := &Seeds{}

	var issues struct {
		Groups []IssueGroup `yaml:"groups"`
	}
	if err := readYAML(filepath.Join(dir, "issues.yaml"), &issues); err != nil {
		return nil, err
	}
	s.Issues = issues.Groups

	var sources struct {
		Sources []SourceSeed `yaml:"sources"`
	}
	if err := readYAML(filepath.Join(dir, "sources.yaml"), &sources); err != nil {
		return nil, err
	}
	s.Sources = sources.Sources

	var cats struct {
		Categories []CategorySeed `yaml:"categories"`
	}
	if err := readYAML(filepath.Join(dir, "categories.yaml"), &cats); err != nil {
		return nil, err
	}
	s.Categories = cats.Categories

	var naics struct {
		Industries map[string]NAICSEntry `yaml:"industries"`
	}
	if err := readYAML(filepath.Join(dir, "naics_map.yaml"), &naics); err != nil {
		return nil, err
	}
	s.NAICS = naics.Industries

	if err := s.loadQuiz(dir); err != nil {
		return nil, err
	}

	return s, s.validate()
}

func readYAML(path string, dst any) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read seed: %w", err)
	}
	if err := yaml.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func (s *Seeds) validate() error {
	if len(s.Issues) == 0 {
		return fmt.Errorf("seed/issues.yaml has no groups")
	}
	if len(s.Sources) == 0 {
		return fmt.Errorf("seed/sources.yaml has no sources")
	}
	known := map[string]bool{}
	for _, src := range s.Sources {
		if src.Name == "" || src.LicenseID == "" || src.Attribution == "" {
			return fmt.Errorf("source %q needs a name, license_id and attribution", src.Name)
		}
		if _, err := db.ParseInterval(src.MaxStaleness); err != nil {
			return fmt.Errorf("source %s: %w", src.Name, err)
		}
		known[src.Name] = true
	}
	seenIssue := map[string]bool{}
	for _, g := range s.Issues {
		if g.Polarity != "harm" && g.Polarity != "benefit" && g.Polarity != "directional" {
			return fmt.Errorf("issue group %s: polarity %q is not harm|benefit|directional", g.Code, g.Polarity)
		}
		for _, i := range g.Issues {
			if seenIssue[i.Code] {
				return fmt.Errorf("issue code %s is defined twice", i.Code)
			}
			seenIssue[i.Code] = true
			// An issue claiming a source that is not registered would silently
			// promise coverage the pipeline never delivers.
			for _, src := range i.V1Sources {
				if !known[src] {
					return fmt.Errorf("issue %s names unregistered source %q", i.Code, src)
				}
			}
		}
	}
	if err := s.validateQuiz(); err != nil {
		return err
	}
	return nil
}

// IssueSources maps each issue code to the v1 sources that cover it. Issues absent
// from the result have no v1 coverage.
func (s *Seeds) IssueSources() map[string][]string {
	out := map[string][]string{}
	for _, g := range s.Issues {
		for _, i := range g.Issues {
			if len(i.V1Sources) > 0 {
				out[i.Code] = i.V1Sources
			}
		}
	}
	return out
}

// IssueCodes lists every leaf issue code, in seed order.
func (s *Seeds) IssueCodes() []string {
	var out []string
	for _, g := range s.Issues {
		for _, i := range g.Issues {
			out = append(out, i.Code)
		}
	}
	return out
}

// Apply writes the seeds to the database. It is idempotent: running it again after
// editing a YAML file updates the rows in place.
func (s *Seeds) Apply(ctx context.Context, d *db.DB) error {
	for _, src := range s.Sources {
		staleness, err := db.ParseInterval(src.MaxStaleness)
		if err != nil {
			return err
		}
		enabled := true
		if src.Enabled != nil {
			enabled = *src.Enabled
		}
		phase := src.Phase
		if phase == 0 {
			phase = 1
		}
		sched := src.ScheduleCron
		if src.Schedule == "manual" {
			sched = "manual"
		}
		if _, err := d.UpsertSource(ctx, db.Source{
			Name: src.Name, LicenseID: src.LicenseID, Attribution: src.Attribution,
			HomepageURL: src.HomepageURL, ScheduleCron: sched,
			MaxStaleness: staleness, Authority: src.Authority, Phase: phase,
			Enabled: enabled,
		}); err != nil {
			return err
		}
	}

	order := 0
	for _, g := range s.Issues {
		order++
		if err := d.UpsertIssue(ctx, db.Issue{
			Code: g.Code, Name: g.Name, Description: g.Description, Polarity: g.Polarity,
		}, order); err != nil {
			return fmt.Errorf("seed issue group %s: %w", g.Code, err)
		}
		for _, i := range g.Issues {
			order++
			parent := g.Code
			if err := d.UpsertIssue(ctx, db.Issue{
				Code: i.Code, Name: i.Name, ParentCode: &parent,
				Description: i.Description, Polarity: g.Polarity,
			}, order); err != nil {
				return fmt.Errorf("seed issue %s: %w", i.Code, err)
			}
		}
	}

	for _, c := range s.Categories {
		if err := applyCategory(ctx, d, c, nil); err != nil {
			return err
		}
	}
	return nil
}

func applyCategory(ctx context.Context, d *db.DB, c CategorySeed, parent *string) error {
	if err := d.UpsertCategory(ctx, db.Category{Code: c.Code, Name: c.Name, ParentCode: parent}); err != nil {
		return fmt.Errorf("seed category %s: %w", c.Code, err)
	}
	for _, child := range c.Children {
		if err := applyCategory(ctx, d, child, &c.Code); err != nil {
			return err
		}
	}
	return nil
}

// IndustryForNAICS returns the crosswalk entry for a NAICS code, longest prefix first.
func (s *Seeds) IndustryForNAICS(naics string) (string, NAICSEntry, bool) {
	for n := len(naics); n >= 2; n-- {
		key := naics[:n]
		if e, ok := s.NAICS[key]; ok {
			return key, e, true
		}
	}
	return "", NAICSEntry{}, false
}

// StalenessFor is a helper for tests and the CLI.
func (s *SourceSeed) StalenessFor() time.Duration {
	d, _ := db.ParseInterval(s.MaxStaleness)
	return d
}
