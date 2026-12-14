// Package secxbrl computes three-year cash effective tax rates from SEC EDGAR
// XBRL companyfacts.zip (10-K filings) and emits RatingRecords for
// `gov.tax_avoidance` (spec v6 §4.4).
package secxbrl

import (
	"archive/zip"
	"context"
	"encoding/json"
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
	defaultZipURL = "https://www.sec.gov/Archives/edgar/daily-index/xbrl/companyfacts.zip"
	edgarHomeURL  = "https://www.sec.gov/edgar/sec-api-documentation"

	conceptTaxPaid = "IncomeTaxesPaidNet"
	conceptPretax1 = "IncomeLossFromContinuingOperationsBeforeIncomeTaxesExtraordinaryItemsNoncontrollingInterest"
	conceptPretax2 = "IncomeLossFromContinuingOperationsBeforeIncomeTaxesMinorityInterestAndIncomeLossFromEquityMethodInvestments"
)

// Source is the SEC XBRL cash effective tax rate adapter.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the sec_xbrl_tax adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	if base != nil && base.Store != nil {
		base.Store.Limit("www.sec.gov", 5, 5)
	}
	return &Source{Base: base, Log: log}
}

func (s *Source) Name() string { return "sec_xbrl_tax" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Securities and Exchange Commission, EDGAR XBRL companyfacts (public domain)",
		URL:         edgarHomeURL,
	}
}

func (s *Source) Schedule() string { return "0 5 * * 0" }

// Fetch downloads companyfacts.zip (or reads SEC_XBRL_PATH for local runs).
func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if local := strings.TrimSpace(os.Getenv("SEC_XBRL_PATH")); local != "" {
		if _, err := os.Stat(local); err != nil {
			return batch, fmt.Errorf("SEC_XBRL_PATH %q: %w", local, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "companyfacts", Path: local})
		return batch, nil
	}
	url := strings.TrimSpace(os.Getenv("SEC_XBRL_URL"))
	if url == "" {
		url = defaultZipURL
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url, sources.FetchOptions{
		Tag: "companyfacts",
		Ext: ".zip",
	})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

type companyFacts struct {
	CIK        any    `json:"cik"`
	EntityName string `json:"entityName"`
	Facts      struct {
		USGAAP map[string]conceptData `json:"us-gaap"`
	} `json:"facts"`
}

type conceptData struct {
	Units map[string][]factPoint `json:"units"`
}

type factPoint struct {
	Start string  `json:"start"`
	End   string  `json:"end"`
	Val   float64 `json:"val"`
	FY    int     `json:"fy"`
	FP    string  `json:"fp"`
	Form  string  `json:"form"`
	Filed string  `json:"filed"`
}

// Parse streams each CIK JSON file inside companyfacts.zip (or a standalone JSON file
// in tests) and emits a cash_effective_tax_rate RatingRecord when three consecutive
// fiscal years have both IncomeTaxesPaidNet and pretax income with positive 3-year pretax sum.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		for _, f := range batch.Files {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			if strings.HasSuffix(strings.ToLower(f.Path), ".zip") {
				zr, err := zip.OpenReader(f.Path)
				if err != nil {
					yield(nil, err)
					return
				}
				for _, entry := range zr.File {
					if err := ctx.Err(); err != nil {
						zr.Close()
						yield(nil, err)
						return
					}
					if !strings.HasSuffix(strings.ToLower(entry.Name), ".json") {
						continue
					}
					rc, err := entry.Open()
					if err != nil {
						continue
					}
					raw, readErr := io.ReadAll(rc)
					rc.Close()
					if readErr != nil {
						continue
					}
					if rec, ok := s.parseCompanyFacts(raw); ok {
						if !yield(rec, nil) {
							zr.Close()
							return
						}
					}
				}
				zr.Close()
			} else {
				raw, err := os.ReadFile(f.Path)
				if err != nil {
					yield(nil, err)
					return
				}
				if rec, ok := s.parseCompanyFacts(raw); ok {
					if !yield(rec, nil) {
						return
					}
				}
			}
		}
	}
}

func (s *Source) parseCompanyFacts(raw []byte) (sources.RatingRecord, bool) {
	var cf companyFacts
	if err := json.Unmarshal(raw, &cf); err != nil {
		return sources.RatingRecord{}, false
	}
	cik := formatCIK(cf.CIK)
	if cik == "" {
		return sources.RatingRecord{}, false
	}
	taxByYear := annual10KValues(cf.Facts.USGAAP[conceptTaxPaid])
	if len(taxByYear) < 3 {
		return sources.RatingRecord{}, false
	}
	pretaxByYear := annual10KValues(cf.Facts.USGAAP[conceptPretax1])
	if len(pretaxByYear) < 3 {
		pretaxByYear = annual10KValues(cf.Facts.USGAAP[conceptPretax2])
	}
	if len(pretaxByYear) < 3 {
		return sources.RatingRecord{}, false
	}

	// Find common fiscal years, newest first, and take the latest 3.
	var common []int
	for yr := range taxByYear {
		if _, ok := pretaxByYear[yr]; ok {
			common = append(common, yr)
		}
	}
	if len(common) < 3 {
		return sources.RatingRecord{}, false
	}
	sort.Ints(common)
	window := common[len(common)-3:]
	lastFY := window[2]

	var sumTax, sumPretax float64
	for _, yr := range window {
		sumTax += taxByYear[yr]
		sumPretax += pretaxByYear[yr]
	}
	// Spec v6 §4.4: emit only when three-year pretax income is positive.
	if sumPretax <= 0 {
		return sources.RatingRecord{}, false
	}
	rate := sumTax / sumPretax
	if rate < -1 || rate > 1 {
		if s.Log != nil {
			s.Log.Info("clamping out-of-range cash effective tax rate",
				"cik", cik, "entity", cf.EntityName, "raw_rate", rate, "window_end_fy", lastFY)
		}
		if rate < -1 {
			rate = -1
		} else {
			rate = 1
		}
	}

	issue := "gov.tax_avoidance"
	unit := "ratio"
	urlStr := fmt.Sprintf("https://www.sec.gov/edgar/browse/?CIK=%s", cik)
	val := rate
	normVal := rate // already a dimensionless ratio; do not divide by revenue

	return sources.RatingRecord{
		ID: fmt.Sprintf("sec_xbrl_tax:%s:%d", cik, lastFY),
		Entity: sources.EntityRef{
			Scheme:          "cik",
			Value:           cik,
			Name:            cf.EntityName,
			Kind:            db.KindCompany,
			Country:         "US",
			AllowFuzzy:      false,
			CreateIfMissing: false,
		},
		Metric:          "cash_effective_tax_rate",
		Value:           &val,
		NormalizedValue: &normVal,
		HigherIsBetter:  true,
		Year:            &lastFY,
		URL:             &urlStr,
		Basis:           db.RatingBasisMetric,
		IssueCode:       &issue,
		Unit:            &unit,
	}, true
}

// annual10KValues extracts one USD value per fiscal year from 10-K full-year facts,
// keeping the most recently filed value for each year.
func annual10KValues(cd conceptData) map[int]float64 {
	pts := cd.Units["USD"]
	if len(pts) == 0 {
		return nil
	}
	type best struct {
		val   float64
		filed string
	}
	byYear := map[int]best{}
	for _, p := range pts {
		if p.Form != "10-K" && p.Form != "10-K/A" {
			continue
		}
		if !isFullYearDuration(p.Start, p.End) {
			continue
		}
		yr := p.FY
		if endT, err := time.Parse("2006-01-02", p.End); err == nil {
			yr = endT.Year()
		}
		if yr < 1990 || yr > 2100 {
			continue
		}
		if prev, ok := byYear[yr]; !ok || p.Filed >= prev.filed {
			byYear[yr] = best{val: p.Val, filed: p.Filed}
		}
	}
	out := make(map[int]float64, len(byYear))
	for yr, b := range byYear {
		out[yr] = b.val
	}
	return out
}

func isFullYearDuration(start, end string) bool {
	s, err1 := time.Parse("2006-01-02", start)
	e, err2 := time.Parse("2006-01-02", end)
	if err1 != nil || err2 != nil {
		return false
	}
	days := e.Sub(s).Hours() / 24.0
	return days >= 300 && days <= 400
}

func formatCIK(raw any) string {
	switch v := raw.(type) {
	case float64:
		if v <= 0 {
			return ""
		}
		return fmt.Sprintf("%010d", int64(v))
	case int:
		if v <= 0 {
			return ""
		}
		return fmt.Sprintf("%010d", v)
	case string:
		s := strings.TrimSpace(v)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
			return fmt.Sprintf("%010d", n)
		}
	}
	return ""
}
