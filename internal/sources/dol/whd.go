package dol

import (
	"context"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// WHD dataset identifier, confirmed against /v4/datasets on 2026-12-08.
var (
	whdAgency  = envOr("DOL_WHD_AGENCY", "whd")
	whdDataset = envOr("DOL_WHD_DATASET", "enforcement")
)

// whdFields are the columns the mapping reads out of the 100-plus the enforcement
// table carries.
var whdFields = []string{
	"case_id", "trade_nm", "legal_name", "cty_nm", "st_cd", "naic_cd",
	"case_violtn_cnt", "cmp_assd", "ee_violtd_cnt", "bw_atp_amt", "ee_atp_cnt",
	"findings_start_date", "findings_end_date",
	"flsa_violtn_cnt", "flsa_bw_atp_amt", "flsa_cmp_assd_amt",
	"flsa_cl_violtn_cnt", "flsa_cl_minor_cnt", "flsa_cl_cmp_assd_amt",
}

// WHD is the Wage and Hour Division ingester: wage theft and child labor.
//
// One compliance action can carry findings under several statutes, and the child
// labor findings are what the rubric treats most seriously, so an action is emitted
// as a wage-theft incident, a child-labor incident, or both, depending on which
// findings it actually recorded (spec 6.1, 6.2).
type WHD struct {
	*sources.Base
	Log *slog.Logger
}

// NewWHD builds the WHD adapter.
func NewWHD(base *sources.Base, log *slog.Logger) *WHD {
	return &WHD{Base: base, Log: log}
}

// Name implements sources.Source.
func (s *WHD) Name() string { return "whd" }

// License implements sources.Source.
func (s *WHD) License() sources.License {
	return sources.License{SPDXID: "public-domain",
		Attribution: "U.S. Department of Labor, Wage and Hour Division compliance actions (public domain)",
		URL:         "https://enforcedata.dol.gov/views/data_catalogs.php"}
}

// Schedule implements sources.Source: weekly.
func (s *WHD) Schedule() string { return "0 6 * * 3" }

// Fetch pulls compliance actions.
func (s *WHD) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	c := newClient(s.Store, s.Loader.DB, s.Log, s.Name(), s.RunID)
	files, complete, err := c.fetchDataset(ctx, whdAgency, whdDataset, "actions", whdFields, since)
	batch.Files = append(batch.Files, files...)
	if !complete {
		batch.Partial = true
	}
	if err != nil {
		if len(files) > 0 {
			s.Log.Warn("whd fetch stopped early; emitting completed pages", "files", len(files), "err", err)
			return batch, nil
		}
		return batch, err
	}
	return batch, nil
}

// Parse emits one incident per compliance action per issue it establishes.
func (s *WHD) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		for _, f := range batch.FilesWithTag("actions") {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			raw, err := os.ReadFile(f.Path)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			page, err := rows(raw)
			if err != nil {
				if !yield(nil, fmt.Errorf("read %s: %w", f.Path, err)) {
					return
				}
				continue
			}
			for _, row := range page {
				recs, err := s.incidents(row, f.ID)
				if err != nil {
					if !yield(nil, err) {
						return
					}
					continue
				}
				for _, rec := range recs {
					if !yield(rec, nil) {
						return
					}
				}
			}
		}
	}
}

func (s *WHD) incidents(row map[string]any, rawFileID int64) ([]sources.IncidentRecord, error) {
	caseID := field(row, "case_id", "case_no", "case_number")
	if caseID == "" {
		return nil, fmt.Errorf("compliance action row has no case id")
	}
	// The legal name is what resolves against the ownership graph; the trade name is
	// kept as the party when it is the only name given.
	legal := field(row, "legal_name", "legal_nm", "er_legal_name")
	trade := field(row, "trade_nm", "trade_name", "er_trade_name")
	employer := legal
	if employer == "" {
		employer = trade
	}
	if employer == "" {
		return nil, fmt.Errorf("compliance action %s names no employer", caseID)
	}

	endDate := fieldDate(row, "findings_end_date", "findings_end_dt", "case_closed_date")
	startDate := fieldDate(row, "findings_start_date", "findings_start_dt")
	if endDate == nil {
		endDate = startDate
	}
	if endDate == nil {
		return nil, fmt.Errorf("compliance action %s has no usable date", caseID)
	}

	backWages := fieldFloat(row, "bw_atp_amt", "back_wages", "bw_amt")
	// The live column is `cmp_assd`; the longer names are kept as fallbacks in case
	// the portal renames it back.
	penalties := fieldFloat(row, "cmp_assd", "cmp_assd_amt", "civil_money_penalties", "cmp_amt")
	employees := fieldInt(row, "ee_violtd_cnt", "employees_violated", "ee_atp_cnt")
	violations := fieldInt(row, "case_violtn_cnt", "violation_count")

	// Child labor: the minor count and the child-labor penalty are the two fields
	// that establish a finding. Either one makes this a forced-or-child-labor
	// finding, which the rubric scores at its top level (6.2).
	minors := fieldInt(row, "flsa_cl_minor_cnt", "cl_minor_cnt", "minors_employed")
	childPenalty := fieldFloat(row, "flsa_cl_cmp_assd_amt", "cl_cmp_assd_amt")
	childViolations := fieldInt(row, "flsa_cl_violtn_cnt", "cl_violtn_cnt")
	hasChildLabor := minors > 0 || childViolations > 0 ||
		(childPenalty != nil && *childPenalty > 0)

	state := strings.ToUpper(field(row, "st_cd", "state", "cty_st"))
	naics := field(row, "naic_cd", "naics_code", "naics")

	// A WHD compliance action is a concluded agency determination with assessed
	// amounts, so it is recorded as adjudicated.
	status := db.StatusAdjudicated

	party := sources.PartyRecord{
		RawName: employer, Role: db.RoleRespondent, Country: "US", NAICS: naics,
	}
	evidenceURL := "https://enforcedata.dol.gov/views/data_summary.php"

	var out []sources.IncidentRecord

	// Wage theft, when there are back wages or penalties to show for it.
	if (backWages != nil && *backWages > 0) || (penalties != nil && *penalties > 0) || violations > 0 {
		facts := score.Facts{PenaltyUSD: combined(backWages, penalties)}
		if employees > 0 {
			facts.AffectedCount = &employees
		}
		out = append(out, sources.IncidentRecord{
			ID:    caseID + "|wage",
			Title: sources.Truncate(fmt.Sprintf("Wage and Hour findings against %s", employer), 200),
			Summary: sources.Truncate(fmt.Sprintf(
				"The Wage and Hour Division found %d violation(s) at %s%s%s.",
				violations, employer, wagePhrase(backWages), employeePhrase(employees)), 60*8),
			Status:       status,
			Facts:        facts,
			Issues:       []string{"labor.wage_theft"},
			AnnouncedOn:  *endDate,
			OccurredFrom: startDate,
			OccurredTo:   endDate,
			Agency:       "U.S. Department of Labor, Wage and Hour Division",
			Jurisdiction: state,
			Country:      "US",
			Confidence:   1,
			DedupeKey: fmt.Sprintf("%s|labor|%s", strings.ToLower(employer),
				endDate.Format("2006-01")),
			RawFileID: &rawFileID,
			Parties:   []sources.PartyRecord{party},
			Evidence: []db.Evidence{{
				URL: evidenceURL, Publisher: strPtr("U.S. Department of Labor (WHD)"),
				Quote: whdQuote(row, caseID, "wage"), Verified: true,
			}},
		})
	}

	// Child labor is its own incident: it is a different issue, the user weights it
	// separately, and folding it into a wage-theft row would hide it.
	if hasChildLabor {
		facts := score.Facts{
			PenaltyUSD:         childPenalty,
			ForcedOrChildLabor: true,
		}
		if minors > 0 {
			facts.AffectedCount = &minors
		}
		out = append(out, sources.IncidentRecord{
			ID:    caseID + "|child",
			Title: sources.Truncate(fmt.Sprintf("Child labor findings against %s", employer), 200),
			Summary: sources.Truncate(fmt.Sprintf(
				"The Wage and Hour Division found child labor violations at %s%s%s.",
				employer, minorPhrase(minors), wagePhrase(childPenalty)), 60*8),
			Status:       status,
			Facts:        facts,
			Issues:       []string{"labor.forced_child_labor"},
			AnnouncedOn:  *endDate,
			OccurredFrom: startDate,
			OccurredTo:   endDate,
			Agency:       "U.S. Department of Labor, Wage and Hour Division",
			Jurisdiction: state,
			Country:      "US",
			Confidence:   1,
			DedupeKey: fmt.Sprintf("%s|labor-child|%s", strings.ToLower(employer),
				endDate.Format("2006-01")),
			RawFileID: &rawFileID,
			Parties:   []sources.PartyRecord{party},
			Evidence: []db.Evidence{{
				URL: evidenceURL, Publisher: strPtr("U.S. Department of Labor (WHD)"),
				Quote: whdQuote(row, caseID, "child labor"), Verified: true,
			}},
		})
	}

	if len(out) == 0 {
		// No back wages, no penalties, no violations and no child labor findings:
		// the action exists but established nothing to record.
		return nil, sources.Skip("compliance action %s established no findings", caseID)
	}
	return out, nil
}

func whdQuote(row map[string]any, caseID, which string) string {
	parts := []string{"case_id=" + caseID, "findings=" + which}
	for _, f := range []string{"legal_name", "trade_nm", "case_violtn_cnt", "bw_atp_amt",
		"cmp_assd", "ee_violtd_cnt", "flsa_cl_minor_cnt", "flsa_cl_cmp_assd_amt",
		"findings_start_date", "findings_end_date", "st_cd", "naic_cd"} {
		if v := field(row, f); v != "" {
			parts = append(parts, f+"="+v)
		}
	}
	return strings.Join(parts, "; ")
}

// combined adds back wages and civil money penalties: together they are what the
// action cost the employer, which is what the rubric's penalty thresholds read.
func combined(a, b *float64) *float64 {
	if a == nil && b == nil {
		return nil
	}
	var sum float64
	if a != nil {
		sum += *a
	}
	if b != nil {
		sum += *b
	}
	if sum <= 0 {
		return nil
	}
	return &sum
}

func wagePhrase(amount *float64) string {
	if amount == nil || *amount <= 0 {
		return ""
	}
	return fmt.Sprintf(", with $%.0f assessed", *amount)
}

func employeePhrase(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf(", affecting %d employees", n)
}

func minorPhrase(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf(", involving %d minors", n)
}
