// Package tri ingests EPA Toxics Release Inventory (TRI) Basic Data Files,
// aggregating total on-site and off-site releases (pounds) per standardized
// parent company per reporting year into `env.pollution` (spec v6 §4.2).
package tri

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const (
	defaultURLTemplate = "https://data.epa.gov/efservice/downloads/tri/mv_tri_basic_download/%d_US/csv"
	sourcePageURL      = "https://www.epa.gov/toxics-release-inventory-tri-program/tri-basic-data-files-calendar-years-1987-present"
)

// Source is the EPA TRI ingester.
type Source struct {
	*sources.Base
	Log   *slog.Logger
	Years []int
}

// New builds the TRI adapter (default: last three reporting years).
func New(base *sources.Base, log *slog.Logger) *Source {
	y := time.Now().UTC().Year()
	s := &Source{
		Base:  base,
		Log:   log,
		Years: []int{y - 3, y - 2, y - 1},
	}
	if raw := strings.TrimSpace(os.Getenv("TRI_YEARS")); raw != "" {
		s.Years = nil
		for _, p := range strings.Split(raw, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
				s.Years = append(s.Years, n)
			}
		}
	}
	if base != nil && base.Store != nil {
		base.Store.Limit("data.epa.gov", 1, 1)
	}
	return s
}

func (s *Source) Name() string { return "tri" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. EPA Toxics Release Inventory (TRI) Basic Data Files (public domain)",
		URL:         sourcePageURL,
	}
}

func (s *Source) Schedule() string { return "0 6 * * 2" }

// Fetch downloads one TRI Basic Data CSV per configured reporting year (or reads TRI_CSV_PATH).
func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if local := strings.TrimSpace(os.Getenv("TRI_CSV_PATH")); local != "" {
		if _, err := os.Stat(local); err != nil {
			return batch, fmt.Errorf("TRI_CSV_PATH %q: %w", local, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "tri-csv", Path: local})
		return batch, nil
	}
	tmpl := strings.TrimSpace(os.Getenv("TRI_CSV_URL_TEMPLATE"))
	if tmpl == "" {
		tmpl = defaultURLTemplate
	}
	for _, yr := range s.Years {
		url := fmt.Sprintf(tmpl, yr)
		f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url, sources.FetchOptions{
			Tag: fmt.Sprintf("tri-%d", yr),
			Ext: ".csv",
		})
		if err != nil {
			s.Log.Warn("tri year fetch failed; skipping year", "year", yr, "err", err)
			continue
		}
		batch.Files = append(batch.Files, f)
	}
	if len(batch.Files) == 0 {
		return batch, fmt.Errorf("tri: failed to fetch any reporting year from %v", s.Years)
	}
	return batch, nil
}

type parentYearKey struct {
	parent string
	year   int
}

type parentAgg struct {
	totalLbs float64
	duns     string
}

// Parse aggregates total releases (lbs) per standardized parent company per year.
// Facilities with blank or "NA" parent company are skipped.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		aggs := map[parentYearKey]*parentAgg{}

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
				col := indexTRIHeader(header)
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
					parent := getCol(row, col,
						"standard parent co name",
						"standardized parent company name",
						"parent co name",
						"parent company name",
					)
					if isBlankParent(parent) {
						continue
					}
					yrStr := getCol(row, col, "year", "reporting year")
					yr, err := strconv.Atoi(yrStr)
					if err != nil || yr < 1987 || yr > 2100 {
						continue
					}
					relStr := getCol(row, col, "total releases", "total_releases")
					if relStr == "" {
						continue
					}
					lbs, err := strconv.ParseFloat(strings.ReplaceAll(relStr, ",", ""), 64)
					if err != nil || lbs < 0 {
						continue
					}
					duns := cleanDUNS(getCol(row, col, "parent co db num", "parent duns", "parent_co_db_num"))

					key := parentYearKey{parent: strings.Join(strings.Fields(parent), " "), year: yr}
					agg := aggs[key]
					if agg == nil {
						agg = &parentAgg{}
						aggs[key] = agg
					}
					agg.totalLbs += lbs
					if agg.duns == "" && duns != "" {
						agg.duns = duns
					}
				}
			}()
			if err != nil {
				yield(nil, err)
				return
			}
		}

		keys := make([]parentYearKey, 0, len(aggs))
		for k := range aggs {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].parent != keys[j].parent {
				return keys[i].parent < keys[j].parent
			}
			return keys[i].year < keys[j].year
		})

		issue := "env.pollution"
		unit := "lbs"
		urlStr := sourcePageURL
		for _, k := range keys {
			agg := aggs[k]
			val := agg.totalLbs
			yr := k.year
			ref := sources.EntityRef{
				Name:            k.parent,
				Kind:            db.KindCompany,
				Country:         "US",
				AllowFuzzy:      false,
				CreateIfMissing: false,
			}
			if agg.duns != "" {
				ref.Scheme = "duns"
				ref.Value = agg.duns
			}
			rec := sources.RatingRecord{
				ID:             fmt.Sprintf("tri:%s:%d", strings.ToLower(k.parent), yr),
				Entity:         ref,
				Metric:         "tri_total_releases_lbs",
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

// indexTRIHeader strips leading column numbers like "17. STANDARDIZED PARENT COMPANY NAME".
func indexTRIHeader(h []string) map[string]int {
	m := make(map[string]int, len(h))
	for i, name := range h {
		k := strings.TrimSpace(strings.TrimPrefix(name, "\ufeff"))
		if dot := strings.Index(k, "."); dot > 0 && dot <= 4 {
			if _, err := strconv.Atoi(strings.TrimSpace(k[:dot])); err == nil {
				k = strings.TrimSpace(k[dot+1:])
			}
		}
		m[strings.ToLower(k)] = i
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

func isBlankParent(s string) bool {
	u := strings.ToUpper(strings.TrimSpace(s))
	return u == "" || u == "NA" || u == "N/A" || u == "NONE" || u == "NULL"
}

func cleanDUNS(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "-", ""))
	if isBlankParent(s) || len(s) < 7 {
		return ""
	}
	return s
}
