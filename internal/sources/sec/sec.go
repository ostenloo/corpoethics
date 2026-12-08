// Package sec ingests EDGAR: the CIK/ticker/name map, registrant facts, and the
// Exhibit 21 subsidiary list from each public parent's latest 10-K. SEC EX-21 is the
// highest-authority source for a current parent (spec 3, 5.1, 5.2).
package sec

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// Endpoints confirmed 2026-12-07. EDGAR requires a User-Agent carrying a contact
// address and asks for no more than 10 requests a second.
const (
	tickersURL     = "https://www.sec.gov/files/company_tickers.json"
	submissionsFmt = "https://data.sec.gov/submissions/CIK%010d.json"
	filingIndexFmt = "https://www.sec.gov/Archives/edgar/data/%d/%s/%s-index.html"
	archiveBase    = "https://www.sec.gov"
)

// Source is the EDGAR ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger

	// MaxRegistrants bounds one run. EDGAR lists about 12,000 registrants and the
	// full walk is three requests each, so a bounded run is the way to make
	// progress inside a weekend. 0 means all of them.
	MaxRegistrants int

	// UnparsedPath collects exhibits the rules could not read, for the phase-2 LLM
	// fallback to pick up (5.1).
	UnparsedPath string
}

// New builds the adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	max := 0
	if v := os.Getenv("SEC_MAX_REGISTRANTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			max = n
		}
	}
	base.Store.Limit("www.sec.gov", 8, 8)
	base.Store.Limit("data.sec.gov", 8, 8)
	return &Source{Base: base, Log: log, MaxRegistrants: max,
		UnparsedPath: envOr("SEC_UNPARSED_PATH", "docs/ex21-unparsed.csv")}
}

// Name implements sources.Source.
func (s *Source) Name() string { return "sec" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{SPDXID: "public-domain",
		Attribution: "U.S. Securities and Exchange Commission, EDGAR (public domain)",
		URL:         "https://www.sec.gov/edgar"}
}

// Schedule implements sources.Source: quarterly, after 10-K season.
func (s *Source) Schedule() string { return "0 4 1 1,4,7,10 *" }

// registrant is the condensed record we keep per CIK.
type registrant struct {
	CIK            int      `json:"cik"`
	Name           string   `json:"name"`
	Tickers        []string `json:"tickers,omitempty"`
	LEI            string   `json:"lei,omitempty"`
	Website        string   `json:"website,omitempty"`
	SIC            string   `json:"sic,omitempty"`
	SICDescription string   `json:"sic_description,omitempty"`
	State          string   `json:"state_of_incorporation,omitempty"`
	LatestTenK     string   `json:"latest_10k_accession,omitempty"`
	TenKFiledOn    string   `json:"latest_10k_filed_on,omitempty"`
	SourceURL      string   `json:"source_url"`
}

// Fetch walks the ticker map, then each registrant's submissions and the EX-21 of its
// latest 10-K. `since` skips registrants whose newest 10-K predates the last run.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}

	tickersFile, err := s.Store.Fetch(ctx, s.Name(), s.RunID, tickersURL,
		sources.FetchOptions{Tag: "tickers", Ext: ".json"})
	if err != nil {
		return batch, fmt.Errorf("company_tickers.json: %w", err)
	}
	batch.Files = append(batch.Files, tickersFile)

	ciks, names, err := readTickerMap(tickersFile.Path)
	if err != nil {
		return batch, err
	}
	s.Log.Info("ticker map read", "source", s.Name(), "registrants", len(ciks))
	if s.MaxRegistrants > 0 && len(ciks) > s.MaxRegistrants {
		ciks = ciks[:s.MaxRegistrants]
		s.Log.Info("bounding this run", "source", s.Name(), "registrants", len(ciks),
			"env", "SEC_MAX_REGISTRANTS")
	}

	var regs []registrant
	for i, cik := range ciks {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		reg, err := s.fetchRegistrant(ctx, cik, names[cik])
		if err != nil {
			s.Log.Warn("registrant skipped", "source", s.Name(), "cik", cik, "err", err)
			continue
		}
		regs = append(regs, reg)

		// Only walk to the exhibit when the 10-K is newer than our last run.
		if reg.LatestTenK != "" && newerThan(reg.TenKFiledOn, since) {
			f, err := s.fetchEX21(ctx, reg)
			if err != nil {
				s.Log.Warn("ex-21 not retrieved", "source", s.Name(), "cik", cik, "err", err)
			} else if f != nil {
				batch.Files = append(batch.Files, *f)
			}
		}
		if (i+1)%250 == 0 {
			s.Log.Info("registrant progress", "source", s.Name(), "done", i+1, "of", len(ciks))
		}
	}

	body, err := json.Marshal(regs)
	if err != nil {
		return batch, err
	}
	regFile, err := s.Store.Save(ctx, s.Name(), s.RunID, "registrants", body,
		sources.FetchOptions{Tag: "registrants", Ext: ".json"})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, regFile)
	return batch, nil
}

func (s *Source) fetchRegistrant(ctx context.Context, cik int, fallbackName string) (registrant, error) {
	url := fmt.Sprintf(submissionsFmt, cik)
	body, err := s.Store.GetJSON(ctx, url)
	if err != nil {
		return registrant{}, err
	}
	var sub struct {
		CIK            string   `json:"cik"`
		Name           string   `json:"name"`
		Tickers        []string `json:"tickers"`
		LEI            string   `json:"lei"`
		Website        string   `json:"website"`
		SIC            string   `json:"sic"`
		SICDescription string   `json:"sicDescription"`
		State          string   `json:"stateOfIncorporation"`
		Filings        struct {
			Recent struct {
				Accession  []string `json:"accessionNumber"`
				FilingDate []string `json:"filingDate"`
				Form       []string `json:"form"`
			} `json:"recent"`
		} `json:"filings"`
	}
	if err := json.Unmarshal(body, &sub); err != nil {
		return registrant{}, fmt.Errorf("decode submissions: %w", err)
	}

	reg := registrant{
		CIK: cik, Name: orElse(sub.Name, fallbackName), Tickers: sub.Tickers,
		LEI: sub.LEI, Website: sub.Website, SIC: sub.SIC,
		SICDescription: sub.SICDescription, State: sub.State, SourceURL: url,
	}
	r := sub.Filings.Recent
	for i, form := range r.Form {
		// The recent list is newest first, so the first 10-K is the latest one.
		if form == "10-K" && i < len(r.Accession) && i < len(r.FilingDate) {
			reg.LatestTenK = r.Accession[i]
			reg.TenKFiledOn = r.FilingDate[i]
			break
		}
	}
	return reg, nil
}

// exhibitRow matches a row of the filing index whose Type column is EX-21.
var exhibitRow = regexp.MustCompile(`(?is)<tr[^>]*>(.*?)</tr>`)
var hrefPattern = regexp.MustCompile(`(?i)href="([^"]+)"`)

// fetchEX21 finds the EX-21 document in a filing's index and stores it. The index
// types each document, which is the only reliable way to find the exhibit: file
// naming differs for every registrant.
func (s *Source) fetchEX21(ctx context.Context, reg registrant) (*sources.RawFile, error) {
	bare := strings.ReplaceAll(reg.LatestTenK, "-", "")
	indexURL := fmt.Sprintf(filingIndexFmt, reg.CIK, bare, reg.LatestTenK)
	body, err := s.Store.GetJSON(ctx, indexURL)
	if err != nil {
		return nil, err
	}

	var href string
	for _, m := range exhibitRow.FindAllSubmatch(body, -1) {
		row := string(m[1])
		if !strings.Contains(strings.ToUpper(stripTags(row)), "EX-21") {
			continue
		}
		if h := hrefPattern.FindStringSubmatch(row); h != nil {
			href = h[1]
			break
		}
	}
	if href == "" {
		return nil, fmt.Errorf("no EX-21 in filing %s", reg.LatestTenK)
	}
	if strings.HasPrefix(href, "/") {
		href = archiveBase + href
	}

	ext := filepath.Ext(href)
	if ext == "" {
		ext = ".htm"
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, href, sources.FetchOptions{
		Tag: fmt.Sprintf("ex21|%d|%s|%s", reg.CIK, reg.LatestTenK, reg.TenKFiledOn),
		Ext: ext,
	})
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// Parse emits registrant entities, then the ownership edges from each EX-21.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		var unparsed []unparsedExhibit

		if f, ok := batch.File("registrants"); ok {
			raw, err := os.ReadFile(f.Path)
			if err != nil {
				yield(nil, err)
				return
			}
			var regs []registrant
			if err := json.Unmarshal(raw, &regs); err != nil {
				yield(nil, fmt.Errorf("decode registrants: %w", err))
				return
			}
			for _, reg := range regs {
				if !yield(registrantRecord(reg), nil) {
					return
				}
			}
		}

		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, "ex21|") {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			cik, accession, filedOn, err := parseEX21Tag(f.Tag)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			raw, err := os.ReadFile(f.Path)
			if err != nil {
				if !yield(nil, fmt.Errorf("read %s: %w", f.Path, err)) {
					return
				}
				continue
			}

			subs, err := ParseExhibit21(raw)
			if err != nil || len(subs) == 0 {
				// An exhibit the rules cannot read is logged and skipped in v1; the
				// phase-2 LLM fallback reads this file (5.1).
				reason := "no subsidiary rows recognised"
				if err != nil {
					reason = err.Error()
				}
				unparsed = append(unparsed, unparsedExhibit{
					CIK: cik, Accession: accession, URL: f.URL, Reason: reason})
				continue
			}

			parentRef := sources.EntityRef{
				Scheme: db.SchemeCIK, Value: fmt.Sprintf("%010d", cik),
				Kind: db.KindCompany, CreateIfMissing: false,
			}
			for _, sub := range subs {
				for _, rec := range sub.records(parentRef, cik, accession, filedOn, f.ID) {
					if !yield(rec, nil) {
						return
					}
				}
			}
		}

		if len(unparsed) > 0 {
			if err := s.writeUnparsed(unparsed); err != nil {
				s.Log.Warn("could not write the unparsed-exhibit log",
					"path", s.UnparsedPath, "err", err)
			} else {
				s.Log.Info("exhibits the rules could not read were logged",
					"count", len(unparsed), "path", s.UnparsedPath)
			}
		}
	}
}

var edgarStateSuffix = regexp.MustCompile(`\s+/[A-Z]{2,3}/?\s*$`)

func cleanEDGARName(name string) string {
	cleaned := strings.TrimSpace(edgarStateSuffix.ReplaceAllString(strings.TrimSpace(name), ""))
	if cleaned == "" {
		return strings.TrimSpace(name)
	}
	return cleaned
}

func registrantRecord(reg registrant) sources.EntityRecord {
	displayName := cleanEDGARName(reg.Name)
	rec := sources.EntityRecord{
		ID: fmt.Sprintf("registrant|%010d", reg.CIK),
		Ref: sources.EntityRef{Scheme: db.SchemeCIK, Value: fmt.Sprintf("%010d", reg.CIK),
			Name: displayName, Kind: db.KindCompany, CreateIfMissing: true},
		Kind: db.KindCompany,
		Name: displayName,
		Keys: map[string]string{db.SchemeCIK: fmt.Sprintf("%010d", reg.CIK)},
	}
	if displayName != strings.TrimSpace(reg.Name) && strings.TrimSpace(reg.Name) != "" {
		rec.Aliases = append(rec.Aliases, sources.Alias{Name: strings.TrimSpace(reg.Name), Type: db.AliasOfficial})
	}
	if reg.LEI != "" {
		rec.Keys[db.SchemeLEI] = strings.ToUpper(reg.LEI)
	}
	for _, t := range reg.Tickers {
		if t != "" {
			rec.Keys[db.SchemeTicker] = strings.ToUpper(t)
			break // the identifier table holds one ticker; the rest are aliases
		}
	}
	for _, t := range reg.Tickers {
		rec.Aliases = append(rec.Aliases, sources.Alias{Name: t, Type: db.AliasTicker})
	}
	// Every EDGAR registrant is a US filer, which is what makes the US enforcement
	// sources' coverage meaningful for it (6.4).
	us := "US"
	rec.Facts.Country = &us
	yes := true
	rec.Facts.IsPublic = &yes
	if reg.Website != "" {
		w := reg.Website
		rec.Facts.Website = &w
	}
	if sic := sicToNAICS(reg.SIC); sic != "" {
		rec.Facts.IndustryCode = &sic
	}
	return rec
}

func parseEX21Tag(tag string) (cik int, accession, filedOn string, err error) {
	parts := strings.Split(tag, "|")
	if len(parts) != 4 {
		return 0, "", "", fmt.Errorf("malformed ex21 tag %q", tag)
	}
	cik, err = strconv.Atoi(parts[1])
	if err != nil {
		return 0, "", "", fmt.Errorf("malformed cik in tag %q", tag)
	}
	return cik, parts[2], parts[3], nil
}

type unparsedExhibit struct {
	CIK       int
	Accession string
	URL       string
	Reason    string
}

func (s *Source) writeUnparsed(rows []unparsedExhibit) error {
	if err := os.MkdirAll(filepath.Dir(s.UnparsedPath), 0o755); err != nil {
		return err
	}
	f, err := os.Create(s.UnparsedPath)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	if err := w.Write([]string{"cik", "accession", "url", "reason"}); err != nil {
		return err
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].CIK < rows[j].CIK })
	for _, r := range rows {
		if err := w.Write([]string{strconv.Itoa(r.CIK), r.Accession, r.URL, r.Reason}); err != nil {
			return err
		}
	}
	return w.Error()
}

func readTickerMap(path string) ([]int, map[int]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	// The file is a JSON object keyed by row number: {"0":{"cik_str":320193,...}}.
	var rows map[string]struct {
		CIK    int    `json:"cik_str"`
		Ticker string `json:"ticker"`
		Title  string `json:"title"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, nil, fmt.Errorf("decode company_tickers.json: %w", err)
	}
	names := map[int]string{}
	seen := map[int]bool{}
	var ciks []int
	for _, r := range rows {
		if r.CIK == 0 || seen[r.CIK] {
			continue
		}
		seen[r.CIK] = true
		ciks = append(ciks, r.CIK)
		names[r.CIK] = r.Title
	}
	sort.Ints(ciks)
	return ciks, names, nil
}

func newerThan(filedOn string, since time.Time) bool {
	if since.IsZero() || since.Year() < 1900 {
		return true
	}
	t, err := sources.ParseDate(filedOn)
	if err != nil {
		return true // an unreadable date is not a reason to skip the exhibit
	}
	return t.After(since)
}

var tagPattern = regexp.MustCompile(`(?s)<[^>]+>`)

func stripTags(s string) string { return tagPattern.ReplaceAllString(s, " ") }

func orElse(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
