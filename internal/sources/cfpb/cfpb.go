// Package cfpb ingests the CFPB Consumer Complaint Database as company-year
// metrics mapped to consumer.predatory_finance and consumer.fraud_deception
// (spec v6 §4.1).
package cfpb

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const (
	defaultCSVURL = "https://files.consumerfinance.gov/ccdb/complaints.csv.zip"
	sourcePageURL = "https://www.consumerfinance.gov/data-research/consumer-complaints/"
)

// Source is the CFPB consumer complaints adapter.
type Source struct {
	*sources.Base
	Log   *slog.Logger
	Years []int // last three complete calendar years by default
}

// New builds the CFPB adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	y := time.Now().UTC().Year()
	s := &Source{
		Base:  base,
		Log:   log,
		Years: []int{y - 3, y - 2, y - 1},
	}
	if base != nil && base.Store != nil {
		base.Store.Limit("files.consumerfinance.gov", 1, 1)
	}
	return s
}

func (s *Source) Name() string { return "cfpb" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "Consumer Financial Protection Bureau, Consumer Complaint Database (public domain)",
		URL:         sourcePageURL,
	}
}

func (s *Source) Schedule() string { return "0 6 * * 1" }

// Fetch downloads the CFPB bulk CSV zip (or reads CFPB_CSV_PATH for local/offline runs).
func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if local := strings.TrimSpace(os.Getenv("CFPB_CSV_PATH")); local != "" {
		if _, err := os.Stat(local); err != nil {
			return batch, fmt.Errorf("CFPB_CSV_PATH %q: %w", local, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "complaints", Path: local})
		return batch, nil
	}
	rawURL := strings.TrimSpace(os.Getenv("CFPB_CSV_URL"))
	if rawURL == "" {
		rawURL = defaultCSVURL
	}
	ext := ".zip"
	if strings.HasSuffix(strings.ToLower(rawURL), ".csv") {
		ext = ".csv"
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, rawURL, sources.FetchOptions{
		Tag: "complaints",
		Ext: ext,
	})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

type aggKey struct {
	company string
	year    int
	issue   string
}

type aggCounts struct {
	total          int
	monetaryRelief int
	untimely       int
}

// Parse streams the CFPB CSV (plain or inside a zip) and emits three metric
// RatingRecords per (company, year, issue): cfpb_complaints, cfpb_monetary_relief,
// and cfpb_untimely.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		yearSet := map[int]bool{}
		for _, y := range s.Years {
			yearSet[y] = true
		}

		counts := map[aggKey]*aggCounts{}

		for _, f := range batch.Files {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			if err := readCSVOrZip(f.Path, func(r *csv.Reader) error {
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
					company := getCol(row, col, "company")
					dateStr := getCol(row, col, "date received")
					if company == "" || dateStr == "" {
						continue
					}
					dt, err := sources.ParseDate(dateStr)
					if err != nil {
						continue
					}
					yr := dt.Year()
					if len(yearSet) > 0 && !yearSet[yr] {
						continue
					}
					product := getCol(row, col, "product")
					issue := issueForProduct(product)
					key := aggKey{company: company, year: yr, issue: issue}
					c := counts[key]
					if c == nil {
						c = &aggCounts{}
						counts[key] = c
					}
					c.total++
					resp := strings.ToLower(getCol(row, col, "company response to consumer"))
					if resp == "closed with monetary relief" {
						c.monetaryRelief++
					}
					timely := strings.ToLower(getCol(row, col, "timely response?"))
					if timely == "no" {
						c.untimely++
					}
				}
			}); err != nil {
				yield(nil, err)
				return
			}
		}

		keys := make([]aggKey, 0, len(counts))
		for k := range counts {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].company != keys[j].company {
				return keys[i].company < keys[j].company
			}
			if keys[i].year != keys[j].year {
				return keys[i].year < keys[j].year
			}
			return keys[i].issue < keys[j].issue
		})

		unit := "complaints"
		urlStr := sourcePageURL
		for _, k := range keys {
			c := counts[k]
			yr := k.year
			iss := k.issue
			ref := sources.EntityRef{
				Scheme:          "cfpb_name",
				Value:           strings.ToUpper(strings.TrimSpace(k.company)),
				Name:            k.company,
				Kind:            db.KindCompany,
				Country:         "US",
				AllowFuzzy:      false,
				CreateIfMissing: false,
			}
			emit := func(metric string, val int) bool {
				v := float64(val)
				rec := sources.RatingRecord{
					ID:             fmt.Sprintf("cfpb:%s:%d:%s", strings.ToLower(k.company), yr, iss),
					Entity:         ref,
					Metric:         metric,
					Value:          &v,
					HigherIsBetter: false,
					Year:           &yr,
					URL:            &urlStr,
					Basis:          db.RatingBasisMetric,
					IssueCode:      &iss,
					Unit:           &unit,
				}
				return yield(rec, nil)
			}
			if !emit("cfpb_complaints", c.total) {
				return
			}
			if !emit("cfpb_monetary_relief", c.monetaryRelief) {
				return
			}
			if !emit("cfpb_untimely", c.untimely) {
				return
			}
		}
	}
}

// issueForProduct maps CFPB products to consumer.predatory_finance vs
// consumer.fraud_deception (spec v6 §4.1).
func issueForProduct(product string) string {
	p := strings.ToLower(strings.TrimSpace(product))
	for _, kw := range []string{
		"loan", "card", "mortgage", "debt collection", "credit reporting",
		"credit repair", "payday", "title loan",
	} {
		if strings.Contains(p, kw) {
			return "consumer.predatory_finance"
		}
	}
	return "consumer.fraud_deception"
}

func readCSVOrZip(path string, fn func(*csv.Reader) error) error {
	if strings.HasSuffix(strings.ToLower(path), ".zip") {
		zr, err := zip.OpenReader(path)
		if err != nil {
			return err
		}
		defer zr.Close()
		for _, f := range zr.File {
			if strings.HasSuffix(strings.ToLower(f.Name), ".csv") {
				rc, err := f.Open()
				if err != nil {
					return err
				}
				r := csv.NewReader(rc)
				r.FieldsPerRecord = -1
				r.LazyQuotes = true
				err = fn(r)
				rc.Close()
				return err
			}
		}
		return fmt.Errorf("no .csv entry inside %s", path)
	}
	fh, err := os.Open(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	r := csv.NewReader(fh)
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	return fn(r)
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
