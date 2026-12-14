// Package dol ingests the two Department of Labor enforcement datasets v1 relies on:
// OSHA inspections and violations (worker safety) and Wage and Hour Division
// compliance actions (wage theft and child labor) (spec 3).
//
// Both come from the same catalog, so they share the fetch machinery here and differ
// only in their dataset names and record mapping.
//
// Access: DOL retired the open enforcement CSV catalog at enfxfr.dol.gov (every path
// now redirects to data.dol.gov) and moved the data behind the Open Data Portal API
// at apiprod.dol.gov, which requires a free API key in DOL_API_KEY.
//
// Four things about that API were confirmed by probing it on 2026-12-08 and are not
// what its shape suggests:
//
//  1. /v4/get/... takes the key as a QUERY PARAMETER named exactly "X-API-KEY".
//     The same key sent as a header answers 401, even though /v4/datasets accepts
//     the header form.
//  2. The dataset identifiers are the agency's own short names, not the retired CSV
//     file names: osha/inspection, osha/violation, whd/enforcement.
//  3. `sort`/`sort_by` and `filter_object` answer 500 — they are recognised
//     parameters whose handling is broken server-side, since unknown parameters
//     answer 400 — so there is no server-side ordering or filtering at all.
//     Offsets are not in date order either (offset 1,000,000 lands in 2004 and
//     offset 2,000,000 in 1976), so there is no way to fetch only recent rows and
//     no useful watermark: a complete pass is the only correct option. `fields`
//     does work, which cuts the payload to the columns the mapping reads.
//  4. limit caps out at 1,000 rows (10,000 answers 413) and the portal rate limits
//     hard: roughly ten requests in quick succession trips a 429 that persists for
//     tens of minutes. At that rate a complete pass over OSHA's inspection table
//     (millions of rows, 1,000 per request) takes days, not hours.
//
// Point 4 is why the walk is resumable. The offset reached is persisted per dataset,
// so each scheduled run continues where the last one stopped instead of starting
// over, and the table fills in across nights. Raising the key's quota with DOL is
// the real fix; until then a partial load is an arbitrary slice of history rather
// than the recent part, and `/v1/meta/sources` reports the source as incomplete.
//
// See docs/source-notes.md.
package dol

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// apiBase is the Open Data Portal data endpoint.
const apiBase = "https://apiprod.dol.gov/v4/get"

// apiBaseOverride lets the walk tests run against a local server. It is empty in
// every normal build.
var apiBaseOverride string

func base() string {
	if apiBaseOverride != "" {
		return apiBaseOverride
	}
	return apiBase
}

// catalogURL lists every dataset with its agency and api_url, which is how the
// dataset identifiers above were confirmed. `ce sources dol` prints it.
const catalogURL = "https://apiprod.dol.gov/v4/datasets"

// pageSize is the portal's usable rows per request. 1,000 answers 200 and 10,000
// answers 413, so this is the ceiling rather than a tuning choice.
const pageSize = 1000

// client fetches pages of one DOL dataset.
type client struct {
	db     *db.DB
	store  *sources.RawStore
	log    *slog.Logger
	apiKey string
	runID  int64
	source string
	// maxRows bounds a run: the OSHA inspection table holds millions of rows and a
	// weekend build needs to make progress rather than finish.
	maxRows int
}

func newClient(store *sources.RawStore, d *db.DB, log *slog.Logger, source string, runID int64) *client {
	// The portal rate limits hard and stays angry for a while once tripped, so the
	// default is deliberately slow. DOL_RATE_PER_SEC raises it if the published
	// limit turns out to be higher.
	rate := envFloat("DOL_RATE_PER_SEC", 1)
	store.Limit("apiprod.dol.gov", rate, 1)
	return &client{
		db: d, store: store, log: log, source: source, runID: runID,
		apiKey: os.Getenv("DOL_API_KEY"),
		// 0 means walk the whole table, which is the only way to get recent rows out
		// of an API that will not sort or filter. DOL_MAX_ROWS caps it for a smoke
		// test; a capped run is explicitly incomplete.
		maxRows: envInt("DOL_MAX_ROWS", 0),
	}
}

// fetchDataset pages one agency/dataset pair into the raw store.
//
// There is no server-side ordering or filtering (see the package comment), so `since`
// cannot be pushed down and a bounded run would hold an arbitrary slice of history
// rather than the recent part. maxRows is therefore a safety valve, not a watermark:
// it defaults to unlimited, and a run that hits it says so loudly.
//
// `fields` narrows the response to the columns the mapping reads, which is the one
// lever the portal does offer: it cuts the OSHA inspection payload by about a third.
func (c *client) fetchDataset(ctx context.Context, agency, dataset, tag string, fields []string, since time.Time) ([]sources.RawFile, bool, error) {
	if c.apiKey == "" {
		return nil, false, fmt.Errorf("DOL_API_KEY is required: DOL moved its enforcement data " +
			"behind the Open Data Portal API (see docs/source-notes.md)")
	}

	// Where the last run stopped. The portal offers no watermark of its own, so this
	// is the only way a scheduled run makes forward progress instead of re-reading
	// the first pages forever.
	cursorKey := offsetKey(agency, dataset)
	startOffset := 0
	if c.db != nil {
		if _, err := c.db.GetSetting(ctx, cursorKey, &startOffset); err != nil {
			c.log.Warn("could not read the stored offset; starting over",
				"source", c.source, "dataset", dataset, "err", err)
			startOffset = 0
		}
	}
	if startOffset > 0 {
		c.log.Info("resuming walk", "source", c.source, "dataset", dataset,
			"from_offset", startOffset)
	}

	var files []sources.RawFile
	var rowsSeen int
	started := time.Now()
	for offset := startOffset; c.maxRows == 0 || offset-startOffset < c.maxRows; offset += pageSize {
		q := url.Values{}
		q.Set("limit", strconv.Itoa(pageSize))
		q.Set("offset", strconv.Itoa(offset))
		if len(fields) > 0 {
			q.Set("fields", strings.Join(fields, ","))
		}
		// The key goes in the query string: the header form answers 401 here.
		q.Set("X-API-KEY", c.apiKey)
		full := fmt.Sprintf("%s/%s/%s/json?%s", base(), agency, dataset, q.Encode())

		body, err := c.get(ctx, full)
		if err != nil {
			c.recordProgress(ctx, agency, dataset, offset, rowsSeen, started)
			return files, false, fmt.Errorf("%s/%s offset %d: %w", agency, dataset, offset, err)
		}
		n, err := countRows(body)
		if err != nil {
			return files, false, fmt.Errorf("%s/%s offset %d: %w", agency, dataset, offset, err)
		}
		if n == 0 {
			// The end of the table: the next run starts a fresh pass.
			c.saveOffset(ctx, cursorKey, 0)
			c.recordProgress(ctx, agency, dataset, 0, rowsSeen, started)
			c.log.Info("walk complete", "source", c.source, "dataset", dataset,
				"rows_this_run", rowsSeen, "final_offset", offset)
			return files, true, nil
		}
		// The stored label keeps the key out of the raw-file record.
		f, err := c.store.Save(ctx, c.source, c.runID,
			fmt.Sprintf("%s/%s/%s?limit=%d&offset=%d", base(), agency, dataset, pageSize, offset),
			body, sources.FetchOptions{Tag: tag, Ext: ".json"})
		if err != nil {
			return files, false, err
		}
		files = append(files, f)
		rowsSeen += n
		// Persisted after the page is safely stored, so a crash re-reads one page
		// rather than skipping it.
		c.saveOffset(ctx, cursorKey, offset+n)
		c.recordProgress(ctx, agency, dataset, offset+n, rowsSeen, started)
		if offset%(pageSize*50) == 0 {
			rate := float64(rowsSeen) / time.Since(started).Seconds()
			c.log.Info("walking", "source", c.source, "dataset", dataset,
				"offset", offset, "rows_so_far", rowsSeen,
				"rows_per_sec", fmt.Sprintf("%.0f", rate))
		}
		if n < pageSize {
			c.saveOffset(ctx, cursorKey, 0)
			c.recordProgress(ctx, agency, dataset, 0, rowsSeen, started)
			c.log.Info("walk complete", "source", c.source, "dataset", dataset,
				"rows_this_run", rowsSeen, "final_offset", offset+n)
			return files, true, nil
		}
		if err := ctx.Err(); err != nil {
			return files, false, err
		}
	}
	// Hitting the cap means the stored slice is an arbitrary part of history, not
	// the recent part, because the portal will not order or filter. That is a
	// correctness problem, not a performance note.
	c.log.Warn("DOL_MAX_ROWS reached: this dataset is only partly loaded, and the "+
		"portion held is an arbitrary slice of history rather than the newest rows. "+
		"The next run resumes from the stored offset.",
		"source", c.source, "dataset", dataset, "max_rows", c.maxRows,
		"rows_loaded", rowsSeen)
	return files, false, nil
}

// WalkProgress tracks a resumable DOL dataset walk for `ce sources progress` (spec v6 §2.1).
type WalkProgress struct {
	Dataset        string    `json:"dataset"`
	Offset         int       `json:"offset"`
	EstimatedTotal int       `json:"estimated_total"`
	StartedAt      time.Time `json:"started_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	RowsPerDay     float64   `json:"rows_per_day"`
}

// defaultEstimatedTotals holds approximate row counts for known DOL datasets
// when the API does not report a total count.
var defaultEstimatedTotals = map[string]int{
	"osha/inspection":      5000000,
	"osha/violation":       12000000,
	"osha/accident_injury": 500000,
	"whd/enforcement":      360000,
}

func progressKey(agency, dataset string) string {
	return fmt.Sprintf("dol_progress:%s/%s", agency, dataset)
}

func (c *client) recordProgress(ctx context.Context, agency, dataset string, offset, rowsThisRun int, started time.Time) {
	if c.db == nil {
		return
	}
	name := agency + "/" + dataset
	key := progressKey(agency, dataset)
	var prev WalkProgress
	ok, _ := c.db.GetSetting(ctx, key, &prev)
	now := time.Now().UTC()
	if !ok || prev.StartedAt.IsZero() || offset < prev.Offset {
		prev.StartedAt = started.UTC()
	}
	prev.Dataset = name
	prev.Offset = offset
	prev.UpdatedAt = now
	if est, ok := defaultEstimatedTotals[name]; ok && est > prev.EstimatedTotal {
		prev.EstimatedTotal = est
	}
	if offset > prev.EstimatedTotal {
		prev.EstimatedTotal = offset
	}
	elapsedDays := now.Sub(prev.StartedAt).Hours() / 24.0
	if elapsedDays > 0 && offset > 0 {
		prev.RowsPerDay = float64(offset) / elapsedDays
	} else if rowsThisRun > 0 {
		dur := now.Sub(started).Hours() / 24.0
		if dur > 0 {
			prev.RowsPerDay = float64(rowsThisRun) / dur
		}
	}
	_ = c.db.SetSetting(ctx, key, prev)
}

// ListWalkProgress returns every persisted resumable walk with its offset,
// estimated total, observed rate and estimated completion (spec v6 §2.1).
func ListWalkProgress(ctx context.Context, d *db.DB) ([]WalkProgress, error) {
	offsets, err := d.ListSettingsByPrefix(ctx, "dol_offset:")
	if err != nil {
		return nil, err
	}
	progs, err := d.ListSettingsByPrefix(ctx, "dol_progress:")
	if err != nil {
		return nil, err
	}
	byName := map[string]WalkProgress{}
	for _, row := range progs {
		name := strings.TrimPrefix(row.Key, "dol_progress:")
		var p WalkProgress
		if err := json.Unmarshal(row.Value, &p); err == nil {
			p.Dataset = name
			if p.UpdatedAt.IsZero() {
				p.UpdatedAt = row.UpdatedAt
			}
			byName[name] = p
		}
	}
	for _, row := range offsets {
		name := strings.TrimPrefix(row.Key, "dol_offset:")
		var off int
		if err := json.Unmarshal(row.Value, &off); err != nil {
			continue
		}
		p := byName[name]
		p.Dataset = name
		p.Offset = off
		if p.UpdatedAt.IsZero() {
			p.UpdatedAt = row.UpdatedAt
		}
		if p.EstimatedTotal == 0 {
			p.EstimatedTotal = defaultEstimatedTotals[name]
		}
		if off > p.EstimatedTotal {
			p.EstimatedTotal = off
		}
		byName[name] = p
	}
	out := make([]WalkProgress, 0, len(byName))
	for _, p := range byName {
		out = append(out, p)
	}
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j].Dataset < out[i].Dataset {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

// offsetKey names the stored walk position for one dataset.
func offsetKey(agency, dataset string) string {
	return fmt.Sprintf("dol_offset:%s/%s", agency, dataset)
}

// saveOffset persists the walk position. A failure here costs re-reading pages on the
// next run, which the idempotent upserts absorb, so it is logged rather than fatal.
func (c *client) saveOffset(ctx context.Context, key string, offset int) {
	if c.db == nil {
		return
	}
	if err := c.db.SetSetting(ctx, key, offset); err != nil {
		c.log.Warn("could not persist the walk offset",
			"source", c.source, "key", key, "offset", offset, "err", err)
	}
}

// ResetWalk clears the stored position for one dataset, so the next run starts over.
// `ce dol reset` uses it after a schema change makes the stored rows untrustworthy.
func ResetWalk(ctx context.Context, d *db.DB, agency, dataset string) error {
	return d.SetSetting(ctx, offsetKey(agency, dataset), 0)
}

// get fetches one page, waiting out the portal's rate limit rather than failing.
//
// The portal answers 429 for a sustained window once tripped, so the backoff starts
// long. A 429 is the normal cost of a large walk, not an error.
func (c *client) get(ctx context.Context, rawURL string) ([]byte, error) {
	const maxAttempts = 7
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		body, status, err := c.store.GetStatus(ctx, rawURL, nil)
		switch {
		case err == nil && status == 200:
			return body, nil
		case status == 429 || status >= 500:
			wait := time.Duration(30*(1<<attempt)) * time.Second
			if wait > 10*time.Minute {
				wait = 10 * time.Minute
			}
			lastErr = fmt.Errorf("portal returned %d", status)
			c.log.Info("DOL portal is throttling; waiting",
				"source", c.source, "status", status,
				"wait", wait.Round(time.Second), "attempt", attempt+1)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(wait):
			}
		case err != nil:
			return nil, err
		default:
			return nil, fmt.Errorf("portal returned %d: %s", status,
				sources.Truncate(string(body), 200))
		}
	}
	return nil, fmt.Errorf("gave up after %d attempts: %w", maxAttempts, lastErr)
}

// Catalog lists every dataset the portal publishes, with its agency and the api_url
// that addresses it. This is what confirms a dataset identifier without guessing.
func Catalog(ctx context.Context, store *sources.RawStore, apiKey string) ([]CatalogEntry, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("DOL_API_KEY is required")
	}
	var out []CatalogEntry
	for page := 1; page <= 20; page++ {
		// The catalog, unlike the data endpoint, accepts the key as a header.
		body, err := store.GetWithHeaders(ctx,
			fmt.Sprintf("%s?page=%d", catalogURL, page),
			map[string]string{"X-API-KEY": apiKey})
		if err != nil {
			return out, err
		}
		var resp struct {
			Datasets []CatalogEntry `json:"datasets"`
			Meta     struct {
				NextPage *int `json:"next_page"`
			} `json:"meta"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return out, fmt.Errorf("decode catalog page %d: %w", page, err)
		}
		out = append(out, resp.Datasets...)
		if resp.Meta.NextPage == nil {
			break
		}
	}
	return out, nil
}

// CatalogEntry is one published dataset.
type CatalogEntry struct {
	Name      string `json:"name"`
	APIURL    string `json:"api_url"`
	TableName string `json:"tablename"`
	Frequency string `json:"frequency"`
	Agency    struct {
		Name string `json:"name"`
		Abbr string `json:"abbr"`
	} `json:"agency"`
}

// rows pulls the record array out of a portal response. The portal has wrapped its
// payload under different keys across versions, so each known shape is tried.
func rows(body []byte) ([]map[string]any, error) {
	var asObject map[string]json.RawMessage
	if err := json.Unmarshal(body, &asObject); err == nil {
		for _, key := range []string{"data", "results", "records", "rows", "items"} {
			if raw, ok := asObject[key]; ok {
				var out []map[string]any
				if err := json.Unmarshal(raw, &out); err == nil {
					return out, nil
				}
			}
		}
		// An error document rather than data.
		if msg, ok := asObject["message"]; ok {
			return nil, fmt.Errorf("portal returned: %s", strings.Trim(string(msg), `"`))
		}
	}
	var asArray []map[string]any
	if err := json.Unmarshal(body, &asArray); err == nil {
		return asArray, nil
	}
	return nil, fmt.Errorf("response is not a recognised Open Data Portal payload")
}

func countRows(body []byte) (int, error) {
	r, err := rows(body)
	if err != nil {
		return 0, err
	}
	return len(r), nil
}

// field reads a value from a portal row by any of the given names, so a column rename
// does not silently blank a field.
func field(row map[string]any, names ...string) string {
	for _, n := range names {
		if v, ok := row[n]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" && s != "<nil>" {
				return s
			}
		}
		// Portal responses have varied between snake_case and upper case.
		if v, ok := row[strings.ToUpper(n)]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" {
				return s
			}
		}
	}
	return ""
}

func fieldFloat(row map[string]any, names ...string) *float64 {
	if s := field(row, names...); s != "" {
		return sources.USD(s)
	}
	return nil
}

func fieldInt(row map[string]any, names ...string) int {
	if f := fieldFloat(row, names...); f != nil {
		return int(*f)
	}
	return 0
}

func fieldDate(row map[string]any, names ...string) *time.Time {
	if s := field(row, names...); s != "" {
		if t, err := sources.ParseDate(s); err == nil {
			return &t
		}
	}
	return nil
}

func envFloat(key string, def float64) float64 {
	if v := os.Getenv(key); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			return f
		}
	}
	return def
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return def
}
