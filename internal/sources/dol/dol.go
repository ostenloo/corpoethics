// Package dol ingests the two Department of Labor enforcement datasets v1 relies on:
// OSHA inspections and violations (worker safety) and Wage and Hour Division
// compliance actions (wage theft and child labor) (spec 3).
//
// Both come from the same catalog, so they share the fetch machinery here and differ
// only in their dataset names and record mapping.
//
// Access: DOL retired the open enforcement CSV catalog at enfxfr.dol.gov (every path
// now redirects to data.dol.gov) and moved the data behind the Open Data Portal API
// at apiprod.dol.gov, which requires a free API key. Without DOL_API_KEY these
// adapters cannot run. See docs/source-notes.md.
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

	"github.com/ostenloo/corpoethics/internal/sources"
)

// apiBase is the Open Data Portal data endpoint, confirmed 2026-12-07: the route
// answers 401 without a key rather than 404.
const apiBase = "https://apiprod.dol.gov/v4/get"

// pageSize is the portal's maximum rows per request.
const pageSize = 10000

// client fetches pages of one DOL dataset.
type client struct {
	store  *sources.RawStore
	log    *slog.Logger
	apiKey string
	runID  int64
	source string
	// maxRows bounds a run: the OSHA inspection table holds millions of rows and a
	// weekend build needs to make progress rather than finish.
	maxRows int
}

func newClient(store *sources.RawStore, log *slog.Logger, source string, runID int64) *client {
	store.Limit("apiprod.dol.gov", 4, 4)
	return &client{
		store: store, log: log, source: source, runID: runID,
		apiKey:  os.Getenv("DOL_API_KEY"),
		maxRows: envInt("DOL_MAX_ROWS", 200000),
	}
}

// fetchDataset pages one agency/endpoint pair into the raw store, newest first.
//
// The portal filters with an OData-style $filter, which is how an incremental refresh
// stays small. When `since` is zero the whole table is walked, bounded by maxRows.
func (c *client) fetchDataset(ctx context.Context, agency, endpoint, tag, dateField string, since time.Time) ([]sources.RawFile, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("DOL_API_KEY is required: DOL moved its enforcement data " +
			"behind the Open Data Portal API (see docs/source-notes.md)")
	}

	var files []sources.RawFile
	for offset := 0; offset < c.maxRows; offset += pageSize {
		q := url.Values{}
		q.Set("limit", strconv.Itoa(pageSize))
		q.Set("offset", strconv.Itoa(offset))
		if dateField != "" {
			q.Set("sort", dateField)
			q.Set("sort_by", "desc")
			if !since.IsZero() && since.Year() > 1970 {
				// Overlap by a week: enforcement records are revised after filing.
				from := since.AddDate(0, 0, -7).Format("2006-01-02")
				q.Set("filter_object", fmt.Sprintf(`{"%s":{"gte":"%s"}}`, dateField, from))
			}
		}
		full := fmt.Sprintf("%s/%s/%s/json?%s", apiBase, agency, endpoint, q.Encode())

		body, err := c.getWithKey(ctx, full)
		if err != nil {
			return files, fmt.Errorf("%s/%s offset %d: %w", agency, endpoint, offset, err)
		}
		n, err := countRows(body)
		if err != nil {
			return files, fmt.Errorf("%s/%s offset %d: %w", agency, endpoint, offset, err)
		}
		if n == 0 {
			return files, nil
		}
		f, err := c.store.Save(ctx, c.source, c.runID,
			fmt.Sprintf("%s/%s?offset=%d", agency, endpoint, offset), body,
			sources.FetchOptions{Tag: tag, Ext: ".json"})
		if err != nil {
			return files, err
		}
		files = append(files, f)
		c.log.Info("fetched", "source", c.source, "dataset", endpoint,
			"offset", offset, "rows", n)
		if n < pageSize {
			return files, nil
		}
		if err := ctx.Err(); err != nil {
			return files, err
		}
	}
	c.log.Warn("row cap reached; the rest of the table waits for the next run",
		"source", c.source, "dataset", endpoint, "max_rows", c.maxRows, "env", "DOL_MAX_ROWS")
	return files, nil
}

// getWithKey sends the API key in the header the portal expects.
func (c *client) getWithKey(ctx context.Context, rawURL string) ([]byte, error) {
	sep := "&"
	if !strings.Contains(rawURL, "?") {
		sep = "?"
	}
	// The portal accepts the key as a header or a query parameter; the header keeps
	// it out of the stored raw-file label.
	return c.store.GetWithHeaders(ctx, rawURL+sep+"format=json",
		map[string]string{"X-API-KEY": c.apiKey})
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

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}
