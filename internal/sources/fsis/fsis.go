// Package fsis ingests USDA Food Safety and Inspection Service (FSIS) meat,
// poultry and egg recalls into `consumer.product_safety` (spec v6 §4.3).
package fsis

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const (
	defaultAPIURL = "https://www.fsis.usda.gov/fsis/api/recall/v/1"
	recallHomeURL = "https://www.fsis.usda.gov/recalls"
)

// Source is the USDA FSIS recall adapter.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the FSIS adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	if base != nil && base.Store != nil {
		base.Store.Limit("www.fsis.usda.gov", 1, 1)
	}
	return &Source{Base: base, Log: log}
}

func (s *Source) Name() string { return "fsis" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Department of Agriculture, Food Safety and Inspection Service (FSIS) Recall API (public domain)",
		URL:         recallHomeURL,
	}
}

func (s *Source) Schedule() string { return "0 7 * * 1" }

// Fetch downloads the full FSIS recall JSON response (or reads FSIS_JSON_PATH).
func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if local := strings.TrimSpace(os.Getenv("FSIS_JSON_PATH")); local != "" {
		if _, err := os.Stat(local); err != nil {
			return batch, fmt.Errorf("FSIS_JSON_PATH %q: %w", local, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "recalls", Path: local})
		return batch, nil
	}
	url := strings.TrimSpace(os.Getenv("FSIS_API_URL"))
	if url == "" {
		url = defaultAPIURL
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url, sources.FetchOptions{
		Tag: "recalls",
		Ext: ".json",
	})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

// Parse reads the FSIS recall JSON array and emits one IncidentRecord per recall
// (skipping public health alerts that are not recalls).
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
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
			var items []map[string]any
			if err := json.Unmarshal(raw, &items); err != nil {
				yield(nil, fmt.Errorf("decode %s: %w", f.Path, err))
				return
			}
			for _, row := range items {
				if err := ctx.Err(); err != nil {
					yield(nil, err)
					return
				}
				rec, ok := parseRecall(row, f.ID)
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

func parseRecall(row map[string]any, rawFileID int64) (sources.IncidentRecord, bool) {
	// Skip public health alerts that are not recalls (spec v6 §4.3).
	recallType := strings.ToLower(strField(row, "field_recall_type", "recall_type"))
	if strings.Contains(recallType, "public health alert") || strings.Contains(recallType, "pha") {
		return sources.IncidentRecord{}, false
	}
	if strings.EqualFold(strField(row, "field_active_notice"), "public health alert") {
		return sources.IncidentRecord{}, false
	}

	recallNum := strField(row, "field_recall_number", "recall_number")
	estab := strField(row, "field_establishment", "establishment")
	dateStr := strField(row, "field_recall_date", "recall_date")
	if recallNum == "" || estab == "" || dateStr == "" {
		return sources.IncidentRecord{}, false
	}
	// PHA numbers sometimes start with "PHA-".
	if strings.HasPrefix(strings.ToUpper(recallNum), "PHA") {
		return sources.IncidentRecord{}, false
	}
	announced, err := sources.ParseDate(dateStr)
	if err != nil {
		return sources.IncidentRecord{}, false
	}

	recallClass := strField(row, "field_recall_classification", "recall_classification", "field_recall_class")
	reason := strField(row, "field_recall_reason", "recall_reason")
	title := strField(row, "field_title", "title")
	if title == "" {
		title = fmt.Sprintf("USDA FSIS recall %s: %s", recallNum, estab)
	}
	estNum := strField(row, "field_est_number", "est_number", "establishment_number")
	state := strings.ToUpper(strField(row, "field_states", "states", "field_state"))
	if len(state) > 2 {
		state = ""
	}
	urlStr := strField(row, "field_recall_url", "recall_url")
	if urlStr == "" {
		urlStr = recallHomeURL
	} else if strings.HasPrefix(urlStr, "/") {
		urlStr = "https://www.fsis.usda.gov" + urlStr
	}

	// Only set Deaths / SeriousInjuries when explicitly stated; recall class alone
	// does NOT set severity facts (spec v6 §4.3).
	facts := score.Facts{
		Deaths:          intField(row, "deaths", "field_deaths"),
		SeriousInjuries: intField(row, "serious_injuries", "hospitalizations", "field_hospitalizations"),
	}

	summary := strField(row, "field_summary", "summary")
	if summary == "" {
		summary = fmt.Sprintf("%s issued USDA FSIS recall %s (%s).", estab, recallNum, reason)
	}
	if isClassI(recallClass) {
		summary = "[class_i] " + summary
	}

	var keys map[string]string
	if estNum != "" {
		keys = map[string]string{"fsis_est": estNum}
	}
	var rfPtr *int64
	if rawFileID > 0 {
		rfPtr = &rawFileID
	}
	pub := "U.S. Department of Agriculture, FSIS"
	quote := fmt.Sprintf("recall_number=%s; establishment=%s; class=%s; reason=%s; date=%s",
		recallNum, estab, recallClass, reason, announced.Format("2006-01-02"))

	return sources.IncidentRecord{
		ID:           "fsis:" + recallNum,
		Title:        sources.Truncate(title, 200),
		Summary:      sources.Truncate(summary, 500),
		Status:       db.StatusSettled,
		Facts:        facts,
		Issues:       []string{"consumer.product_safety"},
		AnnouncedOn:  announced,
		Agency:       "USDA FSIS",
		Jurisdiction: state,
		Country:      "US",
		Confidence:   1.0,
		DedupeKey:    fmt.Sprintf("fsis|%s|%s", strings.ToLower(estab), announced.Format("2006-01")),
		RawFileID:    rfPtr,
		Parties: []sources.PartyRecord{{
			RawName: estab,
			Role:    db.RoleRespondent,
			Country: "US",
			Keys:    keys,
		}},
		Evidence: []db.Evidence{{
			URL:       urlStr,
			Publisher: &pub,
			Quote:     sources.Truncate(quote, 1000),
			Verified:  true,
			RawFileID: rfPtr,
		}},
	}, true
}

func isClassI(c string) bool {
	u := strings.ToUpper(strings.TrimSpace(c))
	return u == "CLASS I" || u == "HIGH - CLASS I" || u == "I" || strings.HasPrefix(u, "CLASS I ")
}

func strField(row map[string]any, names ...string) string {
	for _, n := range names {
		if v, ok := row[n]; ok && v != nil {
			s := strings.TrimSpace(sources.CleanUTF8(fmt.Sprint(v)))
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

func intField(row map[string]any, names ...string) int {
	for _, n := range names {
		if s := strField(row, n); s != "" {
			if v, err := strconv.Atoi(s); err == nil && v > 0 {
				return v
			}
		}
	}
	return 0
}
