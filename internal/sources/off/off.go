// Package off ingests Open Food Facts: grocery and household barcodes, their brands,
// and the brand owner behind each brand (spec 3, 5.1).
//
// Open Food Facts is ODbL, which puts share-alike terms on any derived database. The
// licence and attribution are registered in the sources table and returned by the API
// with every record that comes from here.
package off

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// dumpURL is the delimited export, confirmed 2026-12-07. It is tab-separated despite
// the .csv name, redirects to S3, and runs to several gigabytes.
const dumpURL = "https://static.openfoodfacts.org/data/en.openfoodfacts.org.products.csv.gz"

// minProducts is the threshold from spec 5.1: a brand needs this many products before
// it is worth an entity. Below it the "brand" is usually a typo or a one-off import.
const minProducts = 5

// Source is the Open Food Facts ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger

	// MinProducts can be lowered for a focused run.
	MinProducts int
}

// New builds the adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	min := minProducts
	if v := os.Getenv("OFF_MIN_PRODUCTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			min = n
		}
	}
	return &Source{Base: base, Log: log, MinProducts: min}
}

// Name implements sources.Source.
func (s *Source) Name() string { return "off" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{SPDXID: "ODbL-1.0",
		Attribution: "Contains information from Open Food Facts, made available under the " +
			"Open Database License (ODbL) v1.0. Any derived database is shared under the same licence.",
		URL: "https://world.openfoodfacts.org"}
}

// Schedule implements sources.Source: monthly.
func (s *Source) Schedule() string { return "0 5 1 * *" }

// Fetch downloads the monthly dump.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, dumpURL,
		sources.FetchOptions{Tag: "products", Ext: ".csv.gz"})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)
	return batch, nil
}

// brandStats is what the counting pass learns about one brand.
type brandStats struct {
	Display    string
	Products   int
	Owner      string
	Countries  map[string]int
	Categories map[string]int
	// Sample GTINs, capped: a brand with 40,000 barcodes does not need all of them
	// in memory, and the product_codes table is filled from the second pass anyway.
	FirstGTIN string
}

// Parse makes two passes over the dump. The first counts products per brand so the
// threshold can be applied; the second emits the brands that clear it, their owner
// edges, and the barcodes. Two passes over a local file are cheaper than holding
// every row of a multi-gigabyte export in memory.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		f, ok := batch.File("products")
		if !ok {
			yield(nil, fmt.Errorf("no products file in batch"))
			return
		}

		stats, err := s.countBrands(ctx, f.Path)
		if err != nil {
			yield(nil, err)
			return
		}
		kept := 0
		for _, st := range stats {
			if st.Products >= s.MinProducts {
				kept++
			}
		}
		s.Log.Info("brands counted", "source", s.Name(), "brands", len(stats),
			"above_threshold", kept, "min_products", s.MinProducts)

		// Brand entities, their categories and their owner edges.
		for norm, st := range stats {
			if st.Products < s.MinProducts {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			brandRef := sources.EntityRef{
				Name: st.Display, Kind: db.KindBrand, CreateIfMissing: true,
			}
			entity := sources.EntityRecord{
				ID:         "brand|" + norm,
				Ref:        brandRef,
				Kind:       db.KindBrand,
				Name:       st.Display,
				Categories: topCategories(st.Categories),
			}
			if c := topKey(st.Countries); c != "" {
				entity.Facts.Country = &c
			}
			if !yield(entity, nil) {
				return
			}

			if st.Owner != "" {
				// The owner is resolved by alias against the graph the authoritative
				// sources built. A brand owner that matches nothing is not invented
				// as a company: the edge is rejected and the brand stands alone
				// (spec priority 1).
				if !yield(sources.EdgeRecord{
					ID:        fmt.Sprintf("off|%s|%s", norm, strings.ToLower(st.Owner)),
					Child:     brandRef,
					Parent:    sources.EntityRef{Name: st.Owner, Kind: db.KindCompany, CreateIfMissing: false},
					Relation:  db.RelBrandOf,
					RawFileID: &f.ID,
				}, nil) {
					return
				}
			}
		}

		// Barcodes, in a second streaming pass.
		for rec, err := range s.emitProducts(ctx, f, stats) {
			if !yield(rec, err) {
				return
			}
		}
	}
}

// countBrands is the first pass: products, owner, countries and categories per brand.
func (s *Source) countBrands(ctx context.Context, path string) (map[string]*brandStats, error) {
	reader, cols, closer, err := sources.OpenCSV(path, '\t')
	if err != nil {
		return nil, err
	}
	defer closer.Close()

	stats := map[string]*brandStats{}
	rows := 0
	for {
		rec, err := reader.Read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			// The export carries occasional ragged rows; skipping one is better than
			// abandoning the file.
			continue
		}
		rows++
		if rows%2_000_000 == 0 {
			s.Log.Info("counting", "source", s.Name(), "rows", rows, "brands", len(stats))
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		row := sources.NewRow(rec, cols)
		brand := primaryBrand(row.Str("brands"))
		if brand == "" {
			continue
		}
		norm := strings.ToLower(brand)
		st := stats[norm]
		if st == nil {
			st = &brandStats{Display: brand,
				Countries: map[string]int{}, Categories: map[string]int{}}
			stats[norm] = st
		}
		st.Products++
		if st.Owner == "" {
			if owner := strings.TrimSpace(row.Str("brand_owner")); owner != "" {
				st.Owner = owner
			}
		}
		if c := primaryCountry(row.Str("countries_tags")); c != "" {
			st.Countries[c]++
		}
		for _, cat := range mapCategories(row.Str("categories_tags")) {
			st.Categories[cat]++
		}
		if st.FirstGTIN == "" {
			st.FirstGTIN = normalizeGTIN(row.Str("code"))
		}
	}
	s.Log.Info("counting complete", "source", s.Name(), "rows", rows, "brands", len(stats))
	return stats, nil
}

// emitProducts is the second pass: one GTIN record per product of a kept brand.
func (s *Source) emitProducts(ctx context.Context, f sources.RawFile, stats map[string]*brandStats) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		reader, cols, closer, err := sources.OpenCSV(f.Path, '\t')
		if err != nil {
			yield(nil, err)
			return
		}
		defer closer.Close()

		for {
			rec, err := reader.Read()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return
				}
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			row := sources.NewRow(rec, cols)
			brand := primaryBrand(row.Str("brands"))
			if brand == "" {
				continue
			}
			st := stats[strings.ToLower(brand)]
			if st == nil || st.Products < s.MinProducts {
				continue
			}
			gtin := normalizeGTIN(row.Str("code"))
			if gtin == "" {
				continue
			}
			name := strings.TrimSpace(row.Str("product_name"))

			// The barcode hangs off the brand: Open Food Facts does not model a
			// product's own corporate identity, and a product entity per barcode
			// would add millions of rows the graph never walks.
			if !yield(sources.EntityRecord{
				ID:    "gtin|" + gtin,
				Ref:   sources.EntityRef{Name: st.Display, Kind: db.KindBrand, CreateIfMissing: true},
				Kind:  db.KindBrand,
				Name:  st.Display,
				GTINs: []sources.GTIN{{Code: gtin, Name: name}},
			}, nil) {
				return
			}
		}
	}
}

// primaryBrand takes the first brand from the comma-separated list, which is the one
// shown on the pack.
func primaryBrand(brands string) string {
	for _, part := range strings.Split(brands, ",") {
		b := strings.Join(strings.Fields(part), " ")
		b = strings.Trim(b, " -_.")
		if len(b) >= 2 && len(b) <= 120 {
			return b
		}
	}
	return ""
}

// primaryCountry reads the first countries_tags entry ("en:france") as an ISO-2 code.
func primaryCountry(tags string) string {
	for _, part := range strings.Split(tags, ",") {
		part = strings.TrimSpace(part)
		if i := strings.IndexByte(part, ':'); i >= 0 {
			part = part[i+1:]
		}
		if code, ok := countryByName[strings.ToLower(strings.ReplaceAll(part, "-", " "))]; ok {
			return code
		}
	}
	return ""
}

// normalizeGTIN keeps digit-only codes of a plausible barcode length.
func normalizeGTIN(code string) string {
	var b strings.Builder
	for _, r := range code {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	s := b.String()
	if len(s) < 8 || len(s) > 14 {
		return ""
	}
	return s
}

func topKey(m map[string]int) string {
	best, bestN := "", 0
	for k, n := range m {
		if n > bestN || (n == bestN && k < best) {
			best, bestN = k, n
		}
	}
	return best
}

// topCategories returns the consumer categories a brand's products most often fall
// into, capped so one brand does not claim the whole tree.
func topCategories(m map[string]int) []string {
	type kv struct {
		k string
		n int
	}
	var all []kv
	for k, n := range m {
		all = append(all, kv{k, n})
	}
	// Deterministic: by count, then code.
	for i := 0; i < len(all); i++ {
		for j := i + 1; j < len(all); j++ {
			if all[j].n > all[i].n || (all[j].n == all[i].n && all[j].k < all[i].k) {
				all[i], all[j] = all[j], all[i]
			}
		}
	}
	var out []string
	for i, e := range all {
		if i == 3 {
			break
		}
		out = append(out, e.k)
	}
	return out
}
