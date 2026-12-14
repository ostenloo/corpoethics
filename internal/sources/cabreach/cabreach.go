// Package cabreach ingests the California Attorney General's Data Breach
// Notices list into `consumer.privacy_data` (spec v6 §4.5).
package cabreach

import (
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const (
	defaultCSVURL = "https://oag.ca.gov/privacy/databreach/list-export"
	portalURL     = "https://oag.ca.gov/privacy/databreach/list"
	notifierNote  = "Note: the California Attorney General notes that the notifying organization may not be the organization that was breached."
)

// Source is the California AG data breach adapter.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the ca_breach adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	if base != nil && base.Store != nil {
		base.Store.Limit("oag.ca.gov", 1, 1)
	}
	return &Source{Base: base, Log: log}
}

func (s *Source) Name() string { return "ca_breach" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "California Office of the Attorney General, Data Breach Reports (public records)",
		URL:         portalURL,
	}
}

func (s *Source) Schedule() string { return "0 8 * * 2" }

// Fetch downloads the CA AG full breach list CSV (or reads CA_BREACH_CSV_PATH).
func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if local := strings.TrimSpace(os.Getenv("CA_BREACH_CSV_PATH")); local != "" {
		if _, err := os.Stat(local); err != nil {
			return batch, fmt.Errorf("CA_BREACH_CSV_PATH %q: %w", local, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "ca-breach-csv", Path: local})
		return batch, nil
	}
	url := strings.TrimSpace(os.Getenv("CA_BREACH_CSV_URL"))
	if url == "" {
		url = defaultCSVURL
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url, sources.FetchOptions{
		Tag: "ca-breach-csv",
		Ext: ".csv",
	})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

// Parse reads the CA AG breach CSV and emits one IncidentRecord per notice.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		for _, f := range batch.Files {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			fh, err := os.Open(f.Path)
			if err != nil {
				yield(nil, err)
				return
			}
			err = func() error {
				defer fh.Close()
				r := csv.NewReader(fh)
				r.FieldsPerRecord = -1
				r.LazyQuotes = true
				header, err := r.Read()
				if err != nil {
					return err
				}
				col := indexHeader(header)
				for {
					if err := ctx.Err(); err != nil {
						return err
					}
					row, err := r.Read()
					if err == io.EOF {
						return nil
					}
					if err != nil {
						continue
					}
					rec, ok := parseNotice(row, col, f.ID)
					if !ok {
						continue
					}
					if !yield(rec, nil) {
						return nil
					}
				}
			}()
			if err != nil {
				yield(nil, err)
				return
			}
		}
	}
}

func parseNotice(row []string, col map[string]int, rawFileID int64) (sources.IncidentRecord, bool) {
	org := getCol(row, col, "organization name", "organization", "entity")
	reportedStr := getCol(row, col, "reported date", "date reported", "reported")
	if org == "" || reportedStr == "" {
		return sources.IncidentRecord{}, false
	}
	reported, err := sources.ParseDate(reportedStr)
	if err != nil {
		return sources.IncidentRecord{}, false
	}
	breachDatesStr := getCol(row, col, "date(s) of breach", "dates of breach", "breach date")
	occFrom, occTo := parseBreachDates(breachDatesStr)

	h := sha256.Sum256([]byte(strings.ToLower(org) + "|" + reported.Format("2006-01-02") + "|" + breachDatesStr))
	recID := "ca_breach:" + hex.EncodeToString(h[:10])

	// Dedupe key by (normalized org, breach month) so it aligns with hhs_ocr (spec v6 §4.5).
	breachMonth := reported.Format("2006-01")
	if occFrom != nil {
		breachMonth = occFrom.Format("2006-01")
	}
	dedupeKey := fmt.Sprintf("breach|%s|%s", resolve.Normalize(org), breachMonth)

	title := fmt.Sprintf("California data breach notice: %s", org)
	summary := fmt.Sprintf("%s filed a California data breach notice reported on %s. %s",
		org, reported.Format("2006-01-02"), notifierNote)

	pub := "California Office of the Attorney General"
	quote := fmt.Sprintf("organization=%s; breach_dates=%s; reported_date=%s. %s",
		org, breachDatesStr, reported.Format("2006-01-02"), notifierNote)

	var rfPtr *int64
	if rawFileID > 0 {
		rfPtr = &rawFileID
	}
	return sources.IncidentRecord{
		ID:           recID,
		Title:        sources.Truncate(title, 200),
		Summary:      sources.Truncate(summary, 500),
		Status:       db.StatusSettled,
		Facts:        score.Facts{}, // no affected count -> rubric default applies
		Issues:       []string{"consumer.privacy_data"},
		OccurredFrom: occFrom,
		OccurredTo:   occTo,
		AnnouncedOn:  reported,
		Agency:       "California Attorney General",
		Jurisdiction: "CA",
		Country:      "US",
		Confidence:   1.0,
		DedupeKey:    dedupeKey,
		RawFileID:    rfPtr,
		Parties: []sources.PartyRecord{{
			RawName: org,
			Role:    db.RoleRespondent,
			Country: "US",
		}},
		Evidence: []db.Evidence{{
			URL:       portalURL,
			Publisher: &pub,
			Quote:     sources.Truncate(quote, 1000),
			Verified:  true,
			RawFileID: rfPtr,
		}},
	}, true
}

func parseBreachDates(raw string) (*time.Time, *time.Time) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	// CA AG lists comma-separated dates or "MM/DD/YYYY - MM/DD/YYYY" ranges.
	cleaned := strings.ReplaceAll(raw, " to ", ",")
	cleaned = strings.ReplaceAll(cleaned, " - ", ",")
	parts := strings.Split(cleaned, ",")
	var minT, maxT *time.Time
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || strings.EqualFold(p, "n/a") {
			continue
		}
		t, err := sources.ParseDate(p)
		if err != nil {
			continue
		}
		tt := t
		if minT == nil || tt.Before(*minT) {
			minT = &tt
		}
		if maxT == nil || tt.After(*maxT) {
			maxT = &tt
		}
	}
	return minT, maxT
}

func indexHeader(h []string) map[string]int {
	m := make(map[string]int, len(h))
	for i, name := range h {
		k := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\ufeff")))
		m[k] = i
	}
	return m
}

func getCol(row []string, col map[string]int, names ...string) string {
	for _, n := range names {
		if idx, ok := col[n]; ok && idx < len(row) {
			if v := strings.TrimSpace(sources.CleanUTF8(row[idx])); v != "" {
				return v
			}
		}
	}
	return ""
}
