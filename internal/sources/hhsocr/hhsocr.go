// Package hhsocr ingests U.S. HHS Office for Civil Rights (OCR) HIPAA health-data
// breach reports affecting 500 or more individuals into `consumer.privacy_data`
// (spec v2 §B.1).
//
// Because the HHS OCR Breach Portal (https://ocrportal.hhs.gov/ocr/breach/breach_report.jsf)
// serves CSV exports through a stateful JSF web session rather than a static URL,
// configure HHS_OCR_CSV_PATH (local exported CSV) or HHS_OCR_CSV_URL before running
// `ce ingest hhs_ocr`.
package hhsocr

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
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const portalURL = "https://ocrportal.hhs.gov/ocr/breach/breach_report.jsf"

// Source is the HHS OCR breach portal ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	return &Source{Base: base, Log: log}
}

// Name implements sources.Source.
func (s *Source) Name() string { return "hhs_ocr" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Department of Health and Human Services, Office for Civil Rights Breach Portal (public domain)",
		URL:         portalURL,
	}
}

// Schedule implements sources.Source: monthly.
func (s *Source) Schedule() string { return "0 8 8 * *" }

// Fetch reads a local CSV via HHS_OCR_CSV_PATH or downloads one from HHS_OCR_CSV_URL.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if localPath := strings.TrimSpace(os.Getenv("HHS_OCR_CSV_PATH")); localPath != "" {
		if _, err := os.Stat(localPath); err != nil {
			return batch, fmt.Errorf("HHS_OCR_CSV_PATH %q: %w", localPath, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "hhs-ocr-csv", Path: localPath})
		return batch, nil
	}
	csvURL := strings.TrimSpace(os.Getenv("HHS_OCR_CSV_URL"))
	if csvURL == "" {
		return batch, fmt.Errorf("hhs_ocr requires HHS_OCR_CSV_PATH or HHS_OCR_CSV_URL (export CSV from %s)", portalURL)
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, csvURL, sources.FetchOptions{
		Tag: "hhs-ocr-csv",
		Ext: ".csv",
	})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

// Parse reads HHS OCR breach CSV files and emits IncidentRecords for breaches
// affecting >= 500 individuals mapped to `consumer.privacy_data`.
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

func parseRow(row []string, col map[string]int, rawFileID int64) (sources.IncidentRecord, bool) {
	entity := getCol(row, col, "name of covered entity", "covered entity")
	dateStr := getCol(row, col, "breach submission date", "submission date")
	affStr := getCol(row, col, "individuals affected", "affected")
	if entity == "" || dateStr == "" {
		return sources.IncidentRecord{}, false
	}
	announced, err := parseOCRDate(dateStr)
	if err != nil {
		return sources.IncidentRecord{}, false
	}
	affClean := strings.ReplaceAll(affStr, ",", "")
	affected, err := strconv.Atoi(affClean)
	if err != nil || affected < 500 {
		return sources.IncidentRecord{}, false
	}

	state := strings.ToUpper(getCol(row, col, "state"))
	breachType := getCol(row, col, "type of breach")
	location := getCol(row, col, "location of breached information")
	webDesc := getCol(row, col, "web description")

	h := sha256.Sum256([]byte(strings.ToLower(entity) + "|" + announced.Format("2006-01-02") + "|" + strconv.Itoa(affected)))
	recID := "hhs_ocr:" + hex.EncodeToString(h[:10])

	title := fmt.Sprintf("Health data breach affecting %d individuals: %s", affected, entity)
	summary := fmt.Sprintf("%s reported a HIPAA breach affecting %d individuals (%s; %s).",
		entity, affected, nonEmptyOr(breachType, "unspecified breach type"), nonEmptyOr(location, "unspecified location"))
	if webDesc != "" {
		summary = summary + " " + webDesc
	}

	pub := "U.S. HHS Office for Civil Rights (OCR Breach Portal)"
	quote := fmt.Sprintf("covered_entity=%s; submission_date=%s; individuals_affected=%d; type=%s; location=%s",
		entity, announced.Format("2006-01-02"), affected, breachType, location)

	var rfPtr *int64
	if rawFileID > 0 {
		rfPtr = &rawFileID
	}
	return sources.IncidentRecord{
		ID:           recID,
		Title:        sources.Truncate(title, 200),
		Summary:      sources.Truncate(summary, 500),
		Status:       db.StatusSettled, // statutory breach disclosure, not an adjudicated enforcement fine
		Facts:        score.Facts{AffectedCount: &affected},
		Issues:       []string{"consumer.privacy_data"},
		AnnouncedOn:  announced,
		Agency:       "HHS OCR",
		Jurisdiction: state,
		Country:      "US",
		Confidence:   1.0,
		DedupeKey:    fmt.Sprintf("breach|%s|%s", resolve.Normalize(entity), announced.Format("2006-01")),
		RawFileID:    rfPtr,
		Parties: []sources.PartyRecord{{
			RawName: entity,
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

func parseOCRDate(raw string) (time.Time, error) {
	for _, layout := range []string{"01/02/2006", "1/2/2006", "2006-01-02"} {
		if t, err := time.Parse(layout, strings.TrimSpace(raw)); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unparseable OCR date %q", raw)
}

func nonEmptyOr(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
