package lda

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const contributionsBase = "https://lda.gov/api/v1/contributions/"

// Source203 ingests LD-203 lobbyist and registrant political contributions from
// https://lda.gov/api/v1/contributions/ for in-house registrants only (spec v6 §3.3).
// Individual contributor/lobbyist names are never stored in the database.
type Source203 struct {
	*sources.Base
	Log   *slog.Logger
	Years []int
}

// New203 builds the lda203 adapter using the same key and rate limit as lda.
func New203(base *sources.Base, log *slog.Logger) *Source203 {
	if base != nil && base.Store != nil {
		if strings.TrimSpace(os.Getenv("LDA_API_KEY")) != "" {
			base.Store.Limit("lda.gov", 1.8, 2)
		} else {
			base.Store.Limit("lda.gov", 0.23, 1)
		}
	}
	return &Source203{
		Base:  base,
		Log:   log,
		Years: configuredYears(time.Now().UTC()),
	}
}

func (s *Source203) Name() string { return "lda203" }

func (s *Source203) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Senate Office of Public Records & House Clerk, LD-203 Contribution Reports (lda.gov, public domain)",
		URL:         "https://lda.gov",
	}
}

func (s *Source203) Schedule() string { return "0 10 5 1,4,7,10 *" }

// Fetch pages https://lda.gov/api/v1/contributions/ for each configured year
// (or reads LDA203_JSON_PATH for local/offline runs).
func (s *Source203) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if local := strings.TrimSpace(os.Getenv("LDA203_JSON_PATH")); local != "" {
		if _, err := os.Stat(local); err != nil {
			return batch, fmt.Errorf("LDA203_JSON_PATH %q: %w", local, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "ld203-page", Path: local})
		return batch, nil
	}

	apiKey := strings.TrimSpace(os.Getenv("LDA_API_KEY"))
	headers := map[string]string{}
	if apiKey != "" {
		headers["Authorization"] = "Token " + apiKey
	}
	maxPages := configuredMaxPages()
	years := s.Years
	if len(years) == 0 {
		years = configuredYears(time.Now().UTC())
	}

	for _, yr := range years {
		nextURL := fmt.Sprintf("%s?filing_year=%d&page_size=25", contributionsBase, yr)
		for page := 1; nextURL != "" && page <= maxPages; page++ {
			if err := ctx.Err(); err != nil {
				return batch, err
			}
			body, err := s.Store.GetWithHeaders(ctx, nextURL, headers)
			if err != nil {
				return batch, fmt.Errorf("lda203 year %d page %d: %w", yr, page, err)
			}
			f, err := s.Store.Save(ctx, s.Name(), s.RunID, nextURL, body, sources.FetchOptions{
				Tag: fmt.Sprintf("ld203-%d-%d", yr, page),
				Ext: ".json",
			})
			if err != nil {
				return batch, err
			}
			batch.Files = append(batch.Files, f)

			var envelope struct {
				Next *string `json:"next"`
			}
			if err := json.Unmarshal(body, &envelope); err != nil || envelope.Next == nil || *envelope.Next == "" {
				break
			}
			if _, err := url.Parse(*envelope.Next); err != nil {
				break
			}
			nextURL = *envelope.Next
		}
	}
	return batch, nil
}

type ld203Page struct {
	Results []ld203Filing `json:"results"`
}

type ld203Filing struct {
	FilingUUID        string             `json:"filing_uuid"`
	FilingYear        int                `json:"filing_year"`
	Registrant        ld203Org           `json:"registrant"`
	Client            *ld203Org          `json:"client"`
	ContributionItems []ld203ContribItem `json:"contribution_items"`
}

type ld203Org struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	SelfFiler   *bool  `json:"self_filer"`
}

type ld203ContribItem struct {
	ContributionType string `json:"contribution_type"`
	Amount           string `json:"amount"`
	Date             string `json:"date"`
}

type regCycleKey struct {
	norm  string
	cycle int
}

// Parse aggregates LD-203 contributions per (in-house registrant, election cycle).
// Outside lobbying firms' contributions are skipped and never attached to clients.
func (s *Source203) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		totals := map[regCycleKey]float64{}
		sampleRaw := map[string]string{}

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
			var page ld203Page
			if err := json.Unmarshal(raw, &page); err != nil {
				yield(nil, fmt.Errorf("decode %s: %w", f.Path, err))
				return
			}
			for _, filing := range page.Results {
				if !isInHouseRegistrant(filing) {
					continue
				}
				regName := strings.Join(strings.Fields(filing.Registrant.Name), " ")
				norm := resolve.Normalize(regName)
				if norm == "" || filing.FilingYear < 2000 {
					continue
				}
				cycle := filing.FilingYear
				if cycle%2 != 0 {
					cycle++
				}
				var sum float64
				for _, item := range filing.ContributionItems {
					if amt, err := strconv.ParseFloat(strings.TrimSpace(item.Amount), 64); err == nil && amt > 0 {
						sum += amt
					}
				}
				if sum <= 0 {
					continue
				}
				if sampleRaw[norm] == "" {
					sampleRaw[norm] = regName
				}
				totals[regCycleKey{norm: norm, cycle: cycle}] += sum
			}
		}

		keys := make([]regCycleKey, 0, len(totals))
		for k := range totals {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].norm != keys[j].norm {
				return keys[i].norm < keys[j].norm
			}
			return keys[i].cycle < keys[j].cycle
		})

		for _, k := range keys {
			rec := sources.PoliticalRecord{
				ID: fmt.Sprintf("lda203:%d:%s", k.cycle, k.norm),
				Entity: sources.EntityRef{
					Name:            sampleRaw[k.norm],
					Kind:            db.KindCompany,
					Country:         "US",
					AllowFuzzy:      false,
					CreateIfMissing: false,
				},
				Cycle:     k.cycle,
				Channel:   db.ChannelLobbyistContrib,
				AmountUSD: totals[k],
			}
			if !yield(rec, nil) {
				return
			}
		}
	}
}

// isInHouseRegistrant checks that the filing belongs to an organization lobbying
// for itself, not an outside lobbying or law firm filing on behalf of clients.
func isInHouseRegistrant(f ld203Filing) bool {
	if f.Registrant.SelfFiler != nil {
		return *f.Registrant.SelfFiler
	}
	regNorm := resolve.Normalize(f.Registrant.Name)
	if regNorm == "" {
		return false
	}
	if f.Client != nil && strings.TrimSpace(f.Client.Name) != "" {
		return resolve.Normalize(f.Client.Name) == regNorm
	}
	low := strings.ToLower(f.Registrant.Name + " " + f.Registrant.Description)
	for _, kw := range []string{
		"lobbying firm", "government relations", "public affairs", "public strategies",
		"law firm", "attorneys at law", " llp", "p.c.", "pllc",
	} {
		if strings.Contains(low, kw) {
			return false
		}
	}
	return true
}
