// Package nlrb ingests National Labor Relations Board (NLRB) unfair labor practice
// (ULP / CA) case data to fill `labor.union_busting` (spec v2 §B.1).
//
// NLRB does not publish a static bulk URL; CSV exports are generated from NLRB's
// Advanced Data Search (https://www.nlrb.gov/reports/nlrb-case-activity-reports/advanced-data-search)
// or community mirrors. Set `NLRB_CSV_URL` (remote CSV) or `NLRB_CSV_PATH` (local file)
// before running `ce ingest nlrb`.
package nlrb

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// Source is the NLRB unfair-labor-practice ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

func New(base *sources.Base, log *slog.Logger) *Source {
	return &Source{Base: base, Log: log}
}

func (s *Source) Name() string { return "nlrb" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. National Labor Relations Board case data (public domain)",
		URL:         "https://www.nlrb.gov/search/case",
	}
}

func (s *Source) Schedule() string { return "0 6 * * 5" }

func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if localPath := strings.TrimSpace(os.Getenv("NLRB_CSV_PATH")); localPath != "" {
		if _, err := os.Stat(localPath); err != nil {
			return batch, fmt.Errorf("NLRB_CSV_PATH %q: %w", localPath, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "nlrb-cases", Path: localPath})
		return batch, nil
	}
	csvURL := strings.TrimSpace(os.Getenv("NLRB_CSV_URL"))
	if csvURL == "" {
		return batch, fmt.Errorf("nlrb requires NLRB_CSV_URL or NLRB_CSV_PATH (export C-Case CSV from nlrb.gov Advanced Data Search)")
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, csvURL, sources.FetchOptions{
		Tag: "nlrb-cases",
		Ext: ".csv",
	})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

// MapStatus translates NLRB's Status and Reason Closed fields into our incident
// status enum (spec v2 §B.1):
//   - Board order / court enforcement / compliance -> adjudicated
//   - Settlement (informal, formal, adjusted)      -> settled
//   - Dismissed / withdrawn                        -> dismissed
//   - Open / pending charge                        -> allegation
func MapStatus(status, reasonClosed string) string {
	combined := strings.ToLower(strings.TrimSpace(status + " " + reasonClosed))
	switch {
	case strings.Contains(combined, "board order") ||
		strings.Contains(combined, "court") ||
		strings.Contains(combined, "injunction") ||
		strings.Contains(combined, "compliance"):
		return db.StatusAdjudicated
	case strings.Contains(combined, "non-adjusted") ||
		strings.Contains(combined, "non adjusted") ||
		strings.Contains(combined, "dismiss") ||
		strings.Contains(combined, "refusal to issue"):
		return db.StatusDismissed
	case strings.Contains(combined, "settle") ||
		strings.Contains(combined, "adjusted") ||
		strings.Contains(combined, "non-board adjustment"):
		return db.StatusSettled
	case strings.Contains(combined, "withdrawn") ||
		strings.Contains(combined, "withdrawal"):
		return db.StatusDismissed
	default:
		return db.StatusAllegation
	}
}

// Parse reads NLRB C-Case CSV exports and emits IncidentRecords for employer ULP
// (Case Type "CA") cases mapped to `labor.union_busting`.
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
					rec, ok := parseRow(row, col, f.ID)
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

func indexHeader(h []string) map[string]int {
	m := make(map[string]int, len(h))
	for i, name := range h {
		k := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\ufeff")))
		k = strings.ReplaceAll(k, "_", " ")
		m[k] = i
	}
	return m
}

func firstCol(row []string, col map[string]int, names ...string) string {
	for _, n := range names {
		if idx, ok := col[n]; ok && idx < len(row) {
			if v := strings.TrimSpace(sources.CleanUTF8(row[idx])); v != "" {
				return v
			}
		}
	}
	return ""
}

func parseRow(row []string, col map[string]int, rawFileID int64) (sources.IncidentRecord, bool) {
	caseNum := firstCol(row, col, "case number", "case")
	caseType := strings.ToUpper(firstCol(row, col, "case type"))
	// Only employer unfair-labor-practice charges ("CA"); skip union charges ("CB"/"CC")
	// and representation petitions ("RC"/"RD").
	if caseType != "" && caseType != "CA" {
		return sources.IncidentRecord{}, false
	}
	if caseType == "" && !strings.Contains(strings.ToUpper(caseNum), "-CA-") {
		return sources.IncidentRecord{}, false
	}

	employer := firstCol(row, col, "charged party", "employer", "case name")
	if caseNum == "" || employer == "" {
		return sources.IncidentRecord{}, false
	}

	dateStr := firstCol(row, col, "date closed", "date filed")
	announced, ok := parseNLRBDate(dateStr)
	if !ok {
		return sources.IncidentRecord{}, false
	}

	statusRaw := firstCol(row, col, "status")
	reasonClosed := firstCol(row, col, "reason closed")
	allegations := firstCol(row, col, "allegations", "allegation")
	st := MapStatus(statusRaw, reasonClosed)

	title := fmt.Sprintf("NLRB unfair labor practice case %s (%s)", caseNum, employer)
	summary := strings.TrimSpace(strings.Join(nonEmpty(statusRaw, reasonClosed, allegations), " — "))
	if summary == "" {
		summary = "Unfair labor practice charge filed with the National Labor Relations Board."
	}

	pub := "NLRB"
	urlStr := fmt.Sprintf("https://www.nlrb.gov/case/%s", caseNum)
	quote := fmt.Sprintf("Case %s — %s — %s", caseNum, employer, summary)
	if len(quote) > 400 {
		quote = quote[:399] + "…"
	}

	var rfID *int64
	if rawFileID > 0 {
		rfID = &rawFileID
	}

	return sources.IncidentRecord{
		ID:          "nlrb:" + caseNum,
		Title:       title,
		Summary:     summary,
		Status:      st,
		Facts:       score.Facts{},
		Issues:      []string{"labor.union_busting"},
		AnnouncedOn: announced,
		Agency:      "NLRB",
		Country:     "US",
		Confidence:  1.0,
		DedupeKey:   "nlrb:" + caseNum,
		Parties: []sources.PartyRecord{{
			RawName: employer,
			Role:    db.RoleRespondent,
			Country: "US",
		}},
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

func parseNLRBDate(raw string) (time.Time, bool) {
	for _, layout := range []string{"2006-01-02", "01/02/2006", "1/2/2006", time.RFC3339} {
		if t, err := time.Parse(layout, strings.TrimSpace(raw)); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func nonEmpty(items ...string) []string {
	var out []string
	for _, s := range items {
		if strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}
