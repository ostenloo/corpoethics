// Package cpsc ingests U.S. Consumer Product Safety Commission recalls from the
// official SaferProducts REST API (spec v2 §B.1).
//
// CPSC covers consumer goods openFDA does not (toys, appliances, furniture,
// electronics, children's products) and maps to `consumer.product_safety`.
package cpsc

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const (
	apiBaseURL  = "https://www.saferproducts.gov/RestWebServices/Recall"
	backfillYrs = 10
)

// Source is the CPSC recall ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

func New(base *sources.Base, log *slog.Logger) *Source {
	return &Source{Base: base, Log: log}
}

func (s *Source) Name() string { return "cpsc" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Consumer Product Safety Commission recalls (public domain)",
		URL:         "https://www.saferproducts.gov",
	}
}

func (s *Source) Schedule() string { return "0 7 * * 3" }

// Fetch pulls recalls in annual date windows on a cold backfill (so each JSON payload
// stays small) or from `since` on an incremental refresh.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	now := time.Now().UTC()

	if !since.IsZero() {
		start := since.AddDate(0, 0, -7).Format("2006-01-02")
		url := fmt.Sprintf("%s?format=json&RecallDateStart=%s", apiBaseURL, start)
		f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url, sources.FetchOptions{
			Tag: "recalls-inc-" + start,
			Ext: ".json",
		})
		if err != nil {
			return batch, err
		}
		batch.Files = append(batch.Files, f)
		return batch, nil
	}

	startYear := now.Year() - backfillYrs
	for yr := startYear; yr <= now.Year(); yr++ {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		from := fmt.Sprintf("%d-01-01", yr)
		to := fmt.Sprintf("%d-12-31", yr)
		url := fmt.Sprintf("%s?format=json&RecallDateStart=%s&RecallDateEnd=%s", apiBaseURL, from, to)
		f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url, sources.FetchOptions{
			Tag: fmt.Sprintf("recalls-%d", yr),
			Ext: ".json",
		})
		if err != nil {
			return batch, fmt.Errorf("fetch CPSC %d: %w", yr, err)
		}
		batch.Files = append(batch.Files, f)
	}
	return batch, nil
}

type recallJSON struct {
	RecallID      int           `json:"RecallID"`
	RecallNumber  string        `json:"RecallNumber"`
	RecallDate    string        `json:"RecallDate"`
	Title         string        `json:"Title"`
	Description   string        `json:"Description"`
	URL           string        `json:"URL"`
	Manufacturers []namedItem   `json:"Manufacturers"`
	Importers     []namedItem   `json:"Importers"`
	Distributors  []namedItem   `json:"Distributors"`
	Products      []productItem `json:"Products"`
	Injuries      []namedItem   `json:"Injuries"`
	Hazards       []namedItem   `json:"Hazards"`
}

type namedItem struct {
	Name string `json:"Name"`
}

type productItem struct {
	Name          string `json:"Name"`
	NumberOfUnits string `json:"NumberOfUnits"`
}

// Parse turns CPSC JSON recall arrays into IncidentRecords for consumer.product_safety.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		seen := map[int]bool{}
		for _, f := range batch.Files {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			raw, err := os.ReadFile(f.Path)
			if err != nil {
				yield(nil, err)
				return
			}
			var items []recallJSON
			if err := json.Unmarshal(raw, &items); err != nil {
				yield(nil, fmt.Errorf("decode %s: %w", f.Tag, err))
				return
			}
			for _, it := range items {
				if it.RecallID == 0 || seen[it.RecallID] {
					continue
				}
				seen[it.RecallID] = true
				rec, ok := toIncident(it, f.ID)
				if !ok {
					continue
				}
				if !yield(rec, nil) {
					return
				}
			}
		}
	}
}

func toIncident(it recallJSON, rawFileID int64) (sources.IncidentRecord, bool) {
	title := strings.TrimSpace(sources.CleanUTF8(it.Title))
	if title == "" {
		return sources.IncidentRecord{}, false
	}
	announced, ok := parseRecallDate(it.RecallDate)
	if !ok {
		return sources.IncidentRecord{}, false
	}

	parties := extractParties(it)
	if len(parties) == 0 {
		return sources.IncidentRecord{}, false
	}

	units := sumUnits(it.Products)
	deaths, serious := parseInjurySignals(it.Injuries)
	facts := score.Facts{
		Deaths:          deaths,
		SeriousInjuries: serious,
	}
	if units > 0 {
		facts.AffectedCount = &units
	}

	urlStr := strings.TrimSpace(it.URL)
	if urlStr == "" {
		urlStr = fmt.Sprintf("https://www.cpsc.gov/Recalls?recall_number=%s", it.RecallNumber)
	}
	pub := "CPSC"
	quote := buildQuote(title, it.Hazards, it.Products)

	var rfID *int64
	if rawFileID > 0 {
		rfID = &rawFileID
	}

	return sources.IncidentRecord{
		ID:          fmt.Sprintf("cpsc:%d", it.RecallID),
		Title:       title,
		Summary:     truncate(strings.TrimSpace(sources.CleanUTF8(it.Description)), 500),
		Status:      db.StatusSettled,
		Facts:       facts,
		Issues:      []string{"consumer.product_safety"},
		AnnouncedOn: announced,
		Agency:      "CPSC",
		Country:     "US",
		Confidence:  1.0,
		DedupeKey:   fmt.Sprintf("cpsc:%s", it.RecallNumber),
		Parties:     parties,
		Evidence: []db.Evidence{{
			URL:         urlStr,
			Publisher:   &pub,
			PublishedOn: &announced,
			Quote:       quote,
			Verified:    true,
			RawFileID:   rfID,
		}},
		RawFileID: rfID,
	}, true
}

func parseRecallDate(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{"2006-01-02T15:04:05", time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

var titleRecallsRe = regexp.MustCompile(`(?i)^(.+?)\s+recalls?\b`)

func extractParties(it recallJSON) []sources.PartyRecord {
	seen := map[string]bool{}
	var out []sources.PartyRecord
	add := func(name string) {
		name = strings.TrimSpace(sources.CleanUTF8(name))
		if name == "" || len(name) > 160 {
			return
		}
		key := strings.ToLower(name)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, sources.PartyRecord{
			RawName: name,
			Role:    db.RoleRespondent,
			Country: "US",
		})
	}
	for _, m := range it.Manufacturers {
		add(m.Name)
	}
	for _, m := range it.Importers {
		add(m.Name)
	}
	for _, m := range it.Distributors {
		add(m.Name)
	}
	if len(out) == 0 {
		if m := titleRecallsRe.FindStringSubmatch(it.Title); m != nil {
			add(m[1])
		}
	}
	return out
}

var unitsRe = regexp.MustCompile(`(?i)([0-9][0-9,]*(?:\.[0-9]+)?)\s*(million|thousand)?`)

// ParseUnits extracts a numeric unit count from phrases like "About 14,000" or "1.2 million".
func ParseUnits(raw string) int {
	m := unitsRe.FindStringSubmatch(raw)
	if m == nil {
		return 0
	}
	numStr := strings.ReplaceAll(m[1], ",", "")
	v, err := strconv.ParseFloat(numStr, 64)
	if err != nil || v <= 0 {
		return 0
	}
	switch strings.ToLower(m[2]) {
	case "million":
		v *= 1_000_000
	case "thousand":
		v *= 1_000
	}
	return int(v)
}

func sumUnits(prods []productItem) int {
	total := 0
	for _, p := range prods {
		total += ParseUnits(p.NumberOfUnits)
	}
	return total
}

var noInjuryRe = regexp.MustCompile(`(?i)\bno\s+(?:injuries|deaths|incidents)\b|\bnone\s+reported\b`)
var deathRe = regexp.MustCompile(`(?i)\b(?:death|deaths|died|fatal|fatality|fatalities)\b`)
var seriousRe = regexp.MustCompile(`(?i)\b(?:burn|burns|hospital|fracture|amputation|laceration|concussion|choking|serious injur)\b`)

func parseInjurySignals(injuries []namedItem) (deaths, serious int) {
	for _, it := range injuries {
		txt := strings.TrimSpace(it.Name)
		if txt == "" || noInjuryRe.MatchString(txt) {
			continue
		}
		if deathRe.MatchString(txt) {
			deaths = 1
		}
		if seriousRe.MatchString(txt) {
			serious = 1
		}
	}
	return deaths, serious
}

func buildQuote(title string, hazards []namedItem, prods []productItem) string {
	parts := []string{title}
	if len(hazards) > 0 && strings.TrimSpace(hazards[0].Name) != "" {
		parts = append(parts, strings.TrimSpace(sources.CleanUTF8(hazards[0].Name)))
	}
	if len(prods) > 0 && strings.TrimSpace(prods[0].NumberOfUnits) != "" {
		parts = append(parts, "Units: "+strings.TrimSpace(sources.CleanUTF8(prods[0].NumberOfUnits)))
	}
	return truncate(strings.Join(parts, " — "), 400)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return strings.TrimSpace(s[:max-1]) + "…"
}
