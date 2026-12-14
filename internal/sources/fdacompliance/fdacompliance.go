// Package fdacompliance ingests FDA Data Dashboard Compliance Actions
// (warning letters, injunctions, seizures) into `consumer.product_safety`
// (spec v6 §4.9).
package fdacompliance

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
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const dashboardURL = "https://datadashboard.fda.gov/ora/cd/complianceactions.htm"

// Source is the FDA Compliance Actions adapter (manual export or URL).
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the fda_compliance adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	return &Source{Base: base, Log: log}
}

func (s *Source) Name() string { return "fda_compliance" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Food and Drug Administration, Data Dashboard Compliance Actions (public domain)",
		URL:         dashboardURL,
	}
}

func (s *Source) Schedule() string { return "manual" }

// Fetch reads a local CSV via FDA_COMPLIANCE_CSV_PATH or downloads from FDA_COMPLIANCE_CSV_URL.
func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if local := strings.TrimSpace(os.Getenv("FDA_COMPLIANCE_CSV_PATH")); local != "" {
		if _, err := os.Stat(local); err != nil {
			return batch, fmt.Errorf("FDA_COMPLIANCE_CSV_PATH %q: %w", local, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "fda-compliance-csv", Path: local})
		return batch, nil
	}
	csvURL := strings.TrimSpace(os.Getenv("FDA_COMPLIANCE_CSV_URL"))
	if csvURL == "" {
		return batch, fmt.Errorf("fda_compliance requires FDA_COMPLIANCE_CSV_PATH or FDA_COMPLIANCE_CSV_URL (download from %s)", dashboardURL)
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, csvURL, sources.FetchOptions{
		Tag: "fda-compliance-csv",
		Ext: ".csv",
	})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

// Parse reads FDA Compliance Actions CSV rows and emits IncidentRecords:
// warning letters -> allegation; injunctions & seizures -> adjudicated.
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
					rec, ok := parseAction(row, col, f.ID)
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

func parseAction(row []string, col map[string]int, rawFileID int64) (sources.IncidentRecord, bool) {
	firm := getCol(row, col, "legal name", "firm name", "company name", "firm")
	actionType := getCol(row, col, "action type", "compliance action type")
	dateStr := getCol(row, col, "action taken date", "action date", "date")
	if firm == "" || actionType == "" || dateStr == "" {
		return sources.IncidentRecord{}, false
	}
	announced, err := sources.ParseDate(dateStr)
	if err != nil {
		return sources.IncidentRecord{}, false
	}

	lowType := strings.ToLower(actionType)
	var status string
	switch {
	case strings.Contains(lowType, "warning letter"):
		status = db.StatusAllegation
	case strings.Contains(lowType, "injunction"), strings.Contains(lowType, "seizure"):
		status = db.StatusAdjudicated
	default:
		return sources.IncidentRecord{}, false
	}

	fei := getCol(row, col, "fei number", "fei")
	caseID := getCol(row, col, "case/injunction id", "case id", "action id")
	state := strings.ToUpper(getCol(row, col, "state"))
	productType := getCol(row, col, "product type")

	recKey := caseID
	if recKey == "" {
		h := sha256.Sum256([]byte(strings.ToLower(firm) + "|" + lowType + "|" + announced.Format("2006-01-02") + "|" + fei))
		recKey = hex.EncodeToString(h[:10])
	}
	recID := "fda_compliance:" + recKey

	var keys map[string]string
	if fei != "" {
		keys = map[string]string{"fei": fei}
	}
	var rfPtr *int64
	if rawFileID > 0 {
		rfPtr = &rawFileID
	}
	pub := "U.S. Food and Drug Administration"
	title := fmt.Sprintf("FDA %s: %s", actionType, firm)
	summary := fmt.Sprintf("FDA issued a %s to %s on %s (%s).",
		actionType, firm, announced.Format("2006-01-02"), nonEmpty(productType, "regulated product"))
	quote := fmt.Sprintf("firm=%s; fei=%s; action_type=%s; product_type=%s; date=%s",
		firm, fei, actionType, productType, announced.Format("2006-01-02"))

	return sources.IncidentRecord{
		ID:           recID,
		Title:        sources.Truncate(title, 200),
		Summary:      sources.Truncate(summary, 500),
		Status:       status,
		Facts:        score.Facts{},
		Issues:       []string{"consumer.product_safety"},
		AnnouncedOn:  announced,
		Agency:       "U.S. Food and Drug Administration",
		Jurisdiction: state,
		Country:      "US",
		Confidence:   1.0,
		DedupeKey:    fmt.Sprintf("fda_compliance|%s|%s", strings.ToLower(firm), announced.Format("2006-01")),
		RawFileID:    rfPtr,
		Parties: []sources.PartyRecord{{
			RawName: firm,
			Role:    db.RoleRespondent,
			Country: "US",
			Keys:    keys,
		}},
		Evidence: []db.Evidence{{
			URL:       dashboardURL,
			Publisher: &pub,
			Quote:     sources.Truncate(quote, 1000),
			Verified:  true,
			RawFileID: rfPtr,
		}},
	}, true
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

func nonEmpty(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
