// Package opensanctions ingests consolidated sanctions listings for corporate
// entities from OpenSanctions (`sanctions/targets.simple.csv`, CC BY-NC 4.0,
// non-commercial use; spec v2 §B.1).
//
// Corporate entities (Company, Organization, LegalEntity) are mapped to
// `hr.conflict_sanctions` with LEI identifier hints when present.
package opensanctions

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const (
	datasetURLTemplate = "https://data.opensanctions.org/datasets/latest/%s/targets.simple.csv"
	forcedLaborDataset = "us_cbp_forced_labor"
)

// Source is the OpenSanctions sanctions and forced-labor list ingester (spec v2 §B.1, v6 §4.8).
type Source struct {
	*sources.Base
	Log      *slog.Logger
	Datasets []string
}

func New(base *sources.Base, log *slog.Logger) *Source {
	ds := []string{"sanctions", forcedLaborDataset}
	if raw := strings.TrimSpace(os.Getenv("OPENSANCTIONS_DATASETS")); raw != "" {
		ds = nil
		for _, p := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(p); s != "" {
				ds = append(ds, s)
			}
		}
	}
	return &Source{Base: base, Log: log, Datasets: ds}
}

func (s *Source) Name() string { return "opensanctions" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "CC-BY-NC-4.0",
		Attribution: "OpenSanctions, CC BY-NC 4.0 (non-commercial use)",
		URL:         "https://www.opensanctions.org",
	}
}

func (s *Source) Schedule() string { return "0 4 * * 6" }

func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	datasets := s.Datasets
	if len(datasets) == 0 {
		datasets = []string{"sanctions", forcedLaborDataset}
	}
	for _, ds := range datasets {
		url := fmt.Sprintf(datasetURLTemplate, ds)
		f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url, sources.FetchOptions{
			Tag: "dataset:" + ds,
			Ext: ".csv",
		})
		if err != nil {
			s.Log.Warn("opensanctions dataset fetch failed", "dataset", ds, "err", err)
			continue
		}
		batch.Files = append(batch.Files, f)
	}
	if len(batch.Files) == 0 {
		return batch, fmt.Errorf("opensanctions: failed to fetch any dataset from %v", datasets)
	}
	return batch, nil
}

var (
	leiRe  = regexp.MustCompile(`^[A-Z0-9]{18}[0-9]{2}$`)
	dateRe = regexp.MustCompile(`\b(19|20)\d{2}-\d{2}-\d{2}\b`)
)

// Parse streams targets.simple.csv and emits IncidentRecords for sanctioned companies.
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
						continue // skip malformed CSV lines
					}
					rec, ok := parseRowForTag(row, col, f.ID, f.Tag)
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
		m[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\ufeff")))] = i
	}
	return m
}

func cell(row []string, col map[string]int, name string) string {
	idx, ok := col[name]
	if !ok || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(sources.CleanUTF8(row[idx]))
}

func parseRow(row []string, col map[string]int, rawFileID int64) (sources.IncidentRecord, bool) {
	return parseRowForTag(row, col, rawFileID, "")
}

func parseRowForTag(row []string, col map[string]int, rawFileID int64, fileTag string) (sources.IncidentRecord, bool) {
	schema := cell(row, col, "schema")
	switch schema {
	case "Company", "Organization", "LegalEntity":
	default:
		return sources.IncidentRecord{}, false
	}

	id := cell(row, col, "id")
	name := cell(row, col, "name")
	if id == "" || name == "" {
		return sources.IncidentRecord{}, false
	}

	sanctions := cell(row, col, "sanctions")
	datasets := cell(row, col, "dataset")
	firstSeen := cell(row, col, "first_seen")
	lastSeen := cell(row, col, "last_seen")
	countries := cell(row, col, "countries")
	identifiers := cell(row, col, "identifiers")

	announced := parseDate(sanctions, firstSeen, lastSeen)
	country := firstCountry(countries)
	keys := extractIdentifiers(identifiers)

	isForcedLabor := fileTag == "dataset:"+forcedLaborDataset ||
		strings.Contains(strings.ToLower(datasets), forcedLaborDataset) ||
		strings.Contains(strings.ToLower(datasets), "uflpa")

	var (
		recID  string
		title  string
		status string
		facts  score.Facts
		issues []string
		agency string
	)
	if isForcedLabor {
		recID = "opensanctions:fl:" + id
		title = fmt.Sprintf("CBP forced labor action: %s", name)
		// Spec v6 §4.8: WROs -> charged, Findings -> adjudicated, ForcedOrChildLabor: true.
		lowSanc := strings.ToLower(sanctions)
		if strings.Contains(lowSanc, "finding") {
			status = db.StatusAdjudicated
		} else {
			status = db.StatusCharged
		}
		facts = score.Facts{ForcedOrChildLabor: true}
		issues = []string{"labor.forced_child_labor"}
		agency = "U.S. Customs and Border Protection (via OpenSanctions)"
	} else {
		recID = "opensanctions:" + id
		title = fmt.Sprintf("Sanctions listing: %s", name)
		if ds := firstSegment(datasets); ds != "" {
			title = fmt.Sprintf("Sanctions listing (%s): %s", ds, name)
		}
		status = db.StatusAdjudicated
		facts = score.Facts{SanctionsListing: true}
		issues = []string{"hr.conflict_sanctions"}
		agency = "OpenSanctions"
	}

	summary := sanctions
	if summary == "" {
		summary = fmt.Sprintf("Listed in OpenSanctions datasets: %s", datasets)
	}
	if len(summary) > 500 {
		summary = summary[:499] + "…"
	}

	quote := fmt.Sprintf("OpenSanctions %s — %s (%s)", id, name, summary)
	if len(quote) > 400 {
		quote = quote[:399] + "…"
	}

	pub := "OpenSanctions"
	urlStr := fmt.Sprintf("https://www.opensanctions.org/entities/%s/", id)
	var rfID *int64
	if rawFileID > 0 {
		rfID = &rawFileID
	}

	return sources.IncidentRecord{
		ID:          recID,
		Title:       title,
		Summary:     summary,
		Status:      status,
		Facts:       facts,
		Issues:      issues,
		AnnouncedOn: announced,
		Agency:      agency,
		Country:     country,
		Confidence:  1.0,
		DedupeKey:   recID,
		Parties: []sources.PartyRecord{{
			RawName: name,
			Role:    db.RoleRespondent,
			Country: country,
			Keys:    keys,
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

func parseDate(fields ...string) time.Time {
	for _, f := range fields {
		if m := dateRe.FindString(f); m != "" {
			if t, err := time.Parse("2006-01-02", m); err == nil {
				return t.UTC()
			}
		}
	}
	return time.Now().UTC().Truncate(24 * time.Hour)
}

func firstCountry(raw string) string {
	seg := firstSegment(raw)
	if len(seg) == 2 {
		return strings.ToUpper(seg)
	}
	return ""
}

func firstSegment(raw string) string {
	for _, p := range strings.Split(raw, ";") {
		p = strings.TrimSpace(p)
		if p != "" {
			return p
		}
	}
	return ""
}

func extractIdentifiers(raw string) map[string]string {
	out := map[string]string{}
	for _, p := range strings.Split(raw, ";") {
		p = strings.TrimSpace(strings.ToUpper(p))
		if leiRe.MatchString(p) {
			out[db.SchemeLEI] = p
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
