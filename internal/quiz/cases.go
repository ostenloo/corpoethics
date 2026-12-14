package quiz

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/seed"
)

// CaseCheckResult is the verification outcome for one curated case (spec v7 §3.2).
type CaseCheckResult struct {
	Case   seed.QuizCase
	Active bool
	Reason string
}

// CheckCases verifies every curated case against verification recency (12 months)
// and live database records (spec v7 §3.2). Inactive cases are never served.
func CheckCases(ctx context.Context, d *db.DB, cases []seed.QuizCase, now time.Time) ([]CaseCheckResult, error) {
	out := make([]CaseCheckResult, 0, len(cases))
	for _, c := range cases {
		res, err := checkOneCase(ctx, d, c, now)
		if err != nil {
			return nil, err
		}
		out = append(out, res)
	}
	return out, nil
}

// ActiveCases returns only cases that pass CheckCases.
func ActiveCases(ctx context.Context, d *db.DB, cases []seed.QuizCase, now time.Time) ([]seed.QuizCase, error) {
	checks, err := CheckCases(ctx, d, cases, now)
	if err != nil {
		return nil, err
	}
	var out []seed.QuizCase
	for _, ch := range checks {
		if ch.Active {
			out = append(out, ch.Case)
		}
	}
	return out, nil
}

func checkOneCase(ctx context.Context, d *db.DB, c seed.QuizCase, now time.Time) (CaseCheckResult, error) {
	if strings.TrimSpace(c.VerifiedBy) == "" || strings.TrimSpace(c.VerifiedOn) == "" {
		return CaseCheckResult{Case: c, Active: false, Reason: "missing verified_by or verified_on"}, nil
	}
	verDate, err := time.Parse("2006-01-02", c.VerifiedOn)
	if err != nil {
		return CaseCheckResult{Case: c, Active: false, Reason: "invalid verified_on date"}, nil
	}
	if verDate.Before(now.AddDate(-1, 0, 0)) {
		return CaseCheckResult{Case: c, Active: false, Reason: fmt.Sprintf("verification expired (%s > 12 months ago)", c.VerifiedOn)}, nil
	}
	if d == nil {
		return CaseCheckResult{Case: c, Active: true, Reason: "ok (no db)"}, nil
	}

	switch c.Kind {
	case "incident":
		chk, err := d.CheckIncidentCase(ctx, c.Source, c.SourceRecordID, c.IssueCode, c.CompanyEntitySlug)
		if err != nil {
			return CaseCheckResult{}, err
		}
		return evalIncidentCaseCheck(c, chk, now), nil
	case "metric":
		chk, err := d.CheckMetricCase(ctx, c.Source, c.SourceRecordID, c.IssueCode, c.CompanyEntitySlug)
		if err != nil {
			return CaseCheckResult{}, err
		}
		return evalMetricCaseCheck(c, chk), nil
	default:
		return CaseCheckResult{Case: c, Active: false, Reason: fmt.Sprintf("unknown kind %q", c.Kind)}, nil
	}
}

func evalIncidentCaseCheck(c seed.QuizCase, chk db.IncidentCaseCheck, now time.Time) CaseCheckResult {
	if !chk.Found {
		return CaseCheckResult{Case: c, Active: false, Reason: "referenced incident not found (or merged)"}
	}
	if !chk.HasIssue {
		return CaseCheckResult{Case: c, Active: false, Reason: "incident does not carry issue " + c.IssueCode}
	}
	switch chk.Status {
	case db.StatusAdjudicated, db.StatusAdmitted, db.StatusSettled:
	default:
		return CaseCheckResult{Case: c, Active: false, Reason: fmt.Sprintf("status %q is not adjudicated|admitted|settled", chk.Status)}
	}
	if chk.AnnouncedOn.Before(now.AddDate(-10, 0, 0)) {
		return CaseCheckResult{Case: c, Active: false, Reason: fmt.Sprintf("incident announced %s is older than 10 years", chk.AnnouncedOn.Format("2006-01-02"))}
	}
	if !chk.ResolvesToCompany {
		return CaseCheckResult{Case: c, Active: false, Reason: "incident does not resolve to " + c.CompanyEntitySlug}
	}
	return CaseCheckResult{Case: c, Active: true, Reason: "ok"}
}

func evalMetricCaseCheck(c seed.QuizCase, chk db.MetricCaseCheck) CaseCheckResult {
	if !chk.Found {
		return CaseCheckResult{Case: c, Active: false, Reason: "referenced rating row not found for issue " + c.IssueCode}
	}
	if !chk.ResolvesToCompany {
		return CaseCheckResult{Case: c, Active: false, Reason: "rating row does not resolve to " + c.CompanyEntitySlug}
	}
	return CaseCheckResult{Case: c, Active: true, Reason: "ok"}
}
