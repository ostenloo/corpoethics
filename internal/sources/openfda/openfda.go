// Package openfda ingests FDA enforcement reports (food, drug and device recalls),
// the product-safety source for v1 (spec 3).
package openfda

import (
	"context"
	"encoding/json"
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

// endpoints confirmed 2026-12-07. openFDA allows 240 requests a minute without a key
// and pages with skip/limit up to 1,000 per request.
var endpoints = map[string]string{
	"food":   "https://api.fda.gov/food/enforcement.json",
	"drug":   "https://api.fda.gov/drug/enforcement.json",
	"device": "https://api.fda.gov/device/enforcement.json",
}

const pageSize = 1000

// maxSkip is openFDA's hard paging ceiling: beyond 25,000 records the API requires a
// search key rather than a skip offset, so the adapter windows by date instead.
const maxSkip = 25000

// Source is the openFDA ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	base.Store.Limit("api.fda.gov", 3, 3)
	return &Source{Base: base, Log: log}
}

// Name implements sources.Source.
func (s *Source) Name() string { return "openfda" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{SPDXID: "public-domain",
		Attribution: "U.S. Food and Drug Administration, openFDA enforcement reports (public domain)",
		URL:         "https://open.fda.gov"}
}

// Schedule implements sources.Source: weekly.
func (s *Source) Schedule() string { return "0 7 * * 2" }

// dateWindow is an inclusive YYYYMMDD range queried against openFDA's report_date.
type dateWindow struct {
	From time.Time
	To   time.Time
}

// buildWindows partitions [start, end] into <= 1-year windows so historical backfills
// for food, drug, and device stay well under openFDA's 25,000 skip ceiling (spec v2 §B.1).
func buildWindows(start, end time.Time) []dateWindow {
	if end.Before(start) {
		return nil
	}
	// openFDA enforcement reports start in 2012; group anything earlier into one bucket.
	var out []dateWindow
	cur := start
	cutoff := time.Date(2012, 1, 1, 0, 0, 0, 0, time.UTC)
	if cur.Before(cutoff) {
		preEnd := cutoff.AddDate(0, 0, -1)
		if preEnd.After(end) {
			preEnd = end
		}
		out = append(out, dateWindow{From: cur, To: preEnd})
		cur = cutoff
	}
	for !cur.After(end) {
		winEnd := time.Date(cur.Year(), 12, 31, 0, 0, 0, 0, time.UTC)
		if winEnd.After(end) {
			winEnd = end
		}
		out = append(out, dateWindow{From: cur, To: winEnd})
		cur = winEnd.AddDate(0, 0, 1)
	}
	return out
}

// splitWindow bisects a window when a single slice still exceeds maxSkip.
func splitWindow(w dateWindow) (dateWindow, dateWindow, bool) {
	days := int(w.To.Sub(w.From).Hours() / 24)
	if days < 1 {
		return w, w, false
	}
	mid := w.From.AddDate(0, 0, days/2)
	return dateWindow{From: w.From, To: mid}, dateWindow{From: mid.AddDate(0, 0, 1), To: w.To}, true
}

// Fetch pages each enforcement endpoint using date windows small enough to stay under
// the 25,000 skip ceiling (spec v2 §B.1). Incremental runs overlap by 7 days.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}

	start := time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC)
	if !since.IsZero() && since.Year() > 1960 {
		// Overlap by a week: reports are revised after publication.
		start = since.UTC().AddDate(0, 0, -7)
	}
	end := time.Now().UTC().AddDate(0, 0, 1)
	apiKey := strings.TrimSpace(os.Getenv("OPENFDA_API_KEY"))

	for kind, base := range endpoints {
		queue := buildWindows(start, end)
		for len(queue) > 0 {
			w := queue[0]
			queue = queue[1:]
			fromStr := w.From.Format("20060102")
			toStr := w.To.Format("20060102")

			var winFiles []sources.RawFile
			hitCap := false
			for skip := 0; skip < maxSkip; skip += pageSize {
				url := fmt.Sprintf("%s?search=report_date:[%s+TO+%s]&limit=%d&skip=%d",
					base, fromStr, toStr, pageSize, skip)
				if apiKey != "" {
					url += "&api_key=" + apiKey
				}
				body, err := s.Store.GetJSON(ctx, url)
				if err != nil {
					// openFDA answers 404 for a search with no results, which is the
					// normal end of a page walk rather than a failure.
					if strings.Contains(err.Error(), "404") {
						break
					}
					return batch, fmt.Errorf("%s recalls [%s..%s]: %w", kind, fromStr, toStr, err)
				}
				var page response
				if err := json.Unmarshal(body, &page); err != nil {
					return batch, fmt.Errorf("decode %s page: %w", kind, err)
				}
				// If the window's total exceeds maxSkip and can be split, bisect it
				// before storing partial pages so nothing past skip=25,000 is lost.
				if skip == 0 && page.Meta.Results.Total > maxSkip {
					if left, right, ok := splitWindow(w); ok {
						s.Log.Info("splitting dense openFDA window",
							"source", s.Name(), "kind", kind,
							"from", fromStr, "to", toStr, "total", page.Meta.Results.Total)
						queue = append([]dateWindow{left, right}, queue...)
						hitCap = true
						break
					}
				}
				if len(page.Results) == 0 {
					break
				}
				f, err := s.Store.Save(ctx, s.Name(), s.RunID,
					fmt.Sprintf("%s?from=%s&to=%s&skip=%d", base, fromStr, toStr, skip), body,
					sources.FetchOptions{Tag: "recalls:" + kind, Ext: ".json"})
				if err != nil {
					return batch, err
				}
				winFiles = append(winFiles, f)
				s.Log.Info("fetched recalls", "source", s.Name(), "kind", kind,
					"from", fromStr, "to", toStr, "skip", skip, "rows", len(page.Results))
				if len(page.Results) < pageSize {
					break
				}
			}
			if !hitCap {
				batch.Files = append(batch.Files, winFiles...)
			}
		}
	}
	return batch, nil
}

type response struct {
	Meta struct {
		Results struct {
			Total int `json:"total"`
		} `json:"results"`
	} `json:"meta"`
	Results []recall `json:"results"`
}

// recall is one enforcement report.
type recall struct {
	RecallNumber         string `json:"recall_number"`
	EventID              any    `json:"event_id"`
	RecallingFirm        string `json:"recalling_firm"`
	Classification       string `json:"classification"`
	Status               string `json:"status"`
	ProductType          string `json:"product_type"`
	ProductDescription   string `json:"product_description"`
	ReasonForRecall      string `json:"reason_for_recall"`
	VoluntaryMandated    string `json:"voluntary_mandated"`
	DistributionPattern  string `json:"distribution_pattern"`
	City                 string `json:"city"`
	State                string `json:"state"`
	Country              string `json:"country"`
	RecallInitiationDate string `json:"recall_initiation_date"`
	ReportDate           string `json:"report_date"`
	TerminationDate      string `json:"termination_date"`
	CodeInfo             string `json:"code_info"`
}

// Parse emits one incident per enforcement report.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, "recalls:") {
				continue
			}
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
			var page response
			if err := json.Unmarshal(raw, &page); err != nil {
				if !yield(nil, fmt.Errorf("decode %s: %w", f.Path, err)) {
					return
				}
				continue
			}
			kind := strings.TrimPrefix(f.Tag, "recalls:")
			for _, r := range page.Results {
				rec, err := incident(r, kind, f.ID)
				if err != nil {
					if !yield(nil, err) {
						return
					}
					continue
				}
				if !yield(rec, nil) {
					return
				}
			}
		}
	}
}

func incident(r recall, kind string, rawFileID int64) (sources.IncidentRecord, error) {
	firm := strings.TrimSpace(r.RecallingFirm)
	if firm == "" {
		return sources.IncidentRecord{}, fmt.Errorf("recall %s names no firm", r.RecallNumber)
	}
	if r.RecallNumber == "" {
		return sources.IncidentRecord{}, fmt.Errorf("recall for %s has no recall number", firm)
	}
	announced, err := sources.ParseDate(firstNonEmpty(r.ReportDate, r.RecallInitiationDate))
	if err != nil {
		return sources.IncidentRecord{}, fmt.Errorf("recall %s: %w", r.RecallNumber, err)
	}

	// A recall is a corrective action, not a finding of fault, so it is never
	// recorded as an admission of wrongdoing. An FDA-mandated recall was imposed by
	// the regulator; a firm-initiated one was resolved without any adjudication.
	status := db.StatusSettled
	if strings.Contains(strings.ToLower(r.VoluntaryMandated), "mandated") {
		status = db.StatusAdjudicated
	}

	// Classification is the FDA's assessment of risk, not of realised harm, so it
	// never sets the deaths or injuries facts: a Class I recall means a reasonable
	// probability of serious harm, not that harm occurred (6.2).
	facts := score.Facts{}

	country := "US"
	if c := countryCode(r.Country); c != "" {
		country = c
	}

	rec := sources.IncidentRecord{
		ID:           r.RecallNumber,
		Title:        sources.Truncate(fmt.Sprintf("%s recall: %s", titleCase(kind), productShort(r)), 200),
		Summary:      summarize(r, kind, announced),
		Status:       status,
		Facts:        facts,
		Issues:       []string{"consumer.product_safety"},
		AnnouncedOn:  announced,
		Agency:       "U.S. Food and Drug Administration",
		Jurisdiction: strings.ToUpper(r.State),
		Country:      country,
		Confidence:   1,
		DedupeKey: fmt.Sprintf("%s|consumer|%s", strings.ToLower(firm),
			announced.Format("2006-01")),
		RawFileID: &rawFileID,
		Parties: []sources.PartyRecord{{
			RawName: firm, Role: db.RoleRespondent, Country: country,
		}},
		Evidence: []db.Evidence{{
			URL: fmt.Sprintf("https://api.fda.gov/%s/enforcement.json?search=recall_number:%q",
				kind, r.RecallNumber),
			Publisher: strPtr("U.S. Food and Drug Administration (openFDA)"),
			Quote:     quote(r),
			Verified:  true,
		}},
	}
	if d, err := sources.ParseDate(r.RecallInitiationDate); err == nil {
		rec.OccurredFrom = &d
	}
	if d, err := sources.ParseDate(r.TerminationDate); err == nil {
		rec.OccurredTo = &d
	}
	return rec, nil
}

func quote(r recall) string {
	var parts []string
	for _, kv := range [][2]string{
		{"recall_number", r.RecallNumber}, {"recalling_firm", r.RecallingFirm},
		{"classification", r.Classification}, {"status", r.Status},
		{"product_type", r.ProductType}, {"reason_for_recall", r.ReasonForRecall},
		{"voluntary_mandated", r.VoluntaryMandated}, {"report_date", r.ReportDate},
	} {
		if v := strings.Join(strings.Fields(kv[1]), " "); v != "" {
			parts = append(parts, kv[0]+"="+v)
		}
	}
	return sources.Truncate(strings.Join(parts, "; "), 1000)
}

func summarize(r recall, kind string, announced time.Time) string {
	reason := strings.Join(strings.Fields(r.ReasonForRecall), " ")
	if reason == "" {
		reason = "no reason stated"
	}
	class := r.Classification
	if class == "" {
		class = "unclassified"
	}
	return sources.Truncate(fmt.Sprintf(
		"%s recalled a %s product (%s): %s (%s).",
		r.RecallingFirm, kind, class, reason, announced.Format("January 2006")), 60*8)
}

func productShort(r recall) string {
	desc := strings.Join(strings.Fields(r.ProductDescription), " ")
	if desc == "" {
		return r.RecallingFirm
	}
	return sources.Truncate(desc, 120)
}

// countryCode maps the country names openFDA uses onto ISO-2 codes.
var countryCodes = map[string]string{
	"united states": "US", "usa": "US", "canada": "CA", "mexico": "MX",
	"united kingdom": "GB", "germany": "DE", "france": "FR", "china": "CN",
	"japan": "JP", "india": "IN", "italy": "IT", "spain": "ES", "netherlands": "NL",
	"switzerland": "CH", "ireland": "IE", "south korea": "KR", "taiwan": "TW",
	"australia": "AU", "brazil": "BR", "israel": "IL", "belgium": "BE",
	"denmark": "DK", "sweden": "SE", "austria": "AT", "poland": "PL",
}

func countryCode(name string) string {
	return countryCodes[strings.ToLower(strings.TrimSpace(name))]
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// titleCase capitalises the first rune, which is all the product-type labels need.
func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func strPtr(s string) *string { return &s }
