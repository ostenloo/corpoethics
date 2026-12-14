package dol

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dbtest"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// The portal offers no watermark and rate limits hard enough that a complete pass
// takes days, so a scheduled run must continue where the last one stopped. Without
// this the nightly job re-read the first pages forever and the table never filled.
func TestWalkResumesFromTheStoredOffset(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)

	var served atomic.Int64
	var offsets []string
	// A table of 2,500 rows, so a full pass is three pages of 1,000.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		off := r.URL.Query().Get("offset")
		offsets = append(offsets, off)
		var start int
		fmt.Sscanf(off, "%d", &start)
		n := 1000
		if start+n > 2500 {
			n = 2500 - start
		}
		if n < 0 {
			n = 0
		}
		rows := make([]map[string]any, 0, n)
		for i := 0; i < n; i++ {
			rows = append(rows, map[string]any{"case_id": fmt.Sprint(start + i)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": rows})
	}))
	defer srv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sourceID, err := d.UpsertSource(ctx, db.Source{
		Name: "whd", LicenseID: "public-domain", Attribution: "DOL", HomepageURL: "https://dol.gov",
		ScheduleCron: "0 6 * * 3", MaxStaleness: 240 * 3600 * 1e9, Phase: 1, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := d.StartRun(ctx, sourceID)
	if err != nil {
		t.Fatal(err)
	}

	newRun := func(maxRows int) *client {
		c := newClient(sources.NewRawStore(d, t.TempDir(), log, "test"), d, log, "whd", runID)
		c.apiKey = "test-key"
		c.maxRows = maxRows
		return c
	}
	// Point the client at the test server.
	origBase := apiBaseOverride
	apiBaseOverride = srv.URL + "/v4/get"
	defer func() { apiBaseOverride = origBase }()

	// First run, capped at one page.
	if _, complete, err := newRun(1000).fetchDataset(ctx, "whd", "enforcement", "actions", nil, zeroTime()); err != nil {
		t.Fatalf("first run: %v", err)
	} else if complete {
		t.Fatalf("first run should be incomplete")
	}
	var stored int
	if _, err := d.GetSetting(ctx, offsetKey("whd", "enforcement"), &stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1000 {
		t.Fatalf("stored offset after one page = %d, want 1000", stored)
	}

	// Second run resumes rather than re-reading page one.
	offsets = nil
	if _, complete, err := newRun(1000).fetchDataset(ctx, "whd", "enforcement", "actions", nil, zeroTime()); err != nil {
		t.Fatalf("second run: %v", err)
	} else if complete {
		t.Fatalf("second run should be incomplete")
	}
	if len(offsets) == 0 || offsets[0] != "1000" {
		t.Errorf("second run started at offset %v, want it to resume at 1000", offsets)
	}
	if _, err := d.GetSetting(ctx, offsetKey("whd", "enforcement"), &stored); err != nil {
		t.Fatal(err)
	}
	if stored != 2000 {
		t.Errorf("stored offset after two pages = %d, want 2000", stored)
	}

	// Third run reaches the end and resets, so the next pass starts fresh.
	if _, complete, err := newRun(1000).fetchDataset(ctx, "whd", "enforcement", "actions", nil, zeroTime()); err != nil {
		t.Fatalf("third run: %v", err)
	} else if !complete {
		t.Fatalf("third run should be complete")
	}
	if _, err := d.GetSetting(ctx, offsetKey("whd", "enforcement"), &stored); err != nil {
		t.Fatal(err)
	}
	if stored != 0 {
		t.Errorf("stored offset after a complete pass = %d, want 0", stored)
	}
}

func zeroTime() time.Time { return time.Time{} }

func TestResetWalkClearsThePosition(t *testing.T) {
	ctx := context.Background()
	d := dbtest.New(t)
	if err := d.SetSetting(ctx, offsetKey("osha", "inspection"), 5000); err != nil {
		t.Fatal(err)
	}
	if err := ResetWalk(ctx, d, "osha", "inspection"); err != nil {
		t.Fatal(err)
	}
	var stored int
	if _, err := d.GetSetting(ctx, offsetKey("osha", "inspection"), &stored); err != nil {
		t.Fatal(err)
	}
	if stored != 0 {
		t.Errorf("offset after reset = %d, want 0", stored)
	}
}
