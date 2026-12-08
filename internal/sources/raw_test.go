package sources_test

import (
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dbtest"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// TestFetchStoresDecompressedBodies is the regression test for a fetch that stored a
// gzip stream under a .json name. Setting Accept-Encoding by hand turns off Go's
// transparent decompression, and every JSON adapter then fails at parse time.
func TestFetchStoresDecompressedBodies(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	const payload = `{"0":{"cik_str":320193,"ticker":"AAPL","title":"Apple Inc."}}`

	// A server that compresses when the client says it can, exactly as EDGAR does.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !containsGzip(r.Header.Get("Accept-Encoding")) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, payload)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		_, _ = io.WriteString(gz, payload)
	}))
	defer srv.Close()

	sourceID, err := d.UpsertSource(ctx, db.Source{
		Name: "test", LicenseID: "public-domain", Attribution: "test",
		HomepageURL: srv.URL, ScheduleCron: "0 0 * * *",
		MaxStaleness: 24 * 60 * 60 * 1e9, Phase: 1, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := d.StartRun(ctx, sourceID)
	if err != nil {
		t.Fatal(err)
	}

	store := sources.NewRawStore(d, t.TempDir(),
		slog.New(slog.NewTextHandler(io.Discard, nil)), "corpoethics-test")

	f, err := store.Fetch(ctx, "test", runID, srv.URL+"/company_tickers.json",
		sources.FetchOptions{Tag: "tickers", Ext: ".json"})
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	raw, err := os.ReadFile(f.Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		t.Fatal("the stored file is a gzip stream: transparent decompression was bypassed")
	}
	if string(raw) != payload {
		t.Errorf("stored body = %q, want the decompressed JSON", string(raw))
	}

	// GetWithHeaders and GetJSON take the same path and must behave the same way.
	body, err := store.GetJSON(ctx, srv.URL+"/x.json")
	if err != nil {
		t.Fatalf("GetJSON: %v", err)
	}
	if string(body) != payload {
		t.Errorf("GetJSON body = %q, want the decompressed JSON", string(body))
	}
}

func containsGzip(header string) bool {
	for _, part := range splitComma(header) {
		if part == "gzip" {
			return true
		}
	}
	return false
}

func splitComma(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		switch r {
		case ',':
			out = append(out, trimSpace(cur))
			cur = ""
		default:
			cur += string(r)
		}
	}
	return append(out, trimSpace(cur))
}

func trimSpace(s string) string {
	for len(s) > 0 && (s[0] == ' ' || s[0] == '\t') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == ' ' || s[len(s)-1] == '\t') {
		s = s[:len(s)-1]
	}
	return s
}

func TestCleanUTF8StripsNulAndInvalidBytes(t *testing.T) {
	if got := sources.CleanUTF8("ACME\x00 CORP"); got != "ACME CORP" {
		t.Errorf("CleanUTF8(nul) = %q, want %q", got, "ACME CORP")
	}
	if got := sources.CleanUTF8("Speedy\xffs Truck Stop"); got != "Speedys Truck Stop" {
		t.Errorf("CleanUTF8(invalid) = %q, want %q", got, "Speedys Truck Stop")
	}
	if got := sources.CleanUTF8("Nestlé S.A."); got != "Nestlé S.A." {
		t.Errorf("CleanUTF8(valid utf8) = %q, want unchanged", got)
	}
}
