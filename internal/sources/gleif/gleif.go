// Package gleif ingests GLEIF Level 2 Golden Copy Relationship Records (RR 2.1),
// providing legal-entity direct ownership links by LEI (spec 3, 5.2, v2 §B.1).
// GLEIF sits at ownership_authority = 30 (authority #2, below SEC EX-21 and above
// Wikidata).
package gleif

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// latestPublishURL returns metadata and download URLs for the latest GLEIF Golden Copy.
// Confirmed 2026-12-08 (CC0-1.0, RR_2.1 CSV zip ~23.5 MB).
const latestPublishURL = "https://goldencopy.gleif.org/api/v2/golden-copies/publishes/latest"

// Source is the GLEIF Level 2 ownership ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	base.Store.Limit("goldencopy.gleif.org", 2, 2)
	return &Source{Base: base, Log: log}
}

// Name implements sources.Source.
func (s *Source) Name() string { return "gleif" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "CC0-1.0",
		Attribution: "GLEIF LEI data, CC0 1.0",
		URL:         "https://www.gleif.org",
	}
}

// Schedule implements sources.Source: weekly.
func (s *Source) Schedule() string { return "0 3 * * 1" }

type publishMeta struct {
	Data struct {
		RR struct {
			FullFile struct {
				CSV struct {
					URL string `json:"url"`
				} `json:"csv"`
			} `json:"full_file"`
		} `json:"rr"`
	} `json:"data"`
}

// Fetch resolves the latest Golden Copy RR CSV zip URL and downloads it.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	body, err := s.Store.GetJSON(ctx, latestPublishURL)
	if err != nil {
		return batch, fmt.Errorf("fetch gleif publish metadata: %w", err)
	}
	var meta publishMeta
	if err := json.Unmarshal(body, &meta); err != nil {
		return batch, fmt.Errorf("decode gleif publish metadata: %w", err)
	}
	rrURL := strings.TrimSpace(meta.Data.RR.FullFile.CSV.URL)
	if rrURL == "" {
		return batch, fmt.Errorf("gleif publish metadata has no rr.full_file.csv.url")
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, rrURL, sources.FetchOptions{
		Tag: "gleif-rr",
		Ext: ".zip",
	})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

// Parse streams the zipped RR CSV and emits direct ownership edges between entities
// already identified by LEI in the graph.
//
// Only ACTIVE direct corporate consolidation (IS_DIRECTLY_CONSOLIDATED_BY) and
// international branches (IS_INTERNATIONAL_BRANCH_OF) are emitted:
//   - IS_ULTIMATELY_CONSOLIDATED_BY is skipped so RebuildClosure computes transitive
//     parents without creating shortcut edges that conflict with intermediate parents.
//   - Fund-management relationships (IS_FUND-MANAGED_BY, IS_SUBFUND_OF, IS_FEEDER_TO)
//     are skipped per spec 5.2 (asset managers and funds are not operating parents).
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		for _, f := range batch.Files {
			if f.Tag != "gleif-rr" {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			err := parseZip(ctx, f.Path, f.ID, yield)
			if err != nil {
				yield(nil, err)
				return
			}
		}
	}
}

func parseZip(ctx context.Context, path string, rawFileID int64, yield func(sources.Record, error) bool) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("open gleif zip: %w", err)
	}
	defer zr.Close()

	for _, zf := range zr.File {
		if !strings.HasSuffix(strings.ToLower(zf.Name), ".csv") {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return fmt.Errorf("open %s: %w", zf.Name, err)
		}
		err = parseCSV(ctx, rc, rawFileID, yield)
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func parseCSV(ctx context.Context, r io.Reader, rawFileID int64, yield func(sources.Record, error) bool) error {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.ReuseRecord = true

	header, err := cr.Read()
	if err != nil {
		return fmt.Errorf("read gleif header: %w", err)
	}
	col := make(map[string]int, len(header))
	for i, h := range header {
		col[strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))] = i
	}
	startIdx, okStart := col["Relationship.StartNode.NodeID"]
	startTypeIdx, okStartType := col["Relationship.StartNode.NodeIDType"]
	endIdx, okEnd := col["Relationship.EndNode.NodeID"]
	endTypeIdx, okEndType := col["Relationship.EndNode.NodeIDType"]
	relIdx, okRel := col["Relationship.RelationshipType"]
	statusIdx, okStatus := col["Relationship.RelationshipStatus"]
	if !okStart || !okStartType || !okEnd || !okEndType || !okRel || !okStatus {
		return fmt.Errorf("gleif RR CSV missing required columns")
	}

	p1Start, hasP1Start := col["Relationship.Period.1.startDate"]
	p1End, hasP1End := col["Relationship.Period.1.endDate"]
	p1Type, hasP1Type := col["Relationship.Period.1.periodType"]

	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, err := cr.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			continue
		}
		if maxIdx(startIdx, startTypeIdx, endIdx, endTypeIdx, relIdx, statusIdx) >= len(row) {
			continue
		}
		if strings.TrimSpace(row[statusIdx]) != "ACTIVE" {
			continue
		}
		if strings.TrimSpace(row[startTypeIdx]) != "LEI" || strings.TrimSpace(row[endTypeIdx]) != "LEI" {
			continue
		}
		rel := mapRelation(strings.TrimSpace(row[relIdx]))
		if rel == "" {
			continue
		}
		childLEI := strings.ToUpper(strings.TrimSpace(row[startIdx]))
		parentLEI := strings.ToUpper(strings.TrimSpace(row[endIdx]))
		if childLEI == "" || parentLEI == "" || childLEI == parentLEI {
			continue
		}

		rec := sources.EdgeRecord{
			ID: fmt.Sprintf("gleif:%s:%s:%s", childLEI, parentLEI, rel),
			Child: sources.EntityRef{
				Scheme:          "lei",
				Value:           childLEI,
				Kind:            db.KindCompany,
				CreateIfMissing: false,
			},
			Parent: sources.EntityRef{
				Scheme:          "lei",
				Value:           parentLEI,
				Kind:            db.KindCompany,
				CreateIfMissing: false,
			},
			Relation:  rel,
			RawFileID: &rawFileID,
		}
		if hasP1Type && p1Type < len(row) && strings.TrimSpace(row[p1Type]) == "RELATIONSHIP_PERIOD" {
			if hasP1Start && p1Start < len(row) {
				if t, err := parseISO(row[p1Start]); err == nil {
					rec.ValidFrom = &t
				}
			}
			if hasP1End && p1End < len(row) {
				if t, err := parseISO(row[p1End]); err == nil {
					rec.ValidTo = &t
				}
			}
		}
		if !yield(rec, nil) {
			return nil
		}
	}
}

func mapRelation(rrType string) string {
	switch rrType {
	case "IS_DIRECTLY_CONSOLIDATED_BY", "IS_INTERNATIONAL_BRANCH_OF":
		return db.RelSubsidiary
	default:
		return ""
	}
}

func parseISO(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty date")
	}
	if len(raw) >= 10 {
		if t, err := time.Parse("2006-01-02", raw[:10]); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Parse(time.RFC3339, raw)
}

func maxIdx(vals ...int) int {
	m := -1
	for _, v := range vals {
		if v > m {
			m = v
		}
	}
	return m
}
