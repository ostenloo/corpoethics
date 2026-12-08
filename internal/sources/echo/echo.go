// Package echo ingests EPA ECHO / ICIS federal enforcement cases: the pollution and
// environmental-violation source for v1 (spec 3).
//
// The REST service caps a result set and refuses broad queries, so the adapter uses
// the bulk case download, which is one zip of related CSVs. Cases come from
// CASE_ENFORCEMENTS and their named respondents from CASE_DEFENDANTS.
package echo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// bulkURL is the ECHO case download, confirmed 2026-12-07 (about 80 MB).
const bulkURL = "https://echo.epa.gov/files/echodownloads/case_downloads.zip"

// caseURLFmt is the public page for one enforcement case, which evidence points at.
const caseURLFmt = "https://echo.epa.gov/enforcement-case-report?id=%s"

// Source is the ECHO ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	return &Source{Base: base, Log: log}
}

// Name implements sources.Source.
func (s *Source) Name() string { return "echo" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{SPDXID: "public-domain",
		Attribution: "U.S. EPA, ECHO / ICIS federal enforcement cases (public domain)",
		URL:         "https://echo.epa.gov"}
}

// Schedule implements sources.Source: weekly.
func (s *Source) Schedule() string { return "0 6 * * 4" }

// Fetch downloads the bulk zip.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, bulkURL,
		sources.FetchOptions{Tag: "cases", Ext: ".zip"})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

// outcomes maps ECHO's ENF_OUTCOME_DESC onto our status enum.
//
// A final or default order is an agency adjudication; a litigated outcome is a court
// one. "Source Agrees" is a settlement. A unilateral order carries no adjudication at
// all, so it is only a charge. Withdrawals, dismissals and EPA losses are kept and
// marked, scoring zero but still visible (6.2).
var outcomes = map[string]string{
	"Final Order With Penalty":                             db.StatusAdjudicated,
	"Final Order No Penalty":                               db.StatusAdjudicated,
	"Final Order With Specified Cost Recovery":             db.StatusAdjudicated,
	"Final Order With Unspecified Cost Recovery":           db.StatusAdjudicated,
	"Final Order With Penalty & Specified Cost Recovery":   db.StatusAdjudicated,
	"Final Order With Pen & Unspecified Cost Recovery":     db.StatusAdjudicated,
	"Default Order With Penalty":                           db.StatusAdjudicated,
	"Default Order, No Penalty":                            db.StatusAdjudicated,
	"Default Order With Specified Cost Recovery":           db.StatusAdjudicated,
	"Litigated With Penalty":                               db.StatusAdjudicated,
	"Litigated No Penalty":                                 db.StatusAdjudicated,
	"Litigated With Specified Cost Recovery":               db.StatusAdjudicated,
	"Litigated, Lost":                                      db.StatusDismissed,
	"Source Agrees":                                        db.StatusSettled,
	"Unilateral Administrative Order Without Adjudication": db.StatusCharged,
	"Withdrawn by Region/State":                            db.StatusDismissed,
	"Withdrawn By EPA HQ":                                  db.StatusDismissed,
	"Withdrawn: Deferred To State":                         db.StatusDismissed,
	"EPA Did Not Pursue":                                   db.StatusDismissed,
	"Voluntarily Dismissed After Filing":                   db.StatusDismissed,
	"Dismissed By Tribunal":                                db.StatusDismissed,
}

// bookkeepingOutcomes are rows that point at another case rather than describing an
// enforcement of their own. Loading them would double-count the real case.
var bookkeepingOutcomes = map[string]bool{
	"Combined With Another Case(s)":            true,
	"Superseded by Another Enforcement Action": true,
}

// Parse joins cases to their defendants and emits one incident per case.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		f, ok := batch.File("cases")
		if !ok {
			yield(nil, fmt.Errorf("no cases file in batch"))
			return
		}

		defendants, err := s.readDefendants(f.Path)
		if err != nil {
			yield(nil, err)
			return
		}
		s.Log.Info("defendants indexed", "source", s.Name(), "activities", len(defendants))

		reader, cols, closer, err := sources.OpenCSVInZip(f.Path, "CASE_ENFORCEMENTS.csv", ',')
		if err != nil {
			yield(nil, err)
			return
		}
		defer closer.Close()

		for i := 0; ; i++ {
			rec, err := reader.Read()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return
				}
				if !yield(nil, fmt.Errorf("CASE_ENFORCEMENTS row %d: %w", i, err)) {
					return
				}
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			row := sources.NewRow(rec, cols)
			incident, err := s.incident(row, defendants, f.ID)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			if incident == nil {
				continue // bookkeeping row, silently skipped
			}
			if !yield(*incident, nil) {
				return
			}
		}
	}
}

// readDefendants indexes CASE_DEFENDANTS by ACTIVITY_ID. The file is small enough to
// hold in memory, and the alternative is a second pass per case.
func (s *Source) readDefendants(zipPath string) (map[string][]string, error) {
	reader, cols, closer, err := sources.OpenCSVInZip(zipPath, "CASE_DEFENDANTS.csv", ',')
	if err != nil {
		return nil, err
	}
	defer closer.Close()

	out := map[string][]string{}
	for {
		rec, err := reader.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			return out, err
		}
		row := sources.NewRow(rec, cols)
		id := row.Str("ACTIVITY_ID")
		name := cleanName(row.Str("DEFENDANT_NAME"))
		if id == "" || name == "" {
			continue
		}
		// Only respondents actually named in the complaint or the settlement.
		if !row.Bool("NAMED_IN_COMPLAINT_FLAG") && !row.Bool("NAMED_IN_SETTLEMENT_FLAG") {
			continue
		}
		if len(out[id]) < 20 { // a handful of cases name hundreds of respondents
			out[id] = append(out[id], name)
		}
	}
}

func (s *Source) incident(row sources.Row, defendants map[string][]string, rawFileID int64) (*sources.IncidentRecord, error) {
	activityID := row.Str("ACTIVITY_ID")
	if activityID == "" {
		return nil, fmt.Errorf("case row has no ACTIVITY_ID")
	}
	outcome := row.Str("ENF_OUTCOME_DESC")
	if bookkeepingOutcomes[outcome] {
		return nil, nil
	}
	status, ok := outcomes[outcome]
	if !ok {
		// Unknown or blank outcome: the case exists, its result is not stated.
		status = db.StatusCharged
	}

	announced, err := row.MustDate("CASE_STATUS_DATE", "ACTIVITY_STATUS_DATE")
	if err != nil {
		// Fall back to the fiscal year, which every row carries.
		if fy := row.Int("FISCAL_YEAR"); fy != nil && *fy > 1970 && *fy < 2100 {
			announced = time.Date(*fy, 9, 30, 0, 0, 0, 0, time.UTC)
		} else {
			return nil, fmt.Errorf("case %s: %w", activityID, err)
		}
	}

	names := defendants[activityID]
	if len(names) == 0 {
		// Without a respondent there is nothing to attach the incident to, so the
		// case is dropped rather than stored unattributable.
		if n := cleanName(row.First("ACTIVITY_NAME", "CASE_NAME")); n != "" {
			names = []string{n}
		} else {
			return nil, fmt.Errorf("case %s names no respondent", activityID)
		}
	}

	penalty := firstNonNil(
		row.Float("TOTAL_PENALTY_ASSESSED_AMT"),
		row.Float("TOTAL_COST_RECOVERY_AMT"),
		row.Float("TOTAL_COMP_ACTION_AMT"),
	)

	caseName := cleanName(row.First("CASE_NAME", "ACTIVITY_NAME"))
	title := fmt.Sprintf("EPA enforcement: %s", caseName)
	if caseName == "" {
		title = "EPA enforcement case " + row.Str("CASE_NUMBER")
	}

	summary := summarize(row, outcome, penalty, announced)
	state := strings.ToUpper(row.Str("STATE_CODE"))

	parties := make([]sources.PartyRecord, 0, len(names))
	for i, n := range names {
		role := db.RoleRespondent
		if i > 0 {
			role = db.RoleCoDefendant
		}
		parties = append(parties, sources.PartyRecord{RawName: n, Role: role, Country: "US"})
	}

	rec := &sources.IncidentRecord{
		ID:           activityID,
		Title:        sources.Truncate(title, 200),
		Summary:      summary,
		Status:       status,
		Facts:        score.Facts{PenaltyUSD: penalty},
		Issues:       []string{"env.pollution"},
		AnnouncedOn:  announced,
		Agency:       "U.S. Environmental Protection Agency",
		Jurisdiction: state,
		Country:      "US",
		Confidence:   1,
		DedupeKey: fmt.Sprintf("%s|env|%s", strings.ToLower(names[0]),
			announced.Format("2006-01")),
		RawFileID: &rawFileID,
		Parties:   parties,
		Evidence: []db.Evidence{{
			URL:       fmt.Sprintf(caseURLFmt, activityID),
			Publisher: strPtr("U.S. Environmental Protection Agency (ECHO)"),
			Quote:     recordQuote(row),
			Verified:  true,
		}},
	}
	return rec, nil
}

func summarize(row sources.Row, outcome string, penalty *float64, announced time.Time) string {
	// ECHO's own summary text is the best description when it is present, but it is
	// padded and sometimes holds only an address, so it is used only when it reads
	// like prose.
	if text := strings.Join(strings.Fields(row.Str("ENF_SUMMARY_TEXT")), " "); len(text) > 25 &&
		!strings.HasPrefix(strings.ToUpper(text), "FACILITY ADDRESS") {
		return sources.Truncate(text, 60*8)
	}
	var b strings.Builder
	b.WriteString("EPA ")
	b.WriteString(strings.ToLower(orElse(row.Str("ACTIVITY_TYPE_DESC"), "enforcement")))
	b.WriteString(" action")
	if outcome != "" {
		fmt.Fprintf(&b, " concluded as %q", outcome)
	}
	if penalty != nil && *penalty > 0 {
		fmt.Fprintf(&b, " with $%.0f assessed", *penalty)
	}
	fmt.Fprintf(&b, " (%s).", announced.Format("January 2006"))
	return sources.Truncate(b.String(), 60*8)
}

func recordQuote(row sources.Row) string {
	var parts []string
	for _, col := range []string{"ACTIVITY_ID", "CASE_NUMBER", "CASE_NAME",
		"ACTIVITY_TYPE_DESC", "ENF_OUTCOME_DESC", "TOTAL_PENALTY_ASSESSED_AMT",
		"CASE_STATUS_DATE", "STATE_CODE"} {
		if v := strings.Join(strings.Fields(row.Str(col)), " "); v != "" {
			parts = append(parts, col+"="+v)
		}
	}
	return strings.Join(parts, "; ")
}

// cleanName trims the fixed-width padding and the mojibake that ICIS exports carry.
func cleanName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.ReplaceAll(s, "�", "'") // a mangled apostrophe is the common case
	return strings.Trim(s, " ,;.")
}

func firstNonNil(vals ...*float64) *float64 {
	for _, v := range vals {
		if v != nil && *v > 0 {
			return v
		}
	}
	return nil
}

func orElse(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func strPtr(s string) *string { return &s }
