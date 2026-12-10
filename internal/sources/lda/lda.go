// Package lda ingests federal lobbying disclosure filings from Congress's migrated
// LDA REST API (https://lda.gov/api/v1/filings/, public domain, spec v1 §3, v2 §B.1).
//
// Political activity is shown factually: this adapter records lobbying spend by
// client company, filing year, and LDA general issue code, never scoring lobbying
// as good or bad.
package lda

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// apiBase is the migrated Senate/House joint LDA API root (confirmed 2026-12-10;
// lda.senate.gov retired / 503).
const apiBase = "https://lda.gov/api/v1/filings/"

// Source is the federal lobbying disclosure ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the adapter. Rate limits respect lda.gov's documented ceilings:
// 15 req/min anonymous (0.23 req/s) or 120 req/min with LDA_API_KEY (1.8 req/s).
func New(base *sources.Base, log *slog.Logger) *Source {
	if strings.TrimSpace(os.Getenv("LDA_API_KEY")) != "" {
		base.Store.Limit("lda.gov", 1.8, 2)
	} else {
		base.Store.Limit("lda.gov", 0.23, 1)
	}
	return &Source{Base: base, Log: log}
}

// Name implements sources.Source.
func (s *Source) Name() string { return "lda" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Senate Office of Public Records & House Clerk, Lobbying Disclosure Act filings (lda.gov, public domain)",
		URL:         "https://lda.gov",
	}
}

// Schedule implements sources.Source: quarterly.
func (s *Source) Schedule() string { return "0 9 5 1,4,7,10 *" }

func configuredYears(now time.Time) []int {
	if raw := strings.TrimSpace(os.Getenv("LDA_YEARS")); raw != "" {
		var out []int
		for _, p := range strings.Split(raw, ",") {
			if y, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && y >= 1999 && y <= now.Year()+1 {
				out = append(out, y)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return []int{now.Year(), now.Year() - 1}
}

func configuredMinAmount() int {
	if raw := strings.TrimSpace(os.Getenv("LDA_MIN_AMOUNT")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			return n
		}
	}
	return 5000
}

func configuredMaxPages() int {
	if raw := strings.TrimSpace(os.Getenv("LDA_MAX_PAGES")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return 0
}

type pageResp struct {
	Count   int      `json:"count"`
	Next    *string  `json:"next"`
	Results []filing `json:"results"`
}

type filing struct {
	UUID       string  `json:"filing_uuid"`
	Type       string  `json:"filing_type"`
	Year       int     `json:"filing_year"`
	Period     string  `json:"filing_period"`
	Income     *string `json:"income"`
	Expenses   *string `json:"expenses"`
	DTPosted   string  `json:"dt_posted"`
	Registrant struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	} `json:"registrant"`
	Client struct {
		ID               int    `json:"id"`
		Name             string `json:"name"`
		GovernmentEntity *bool  `json:"client_government_entity"`
	} `json:"client"`
	Activities []struct {
		GeneralIssueCode string `json:"general_issue_code"`
	} `json:"lobbying_activities"`
}

// Fetch pages lda.gov/api/v1/filings/ for each configured year (or since last run
// on incremental refreshes), saving compact yearly JSON slices to RawStore.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	years := configuredYears(time.Now().UTC())
	minAmt := configuredMinAmount()
	maxPages := configuredMaxPages()

	headers := map[string]string{"Accept": "application/json"}
	if key := strings.TrimSpace(os.Getenv("LDA_API_KEY")); key != "" {
		headers["Authorization"] = "Token " + key
	}

	postedAfter := ""
	if !since.IsZero() && since.Year() > 1999 && strings.TrimSpace(os.Getenv("LDA_FULL")) == "" {
		postedAfter = since.UTC().AddDate(0, 0, -7).Format("2006-01-02")
	}

	for _, yr := range years {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		nextURL := fmt.Sprintf("%s?filing_year=%d&filing_amount_reported_min=%d&page_size=25",
			apiBase, yr, minAmt)
		if postedAfter != "" {
			nextURL += "&filing_dt_posted_after=" + postedAfter
		}

		var collected []filing
		pages := 0
		for nextURL != "" {
			if err := ctx.Err(); err != nil {
				return batch, err
			}
			if maxPages > 0 && pages >= maxPages {
				s.Log.Info("lda page cap reached", "year", yr, "pages", pages, "filings", len(collected))
				break
			}
			raw, err := s.Store.GetWithHeaders(ctx, nextURL, headers)
			if err != nil {
				if len(collected) > 0 {
					s.Log.Warn("lda page walk interrupted; keeping collected filings",
						"year", yr, "pages", pages, "filings", len(collected), "err", err)
					break
				}
				return batch, fmt.Errorf("lda %d page %d: %w", yr, pages+1, err)
			}
			var page pageResp
			if err := json.Unmarshal(raw, &page); err != nil {
				return batch, fmt.Errorf("decode lda %d page %d: %w", yr, pages+1, err)
			}
			collected = append(collected, page.Results...)
			pages++
			if pages%50 == 0 {
				s.Log.Info("lda fetch progress", "source", s.Name(), "year", yr,
					"pages", pages, "filings", len(collected), "total", page.Count)
			}
			if page.Next == nil || *page.Next == "" || len(page.Results) == 0 {
				break
			}
			nextURL = *page.Next
		}
		if len(collected) == 0 {
			continue
		}
		merged, err := json.Marshal(pageResp{Count: len(collected), Results: collected})
		if err != nil {
			return batch, err
		}
		f, err := s.Store.Save(ctx, s.Name(), s.RunID,
			fmt.Sprintf("%s?filing_year=%d&min=%d", apiBase, yr, minAmt), merged,
			sources.FetchOptions{Tag: fmt.Sprintf("lda:%d", yr), Ext: ".json"})
		if err != nil {
			return batch, err
		}
		batch.Files = append(batch.Files, f)
		s.Log.Info("fetched lda year", "source", s.Name(), "year", yr,
			"pages", pages, "filings", len(collected))
	}
	return batch, nil
}

// Parse deduplicates amended filings (keeping the latest dt_posted per
// client/registrant/year/period), skips government clients, splits each filing's
// reported spend evenly across its distinct LDA general issue codes, and aggregates
// to one PoliticalRecord per (client, year, issue_code).
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		type slotKey struct {
			clientNorm string
			registrant int
			year       int
			period     string
		}
		latest := map[slotKey]filing{}

		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, "lda:") {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			raw, err := os.ReadFile(f.Path)
			if err != nil {
				yield(nil, err)
				return
			}
			var page pageResp
			if err := json.Unmarshal(raw, &page); err != nil {
				yield(nil, fmt.Errorf("decode %s: %w", f.Path, err))
				return
			}
			for _, fl := range page.Results {
				if fl.Client.GovernmentEntity != nil && *fl.Client.GovernmentEntity {
					continue
				}
				clientName := strings.TrimSpace(sources.CleanUTF8(fl.Client.Name))
				if clientName == "" || fl.Year == 0 {
					continue
				}
				if filingAmount(fl) <= 0 {
					continue
				}
				k := slotKey{
					clientNorm: strings.ToLower(clientName),
					registrant: fl.Registrant.ID,
					year:       fl.Year,
					period:     strings.ToLower(strings.TrimSpace(fl.Period)),
				}
				if prev, exists := latest[k]; !exists || fl.DTPosted > prev.DTPosted {
					latest[k] = fl
				}
			}
		}

		type aggKey struct {
			clientNorm string
			year       int
			issue      string
		}
		type aggVal struct {
			clientName string
			amount     float64
		}
		totals := map[aggKey]*aggVal{}
		for _, fl := range latest {
			amt := filingAmount(fl)
			if amt <= 0 {
				continue
			}
			issues := distinctIssues(fl)
			share := amt / float64(len(issues))
			name := strings.TrimSpace(sources.CleanUTF8(fl.Client.Name))
			norm := strings.ToLower(name)
			for _, iss := range issues {
				k := aggKey{clientNorm: norm, year: fl.Year, issue: iss}
				if cur, ok := totals[k]; ok {
					cur.amount += share
				} else {
					totals[k] = &aggVal{clientName: name, amount: share}
				}
			}
		}

		keys := make([]aggKey, 0, len(totals))
		for k := range totals {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].year != keys[j].year {
				return keys[i].year < keys[j].year
			}
			if keys[i].clientNorm != keys[j].clientNorm {
				return keys[i].clientNorm < keys[j].clientNorm
			}
			return keys[i].issue < keys[j].issue
		})

		for _, k := range keys {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			v := totals[k]
			amt := math.Round(v.amount*100) / 100
			if amt <= 0 {
				continue
			}
			iss := k.issue
			rec := sources.PoliticalRecord{
				ID: fmt.Sprintf("lda:%d:%s:%s", k.year, k.clientNorm, iss),
				Entity: sources.EntityRef{
					Name:            v.clientName,
					Kind:            db.KindCompany,
					CreateIfMissing: false,
				},
				Cycle:     k.year,
				Channel:   "lobbying",
				IssueCode: &iss,
				AmountUSD: amt,
			}
			if !yield(rec, nil) {
				return
			}
		}
	}
}

// filingAmount returns expenses (in-house corporate lobbying) if positive, otherwise
// income (outside firm fees billed to the client).
func filingAmount(fl filing) float64 {
	if fl.Expenses != nil {
		if v, err := strconv.ParseFloat(strings.TrimSpace(*fl.Expenses), 64); err == nil && v > 0 {
			return v
		}
	}
	if fl.Income != nil {
		if v, err := strconv.ParseFloat(strings.TrimSpace(*fl.Income), 64); err == nil && v > 0 {
			return v
		}
	}
	return 0
}

func distinctIssues(fl filing) []string {
	seen := map[string]bool{}
	var out []string
	for _, a := range fl.Activities {
		c := strings.ToUpper(strings.TrimSpace(a.GeneralIssueCode))
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return []string{"GEN"}
	}
	sort.Strings(out)
	return out
}
