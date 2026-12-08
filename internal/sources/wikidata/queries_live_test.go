package wikidata

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestQueriesRunLive sends each harvest query to the real SPARQL endpoint with a tiny
// LIMIT. It is the check that the queries are valid against the live service and that
// the endpoint still answers. It is skipped unless CE_LIVE_SOURCES=1, so the normal
// test run never touches the network (spec 8.2).
func TestQueriesRunLive(t *testing.T) {
	if os.Getenv("CE_LIVE_SOURCES") != "1" {
		t.Skip("set CE_LIVE_SOURCES=1 to check live source endpoints")
	}
	endpoint := envOr("WIKIDATA_SPARQL", DefaultEndpoint)
	client := &http.Client{Timeout: 90 * time.Second}

	queries := map[string]string{
		"entities:Q4830453": entityQuery("Q4830453"),
		"entities:Q431289":  entityQuery("Q431289"),
		"funds":             fundQuery(),
	}
	for _, p := range ownershipProps {
		queries["edges:"+p.PID] = edgeQuery(p)
	}

	for name, q := range queries {
		q += "\nLIMIT 2"
		req, err := http.NewRequest(http.MethodPost, endpoint, strings.NewReader(q))
		if err != nil {
			t.Fatal(err)
		}
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(q)), nil
		}
		req.Header.Set("Content-Type", "application/sparql-query")
		req.Header.Set("Accept", "application/sparql-results+json")
		req.Header.Set("User-Agent", "corpoethics-test (+https://github.com/ostenloo/corpoethics)")

		// The endpoint meters query time per client, so a 429 is a wait, not a
		// failure: the adapter does the same thing in production.
		var resp *http.Response
		var body []byte
		for attempt := 0; attempt < 4; attempt++ {
			r, err := client.Do(req.Clone(req.Context()))
			if err != nil {
				t.Errorf("%s: %v", name, err)
				resp = nil
				break
			}
			body, _ = io.ReadAll(io.LimitReader(r.Body, 1<<20))
			r.Body.Close()
			resp = r
			if r.StatusCode != http.StatusTooManyRequests {
				break
			}
			wait := retryAfterFrom(r.Header.Get("Retry-After"), body)
			if wait <= 0 {
				wait = 30 * time.Second
			}
			t.Logf("%s: budget exhausted, waiting %s", name, wait.Round(time.Second))
			time.Sleep(wait)
		}
		if resp == nil {
			continue
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %s: %s", name, resp.Status, truncate(string(body), 300))
			continue
		}
		if strings.Contains(string(body), `"exception"`) {
			t.Errorf("%s: endpoint reported an error: %s", name, truncate(string(body), 400))
			continue
		}
		if !strings.Contains(string(body), `"bindings"`) {
			t.Errorf("%s: response has no bindings: %s", name, truncate(string(body), 200))
			continue
		}
		fmt.Printf("  %-20s ok\n", name)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
