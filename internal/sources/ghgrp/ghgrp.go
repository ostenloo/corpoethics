// Package ghgrp ingests EPA Greenhouse Gas Reporting Program (GHGRP) facility
// emissions and reported parent companies from EPA Envirofacts (spec v2 §B.1).
//
// Each facility's CO2e emissions are allocated across its reported parent companies
// by ownership share and emitted as a `metric` rating for `env.climate`, which the
// scoring engine normalizes per $B revenue and ranks within industry (spec v2 §B.2).
package ghgrp

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const (
	efBaseURL    = "https://data.epa.gov/efservice"
	facilityPage = 5000
	emissionPage = 10000
	defaultYear  = 2023
	ghgrpURL     = "https://ghgdata.epa.gov/ghgp/main.do"
)

// Source is the EPA GHGRP adapter.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	return &Source{Base: base, Log: log}
}

func (s *Source) Name() string { return "ghgrp" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. EPA Greenhouse Gas Reporting Program (GHGRP), Envirofacts (public domain)",
		URL:         "https://www.epa.gov/ghgreporting",
	}
}

func (s *Source) Schedule() string { return "0 5 10 * *" }

func targetYear() int {
	if raw := strings.TrimSpace(os.Getenv("GHGRP_YEAR")); raw != "" {
		if yr, err := strconv.Atoi(raw); err == nil && yr >= 2010 && yr <= 2100 {
			return yr
		}
	}
	return defaultYear
}

// Fetch pages facilities and sector GHG emissions for the reporting year from EPA
// Envirofacts and stores each page in RawStore.
func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	year := targetYear()

	facFiles, err := s.fetchPagedTable(ctx, "pub_dim_facility", "facilities", year, facilityPage)
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, facFiles...)

	emFiles, err := s.fetchPagedTable(ctx, "pub_facts_sector_ghg_emission", "emissions", year, emissionPage)
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, emFiles...)
	return batch, nil
}

func (s *Source) fetchPagedTable(ctx context.Context, table, tag string, year, pageSize int) ([]sources.RawFile, error) {
	var files []sources.RawFile
	for offset := 0; ; offset += pageSize {
		if err := ctx.Err(); err != nil {
			return files, err
		}
		end := offset + pageSize - 1
		url := fmt.Sprintf("%s/%s/year/%d/rows/%d:%d/JSON", efBaseURL, table, year, offset, end)
		f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url, sources.FetchOptions{
			Tag: fmt.Sprintf("%s-%d-%d", tag, year, offset),
			Ext: ".json",
		})
		if err != nil {
			return files, fmt.Errorf("fetch %s offset %d: %w", table, offset, err)
		}
		raw, err := os.ReadFile(f.Path)
		if err != nil {
			return files, err
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err != nil {
			return files, fmt.Errorf("decode %s offset %d: %w", table, offset, err)
		}
		if len(rows) == 0 {
			break
		}
		files = append(files, f)
		if len(rows) < pageSize {
			break
		}
	}
	return files, nil
}

type facilityRow struct {
	FacilityID    int64   `json:"facility_id"`
	Year          int     `json:"year"`
	FacilityName  string  `json:"facility_name"`
	ParentCompany *string `json:"parent_company"`
}

type emissionRow struct {
	FacilityID   int64    `json:"facility_id"`
	Year         int      `json:"year"`
	CO2eEmission *float64 `json:"co2e_emission"`
}

// ParentShare is one reported parent company and its fractional ownership of a facility.
type ParentShare struct {
	Name  string
	Share float64
}

var pctRe = regexp.MustCompile(`\(\s*([0-9]+(?:\.[0-9]+)?)\s*%\s*\)\s*$`)

// ParseParentShares splits EPA's `parent_company` field (e.g.
// "EXXON MOBIL CORP (50%); CHEVRON CORP (50%)") into parent names and shares.
func ParseParentShares(raw string) []ParentShare {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ";")
	var out []ParentShare
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		share := 1.0
		if m := pctRe.FindStringSubmatchIndex(p); m != nil {
			if v, err := strconv.ParseFloat(p[m[2]:m[3]], 64); err == nil && v > 0 {
				share = math.Min(100, v) / 100.0
			}
			p = strings.TrimSpace(p[:m[0]])
		}
		if p != "" {
			out = append(out, ParentShare{Name: p, Share: share})
		}
	}
	if len(out) > 1 {
		// If none had explicit percentages, split evenly.
		allOne := true
		for _, ps := range out {
			if ps.Share != 1.0 {
				allOne = false
				break
			}
		}
		if allOne {
			eq := 1.0 / float64(len(out))
			for i := range out {
				out[i].Share = eq
			}
		}
	}
	return out
}

// Parse joins facility parent-company records with CO2e emission rows and emits one
// `metric` RatingRecord per (parent company, year) for `env.climate`.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		type facKey struct {
			id   int64
			year int
		}
		parentsByFac := map[facKey][]ParentShare{}
		emissionsByFac := map[facKey]float64{}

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
			if strings.HasPrefix(f.Tag, "facilities") {
				var rows []facilityRow
				if err := json.Unmarshal(raw, &rows); err != nil {
					yield(nil, fmt.Errorf("parse %s: %w", f.Tag, err))
					return
				}
				for _, r := range rows {
					if r.ParentCompany == nil {
						continue
					}
					shares := ParseParentShares(sources.CleanUTF8(*r.ParentCompany))
					if len(shares) > 0 {
						parentsByFac[facKey{r.FacilityID, r.Year}] = shares
					}
				}
			} else if strings.HasPrefix(f.Tag, "emissions") {
				var rows []emissionRow
				if err := json.Unmarshal(raw, &rows); err != nil {
					yield(nil, fmt.Errorf("parse %s: %w", f.Tag, err))
					return
				}
				for _, r := range rows {
					if r.CO2eEmission != nil && *r.CO2eEmission > 0 {
						emissionsByFac[facKey{r.FacilityID, r.Year}] += *r.CO2eEmission
					}
				}
			}
		}

		type parentYear struct {
			name string
			year int
		}
		totals := map[parentYear]float64{}
		for fk, tonnes := range emissionsByFac {
			shares := parentsByFac[fk]
			for _, ps := range shares {
				totals[parentYear{name: ps.Name, year: fk.year}] += tonnes * ps.Share
			}
		}

		issue := "env.climate"
		unit := "metric tons CO2e"
		urlStr := ghgrpURL
		for py, tonnes := range totals {
			if tonnes <= 0 {
				continue
			}
			val := math.Round(tonnes*100) / 100
			yr := py.year
			rec := sources.RatingRecord{
				ID: fmt.Sprintf("ghgrp:%d:%s", py.year, strings.ToLower(py.name)),
				Entity: sources.EntityRef{
					Name:            py.name,
					Kind:            db.KindCompany,
					CreateIfMissing: false,
				},
				Metric:         "ghgrp_co2e_tonnes",
				Value:          &val,
				HigherIsBetter: false,
				Year:           &yr,
				URL:            &urlStr,
				Basis:          db.RatingBasisMetric,
				IssueCode:      &issue,
				Unit:           &unit,
			}
			if !yield(rec, nil) {
				return
			}
		}
	}
}
