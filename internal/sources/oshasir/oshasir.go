// Package oshasir ingests OSHA Severe Injury Reports (hospitalizations,
// amputations, and eye-loss reports under 29 CFR 1904.39) into `labor.worker_safety`.
package oshasir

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
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const portalURL = "https://www.osha.gov/severeinjury"

// Source is the OSHA Severe Injury Reports adapter (manual CSV export or URL).
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the osha_sir adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	return &Source{Base: base, Log: log}
}

func (s *Source) Name() string { return "osha_sir" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Occupational Safety and Health Administration, Severe Injury Reports (public domain)",
		URL:         portalURL,
	}
}

func (s *Source) Schedule() string { return "manual" }

// Fetch reads a local CSV via OSHA_SIR_CSV_PATH or downloads from OSHA_SIR_CSV_URL.
func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if local := strings.TrimSpace(os.Getenv("OSHA_SIR_CSV_PATH")); local != "" {
		if _, err := os.Stat(local); err != nil {
			return batch, fmt.Errorf("OSHA_SIR_CSV_PATH %q: %w", local, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "osha-sir-csv", Path: local})
		return batch, nil
	}
	csvURL := strings.TrimSpace(os.Getenv("OSHA_SIR_CSV_URL"))
	if csvURL == "" {
		return batch, fmt.Errorf("osha_sir requires OSHA_SIR_CSV_PATH or OSHA_SIR_CSV_URL (download from %s)", portalURL)
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, csvURL, sources.FetchOptions{
		Tag: "osha-sir-csv",
		Ext: ".csv",
	})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

// Parse reads OSHA Severe Injury Report CSV rows and emits IncidentRecords
// mapped to `labor.worker_safety`.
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

func indexHeader(header []string) map[string]int {
	col := make(map[string]int, len(header))
	for i, h := range header {
		key := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF")))
		col[key] = i
	}
	return col
}

func field(row []string, col map[string]int, names ...string) string {
	for _, n := range names {
		if idx, ok := col[n]; ok && idx < len(row) {
			if v := strings.TrimSpace(row[idx]); v != "" {
				return v
			}
		}
	}
	return ""
}

func parseFloat(s string) float64 {
	if s == "" {
		return 0
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return v
}

func parseDate(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{"1/2/2006", "01/02/2006", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func parseRow(row []string, col map[string]int, rawFileID int64) (sources.IncidentRecord, bool) {
	employer := field(row, col, "employer")
	if employer == "" {
		return sources.IncidentRecord{}, false
	}
	eventDate, ok := parseDate(field(row, col, "eventdate", "event_date", "event date"))
	if !ok {
		return sources.IncidentRecord{}, false
	}

	id := field(row, col, "id")
	upa := field(row, col, "upa")
	state := field(row, col, "state")
	city := field(row, col, "city")
	naics := field(row, col, "primary naics", "naics")
	insp := field(row, col, "inspection")
	narrative := strings.Join(strings.Fields(field(row, col, "final narrative", "narrative")), " ")
	nature := field(row, col, "naturetitle", "nature title")
	bodyPart := field(row, col, "part of body title", "partofbodytitle")
	eventTitle := field(row, col, "eventtitle", "event title")

	hosp := parseFloat(field(row, col, "hospitalized"))
	amp := parseFloat(field(row, col, "amputation"))
	eye := parseFloat(field(row, col, "loss of eye", "lossofeye"))

	var kindParts []string
	if amp >= 1 {
		kindParts = append(kindParts, "amputation")
	}
	if eye >= 1 {
		kindParts = append(kindParts, "loss of eye")
	}
	if hosp >= 1 {
		kindParts = append(kindParts, "hospitalization")
	}
	if len(kindParts) == 0 {
		kindParts = append(kindParts, "severe injury")
	}

	recKey := id
	if recKey == "" {
		h := sha256.Sum256([]byte(strings.ToLower(employer) + "|" + eventDate.Format("2006-01-02") + "|" + upa + "|" + narrative))
		recKey = hex.EncodeToString(h[:10])
	}
	recID := "osha_sir:" + recKey

	title := fmt.Sprintf("OSHA severe injury (%s): %s", strings.Join(kindParts, ", "), employer)
	if nature != "" && !strings.EqualFold(nature, "Nonclassifiable") {
		title = fmt.Sprintf("OSHA severe injury: %s", nature)
		if bodyPart != "" && !strings.EqualFold(bodyPart, "Nonclassifiable") {
			title = fmt.Sprintf("%s (%s)", title, bodyPart)
		}
	} else if eventTitle != "" && !strings.EqualFold(eventTitle, "Nonclassifiable") {
		title = fmt.Sprintf("OSHA severe injury: %s", eventTitle)
	}

	summary := narrative
	if summary == "" {
		summary = fmt.Sprintf("Employer-reported severe workplace injury (%s) at %s", strings.Join(kindParts, ", "), employer)
		if city != "" && state != "" {
			summary += fmt.Sprintf(" in %s, %s", city, state)
		}
	}

	srcURL := portalURL
	if insp != "" {
		srcURL = "https://www.osha.gov/ords/imis/establishment.inspection_detail?id=" + insp
	}

	var keys map[string]string
	if naics != "" {
		keys = map[string]string{"naics": naics}
	}
	var rfPtr *int64
	if rawFileID > 0 {
		rfPtr = &rawFileID
	}
	pub := "U.S. Occupational Safety and Health Administration"
	quote := fmt.Sprintf("employer=%s; date=%s; kind=%s; city=%s; state=%s; naics=%s",
		employer, eventDate.Format("2006-01-02"), strings.Join(kindParts, ","), city, state, naics)

	totalInjuries := int(hosp + amp + eye)
	if totalInjuries < 1 {
		totalInjuries = 1
	}
	facts := score.Facts{
		SeriousInjuries: totalInjuries,
		OSHASerious:     amp >= 1 || eye >= 1 || hosp >= 2,
	}

	return sources.IncidentRecord{
		ID:           recID,
		Title:        sources.Truncate(title, 200),
		Summary:      sources.Truncate(summary, 500),
		Status:       db.StatusAdmitted,
		Facts:        facts,
		Issues:       []string{"labor.worker_safety"},
		AnnouncedOn:  eventDate,
		Agency:       "U.S. Occupational Safety and Health Administration",
		Jurisdiction: state,
		Country:      "US",
		Confidence:   1.0,
		DedupeKey:    fmt.Sprintf("osha_sir|%s|%s", strings.ToLower(employer), eventDate.Format("2006-01-02")),
		RawFileID:    rfPtr,
		Parties: []sources.PartyRecord{{
			RawName: employer,
			Role:    db.RoleRespondent,
			Country: "US",
			Keys:    keys,
		}},
		Evidence: []db.Evidence{{
			URL:       srcURL,
			Publisher: &pub,
			Quote:     sources.Truncate(quote, 1000),
			Verified:  true,
			RawFileID: rfPtr,
		}},
	}, true
}
