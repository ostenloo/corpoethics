// Package wikirate ingests corporate ESG benchmarks (`wikirate`) and B Lab B Corp
// certification status (`bcorp`) from Wikirate's PostgREST API
// (https://data.wikirate.org/rest/v1/, CC BY 4.0, spec v2 §B.1, §B.2).
//
// Authentication requires two environment variables:
//   - WIKIRATE_PUBLISHABLE_KEY (sent in `apikey` header)
//   - WIKIRATE_API_KEY         (sent in `x-api-token` header)
//
// Companies are resolved deterministically via Wikirate's stored Wikidata QID, LEI,
// or SEC CIK when present, falling back to exact normalized name (CreateIfMissing=false).
package wikirate

import (
	"context"
	"encoding/json"
	"fmt"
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

const apiBase = "https://data.wikirate.org/rest/v1"

// benchmarkSpec defines one published-method Wikirate metric to ingest.
type benchmarkSpec struct {
	MetricID       int
	Slug           string // stored in ratings.metric
	IssueCode      string // empty for certifications
	Basis          string // db.RatingBasisRating | db.RatingBasisCertification
	ScaleMin       float64
	ScaleMax       float64
	HigherIsBetter bool
	Categorical    bool // true for B Corp Certification Status ("Certified" / "De-certified")
}

// benchmarkSpecs are published-method Wikirate benchmarks (>= 50 companies, spec v2 §B.1).
var benchmarkSpecs = []benchmarkSpec{
	{
		MetricID:       15519369,
		Slug:           "fashion_transparency_index",
		IssueCode:      "hr.supply_chain_abuse",
		Basis:          db.RatingBasisRating,
		ScaleMin:       0,
		ScaleMax:       10,
		HigherIsBetter: true,
	},
	{
		MetricID:       8171094,
		Slug:           "wba_chrb_ungp_score",
		IssueCode:      "hr.supply_chain_abuse",
		Basis:          db.RatingBasisRating,
		ScaleMin:       0,
		ScaleMax:       26,
		HigherIsBetter: true,
	},
	{
		MetricID:       171845,
		Slug:           "cdp_climate_disclosure_score",
		IssueCode:      "env.climate",
		Basis:          db.RatingBasisRating,
		ScaleMin:       0,
		ScaleMax:       100,
		HigherIsBetter: true,
	},
}

// bcorpSpecs pulls B Lab B Corp Certification Status (yes/no + year) via Wikirate
// instead of retired data.world (spec v2 §B.1). Stored with basis="certification"
// so it NEVER offsets harms.
var bcorpSpecs = []benchmarkSpec{
	{
		MetricID:       13660491,
		Slug:           "b_corp_certified",
		IssueCode:      "",
		Basis:          db.RatingBasisCertification,
		ScaleMin:       0,
		ScaleMax:       1,
		HigherIsBetter: true,
		Categorical:    true,
	},
}

// Source implements sources.Source for either `wikirate` benchmarks or `bcorp` certification.
type Source struct {
	*sources.Base
	Log   *slog.Logger
	name  string
	specs []benchmarkSpec
}

// New builds the `wikirate` ESG benchmarks adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	base.Store.Limit("data.wikirate.org", 4, 4)
	return &Source{Base: base, Log: log, name: "wikirate", specs: benchmarkSpecs}
}

// NewBCorp builds the `bcorp` B Corp Certification Status adapter backed by Wikirate's
// B Lab metric (spec v2 §B.1).
func NewBCorp(base *sources.Base, log *slog.Logger) *Source {
	base.Store.Limit("data.wikirate.org", 4, 4)
	return &Source{Base: base, Log: log, name: "bcorp", specs: bcorpSpecs}
}

// Name implements sources.Source.
func (s *Source) Name() string { return s.name }

// License implements sources.Source.
func (s *Source) License() sources.License {
	if s.name == "bcorp" {
		return sources.License{
			SPDXID:      "CC-BY-4.0",
			Attribution: "B Lab B Corp Certification Status via Wikirate, CC BY 4.0",
			URL:         "https://wikirate.org/B_Lab+B_Corp_Certification_Status",
		}
	}
	return sources.License{
		SPDXID:      "CC-BY-4.0",
		Attribution: "Wikirate contributors, CC BY 4.0",
		URL:         "https://wikirate.org",
	}
}

// Schedule implements sources.Source: monthly.
func (s *Source) Schedule() string {
	if s.name == "bcorp" {
		return "0 9 4 * *"
	}
	return "0 10 6 * *"
}

type apiAnswer struct {
	ID           int      `json:"id"`
	CompanyID    int      `json:"company_id"`
	Company      string   `json:"company"`
	MetricID     int      `json:"metric_id"`
	Year         int      `json:"year"`
	Value        string   `json:"value"`
	ValueNumeric *float64 `json:"value_numeric"`
}

type apiCompany struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Identifiers struct {
		Wikidata string `json:"wikidata"`
		LEI      string `json:"legal_entity_identifier"`
		CIK      string `json:"sec_central_index_key"`
	} `json:"company_identifiers"`
}

type savedBundle struct {
	Spec      benchmarkSpec      `json:"spec"`
	Answers   []apiAnswer        `json:"answers"`
	Companies map[int]apiCompany `json:"companies"`
}

func authHeaders() (map[string]string, error) {
	pub := strings.TrimSpace(os.Getenv("WIKIRATE_PUBLISHABLE_KEY"))
	tok := strings.TrimSpace(os.Getenv("WIKIRATE_API_KEY"))
	if pub == "" || tok == "" {
		return nil, fmt.Errorf("wikirate requires WIKIRATE_PUBLISHABLE_KEY and WIKIRATE_API_KEY")
	}
	return map[string]string{
		"apikey":         pub,
		"x-api-token":    tok,
		"Accept-Profile": "api",
		"Accept":         "application/json",
		"User-Agent":     "corpoethics/2.0 (corporate accountability research)",
	}, nil
}

// Fetch pages v1_answers for each configured metric and resolves company identifiers
// (Wikidata QID, LEI, SEC CIK) from v1_companies in batches of 100.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	headers, err := authHeaders()
	if err != nil {
		return batch, err
	}

	for _, spec := range s.specs {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		var answers []apiAnswer
		const pageSize = 1000
		for offset := 0; ; offset += pageSize {
			u := fmt.Sprintf("%s/v1_answers?select=id,company_id,company,metric_id,year,value,value_numeric&metric_id=eq.%d&order=id.asc&limit=%d&offset=%d",
				apiBase, spec.MetricID, pageSize, offset)
			raw, err := s.Store.GetWithHeaders(ctx, u, headers)
			if err != nil {
				return batch, fmt.Errorf("fetch wikirate metric %d offset %d: %w", spec.MetricID, offset, err)
			}
			var page []apiAnswer
			if err := json.Unmarshal(raw, &page); err != nil {
				return batch, fmt.Errorf("decode wikirate metric %d: %w", spec.MetricID, err)
			}
			answers = append(answers, page...)
			if len(page) < pageSize {
				break
			}
		}

		// Collect unique company IDs and batch-fetch their identifiers.
		seenID := map[int]bool{}
		var cids []int
		for _, a := range answers {
			if a.CompanyID > 0 && !seenID[a.CompanyID] {
				seenID[a.CompanyID] = true
				cids = append(cids, a.CompanyID)
			}
		}
		sort.Ints(cids)
		companies := map[int]apiCompany{}
		for i := 0; i < len(cids); i += 100 {
			end := i + 100
			if end > len(cids) {
				end = len(cids)
			}
			parts := make([]string, end-i)
			for j, id := range cids[i:end] {
				parts[j] = strconv.Itoa(id)
			}
			u := fmt.Sprintf("%s/v1_companies?select=id,name,company_identifiers&id=in.(%s)",
				apiBase, strings.Join(parts, ","))
			raw, err := s.Store.GetWithHeaders(ctx, u, headers)
			if err != nil {
				s.Log.Warn("wikirate companies batch failed", "metric", spec.Slug, "offset", i, "err", err)
				continue
			}
			var rows []apiCompany
			if err := json.Unmarshal(raw, &rows); err == nil {
				for _, c := range rows {
					companies[c.ID] = c
				}
			}
		}

		payload, err := json.Marshal(savedBundle{
			Spec:      spec,
			Answers:   answers,
			Companies: companies,
		})
		if err != nil {
			return batch, err
		}
		f, err := s.Store.Save(ctx, s.Name(), s.RunID,
			fmt.Sprintf("%s/v1_answers?metric_id=%d", apiBase, spec.MetricID), payload,
			sources.FetchOptions{Tag: "wikirate:" + spec.Slug, Ext: ".json"})
		if err != nil {
			return batch, err
		}
		batch.Files = append(batch.Files, f)
		s.Log.Info("fetched wikirate metric", "source", s.Name(), "metric", spec.Slug,
			"answers", len(answers), "companies", len(companies))
	}
	return batch, nil
}

// Parse keeps the latest valid answer per (company, metric) and emits RatingRecords.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, "wikirate:") {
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
			var bundle savedBundle
			if err := json.Unmarshal(raw, &bundle); err != nil {
				yield(nil, fmt.Errorf("decode %s: %w", f.Path, err))
				return
			}
			for _, rec := range parseBundle(bundle) {
				if !yield(rec, nil) {
					return
				}
			}
		}
	}
}

func parseBundle(b savedBundle) []sources.RatingRecord {
	// Keep the latest year's valid answer per company_id.
	latest := map[int]apiAnswer{}
	for _, a := range b.Answers {
		if a.CompanyID <= 0 || strings.TrimSpace(a.Company) == "" {
			continue
		}
		if _, ok := extractValue(b.Spec, a); !ok {
			continue
		}
		if prev, exists := latest[a.CompanyID]; !exists || a.Year > prev.Year || (a.Year == prev.Year && a.ID > prev.ID) {
			latest[a.CompanyID] = a
		}
	}

	cids := make([]int, 0, len(latest))
	for cid := range latest {
		cids = append(cids, cid)
	}
	sort.Ints(cids)

	var out []sources.RatingRecord
	for _, cid := range cids {
		a := latest[cid]
		val, ok := extractValue(b.Spec, a)
		if !ok {
			continue
		}
		ref := buildEntityRef(a.Company, b.Companies[cid])
		sMin, sMax := b.Spec.ScaleMin, b.Spec.ScaleMax
		yr := a.Year
		recURL := fmt.Sprintf("https://wikirate.org/~%d", a.ID)

		rec := sources.RatingRecord{
			ID:             fmt.Sprintf("%s:%d:%d", b.Spec.Slug, cid, yr),
			Entity:         ref,
			Metric:         b.Spec.Slug,
			Value:          &val,
			ScaleMin:       &sMin,
			ScaleMax:       &sMax,
			HigherIsBetter: b.Spec.HigherIsBetter,
			Year:           &yr,
			URL:            &recURL,
			Basis:          b.Spec.Basis,
		}
		if b.Spec.IssueCode != "" {
			iss := b.Spec.IssueCode
			rec.IssueCode = &iss
		}
		out = append(out, rec)
	}
	return out
}

func extractValue(spec benchmarkSpec, a apiAnswer) (float64, bool) {
	if spec.Categorical {
		v := strings.ToLower(strings.TrimSpace(a.Value))
		switch v {
		case "certified", "yes", "true":
			return 1, true
		case "de-certified", "decertified", "no", "false":
			return 0, true
		default:
			return 0, false
		}
	}
	if a.ValueNumeric != nil {
		return *a.ValueNumeric, true
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64); err == nil {
		return v, true
	}
	return 0, false
}

// buildEntityRef prefers deterministic identifiers (Wikidata QID -> LEI -> SEC CIK)
// with fallback to exact normalized company name (CreateIfMissing=false).
func buildEntityRef(companyName string, c apiCompany) sources.EntityRef {
	name := strings.TrimSpace(sources.CleanUTF8(companyName))
	if qid := strings.TrimSpace(c.Identifiers.Wikidata); strings.HasPrefix(qid, "Q") {
		return sources.EntityRef{QID: qid, Name: name, Kind: db.KindCompany, CreateIfMissing: false}
	}
	if lei := strings.ToUpper(strings.TrimSpace(c.Identifiers.LEI)); len(lei) == 20 {
		return sources.EntityRef{Scheme: "lei", Value: lei, Name: name, Kind: db.KindCompany, CreateIfMissing: false}
	}
	if cik := strings.TrimLeft(strings.TrimSpace(c.Identifiers.CIK), "0"); cik != "" {
		return sources.EntityRef{Scheme: "sec_cik", Value: cik, Name: name, Kind: db.KindCompany, CreateIfMissing: false}
	}
	return sources.EntityRef{Name: name, Kind: db.KindCompany, CreateIfMissing: false}
}
