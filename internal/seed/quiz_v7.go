package seed

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// QuizIssueCopy is one leaf issue's plain-language copy in seed/quiz_issues.yaml (spec v7 §2.2).
type QuizIssueCopy struct {
	IssueCode string `yaml:"issue_code" json:"issue_code"`
	Label     string `yaml:"label" json:"label"`
	Plain     string `yaml:"plain" json:"plain"`
}

// QuizCase is one curated, human-verified case card in seed/quiz_cases.yaml (spec v7 §3.2).
type QuizCase struct {
	ID                string `yaml:"id" json:"id"`
	IssueCode         string `yaml:"issue_code" json:"issue_code"`
	Kind              string `yaml:"kind" json:"kind"` // incident | metric
	Source            string `yaml:"source" json:"source"`
	SourceRecordID    string `yaml:"source_record_id" json:"source_record_id"`
	CompanyEntitySlug string `yaml:"company_entity_slug" json:"company_entity_slug"`
	Headline          string `yaml:"headline" json:"headline"`
	StatusLabel       string `yaml:"status_label" json:"status_label"`
	SourceURL         string `yaml:"source_url" json:"source_url"`
	VerifiedBy        string `yaml:"verified_by" json:"verified_by"`
	VerifiedOn        string `yaml:"verified_on" json:"verified_on"`
}

// BillVoteRef is one congressional roll call attached to a QuizBill (spec v7 §4.1).
type BillVoteRef struct {
	Congress int    `yaml:"congress" json:"congress"`
	Chamber  string `yaml:"chamber" json:"chamber"` // house | senate
	Roll     int    `yaml:"roll" json:"roll"`
}

// QuizBill is one real congressional bill vote in seed/quiz_bills.yaml (spec v7 §4.1).
type QuizBill struct {
	ID           string        `yaml:"id" json:"id"`
	Title        string        `yaml:"title" json:"title"`
	Plain        string        `yaml:"plain" json:"plain"`
	Topic        string        `yaml:"topic" json:"topic"`
	Axis         string        `yaml:"axis" json:"axis"`                   // economy | choices
	YeaDirection int           `yaml:"yea_direction" json:"-"`             // +1 | -1 (never sent to client)
	Lists        []string      `yaml:"lists" json:"lists"`                 // short | medium | long
	Votes        []BillVoteRef `yaml:"votes" json:"-"`                     // internal roll-call refs
}

func (s *Seeds) loadQuizV7(dir string) error {
	issuesPath := filepath.Join(dir, "quiz_issues.yaml")
	if _, err := os.Stat(issuesPath); err == nil {
		var qi struct {
			Issues []QuizIssueCopy `yaml:"issues"`
		}
		if err := readYAML(issuesPath, &qi); err != nil {
			return err
		}
		s.QuizIssues = qi.Issues
	}

	casesPath := filepath.Join(dir, "quiz_cases.yaml")
	if _, err := os.Stat(casesPath); err == nil {
		var qc struct {
			Cases []QuizCase `yaml:"cases"`
		}
		if err := readYAML(casesPath, &qc); err != nil {
			return err
		}
		s.QuizCases = qc.Cases
	}

	billsPath := filepath.Join(dir, "quiz_bills.yaml")
	if _, err := os.Stat(billsPath); err == nil {
		var qb struct {
			Bills []QuizBill `yaml:"bills"`
		}
		if err := readYAML(billsPath, &qb); err != nil {
			return err
		}
		s.QuizBills = qb.Bills
	}

	// Frozen v3 statements seed for legacy v3 profile reader positions (spec v7 §4.2).
	v3Path := filepath.Join(dir, "quiz_politics.v3.yaml")
	if _, err := os.Stat(v3Path); err == nil {
		if err := readYAML(v3Path, &s.QuizPoliticsV3); err != nil {
			return err
		}
	} else {
		s.QuizPoliticsV3 = s.QuizPolitics
	}
	return nil
}

func (s *Seeds) validateQuizV7() error {
	known := map[string]bool{}
	for _, code := range s.IssueCodes() {
		known[code] = true
	}

	// Validate quiz_issues.yaml (spec v7 §2.2).
	if len(s.QuizIssues) > 0 {
		seen := map[string]bool{}
		for _, qi := range s.QuizIssues {
			if !known[qi.IssueCode] {
				return fmt.Errorf("quiz_issues: unknown issue_code %q", qi.IssueCode)
			}
			if seen[qi.IssueCode] {
				return fmt.Errorf("quiz_issues: duplicate issue_code %q", qi.IssueCode)
			}
			seen[qi.IssueCode] = true
			if strings.TrimSpace(qi.Label) == "" || strings.TrimSpace(qi.Plain) == "" {
				return fmt.Errorf("quiz_issues: %q needs label and plain", qi.IssueCode)
			}
			if len([]rune(qi.Plain)) > 120 {
				return fmt.Errorf("quiz_issues: %q plain exceeds 120 chars (%d)", qi.IssueCode, len([]rune(qi.Plain)))
			}
		}
		for code := range known {
			if !seen[code] {
				return fmt.Errorf("quiz_issues: missing entry for leaf issue %q", code)
			}
		}
	}

	// Validate quiz_cases.yaml shape (spec v7 §3.2).
	if err := ValidateQuizCasesShape(s.QuizCases, known); err != nil {
		return err
	}

	// Validate quiz_bills.yaml (spec v7 §4.1).
	if len(s.QuizBills) > 0 {
		if err := ValidateQuizBills(s.QuizBills); err != nil {
			return err
		}
	}
	return nil
}

// ValidateQuizCasesShape checks the static shape rules for seed/quiz_cases.yaml.
func ValidateQuizCasesShape(cases []QuizCase, knownIssues map[string]bool) error {
	seen := map[string]bool{}
	for _, c := range cases {
		if strings.TrimSpace(c.ID) == "" {
			return fmt.Errorf("quiz_cases: case missing id")
		}
		if seen[c.ID] {
			return fmt.Errorf("quiz_cases: duplicate id %q", c.ID)
		}
		seen[c.ID] = true
		if len(knownIssues) > 0 && !knownIssues[c.IssueCode] {
			return fmt.Errorf("quiz_cases: case %q references unknown issue %q", c.ID, c.IssueCode)
		}
		if c.Kind != "incident" && c.Kind != "metric" {
			return fmt.Errorf("quiz_cases: case %q kind %q must be incident|metric", c.ID, c.Kind)
		}
		if c.Source == "" || c.SourceRecordID == "" || c.CompanyEntitySlug == "" {
			return fmt.Errorf("quiz_cases: case %q needs source, source_record_id, company_entity_slug", c.ID)
		}
		if strings.TrimSpace(c.Headline) == "" || len([]rune(c.Headline)) > 180 {
			return fmt.Errorf("quiz_cases: case %q headline must be 1..180 chars", c.ID)
		}
		if strings.TrimSpace(c.StatusLabel) == "" || strings.TrimSpace(c.SourceURL) == "" {
			return fmt.Errorf("quiz_cases: case %q needs status_label and source_url", c.ID)
		}
		if strings.TrimSpace(c.VerifiedBy) == "" || strings.TrimSpace(c.VerifiedOn) == "" {
			return fmt.Errorf("quiz_cases: case %q needs verified_by and verified_on", c.ID)
		}
		if _, err := time.Parse("2006-01-02", c.VerifiedOn); err != nil {
			return fmt.Errorf("quiz_cases: case %q verified_on %q must be YYYY-MM-DD", c.ID, c.VerifiedOn)
		}
	}
	return nil
}

// ValidateQuizBills enforces all spec v7 §4.1 bill selection and balance rules.
func ValidateQuizBills(bills []QuizBill) error {
	seenID := map[string]bool{}
	seenRoll := map[string]string{}
	for _, b := range bills {
		if strings.TrimSpace(b.ID) == "" || strings.TrimSpace(b.Title) == "" || strings.TrimSpace(b.Topic) == "" {
			return fmt.Errorf("quiz_bills: bill %q needs id, title, topic", b.ID)
		}
		if seenID[b.ID] {
			return fmt.Errorf("quiz_bills: duplicate id %q", b.ID)
		}
		seenID[b.ID] = true
		if strings.TrimSpace(b.Plain) == "" || len([]rune(b.Plain)) > 160 {
			return fmt.Errorf("quiz_bills: bill %q plain must be 1..160 chars (got %d)", b.ID, len([]rune(b.Plain)))
		}
		if b.Axis != "economy" && b.Axis != "choices" {
			return fmt.Errorf("quiz_bills: bill %q invalid axis %q", b.ID, b.Axis)
		}
		if b.YeaDirection != 1 && b.YeaDirection != -1 {
			return fmt.Errorf("quiz_bills: bill %q invalid yea_direction %d", b.ID, b.YeaDirection)
		}
		if len(b.Votes) == 0 {
			return fmt.Errorf("quiz_bills: bill %q has no mapped roll-call votes", b.ID)
		}
		for _, v := range b.Votes {
			if v.Congress <= 0 || v.Roll <= 0 || (v.Chamber != "house" && v.Chamber != "senate") {
				return fmt.Errorf("quiz_bills: bill %q invalid vote %+v", b.ID, v)
			}
			rk := fmt.Sprintf("%d/%s/%d", v.Congress, v.Chamber, v.Roll)
			if prev, dup := seenRoll[rk]; dup {
				return fmt.Errorf("quiz_bills: roll call %s appears in both %q and %q", rk, prev, b.ID)
			}
			seenRoll[rk] = b.ID
		}
		if len(b.Lists) == 0 {
			return fmt.Errorf("quiz_bills: bill %q has no lists", b.ID)
		}
		for _, l := range b.Lists {
			if !slices.Contains(QuizLists, l) {
				return fmt.Errorf("quiz_bills: bill %q unknown list %q", b.ID, l)
			}
		}
	}

	wantCounts := map[string]map[string]int{
		QuizShort:  {"economy": 3, "choices": 3},
		QuizMedium: {"economy": 8, "choices": 4},
		QuizLong:   {"economy": 14, "choices": 6},
	}
	for _, listName := range QuizLists {
		pos := map[string]int{"economy": 0, "choices": 0}
		neg := map[string]int{"economy": 0, "choices": 0}
		for _, b := range bills {
			if !slices.Contains(b.Lists, listName) {
				continue
			}
			if b.YeaDirection > 0 {
				pos[b.Axis]++
			} else {
				neg[b.Axis]++
			}
		}
		for _, axis := range []string{"economy", "choices"} {
			tot := pos[axis] + neg[axis]
			if tot != wantCounts[listName][axis] {
				return fmt.Errorf("quiz_bills list %q axis %q has %d bills, want %d",
					listName, axis, tot, wantCounts[listName][axis])
			}
			diff := pos[axis] - neg[axis]
			if diff < 0 {
				diff = -diff
			}
			if diff > 1 {
				return fmt.Errorf("quiz_bills list %q axis %q yea_direction unbalanced: +%d / -%d",
					listName, axis, pos[axis], neg[axis])
			}
		}
	}
	return nil
}

// QuizIssueByCode returns a map from issue_code to QuizIssueCopy.
func (s *Seeds) QuizIssueByCode() map[string]QuizIssueCopy {
	out := make(map[string]QuizIssueCopy, len(s.QuizIssues))
	for _, qi := range s.QuizIssues {
		out[qi.IssueCode] = qi
	}
	return out
}

// QuizBillByID returns a map from bill id to QuizBill.
func (s *Seeds) QuizBillByID() map[string]QuizBill {
	out := make(map[string]QuizBill, len(s.QuizBills))
	for _, b := range s.QuizBills {
		out[b.ID] = b
	}
	return out
}
