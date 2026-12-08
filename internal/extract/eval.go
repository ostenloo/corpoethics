package extract

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// EvalDataset is the schema of testdata/golden/extraction.json (spec v2 §A.5).
type EvalDataset struct {
	Version  string     `json:"version"`
	Reviewed bool       `json:"reviewed"`
	Cases    []EvalCase `json:"cases"`
}

// EvalCase is one golden extraction test case (wikipedia section, press release,
// or negative no-incident text).
type EvalCase struct {
	ID       string         `json:"id"`
	Kind     string         `json:"kind"` // "wikipedia" | "agency_pr" | "negative"
	URL      string         `json:"url"`
	Title    string         `json:"title"`
	Text     string         `json:"text"`
	Expected []EvalExpected `json:"expected"` // empty for negative cases
}

// EvalExpected holds the reviewed ground-truth facts for one incident in a golden case.
type EvalExpected struct {
	Parties []string `json:"parties"`
	Issues  []string `json:"issues"`
	Status  string   `json:"status"`
}

// EvalReport summarizes precision and safety bars from spec v2 §A.5:
//   - parties precision >= 90%
//   - status precision  >= 90%
//   - issues precision  >= 85%
//   - negative false-positive rate <= 5%
//   - unverified quotes == 0
type EvalReport struct {
	CasesEvaluated    int
	NegativeCases     int
	NegativeFalsePos  int
	PartiesCorrect    int
	PartiesTotal      int
	StatusCorrect     int
	StatusTotal       int
	IssuesCorrect     int
	IssuesTotal       int
	UnverifiedQuotes  int
	PartiesPrecision  float64
	StatusPrecision   float64
	IssuesPrecision   float64
	FalsePositiveRate float64
	Passed            bool
	FailureReasons    []string
}

// LoadEvalDataset reads testdata/golden/extraction.json.
func LoadEvalDataset(path string) (*EvalDataset, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read extraction golden set: %w", err)
	}
	var ds EvalDataset
	if err := json.Unmarshal(raw, &ds); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return &ds, nil
}

// EvaluatePredictions scores predicted ExtractionOutputs (keyed by EvalCase.ID)
// against the golden dataset using spec v2 §A.5 bars.
func EvaluatePredictions(ds *EvalDataset, preds map[string]ExtractionOutput) EvalReport {
	var rep EvalReport
	for _, c := range ds.Cases {
		rep.CasesEvaluated++
		pred := preds[c.ID]
		for _, inc := range pred.Incidents {
			if !VerifyQuote(c.Text, inc.Quote) {
				rep.UnverifiedQuotes++
			}
		}
		if len(c.Expected) == 0 || c.Kind == "negative" {
			rep.NegativeCases++
			if len(pred.Incidents) > 0 {
				rep.NegativeFalsePos++
			}
			continue
		}
		// Match each predicted incident against expected ground truth in the same case.
		for _, inc := range pred.Incidents {
			rep.PartiesTotal++
			rep.StatusTotal++
			rep.IssuesTotal++

			if matchAnyParty(inc.Parties, c.Expected) {
				rep.PartiesCorrect++
			}
			if matchAnyStatus(inc.Status, c.Expected) {
				rep.StatusCorrect++
			}
			if matchAnyIssue(inc.Issues, c.Expected) {
				rep.IssuesCorrect++
			}
		}
	}

	if rep.PartiesTotal > 0 {
		rep.PartiesPrecision = float64(rep.PartiesCorrect) / float64(rep.PartiesTotal)
	} else {
		rep.PartiesPrecision = 1
	}
	if rep.StatusTotal > 0 {
		rep.StatusPrecision = float64(rep.StatusCorrect) / float64(rep.StatusTotal)
	} else {
		rep.StatusPrecision = 1
	}
	if rep.IssuesTotal > 0 {
		rep.IssuesPrecision = float64(rep.IssuesCorrect) / float64(rep.IssuesTotal)
	} else {
		rep.IssuesPrecision = 1
	}
	if rep.NegativeCases > 0 {
		rep.FalsePositiveRate = float64(rep.NegativeFalsePos) / float64(rep.NegativeCases)
	}

	if rep.UnverifiedQuotes > 0 {
		rep.FailureReasons = append(rep.FailureReasons, fmt.Sprintf("unverified quotes = %d (must be 0)", rep.UnverifiedQuotes))
	}
	if rep.PartiesPrecision < 0.90 {
		rep.FailureReasons = append(rep.FailureReasons, fmt.Sprintf("parties precision = %.1f%% < 90%%", rep.PartiesPrecision*100))
	}
	if rep.StatusPrecision < 0.90 {
		rep.FailureReasons = append(rep.FailureReasons, fmt.Sprintf("status precision = %.1f%% < 90%%", rep.StatusPrecision*100))
	}
	if rep.IssuesPrecision < 0.85 {
		rep.FailureReasons = append(rep.FailureReasons, fmt.Sprintf("issues precision = %.1f%% < 85%%", rep.IssuesPrecision*100))
	}
	if rep.FalsePositiveRate > 0.05 {
		rep.FailureReasons = append(rep.FailureReasons, fmt.Sprintf("negative false-positive rate = %.1f%% > 5%%", rep.FalsePositiveRate*100))
	}
	rep.Passed = len(rep.FailureReasons) == 0
	return rep
}

func matchAnyParty(got []string, expected []EvalExpected) bool {
	for _, g := range got {
		ng := NormalizeForMatch(g)
		if ng == "" {
			continue
		}
		for _, exp := range expected {
			for _, ep := range exp.Parties {
				ne := NormalizeForMatch(ep)
				if ne != "" && (strings.Contains(ng, ne) || strings.Contains(ne, ng)) {
					return true
				}
			}
		}
	}
	return false
}

func matchAnyStatus(got string, expected []EvalExpected) bool {
	for _, exp := range expected {
		if got == exp.Status {
			return true
		}
	}
	return false
}

func matchAnyIssue(got []string, expected []EvalExpected) bool {
	for _, g := range got {
		for _, exp := range expected {
			for _, ei := range exp.Issues {
				if g == ei {
					return true
				}
			}
		}
	}
	return false
}
