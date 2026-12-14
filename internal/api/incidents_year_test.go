package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/narrative"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
)

func TestParseYearParam(t *testing.T) {
	t.Run("empty returns nil", func(t *testing.T) {
		got, err := parseYearParam("")
		if err != nil || got != nil {
			t.Fatalf("parseYearParam(\"\") = (%v, %v), want (nil, nil)", got, err)
		}
	})

	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"1", 1},
		{"2024", 2024},
		{"9999", 9999},
	} {
		t.Run("valid_"+tc.raw, func(t *testing.T) {
			got, err := parseYearParam(tc.raw)
			if err != nil || got == nil || *got != tc.want {
				t.Fatalf("parseYearParam(%q) = (%v, %v), want %d", tc.raw, got, err, tc.want)
			}
		})
	}

	for _, raw := range []string{"0", "-1", "-2024", "10000", "abc", "2024.5", "+2024", " 2024", "2024 "} {
		t.Run("invalid_"+raw, func(t *testing.T) {
			got, err := parseYearParam(raw)
			if err == nil || got != nil {
				t.Fatalf("parseYearParam(%q) = (%v, %v), want error", raw, got, err)
			}
		})
	}
}

func TestIncidentsYearQueryValidation(t *testing.T) {
	cfg := &config.Config{DatabaseURL: "x", AdminToken: "x", RateLimitRPM: 1000}
	scoring, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	seeds, err := seed.Load("../../seed")
	if err != nil {
		t.Fatal(err)
	}
	narrativeCfg, err := narrative.LoadConfig("../../config/narrative.yaml")
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Options{
		Config: cfg, Scoring: scoring, Seeds: seeds, Narrative: narrativeCfg,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}).Handler()

	entityID := uuid.New().String()
	for _, raw := range []string{"0", "-1", "10000", "abc", "2024.5", "%2B2024"} {
		path := "/v1/entities/" + entityID + "/incidents?window=10y&year=" + raw
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400 (body: %s)", path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
			t.Errorf("GET %s: Content-Type = %q, want application/problem+json", path, ct)
		}
		var p Problem
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Errorf("GET %s: invalid problem json: %v", path, err)
		} else if p.Status != http.StatusBadRequest || p.Detail == "" {
			t.Errorf("GET %s: unexpected problem %+v", path, p)
		}
	}
}
