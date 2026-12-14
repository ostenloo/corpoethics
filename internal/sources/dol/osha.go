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

var (
	oshaAgency        = envOr("DOL_OSHA_AGENCY", "osha")
	oshaInspectionSet = envOr("DOL_OSHA_INSPECTION_DATASET", "inspection")
	oshaViolationSet  = envOr("DOL_OSHA_VIOLATION_DATASET", "violation")
	oshaInjurySet     = envOr("DOL_OSHA_INJURY_DATASET", "accident_injury")
)

// The columns each mapping reads. `fields` is the only payload lever the portal
// offers, and the inspection table carries 36 columns of which 8 are used.
var (
	inspectionFields = []string{
		"activity_nr", "estab_name", "site_state", "naics_code", "sic_code",
		"insp_type", "open_date", "case_mod_date", "close_conf_date", "close_case_date",
	}
	violationFields = []string{
		"activity_nr", "citation_id", "delete_flag", "viol_type", "issuance_date",
		"current_penalty", "initial_penalty", "nr_instances", "nr_exposed", "gravity",
		"final_order_date",
	}
	injuryFields = []string{
		"activity_nr", "rel_insp_nr", "summary_nr", "degree_of_inj", "event_date",
		"nature_of_inj",
	}
)

// OSHA is the worker-safety ingester. An inspection becomes an incident only when it
// produced violations: an inspection that found nothing is not something a company
// did (spec 4).
type OSHA struct {
	*sources.Base
	Log *slog.Logger
}

// NewOSHA builds the OSHA adapter.
func NewOSHA(base *sources.Base, log *slog.Logger) *OSHA {
	return &OSHA{Base: base, Log: log}
}

// Name implements sources.Source.
func (s *OSHA) Name() string { return "osha" }

// License implements sources.Source.
func (s *OSHA) License() sources.License {
	return sources.License{SPDXID: "public-domain",
		Attribution: "U.S. Department of Labor, OSHA enforcement data (public domain)",
		URL:         "https://enforcedata.dol.gov/views/data_catalogs.php"}
}

// Schedule implements sources.Source: weekly.
func (s *OSHA) Schedule() string { return "0 6 * * 2" }

// Fetch pulls inspections, violations, and accident_injury pages. When any walk
// is incomplete (e.g. rate-limited or capped), Fetch includes prior raw files so
// Parse can emit incidents from all completed pages seen so far and marks the
// batch Partial so the run is recorded as `partial` rather than `failed` (spec v6 §2.1).
func (s *OSHA) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	var dbHandle *db.DB
	if s.Loader != nil {
		dbHandle = s.Loader.DB
	}
	c := newClient(s.Store, dbHandle, s.Log, s.Name(), s.RunID)

	inspFiles, inspDone, inspErr := c.fetchDataset(ctx, oshaAgency, oshaInspectionSet,
		"inspections", inspectionFields, since)
	if inspErr != nil {
		s.Log.Warn("osha inspections walk incomplete", "files", len(inspFiles), "err", inspErr)
	}
	batch.Files = append(batch.Files, inspFiles...)

	violFiles, violDone, violErr := c.fetchDataset(ctx, oshaAgency, oshaViolationSet,
		"violations", violationFields, since)
	if violErr != nil {
		s.Log.Warn("osha violations walk incomplete", "files", len(violFiles), "err", violErr)
	}
	batch.Files = append(batch.Files, violFiles...)

	injFiles, injDone, injErr := c.fetchDataset(ctx, oshaAgency, oshaInjurySet,
		"injuries", injuryFields, since)
	if injErr != nil {
		s.Log.Warn("osha accident_injury walk incomplete", "files", len(injFiles), "err", injErr)
	}
	batch.Files = append(batch.Files, injFiles...)

	if !inspDone || !violDone || !injDone {
		batch.Partial = true
	}

	// Include previously fetched raw files so partial walks across nights join
	// completed inspection pages against violations and injuries seen so far.
	if dbHandle != nil {
		if prior, err := dbHandle.RawFilesForSource(ctx, s.Name()); err == nil {
			seen := make(map[string]bool, len(batch.Files))
			for _, f := range batch.Files {
				seen[f.Path] = true
			}
			for _, pf := range prior {
				if seen[pf.Path] {
					continue
				}
				if _, statErr := os.Stat(pf.Path); statErr != nil {
					continue
				}
				tag := oshaTagFromURL(pf.URL)
				if tag == "" {
					continue
				}
				seen[pf.Path] = true
				batch.Files = append(batch.Files, sources.RawFile{
					ID:   pf.ID,
					URL:  pf.URL,
					Path: pf.Path,
					Tag:  tag,
				})
			}
		}
	}

	if len(batch.Files) == 0 {
		if inspErr != nil {
			return batch, inspErr
		}
		if violErr != nil {
			return batch, fmt.Errorf("violations: %w", violErr)
		}
		if injErr != nil {
			return batch, fmt.Errorf("accident_injury: %w", injErr)
		}
	}
	return batch, nil
}

func oshaTagFromURL(rawURL string) string {
	switch {
	case strings.Contains(rawURL, "/"+oshaInspectionSet):
		return "inspections"
	case strings.Contains(rawURL, "/"+oshaViolationSet):
		return "violations"
	case strings.Contains(rawURL, "/"+oshaInjurySet):
		return "injuries"
	default:
		return ""
	}
}

// injurySummary aggregates accident_injury rows per inspection activity_nr.
type injurySummary struct {
	Deaths          int
	SeriousInjuries int
}

// violationSummary is what the violations of one inspection add up to.
type violationSummary struct {
	Count           int
	Penalty         float64
	WillfulOrRepeat bool
	Serious         bool
	MaxGravity      int
	Types           map[string]int
	FirstIssuedOn   *time.Time
}

// Parse joins violations and accident_injury rows onto inspections and emits one
// incident per inspection that produced at least one violation.
func (s *OSHA) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		violations, err := s.readViolations(batch)
		if err != nil {
			yield(nil, err)
			return
		}
		injuries, err := s.readInjuries(batch)
		if err != nil {
			yield(nil, err)
			return
		}
		s.Log.Info("violations and injuries indexed", "source", s.Name(),
			"violation_inspections", len(violations), "injury_inspections", len(injuries))

		for _, f := range batch.FilesWithTag("inspections") {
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
				rec, err := s.incident(row, violations, injuries, f.ID)
				if err != nil {
					if !yield(nil, err) {
						return
					}
					continue
				}
				if rec == nil {
					continue // no violations: nothing happened to record
				}
				if !yield(*rec, nil) {
					return
				}
			}
		}
	}
}

func (s *OSHA) readInjuries(batch sources.RawBatch) (map[string]*injurySummary, error) {
	out := map[string]*injurySummary{}
	for _, f := range batch.FilesWithTag("injuries") {
		raw, err := os.ReadFile(f.Path)
		if err != nil {
			return out, err
		}
		page, err := rows(raw)
		if err != nil {
			return out, fmt.Errorf("read %s: %w", f.Path, err)
		}
		for _, row := range page {
			activity := field(row, "rel_insp_nr", "activity_nr", "activity_no", "inspection_number")
			if activity == "" {
				continue
			}
			deg := strings.TrimSpace(field(row, "degree_of_inj", "degree_of_injury"))
			if deg == "" {
				continue
			}
			inj := out[activity]
			if inj == nil {
				inj = &injurySummary{}
				out[activity] = inj
			}
			// OSHA degree_of_inj: 1 = Fatality, 2 = Hospitalized injury, 3 = Non-hospitalized.
			switch {
			case deg == "1" || strings.EqualFold(deg, "fatality") || strings.EqualFold(deg, "fatal"):
				inj.Deaths++
			case deg == "2" || strings.EqualFold(deg, "hospitalized") || strings.Contains(strings.ToLower(deg), "hospital"):
				inj.SeriousInjuries++
			}
		}
	}
	return out, nil
}

func (s *OSHA) readViolations(batch sources.RawBatch) (map[string]*violationSummary, error) {
	out := map[string]*violationSummary{}
	for _, f := range batch.FilesWithTag("violations") {
		raw, err := os.ReadFile(f.Path)
		if err != nil {
			return out, err
		}
		page, err := rows(raw)
		if err != nil {
			return out, fmt.Errorf("read %s: %w", f.Path, err)
		}
		for _, row := range page {
			activity := field(row, "activity_nr", "activity_no", "inspection_number")
			if activity == "" {
				continue
			}
			v := out[activity]
			if v == nil {
				v = &violationSummary{Types: map[string]int{}}
				out[activity] = v
			}
			v.Count += maxInt(1, fieldInt(row, "nr_instances", "instances"))
			if p := fieldFloat(row, "current_penalty", "penalty_current",
				"initial_penalty", "penalty_initial"); p != nil {
				v.Penalty += *p
			}
			// viol_type: W willful, R repeat, S serious, O other.
			vt := strings.ToUpper(field(row, "viol_type", "violation_type", "gravity_type"))
			if vt != "" {
				v.Types[vt]++
			}
			switch {
			case strings.HasPrefix(vt, "W"), strings.HasPrefix(vt, "R"):
				v.WillfulOrRepeat = true
			case strings.HasPrefix(vt, "S"):
				v.Serious = true
			}
			if g := fieldInt(row, "gravity"); g > v.MaxGravity {
				v.MaxGravity = g
			}
			if d := fieldDate(row, "issuance_date", "issue_date"); d != nil &&
				(v.FirstIssuedOn == nil || d.Before(*v.FirstIssuedOn)) {
				v.FirstIssuedOn = d
			}
		}
	}
	return out, nil
}

func (s *OSHA) incident(row map[string]any, violations map[string]*violationSummary, injuries map[string]*injurySummary, rawFileID int64) (*sources.IncidentRecord, error) {
	activity := field(row, "activity_nr", "activity_no", "inspection_number")
	if activity == "" {
		return nil, fmt.Errorf("inspection row has no activity number")
	}
	v := violations[activity]
	if v == nil || v.Count == 0 {
		// An inspection that found nothing is not an incident.
		return nil, nil
	}

	establishment := field(row, "estab_name", "establishment_name", "company_name")
	if establishment == "" {
		return nil, fmt.Errorf("inspection %s names no establishment", activity)
	}

	opened := fieldDate(row, "open_date", "opened_date")
	announced := v.FirstIssuedOn
	if announced == nil {
		announced = fieldDate(row, "case_mod_date", "close_conf_date", "close_case_date")
	}
	if announced == nil {
		announced = opened
	}
	if announced == nil {
		return nil, fmt.Errorf("inspection %s has no usable date", activity)
	}

	penalty := v.Penalty
	if penalty == 0 {
		if p := fieldFloat(row, "total_current_penalty", "current_penalty"); p != nil {
			penalty = *p
		}
	}

	// Fatalities and serious injuries come from explicit inspection fields or
	// the joined accident_injury table (spec v6 §2.1).
	deaths := fieldInt(row, "nr_fatalities", "fatality_count", "fatalities")
	seriousInjuries := 0
	if inj := injuries[activity]; inj != nil {
		if inj.Deaths > deaths {
			deaths = inj.Deaths
		}
		seriousInjuries = inj.SeriousInjuries
	}

	facts := score.Facts{
		Deaths:              deaths,
		SeriousInjuries:     seriousInjuries,
		OSHAWillfulOrRepeat: v.WillfulOrRepeat,
		OSHASerious:         v.Serious,
	}
	if penalty > 0 {
		facts.PenaltyUSD = &penalty
	}

	state := strings.ToUpper(field(row, "site_state", "state", "estab_state"))
	naics := field(row, "naics_code", "naics", "sic_code")

	// An OSHA citation is an agency finding. Contested citations are settled or
	// vacated later, but the dataset's own status fields are not reliable enough to
	// distinguish them, so a citation is recorded as adjudicated only when the case
	// is closed, and as charged while it is open.
	status := db.StatusCharged
	if isClosed(row) {
		status = db.StatusAdjudicated
	}

	rec := &sources.IncidentRecord{
		ID:    activity,
		Title: sources.Truncate(fmt.Sprintf("OSHA citations at %s", establishment), 200),
		Summary: sources.Truncate(fmt.Sprintf(
			"OSHA cited %s for %d violation(s)%s after an inspection opened %s.",
			establishment, v.Count, penaltyPhrase(penalty), datePhrase(opened)), 60*8),
		Status:       status,
		Facts:        facts,
		Issues:       []string{"labor.worker_safety"},
		AnnouncedOn:  *announced,
		OccurredFrom: opened,
		Agency:       "U.S. Occupational Safety and Health Administration",
		Jurisdiction: state,
		Country:      "US",
		Confidence:   1,
		DedupeKey: fmt.Sprintf("%s|labor|%s", strings.ToLower(establishment),
			announced.Format("2006-01")),
		RawFileID: &rawFileID,
		Parties: []sources.PartyRecord{{
			RawName: establishment, Role: db.RoleRespondent,
			Country: "US", NAICS: naics,
		}},
		Evidence: []db.Evidence{{
			URL:       "https://www.osha.gov/ords/imis/establishment.inspection_detail?id=" + activity,
			Publisher: strPtr("U.S. Occupational Safety and Health Administration"),
			Quote:     oshaQuote(row, activity, v, penalty),
			Verified:  true,
		}},
	}
	return rec, nil
}

func oshaQuote(row map[string]any, activity string, v *violationSummary, penalty float64) string {
	parts := []string{
		"activity_nr=" + activity,
		"estab_name=" + field(row, "estab_name", "establishment_name", "company_name"),
		fmt.Sprintf("violations=%d", v.Count),
		fmt.Sprintf("current_penalty=%.2f", penalty),
	}
	if len(v.Types) > 0 {
		var types []string
		for t, n := range v.Types {
			types = append(types, fmt.Sprintf("%s:%d", t, n))
		}
		sortStrings(types)
		parts = append(parts, "viol_type="+strings.Join(types, ","))
	}
	for _, f := range []string{"open_date", "site_state", "naics_code", "insp_type"} {
		if val := field(row, f); val != "" {
			parts = append(parts, f+"="+val)
		}
	}
	return strings.Join(parts, "; ")
}

func isClosed(row map[string]any) bool {
	if d := fieldDate(row, "close_case_date", "close_conf_date"); d != nil {
		return true
	}
	return strings.EqualFold(field(row, "case_status", "status"), "closed")
}

func penaltyPhrase(penalty float64) string {
	if penalty <= 0 {
		return ""
	}
	return fmt.Sprintf(" with $%.0f in penalties", penalty)
}

func datePhrase(d *time.Time) string {
	if d == nil {
		return "on an unrecorded date"
	}
	return d.Format("2 January 2006")
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func sortStrings(s []string) {
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func strPtr(s string) *string { return &s }
