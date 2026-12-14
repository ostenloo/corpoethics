package seed

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// QuizLength is one of the three fixed quiz lengths (spec v3).
const (
	QuizShort  = "short"
	QuizMedium = "medium"
	QuizLong   = "long"
)

// QuizLists is the canonical set of quiz length identifiers.
var QuizLists = []string{QuizShort, QuizMedium, QuizLong}

// QuizValueQuestion is one fixed values question in seed/quiz_values.yaml.
type QuizValueQuestion struct {
	ID        string   `yaml:"id" json:"id"`
	Text      string   `yaml:"text" json:"text"`
	Category  string   `yaml:"category" json:"category"`
	IssueCode string   `yaml:"issue_code" json:"issue_code"`
	Lists     []string `yaml:"lists" json:"lists"`
}

// QuizVoteRef maps a political statement to one recorded congressional roll call.
type QuizVoteRef struct {
	Congress int    `yaml:"congress" json:"congress"`
	Chamber  string `yaml:"chamber" json:"chamber"` // house | senate
	Roll     int    `yaml:"roll" json:"roll"`
	YeaMeans string `yaml:"yea_means" json:"yea_means"` // agree | disagree
	Reason   string `yaml:"reason,omitempty" json:"reason,omitempty"`
}

// QuizPoliticsStatement is one fixed political statement in seed/quiz_politics.yaml.
type QuizPoliticsStatement struct {
	ID             string        `yaml:"id" json:"id"`
	Text           string        `yaml:"text" json:"text"`
	Topic          string        `yaml:"topic" json:"topic"`
	Axis           string        `yaml:"axis" json:"axis"`                       // economy | choices
	AgreeDirection int           `yaml:"agree_direction" json:"agree_direction"` // +1 | -1
	Lean           string        `yaml:"lean" json:"lean"`                       // a | b
	Lists          []string      `yaml:"lists" json:"lists"`
	Votes          []QuizVoteRef `yaml:"votes" json:"votes"`
}

// QuizPoliticsSeed holds the active political statements and the reserve list.
type QuizPoliticsSeed struct {
	Statements    []QuizPoliticsStatement `yaml:"statements" json:"statements"`
	Reserve       []QuizPoliticsStatement `yaml:"reserve" json:"reserve,omitempty"`
	Model         string                  `yaml:"model,omitempty" json:"model,omitempty"`
	PromptVersion string                  `yaml:"prompt_version,omitempty" json:"prompt_version,omitempty"`
}

func (s *Seeds) loadQuiz(dir string) error {
	valPath := filepath.Join(dir, "quiz_values.yaml")
	if _, err := os.Stat(valPath); err == nil {
		var qv struct {
			Questions []QuizValueQuestion `yaml:"questions"`
		}
		if err := readYAML(valPath, &qv); err != nil {
			return err
		}
		s.QuizValues = qv.Questions
	}

	// Prefer the generated statement mapping when present; fall back to the seed file.
	polPath := filepath.Join(dir, "quiz_politics.generated.yaml")
	if _, err := os.Stat(polPath); err != nil {
		polPath = filepath.Join(dir, "quiz_politics.yaml")
	}
	if _, err := os.Stat(polPath); err == nil {
		if err := readYAML(polPath, &s.QuizPolitics); err != nil {
			return err
		}
	}
	return s.loadQuizV7(dir)
}

// validateQuiz enforces the spec v3 loader rules:
//   - Every values question's issue_code exists and has at least one covering source.
//   - Every active political statement has valid axis, direction, lean, and >= 1 mapped vote.
//   - For every list (short, medium, long), on each axis, |count(+1) - count(-1)| <= 1,
//     and lean splits evenly (count(a) == count(b)).
func (s *Seeds) validateQuiz() error {
	covered := s.IssueSources()
	known := map[string]bool{}
	for _, code := range s.IssueCodes() {
		known[code] = true
	}

	seenVal := map[string]bool{}
	for _, q := range s.QuizValues {
		if q.ID == "" || q.Text == "" || q.Category == "" {
			return fmt.Errorf("quiz_values: question %q needs id, text, category", q.ID)
		}
		if seenVal[q.ID] {
			return fmt.Errorf("quiz_values: duplicate id %q", q.ID)
		}
		seenVal[q.ID] = true
		if !known[q.IssueCode] {
			return fmt.Errorf("quiz_values: question %q references unknown issue %q", q.ID, q.IssueCode)
		}
		if len(covered[q.IssueCode]) == 0 {
			return fmt.Errorf("quiz_values: question %q references issue %q which has no covering source", q.ID, q.IssueCode)
		}
		if len(q.Lists) == 0 {
			return fmt.Errorf("quiz_values: question %q has no lists", q.ID)
		}
		for _, l := range q.Lists {
			if !slices.Contains(QuizLists, l) {
				return fmt.Errorf("quiz_values: question %q has unknown list %q", q.ID, l)
			}
		}
	}

	if len(s.QuizPolitics.Statements) == 0 {
		return nil
	}
	seenPol := map[string]bool{}
	for _, st := range s.QuizPolitics.Statements {
		if st.ID == "" || st.Text == "" || st.Topic == "" {
			return fmt.Errorf("quiz_politics: statement %q needs id, text, topic", st.ID)
		}
		if seenPol[st.ID] {
			return fmt.Errorf("quiz_politics: duplicate id %q", st.ID)
		}
		seenPol[st.ID] = true
		if st.Axis != "economy" && st.Axis != "choices" {
			return fmt.Errorf("quiz_politics: statement %q has invalid axis %q", st.ID, st.Axis)
		}
		if st.AgreeDirection != 1 && st.AgreeDirection != -1 {
			return fmt.Errorf("quiz_politics: statement %q has invalid agree_direction %d", st.ID, st.AgreeDirection)
		}
		if st.Lean != "a" && st.Lean != "b" {
			return fmt.Errorf("quiz_politics: statement %q has invalid lean %q", st.ID, st.Lean)
		}
		if len(st.Votes) == 0 {
			return fmt.Errorf("quiz_politics: statement %q has no mapped roll-call votes", st.ID)
		}
		for _, v := range st.Votes {
			if v.Congress <= 0 || v.Roll <= 0 {
				return fmt.Errorf("quiz_politics: statement %q has invalid vote %+v", st.ID, v)
			}
			if v.Chamber != "house" && v.Chamber != "senate" {
				return fmt.Errorf("quiz_politics: statement %q has invalid chamber %q", st.ID, v.Chamber)
			}
			if v.YeaMeans != "agree" && v.YeaMeans != "disagree" {
				return fmt.Errorf("quiz_politics: statement %q has invalid yea_means %q", st.ID, v.YeaMeans)
			}
		}
		for _, l := range st.Lists {
			if !slices.Contains(QuizLists, l) {
				return fmt.Errorf("quiz_politics: statement %q has unknown list %q", st.ID, l)
			}
		}
	}

	if err := ValidatePoliticsBalance(s.QuizPolitics.Statements); err != nil {
		return err
	}
	return s.validateQuizV7()
}

// ValidatePoliticsBalance checks the spec v3 balance rules across all three lists.
func ValidatePoliticsBalance(statements []QuizPoliticsStatement) error {
	for _, listName := range QuizLists {
		pos := map[string]int{"economy": 0, "choices": 0}
		neg := map[string]int{"economy": 0, "choices": 0}
		leanA, leanB := 0, 0
		for _, st := range statements {
			if !slices.Contains(st.Lists, listName) {
				continue
			}
			if st.AgreeDirection > 0 {
				pos[st.Axis]++
			} else {
				neg[st.Axis]++
			}
			if st.Lean == "a" {
				leanA++
			} else {
				leanB++
			}
		}
		for _, axis := range []string{"economy", "choices"} {
			diff := pos[axis] - neg[axis]
			if diff < 0 {
				diff = -diff
			}
			if diff > 1 {
				return fmt.Errorf("quiz_politics list %q axis %q is unbalanced: +%d / -%d (diff must be <= 1)",
					listName, axis, pos[axis], neg[axis])
			}
		}
		if leanA != leanB {
			return fmt.Errorf("quiz_politics list %q wording lean is uneven: a=%d, b=%d (must be equal)",
				listName, leanA, leanB)
		}
	}
	return nil
}

// ValueQuestionsForList returns values questions included in listName, optionally
// restricted to issues in goodIssues (when goodIssues != nil).
func (s *Seeds) ValueQuestionsForList(listName string, goodIssues map[string]bool) []QuizValueQuestion {
	var out []QuizValueQuestion
	for _, q := range s.QuizValues {
		if !slices.Contains(q.Lists, listName) {
			continue
		}
		if goodIssues != nil && !goodIssues[q.IssueCode] {
			continue
		}
		out = append(out, q)
	}
	return out
}

// PoliticsStatementsForList returns active political statements included in listName.
func (s *Seeds) PoliticsStatementsForList(listName string) []QuizPoliticsStatement {
	var out []QuizPoliticsStatement
	for _, st := range s.QuizPolitics.Statements {
		if slices.Contains(st.Lists, listName) && len(st.Votes) > 0 {
			out = append(out, st)
		}
	}
	return out
}
