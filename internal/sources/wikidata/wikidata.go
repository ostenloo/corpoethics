// Package wikidata harvests the ownership graph's breadth: companies, brands and
// products, their parent and owner edges with start and end dates and stake, and the
// identifiers that let the authoritative sources join onto them (spec 5.1).
//
// Queries run against QLever, which has no 60-second timeout, and fall back to the
// Wikidata Query Service. Both are paged by class so no single query is unbounded.
package wikidata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// Endpoints confirmed 2026-12-07. QLever moved from qlever.cs.uni-freiburg.de to
// qlever.dev (the old host answers 308 to the new one).
const (
	DefaultEndpoint  = "https://qlever.dev/api/wikidata"
	FallbackEndpoint = "https://query.wikidata.org/sparql"
)

// businessClasses are the classes whose instances we harvest: business, enterprise,
// brand and retail chain (spec 5.1).
var businessClasses = []struct {
	QID  string
	Kind db.Kind
}{
	{"Q4830453", db.KindCompany}, // business
	{"Q6881511", db.KindCompany}, // enterprise
	{"Q431289", db.KindBrand},    // brand
	{"Q507619", db.KindCompany},  // retail chain
}

// fundClasses mark asset managers and funds. They are stored so holdings can be
// shown, but kind `fund` keeps them out of the ownership closure (5.2).
var fundClasses = []string{
	"Q854022",   // investment fund
	"Q1752459",  // mutual fund
	"Q1753295",  // index fund
	"Q1063085",  // asset management company
	"Q18043413", // sovereign wealth fund
}

// ownershipProp is one Wikidata property that carries an ownership claim, and how it
// maps onto our edge direction.
type ownershipProp struct {
	PID      string
	Inverse  bool // the statement's subject is the parent, not the child
	Relation string
}

// Properties harvested, per spec 5.1: P749 parent organization, P127 owned by,
// P355 subsidiary, P1830 owner of, P1716 brand, P176 manufacturer.
// P1716 ("brand") points from an item/product to its brand/owner (Inverse: false).
var ownershipProps = []ownershipProp{
	{"P749", false, db.RelSubsidiary},
	{"P127", false, db.RelSubsidiary},
	{"P355", true, db.RelSubsidiary},
	{"P1830", true, db.RelSubsidiary},
	{"P1716", false, db.RelBrandOf},
	{"P176", false, db.RelProductOf},
}

// Source is the Wikidata ingester.
type Source struct {
	*sources.Base
	Endpoint string
	Fallback string
	PageSize int
	MaxPages int
	Log      *slog.Logger
}

// New builds the adapter. PageSize and MaxPages bound each query so one bad run
// cannot walk the whole of Wikidata.
func New(base *sources.Base, log *slog.Logger) *Source {
	return &Source{
		Base: base, Endpoint: envOr("WIKIDATA_SPARQL", DefaultEndpoint),
		Fallback: FallbackEndpoint, PageSize: 100000, MaxPages: 50, Log: log,
	}
}

// Name implements sources.Source.
func (s *Source) Name() string { return "wikidata" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{SPDXID: "CC0-1.0",
		Attribution: "Wikidata contributors, CC0 1.0", URL: "https://www.wikidata.org"}
}

// Schedule implements sources.Source: weekly.
func (s *Source) Schedule() string { return "0 3 * * 0" }

// Fetch runs every harvest query and writes each page of results to the raw store.
// `since` is ignored: Wikidata has no usable global change feed for this shape of
// query, so the weekly run is a full re-harvest, which the idempotent upserts absorb.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}

	for _, class := range businessClasses {
		files, err := s.fetchPaged(ctx, "entities:"+class.QID, entityQuery(class.QID))
		if err != nil {
			return batch, fmt.Errorf("entities of %s: %w", class.QID, err)
		}
		batch.Files = append(batch.Files, files...)
	}
	for _, prop := range ownershipProps {
		files, err := s.fetchPaged(ctx, "edges:"+prop.PID, edgeQuery(prop))
		if err != nil {
			return batch, fmt.Errorf("edges of %s: %w", prop.PID, err)
		}
		batch.Files = append(batch.Files, files...)
	}
	files, err := s.fetchPaged(ctx, "funds", fundQuery())
	if err != nil {
		return batch, fmt.Errorf("funds: %w", err)
	}
	batch.Files = append(batch.Files, files...)
	return batch, nil
}

// fetchPaged walks LIMIT/OFFSET pages until a short page ends the result set.
func (s *Source) fetchPaged(ctx context.Context, tag, query string) ([]sources.RawFile, error) {
	var out []sources.RawFile
	for page := 0; page < s.MaxPages; page++ {
		paged := fmt.Sprintf("%s\nLIMIT %d\nOFFSET %d", query, s.PageSize, page*s.PageSize)
		body, err := s.query(ctx, paged)
		if err != nil {
			return out, err
		}
		var res results
		if err := json.Unmarshal(body, &res); err != nil {
			return out, fmt.Errorf("decode %s page %d: %w", tag, page, err)
		}
		if len(res.Results.Bindings) == 0 {
			return out, nil
		}
		f, err := s.Store.Save(ctx, s.Name(), s.RunID,
			fmt.Sprintf("sparql:%s:page=%d", tag, page), body,
			sources.FetchOptions{Tag: tag, Ext: ".json"})
		if err != nil {
			return out, err
		}
		out = append(out, f)
		s.Log.Info("harvested", "source", s.Name(), "tag", tag, "page", page,
			"rows", len(res.Results.Bindings))
		if len(res.Results.Bindings) < s.PageSize {
			return out, nil
		}
	}
	s.Log.Warn("page limit reached; results may be truncated",
		"source", s.Name(), "tag", tag, "max_pages", s.MaxPages)
	return out, nil
}

// query posts SPARQL to the primary endpoint, waiting out the endpoint's query-time
// budget and falling back to WDQS only when the primary is actually broken.
//
// QLever meters each client IP to 30 seconds of query time per 60-second window and
// answers 429 with the seconds remaining. A full harvest runs well past that budget,
// so waiting is the normal path, not an error: failing over to WDQS on a 429 would
// just exhaust its stricter limits too.
func (s *Source) query(ctx context.Context, sparql string) ([]byte, error) {
	const maxAttempts = 6
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		body, err := s.post(ctx, s.Endpoint, sparql)
		if err == nil {
			return body, nil
		}
		lastErr = err

		var throttled *throttleError
		if errors.As(err, &throttled) {
			wait := throttled.retryAfter
			if wait <= 0 || wait > 2*time.Minute {
				wait = time.Duration(1<<attempt) * 15 * time.Second
			}
			s.Log.Info("SPARQL endpoint budget exhausted; waiting",
				"endpoint", s.Endpoint, "wait", wait.Round(time.Second), "attempt", attempt+1)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
			continue
		}
		break
	}

	s.Log.Warn("primary SPARQL endpoint failed; falling back",
		"endpoint", s.Endpoint, "fallback", s.Fallback, "err", lastErr)
	body, err := s.post(ctx, s.Fallback, sparql)
	if err != nil {
		return nil, fmt.Errorf("both SPARQL endpoints failed (primary: %v): %w", lastErr, err)
	}
	return body, nil
}

// throttleError is a 429 carrying the endpoint's own advice on when to retry.
type throttleError struct {
	retryAfter time.Duration
	msg        string
}

func (e *throttleError) Error() string {
	return fmt.Sprintf("rate limited, retry in %s: %s", e.retryAfter, e.msg)
}

// retryInPattern reads QLever's "Please retry in 29s" from the error body, which is
// more accurate than any backoff we could guess.
var retryInPattern = regexp.MustCompile(`retry in (\d+)\s*s`)

func (s *Source) post(ctx context.Context, endpoint, sparql string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(sparql))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/sparql-query")
	req.Header.Set("Accept", "application/sparql-results+json")
	req.Header.Set("User-Agent", s.Store.UserAgent)

	resp, err := s.Store.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 512<<20))
	if readErr != nil {
		return nil, fmt.Errorf("read response from %s: %w", endpoint, readErr)
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &throttleError{
			retryAfter: retryAfterFrom(resp.Header.Get("Retry-After"), body),
			msg:        sources.Truncate(string(body), 200),
		}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s returned %s: %s", endpoint, resp.Status,
			sources.Truncate(string(body), 300))
	}
	// A 200 can still carry an error document rather than results.
	if !json.Valid(body) {
		return nil, fmt.Errorf("%s returned invalid JSON", endpoint)
	}
	return body, nil
}

// retryAfterFrom prefers the Retry-After header, then the endpoint's message.
func retryAfterFrom(header string, body []byte) time.Duration {
	if header != "" {
		if secs, err := strconv.Atoi(strings.TrimSpace(header)); err == nil {
			return time.Duration(secs) * time.Second
		}
	}
	if m := retryInPattern.FindSubmatch(body); m != nil {
		if secs, err := strconv.Atoi(string(m[1])); err == nil {
			// One extra second, so the retry lands after the window opens.
			return time.Duration(secs+1) * time.Second
		}
	}
	return 0
}

// Parse streams entities and funds first, then edges, so funds always land with
// kind = 'fund' before any edge touches them and so broad properties like P127
// ("owned by") can be scoped to harvested business/brand entities rather than
// pulling patents, post offices, weather stations and museum artifacts.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		knownQIDs := map[string]bool{}

		// Pass 1: entities and funds.
		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, "entities:") && f.Tag != "funds" {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			res, err := readSPARQLFile(f.Path)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			kind := db.KindFund
			if strings.HasPrefix(f.Tag, "entities:") {
				kind = kindForClass(strings.TrimPrefix(f.Tag, "entities:"))
			}
			for _, b := range res.Results.Bindings {
				rec, err := entityRecord(b, kind)
				if err != nil {
					if !yield(nil, err) {
						return
					}
					continue
				}
				knownQIDs[rec.ID] = true
				if !yield(rec, nil) {
					return
				}
			}
		}

		// Pass 2: ownership edges, scoped to the harvested corporate/brand universe.
		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, "edges:") {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			prop, ok := propByPID(strings.TrimPrefix(f.Tag, "edges:"))
			if !ok {
				continue
			}
			res, err := readSPARQLFile(f.Path)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			for _, b := range res.Results.Bindings {
				rec, err := edgeRecord(b, prop, f.ID)
				if err != nil {
					if !yield(nil, err) {
						return
					}
					continue
				}
				if len(knownQIDs) > 0 && !edgeInScope(prop.PID, rec.Child.QID, rec.Parent.QID, knownQIDs) {
					continue
				}
				if !yield(rec, nil) {
					return
				}
			}
		}
	}
}

func readSPARQLFile(path string) (results, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return results{}, fmt.Errorf("read %s: %w", path, err)
	}
	var res results
	if err := json.Unmarshal(raw, &res); err != nil {
		return results{}, fmt.Errorf("decode %s: %w", path, err)
	}
	return res, nil
}

// edgeInScope keeps corporate/brand ownership edges while filtering out non-business
// Wikidata items (patents, post offices, weather stations, museum artifacts) that
// carry P127 ("owned by") or P1830 ("owner of").
func edgeInScope(pid, childQID, parentQID string, known map[string]bool) bool {
	switch pid {
	case "P127", "P1830":
		return known[childQID]
	default:
		return known[childQID] || known[parentQID]
	}
}

// results is the SPARQL JSON results shape.
type results struct {
	Results struct {
		Bindings []map[string]binding `json:"bindings"`
	} `json:"results"`
}

type binding struct {
	Type     string `json:"type"`
	Value    string `json:"value"`
	Datatype string `json:"datatype"`
	Lang     string `json:"xml:lang"`
}

func val(b map[string]binding, key string) string {
	if v, ok := b[key]; ok {
		return strings.TrimSpace(v.Value)
	}
	return ""
}

// qid extracts Q123 from a Wikidata entity URI.
func qid(uri string) string {
	if i := strings.LastIndexByte(uri, '/'); i >= 0 {
		uri = uri[i+1:]
	}
	if strings.HasPrefix(uri, "Q") {
		return uri
	}
	return ""
}

func entityRecord(b map[string]binding, kind db.Kind) (sources.EntityRecord, error) {
	id := qid(val(b, "item"))
	if id == "" {
		return sources.EntityRecord{}, fmt.Errorf("binding has no item QID")
	}
	name := val(b, "itemLabel")
	if name == "" {
		name = id
	}
	rec := sources.EntityRecord{
		ID:   id,
		Ref:  sources.EntityRef{QID: id, Name: name, Kind: kind, CreateIfMissing: true},
		Kind: kind,
		Name: name,
		Keys: map[string]string{db.SchemeWikidata: id},
	}
	if official := val(b, "official"); official != "" && official != name {
		rec.Aliases = append(rec.Aliases, sources.Alias{Name: official, Type: db.AliasOfficial})
	}
	if alias := val(b, "alias"); alias != "" && alias != name {
		rec.Aliases = append(rec.Aliases, sources.Alias{Name: alias, Type: db.AliasAlias})
	}
	for scheme, key := range map[string]string{
		db.SchemeCIK: "cik", db.SchemeLEI: "lei",
		db.SchemeTicker: "ticker", db.SchemeOpenCorporates: "opencorporates",
	} {
		if v := val(b, key); v != "" {
			rec.Keys[scheme] = normalizeKey(scheme, v)
		}
	}
	if c := val(b, "countryCode"); len(c) == 2 {
		up := strings.ToUpper(c)
		rec.Facts.Country = &up
	}
	if w := val(b, "website"); w != "" {
		rec.Facts.Website = &w
	}
	if rev := parseFloat(val(b, "revenue")); rev != nil {
		rec.Facts.RevenueUSD = rev
		if y := parseYear(val(b, "revenueDate")); y != nil {
			rec.Facts.RevenueYear = y
		}
	}
	if emp := parseFloat(val(b, "employees")); emp != nil {
		n := int(*emp)
		rec.Facts.Employees = &n
		if y := parseYear(val(b, "employeesDate")); y != nil {
			rec.Facts.EmployeesYear = y
		}
	}
	if d := val(b, "dissolved"); d != "" {
		if t, err := sources.ParseDate(d); err == nil {
			rec.Facts.DissolvedOn = &t
		}
	}
	return rec, nil
}

func edgeRecord(b map[string]binding, prop ownershipProp, rawFileID int64) (sources.EdgeRecord, error) {
	subject, object := qid(val(b, "child")), qid(val(b, "parent"))
	if subject == "" || object == "" {
		return sources.EdgeRecord{}, fmt.Errorf("edge binding is missing a QID")
	}
	child, parent := subject, object
	if prop.Inverse {
		child, parent = object, subject
	}
	childName, parentName := val(b, "childLabel"), val(b, "parentLabel")
	if prop.Inverse {
		childName, parentName = parentName, childName
	}

	childKind := db.KindCompany
	switch prop.Relation {
	case db.RelBrandOf:
		childKind = db.KindBrand
	case db.RelProductOf:
		childKind = db.KindProduct
	}

	rec := sources.EdgeRecord{
		ID: fmt.Sprintf("%s|%s|%s", prop.PID, child, parent),
		// Both endpoints must already exist from the entity harvest, which only
		// creates instances of the business, brand, retail-chain and fund classes.
		// An edge pointing at anything else is rejected and counted rather than
		// inventing a company for it.
		Child:     sources.EntityRef{QID: child, Name: childName, Kind: childKind, CreateIfMissing: false},
		Parent:    sources.EntityRef{QID: parent, Name: parentName, Kind: db.KindCompany, CreateIfMissing: false},
		Relation:  prop.Relation,
		RawFileID: &rawFileID,
	}
	if stake := parseFloat(val(b, "stake")); stake != nil && *stake >= 0 && *stake <= 100 {
		// Wikidata P1107 (proportion) is normally stored as a decimal fraction in (0, 1]
		// (e.g. 0.1663 for 16.63%, 0.85 for 85%). Scale fractions to 0..100 so
		// edge_controls (stake_pct > 50) classifies majority vs minority accurately.
		v := *stake
		if v > 0 && v <= 1 {
			v *= 100
		}
		rec.StakePct = &v
		// A minority holding is a stake, not control (5.2).
		if v <= 50 && rec.Relation == db.RelSubsidiary {
			rec.Relation = db.RelStake
		}
	}
	if t, err := sources.ParseDate(val(b, "start")); err == nil {
		rec.ValidFrom = &t
	}
	if t, err := sources.ParseDate(val(b, "end")); err == nil {
		rec.ValidTo = &t
	}
	return rec, nil
}

func kindForClass(classQID string) db.Kind {
	for _, c := range businessClasses {
		if c.QID == classQID {
			return c.Kind
		}
	}
	return db.KindCompany
}

func propByPID(pid string) (ownershipProp, bool) {
	for _, p := range ownershipProps {
		if p.PID == pid {
			return p, true
		}
	}
	return ownershipProp{}, false
}

// normalizeKey canonicalizes an identifier so the authoritative sources join onto it.
// SEC CIKs are zero-padded to ten digits; LEIs are upper-cased.
func normalizeKey(scheme, value string) string {
	value = strings.TrimSpace(value)
	switch scheme {
	case db.SchemeCIK:
		if n, err := strconv.Atoi(strings.TrimLeft(value, "0")); err == nil {
			return fmt.Sprintf("%010d", n)
		}
	case db.SchemeLEI:
		return strings.ToUpper(value)
	}
	return value
}

func parseFloat(s string) *float64 {
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

func parseYear(s string) *int {
	if len(s) < 4 {
		return nil
	}
	y, err := strconv.Atoi(s[:4])
	if err != nil {
		return nil
	}
	return &y
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
