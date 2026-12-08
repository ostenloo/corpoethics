// Package cpr ingests the Corporate Prosecution Registry (Brandon L. Garrett and Jon
// Ashley, Duke Law / UVA Law): every federal corporate criminal resolution since
// 1990 — guilty pleas, deferred and non-prosecution agreements, trials and
// dismissals (spec 3).
//
// It is the broadest v1 incident source by issue: fraud, bribery, environmental
// crime, antitrust, sanctions and workplace safety all arrive from one file.
package cpr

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

// bulkURL is the registry's free bulk download, confirmed 2026-12-07 from the
// /downloads/ page. The registry asks to be credited, which the sources table does.
const bulkURL = "https://corporate-prosecution-registry.com/media/corp-crime.csv"

// recordURL is what evidence rows point at. The registry publishes the dataset
// rather than a page per case, so evidence carries the dataset URL and the case's
// own CASE_ID, which is how the record is found again (spec 8.3).
const recordURL = bulkURL

// Source is the registry ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	return &Source{Base: base, Log: log}
}

// Name implements sources.Source.
func (s *Source) Name() string { return "cpr" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{SPDXID: "public-records",
		Attribution: "Corporate Prosecution Registry, Brandon L. Garrett and Jon Ashley " +
			"(Duke University School of Law / University of Virginia School of Law).",
		URL: "https://corporate-prosecution-registry.com"}
}

// Schedule implements sources.Source: a monthly check.
func (s *Source) Schedule() string { return "0 8 2 * *" }

// Fetch downloads the bulk CSV. The file is a full replacement every time, which the
// idempotent upserts absorb.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, bulkURL,
		sources.FetchOptions{Tag: "cases", Ext: ".csv"})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

// dispositions maps the registry's DISPOSITION_TYPE onto our status enum. The values
// are the eleven the dataset actually uses.
//
// Dismissals, declinations and acquittals are kept and marked: the status multiplier
// scores them at zero, but the API still shows them, because a company that was
// charged and cleared is a fact a reader is entitled to see (6.2).
var dispositions = map[string]string{
	"plea":        db.StatusAdmitted,    // pleaded guilty
	"trial":       db.StatusAdjudicated, // convicted at trial
	"NP":          db.StatusSettled,     // non-prosecution agreement
	"DP":          db.StatusSettled,     // deferred prosecution agreement
	"dismissal":   db.StatusDismissed,
	"comp_dism":   db.StatusDismissed,
	"declination": db.StatusDismissed,
	"acq":         db.StatusDismissed, // acquitted
	"pardon":      db.StatusOverturned,
}

// crimeIssues maps PRIMARY_CRIME_CODE onto issue codes. Only codes with an
// unambiguous home are mapped: a record whose crime code does not map is rejected
// rather than filed under a guess, because an incident attached to the wrong issue
// is worse than a missing one (spec priority 1: when in doubt, drop it).
//
// Deliberately unmapped: "Other", "False Statements", "Obstruction of Justice",
// "Immigration", "Gambling", "Controlled Substances / Drugs / Meth Act". These are
// real convictions, but none of them lands cleanly on a consumer-facing issue in the
// v1 taxonomy, and inventing a mapping would mislead.
var crimeIssues = map[string][]string{
	"Fraud - General":                       {"consumer.fraud_deception"},
	"Fraud - Health Care":                   {"consumer.fraud_deception"},
	"Fraud - Securities":                    {"gov.securities_fraud"},
	"Fraud - Accounting":                    {"gov.securities_fraud"},
	"Fraud - Tax":                           {"gov.tax_avoidance"},
	"Environmental":                         {"env.pollution"},
	"Act to Prevent Pollution from Ships":   {"env.pollution"},
	"Wildlife":                              {"env.deforestation_biodiversity"},
	"Antitrust":                             {"gov.antitrust"},
	"FCPA":                                  {"gov.bribery_corruption"},
	"Bribery":                               {"gov.bribery_corruption"},
	"Kickbacks":                             {"gov.bribery_corruption"},
	"Money Laundering":                      {"gov.bribery_corruption"},
	"Bank Secrecy Act":                      {"gov.bribery_corruption"},
	"Import / Export":                       {"hr.conflict_sanctions"},
	"Import/Export":                         {"hr.conflict_sanctions"},
	"OSHA / Workplace Safety / Mine Safety": {"labor.worker_safety"},
	"FDCA / Pharma":                         {"consumer.product_safety"},
	"Food":                                  {"consumer.product_safety"},
}

// Parse streams one incident per registry row.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		f, ok := batch.File("cases")
		if !ok {
			yield(nil, fmt.Errorf("no cases file in batch"))
			return
		}
		reader, cols, closer, err := sources.OpenCSV(f.Path, ',')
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
				if !yield(nil, fmt.Errorf("row %d: %w", i, err)) {
					return
				}
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			row := sources.NewRow(rec, cols)
			incident, err := s.incident(row, f.ID, i)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			if !yield(incident, nil) {
				return
			}
		}
	}
}

func (s *Source) incident(row sources.Row, rawFileID int64, line int) (sources.IncidentRecord, error) {
	company := row.Str("COMPANY")
	if company == "" {
		return sources.IncidentRecord{}, fmt.Errorf("row %d has no COMPANY", line)
	}

	crime := row.Str("PRIMARY_CRIME_CODE")
	issues, ok := crimeIssues[crime]
	if !ok {
		// A deliberate drop, not a failure: see crimeIssues for why these codes have
		// no honest home in the v1 taxonomy.
		return sources.IncidentRecord{}, sources.Skip(
			"row %d (%s): crime code %q has no issue mapping", line, company, crime)
	}

	disposition := row.Str("DISPOSITION_TYPE")
	status, ok := dispositions[disposition]
	if !ok {
		// An unrecorded disposition means the case exists but its outcome is not
		// stated: `charged` is the strongest claim the record supports.
		status = db.StatusCharged
	}

	announced, err := row.MustDate("DATE", "JUDGMENT_DATE", "PLEA_DATE")
	if err != nil {
		return sources.IncidentRecord{}, fmt.Errorf("row %d (%s): %w", line, company, err)
	}

	caseID := row.First("CASE_ID", "CASE_NAME")
	if caseID == "" {
		// Without the registry's own key, build one that is still stable across runs.
		caseID = fmt.Sprintf("%s|%s|%s", company, crime, announced.Format("2006-01-02"))
	}

	// Payments: TOTAL_PAYMENT is the registry's all-in figure; the components are
	// summed only when it is absent.
	penalty := row.Float("TOTAL_PAYMENT")
	if penalty == nil {
		var sum float64
		var found bool
		for _, col := range []string{"FINE", "FORFEITURE_DISGORGEMENT", "RESTITUTION",
			"ADDITIONAL_REGULATORY_FINE_OR_PAYMENT", "COMMUNITY_SERVICE_OR_OTHER"} {
			if v := row.Float(col); v != nil {
				sum += *v
				found = true
			}
		}
		if found {
			penalty = &sum
		}
	}

	facts := score.Facts{PenaltyUSD: penalty}
	// A guilty plea or a conviction at trial is a criminal conviction, which the
	// rubric scores at its highest level (6.2).
	switch status {
	case db.StatusAdmitted, db.StatusAdjudicated:
		facts.CriminalConviction = true
	}

	caseName := row.Str("CASE_NAME")
	title := fmt.Sprintf("%s: federal %s case (%s)", company, strings.ToLower(crime),
		dispositionLabel(disposition))
	if caseName != "" {
		title = fmt.Sprintf("%s: %s", company, caseName)
	}

	summary := buildSummary(company, crime, disposition, penalty, announced)

	country := strings.ToUpper(row.Str("COUNTRY"))
	if len(country) != 2 {
		country = "US" // the registry covers US federal prosecutions
	}

	rec := sources.IncidentRecord{
		ID:           caseID,
		Title:        sources.Truncate(title, 200),
		Summary:      summary,
		Status:       status,
		Facts:        facts,
		Issues:       issues,
		AnnouncedOn:  announced,
		Agency:       "U.S. Department of Justice",
		Jurisdiction: row.Str("JURISDICTION"),
		Country:      country,
		Confidence:   1,
		// The dedupe key lets an EPA case and a registry entry for the same plea meet
		// (5.5): same company, same top-level issue, same month.
		DedupeKey: fmt.Sprintf("%s|%s|%s", strings.ToLower(company),
			topLevel(issues[0]), announced.Format("2006-01")),
		RawFileID: &rawFileID,
		Parties: []sources.PartyRecord{{
			RawName: company,
			Role:    db.RoleDefendant,
			Country: country,
			NAICS:   row.Str("NAICS"),
			Keys:    tickerKey(row.Str("TICKER")),
		}},
		Evidence: []db.Evidence{{
			URL:       recordURL,
			Publisher: strPtr("Corporate Prosecution Registry"),
			// For a structured record the quote is the record's own key fields, and
			// it is verified by construction (8.3).
			Quote:    recordQuote(row, caseID),
			Verified: true,
		}},
	}
	if d := row.Date("JUDGMENT_DATE"); d != nil {
		rec.OccurredTo = d
	}
	return rec, nil
}

// recordQuote reproduces the registry fields this incident was built from, so a
// reader can check the claim against the dataset.
func recordQuote(row sources.Row, caseID string) string {
	parts := []string{"CASE_ID=" + caseID}
	for _, col := range []string{"COMPANY", "CASE_NAME", "DISPOSITION_TYPE",
		"PRIMARY_CRIME_CODE", "JURISDICTION", "DATE", "TOTAL_PAYMENT"} {
		if v := row.Str(col); v != "" {
			parts = append(parts, col+"="+v)
		}
	}
	return strings.Join(parts, "; ")
}

func buildSummary(company, crime, disposition string, penalty *float64, announced time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s in a federal %s case", company,
		dispositionVerb(disposition), strings.ToLower(crime))
	if penalty != nil && *penalty > 0 {
		fmt.Fprintf(&b, " with payments of $%s", humanUSD(*penalty))
	}
	fmt.Fprintf(&b, " (%s).", announced.Format("January 2006"))
	return sources.Truncate(b.String(), 60*8)
}

func dispositionVerb(d string) string {
	switch d {
	case "plea":
		return "pleaded guilty"
	case "trial":
		return "was convicted at trial"
	case "NP":
		return "entered a non-prosecution agreement"
	case "DP":
		return "entered a deferred prosecution agreement"
	case "dismissal", "comp_dism":
		return "had the case dismissed"
	case "declination":
		return "was not prosecuted"
	case "acq":
		return "was acquitted"
	case "pardon":
		return "was pardoned"
	default:
		return "was charged"
	}
}

func dispositionLabel(d string) string {
	if d == "" {
		return "disposition not recorded"
	}
	return d
}

func topLevel(issue string) string {
	if i := strings.IndexByte(issue, '.'); i > 0 {
		return issue[:i]
	}
	return issue
}

func tickerKey(ticker string) map[string]string {
	ticker = strings.ToUpper(strings.TrimSpace(ticker))
	if ticker == "" || ticker == "N/A" {
		return nil
	}
	return map[string]string{db.SchemeTicker: ticker}
}

func humanUSD(v float64) string {
	switch {
	case v >= 1e9:
		return fmt.Sprintf("%.1f billion", v/1e9)
	case v >= 1e6:
		return fmt.Sprintf("%.1f million", v/1e6)
	default:
		return fmt.Sprintf("%.0f", v)
	}
}

func strPtr(s string) *string { return &s }
