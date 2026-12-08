package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/extract"
	"github.com/ostenloo/corpoethics/internal/llm"
	"github.com/ostenloo/corpoethics/internal/resolve"
)

// goldenDir holds the hand-verified fixtures (spec 8.1).
const goldenDir = "testdata/golden"

// OwnershipLabel is one labelled ownership chain. The agent drafts these from
// primary sources with links; Austin reviews every label before it counts (8.1).
type OwnershipLabel struct {
	// Reviewed marks a label Austin has checked. Only reviewed labels count toward
	// the bar; drafts are reported separately (8.1).
	Reviewed         bool     `json:"reviewed"`
	Input            string   `json:"input"`
	Kind             string   `json:"kind"`
	ExpectedChain    []string `json:"expected_chain"`
	UltimateParent   string   `json:"ultimate_parent"`
	OwnershipChanged bool     `json:"ownership_changed_recently"`
	ChangeNote       string   `json:"change_note,omitempty"`
	Sources          []string `json:"sources"`
}

// PartyLabel is one labelled party match.
type PartyLabel struct {
	// Reviewed marks a label Austin has checked. See OwnershipLabel.Reviewed.
	Reviewed       bool   `json:"reviewed"`
	Source         string `json:"source"`
	RawName        string `json:"raw_name"`
	ExpectedEntity string `json:"expected_entity"`
	// Unmatchable marks a raw name that should match nothing: a sole trader, a
	// government body, a company outside the graph. Scoring one of these as a match
	// is a precision failure, which is exactly what the sample is measuring.
	Unmatchable bool   `json:"unmatchable,omitempty"`
	Note        string `json:"note,omitempty"`
}

// setResult is one evaluation set's outcome.
type setResult struct {
	Name     string             `json:"set"`
	Size     int                `json:"size"`
	Metrics  map[string]float64 `json:"metrics"`
	Bars     map[string]float64 `json:"bars"`
	Failures []string           `json:"failures,omitempty"`
	Passed   bool               `json:"passed"`
}

// cmdEval runs the evaluation sets and exits non-zero below the bar (spec 8.1).
func cmdEval(ctx context.Context, a *app, args []string) error {
	only, _ := flagValue(args, "set")
	if pos := positional(args); len(pos) > 0 && only == "" {
		only = pos[0]
	}

	var results []setResult
	if only == "" || only == "ownership" {
		res, err := a.evalOwnership(ctx)
		if err != nil {
			return err
		}
		if res != nil {
			results = append(results, *res)
		}
	}
	if only == "" || only == "party" {
		res, err := a.evalParties(ctx)
		if err != nil {
			return err
		}
		if res != nil {
			results = append(results, *res)
		}
	}
	if only == "extraction" {
		res, err := a.evalExtraction(ctx)
		if err != nil {
			return err
		}
		if res != nil {
			results = append(results, *res)
		}
	}

	if len(results) == 0 {
		return fmt.Errorf("no evaluation sets found under %s", goldenDir)
	}

	allPassed := true
	for _, res := range results {
		fmt.Printf("── %s ── %d labels\n", res.Name, res.Size)
		for _, k := range sortedKeys(res.Metrics) {
			bar, hasBar := res.Bars[k]
			status := ""
			if hasBar {
				if res.Metrics[k]+1e-9 < bar {
					status = fmt.Sprintf("  BELOW BAR (%.2f)", bar)
				} else {
					status = fmt.Sprintf("  (bar %.2f)", bar)
				}
			}
			fmt.Printf("   %-28s %6.3f%s\n", k, res.Metrics[k], status)
		}
		for i, f := range res.Failures {
			if i == 15 {
				fmt.Printf("   ... and %d more\n", len(res.Failures)-15)
				break
			}
			fmt.Printf("   fail: %s\n", f)
		}
		if !res.Passed {
			allPassed = false
		}
		fmt.Println()
	}

	// The result is stored so /v1/meta/coverage can report the golden-set pass rate
	// without re-running the sets (spec 7).
	if err := a.db.SetSetting(ctx, "eval_results", map[string]any{
		"ran_at": time.Now().UTC(), "passed": allPassed, "sets": results,
	}); err != nil {
		a.log.Warn("could not store the eval result", "err", err)
	}

	if !allPassed {
		return fmt.Errorf("an evaluation set is below its bar; the deploy is blocked")
	}
	fmt.Println("every evaluation set passed its bar")
	return nil
}

// evalOwnership checks that each labelled product or brand resolves to the right
// chain, and that every labelled ownership change is reflected or flagged (8.1).
func (a *app) evalOwnership(ctx context.Context) (*setResult, error) {
	var labels []OwnershipLabel
	if err := readGolden("ownership_chains.json", &labels); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	drafts := 0
	reviewed := make([]OwnershipLabel, 0, len(labels))
	for _, l := range labels {
		if l.Reviewed {
			reviewed = append(reviewed, l)
		} else {
			drafts++
		}
	}
	if len(labels) == 0 {
		return nil, nil
	}
	if len(reviewed) == 0 {
		return &setResult{
			Name: "ownership chains", Size: len(labels), Passed: false,
			Metrics: map[string]float64{"reviewed_labels": 0, "draft_labels": float64(drafts)},
			Failures: []string{fmt.Sprintf(
				"all %d labels are drafts: set \"reviewed\": true in %s/ownership_chains.json once checked against the linked sources",
				drafts, goldenDir)},
		}, nil
	}
	labels = reviewed

	res := setResult{
		Name: "ownership chains", Size: len(labels),
		Metrics: map[string]float64{},
		Bars: map[string]float64{
			"exact_chain":       a.scoring.EvalBars.OwnershipExact,
			"conflicts_flagged": a.scoring.EvalBars.OwnershipConflictFlagged,
		},
	}

	var exact, resolved, conflictLabels, conflictFlagged int
	for _, label := range labels {
		entity, ok, err := a.lookupEntity(ctx, label.Input, label.Kind)
		if err != nil {
			return nil, err
		}
		if !ok {
			res.Failures = append(res.Failures,
				fmt.Sprintf("%s: nothing in the graph matches it", label.Input))
			continue
		}
		resolved++

		chain, err := a.db.Lineage(ctx, entity, a.scoring.Rollup.MaxDepth)
		if err != nil {
			return nil, err
		}
		got := make([]string, 0, len(chain))
		for _, step := range chain {
			got = append(got, step.Name)
		}

		if chainMatches(got, label.ExpectedChain) {
			exact++
		} else {
			res.Failures = append(res.Failures, fmt.Sprintf("%s: chain is [%s], want [%s]",
				label.Input, strings.Join(got, " -> "), strings.Join(label.ExpectedChain, " -> ")))
		}

		// Every labelled ownership change must be visible: either the chain is
		// already right, or the disagreement is flagged for review. A stale chain
		// that nobody flagged is the failure this check exists for (8.1).
		if label.OwnershipChanged {
			conflictLabels++
			if chainMatches(got, label.ExpectedChain) || anyConflictFlag(chain) {
				conflictFlagged++
			} else {
				res.Failures = append(res.Failures,
					fmt.Sprintf("%s: ownership changed (%s) and neither the chain nor a conflict flag shows it",
						label.Input, label.ChangeNote))
			}
		}
	}

	res.Metrics["draft_labels"] = float64(drafts)
	res.Metrics["resolved"] = ratio(resolved, len(labels))
	res.Metrics["exact_chain"] = ratio(exact, len(labels))
	if conflictLabels > 0 {
		res.Metrics["conflicts_flagged"] = ratio(conflictFlagged, conflictLabels)
	} else {
		res.Metrics["conflicts_flagged"] = 1
	}
	res.Passed = res.Metrics["exact_chain"]+1e-9 >= res.Bars["exact_chain"] &&
		res.Metrics["conflicts_flagged"]+1e-9 >= res.Bars["conflicts_flagged"]
	return &res, nil
}

// evalParties measures the precision of `auto` matches against the labelled sample,
// and reports recall (8.1). Precision is the number that gates the deploy: a wrong
// automatic match attributes someone else's violation to a company.
func (a *app) evalParties(ctx context.Context) (*setResult, error) {
	var labels []PartyLabel
	if err := readGolden("party_matches.json", &labels); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	drafts := 0
	reviewed := make([]PartyLabel, 0, len(labels))
	for _, l := range labels {
		if l.Reviewed {
			reviewed = append(reviewed, l)
		} else {
			drafts++
		}
	}
	if len(labels) == 0 {
		return nil, nil
	}
	if len(reviewed) == 0 {
		return &setResult{
			Name: "party matches", Size: len(labels), Passed: false,
			Metrics: map[string]float64{"reviewed_labels": 0, "draft_labels": float64(drafts)},
			Failures: []string{fmt.Sprintf(
				"all %d labels are drafts: set \"reviewed\": true in %s/party_matches.json once checked against the agency records",
				drafts, goldenDir)},
		}, nil
	}
	labels = reviewed

	res := setResult{
		Name: "party matches", Size: len(labels),
		Metrics: map[string]float64{},
		Bars:    map[string]float64{"auto_precision": a.scoring.EvalBars.PartyPrecision},
	}

	resolver := a.resolver()
	var autoTotal, autoCorrect, shouldMatch, matched int

	for _, label := range labels {
		result, err := resolver.ResolveParty(ctx, label.RawName, db.RoleRespondent,
			resolve.Hints{})
		if err != nil {
			return nil, err
		}
		isAuto := result.Status == db.MatchAuto || result.Status == db.MatchConfirmed

		if !label.Unmatchable {
			shouldMatch++
			if isAuto {
				matched++
			}
		}
		if !isAuto {
			continue
		}
		autoTotal++

		if label.Unmatchable {
			res.Failures = append(res.Failures, fmt.Sprintf(
				"%s (%s): matched automatically but should match nothing%s",
				label.RawName, label.Source, note(label.Note)))
			continue
		}
		name, err := a.entityName(ctx, result.EntityID)
		if err != nil {
			return nil, err
		}
		if namesAgree(name, label.ExpectedEntity) {
			autoCorrect++
		} else {
			res.Failures = append(res.Failures, fmt.Sprintf(
				"%s (%s): matched %q, want %q", label.RawName, label.Source,
				name, label.ExpectedEntity))
		}
	}

	if autoTotal > 0 {
		res.Metrics["auto_precision"] = ratio(autoCorrect, autoTotal)
	} else {
		// No automatic matches at all cannot be called perfect precision.
		res.Metrics["auto_precision"] = 0
	}
	res.Metrics["auto_matches"] = float64(autoTotal)
	res.Metrics["draft_labels"] = float64(drafts)
	if shouldMatch > 0 {
		res.Metrics["recall"] = ratio(matched, shouldMatch)
	}
	res.Passed = autoTotal > 0 && res.Metrics["auto_precision"]+1e-9 >= res.Bars["auto_precision"]
	return &res, nil
}

// lookupEntity resolves a golden-set input the way a user's input is resolved.
func (a *app) lookupEntity(ctx context.Context, input, kind string) (uuid.UUID, bool, error) {
	var kindPtr *string
	if kind != "" {
		kindPtr = &kind
	}
	candidates, err := a.db.SearchEntities(ctx, resolve.Normalize(input), kindPtr, 1)
	if err != nil {
		return uuid.Nil, false, err
	}
	if len(candidates) == 0 {
		// Fall back to any kind: a label may say "brand" for something stored as a
		// product.
		candidates, err = a.db.SearchEntities(ctx, resolve.Normalize(input), nil, 1)
		if err != nil {
			return uuid.Nil, false, err
		}
	}
	if len(candidates) == 0 {
		return uuid.Nil, false, nil
	}
	return candidates[0].ID, true, nil
}

func (a *app) entityName(ctx context.Context, id *uuid.UUID) (string, error) {
	if id == nil {
		return "", nil
	}
	e, err := a.db.GetEntity(ctx, *id)
	if err != nil {
		if err == db.ErrNotFound {
			return "", nil
		}
		return "", err
	}
	return e.Name, nil
}

// chainMatches compares a computed chain with a labelled one by normalized name, so
// "Nestlé S.A." and "Nestle SA" agree.
func chainMatches(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !namesAgree(got[i], want[i]) {
			return false
		}
	}
	return true
}

func namesAgree(a, b string) bool {
	return resolve.Normalize(a) == resolve.Normalize(b)
}

func anyConflictFlag(chain []db.LineageStep) bool {
	for _, step := range chain {
		if step.Conflict {
			return true
		}
	}
	return false
}

func readGolden(name string, dst any) error {
	path := filepath.Join(goldenDir, name)
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func ratio(n, total int) float64 {
	if total == 0 {
		return 0
	}
	return float64(n) / float64(total)
}

func note(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

// evalExtraction scores cached LLM predictions for testdata/golden/extraction.json
// against spec v2 §A.5 bars (parties >= 90%, status >= 90%, issues >= 85%,
// negative FP <= 5%, unverified quotes == 0).
func (a *app) evalExtraction(ctx context.Context) (*setResult, error) {
	ds, err := extract.LoadEvalDataset(filepath.Join(goldenDir, "extraction.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	tasks, err := llm.LoadTasks(a.cfg.LLM.TasksPath)
	if err != nil {
		return nil, err
	}
	tc := tasks.Tasks["incident_extract"]
	model := tc.Model
	if model == "" {
		model = a.cfg.LLM.HostedModel
	}

	preds := map[string]extract.ExtractionOutput{}
	hits := 0
	if model != "" {
		for _, c := range ds.Cases {
			sha := llm.InputHash(extract.SystemPromptExtract, c.Text)
			call, ok, err := a.db.GetLLMCall(ctx, "incident_extract", model, tc.PromptVersion, sha)
			if err != nil {
				return nil, err
			}
			if ok && call.OK {
				var out extract.ExtractionOutput
				if err := json.Unmarshal(call.Output, &out); err == nil {
					preds[c.ID] = out
					hits++
				}
			}
		}
	}

	res := &setResult{
		Name: "extraction",
		Size: len(ds.Cases),
		Bars: map[string]float64{
			"parties_precision":   0.90,
			"status_precision":    0.90,
			"issues_precision":    0.85,
			"false_positive_rate": 0.05,
			"unverified_quotes":   0,
		},
	}
	if !ds.Reviewed {
		res.Failures = append(res.Failures, "golden set is drafted (reviewed: false) — review testdata/golden/extraction.json before trusting bars")
	}
	if hits == 0 {
		res.Metrics = map[string]float64{"cached_predictions": 0}
		res.Failures = append(res.Failures, "no cached hosted batch predictions found in llm_calls yet")
		res.Passed = false
		return res, nil
	}

	rep := extract.EvaluatePredictions(ds, preds)
	res.Metrics = map[string]float64{
		"cached_predictions":  float64(hits),
		"parties_precision":   rep.PartiesPrecision,
		"status_precision":    rep.StatusPrecision,
		"issues_precision":    rep.IssuesPrecision,
		"false_positive_rate": rep.FalsePositiveRate,
		"unverified_quotes":   float64(rep.UnverifiedQuotes),
	}
	res.Failures = append(res.Failures, rep.FailureReasons...)
	res.Passed = ds.Reviewed && rep.Passed
	return res, nil
}
