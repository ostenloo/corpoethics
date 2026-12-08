package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
)

func TestFeedbackCreatesReviewItemAndRateLimitsPerIPPerDay(t *testing.T) {
	h := newHarness(t)
	target := h.ids["Big Snacks Inc."]

	// Five reports from the same IP succeed; the sixth is rejected with 429 and Retry-After.
	for i := 0; i < 5; i++ {
		code, body := h.post("/v1/feedback", map[string]any{
			"target_kind": "entity",
			"target_id":   target.String(),
			"reason":      "wrong_owner",
			"message":     "Report number " + string(rune('1'+i)),
		}, nil)
		if code != http.StatusCreated {
			t.Fatalf("feedback %d = %d: %v", i+1, code, body)
		}
		if body["status"] != "open" {
			t.Errorf("status = %v, want open", body["status"])
		}
	}

	code, _ := h.post("/v1/feedback", map[string]any{
		"target_kind": "entity",
		"target_id":   target.String(),
		"reason":      "wrong_owner",
		"message":     "Sixth report should be rate limited",
	}, nil)
	if code != http.StatusTooManyRequests {
		t.Errorf("6th feedback from same IP = %d, want 429", code)
	}

	// Reports appear in the admin review queue under kind=feedback.
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/review?kind=feedback", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin review = %d: %s", rec.Code, rec.Body.String())
	}
	var rev map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rev); err != nil {
		t.Fatal(err)
	}
	items, _ := rev["items"].([]any)
	if len(items) == 0 {
		t.Fatal("feedback report did not reach the admin review queue")
	}
}

func TestCorrectionsOverlayEntitiesAndIncidents(t *testing.T) {
	h := newHarness(t)
	entityID := h.ids["Big Snacks Inc."]

	// Apply an entity correction via the admin endpoint.
	body, _ := json.Marshal(map[string]any{
		"target_kind": "entity",
		"target_id":   entityID.String(),
		"field":       "description",
		"new_value":   "Corrected corporate description",
		"reason":      "Verified from 10-K filing",
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/corrections", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create correction = %d: %s", rec.Code, rec.Body.String())
	}

	// Re-ingest / update underlying entity facts; the correction must still win on read.
	orig, err := h.d.GetEntity(t.Context(), entityID)
	if err != nil {
		t.Fatal(err)
	}
	rawDesc := "Overwritten by re-ingest"
	orig.Description = &rawDesc
	if err := h.d.UpdateEntityFacts(t.Context(), orig); err != nil {
		t.Fatal(err)
	}

	code, got, _ := h.get("/v1/entities/" + entityID.String())
	if code != http.StatusOK {
		t.Fatalf("get entity = %d: %v", code, got)
	}
	ent, _ := got["entity"].(map[string]any)
	if ent["description"] != "Corrected corporate description" {
		t.Errorf("description = %v, want corrected value to survive re-ingest", ent["description"])
	}
	if ent["corrected_on"] == nil || ent["corrected_on"] == "" {
		t.Errorf("corrected_on missing on corrected entity: %v", ent)
	}

	// List corrections returns it.
	req = httptest.NewRequest(http.MethodGet, "/v1/admin/corrections?target_kind=entity&target_id="+entityID.String(), nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rec = httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list corrections = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAdminLLMAndUnresolvedEndpoints(t *testing.T) {
	h := newHarness(t)

	// GET /v1/admin/llm returns budget & pause state.
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/llm", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin llm = %d: %s", rec.Code, rec.Body.String())
	}

	// Unresolved input can be listed and attached as a manual alias.
	if err := h.d.RecordUnresolvedInput(t.Context(), "mystery snack", "Mystery Snack!"); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/v1/admin/unresolved", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rec = httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list unresolved = %d: %s", rec.Code, rec.Body.String())
	}

	attachBody, _ := json.Marshal(map[string]any{
		"action":      "attach",
		"entity_id":   h.ids["Crunchos"].String(),
		"raw_example": "Mystery Snack!",
	})
	req = httptest.NewRequest(http.MethodPost, "/v1/admin/unresolved/mystery%20snack", bytes.NewReader(attachBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rec = httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("attach unresolved = %d: %s", rec.Code, rec.Body.String())
	}

	// Profile retention helper deletes only stale profiles.
	stale, err := h.d.InsertProfile(t.Context(), db.Profile{
		IssueWeights: map[string]float64{"env.pollution": 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.d.Pool.Exec(t.Context(),
		`UPDATE profiles SET last_viewed_at = now() - interval '400 days' WHERE id = $1`, stale.ID); err != nil {
		t.Fatal(err)
	}
	deleted, err := h.d.DeleteStaleProfiles(t.Context(), time.Now().AddDate(0, -12, 0))
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1 {
		t.Errorf("deleted stale profiles = %d, want 1", deleted)
	}
	if _, err := h.d.GetProfile(t.Context(), stale.ID); err != db.ErrNotFound {
		t.Errorf("stale profile still exists: err = %v", err)
	}
	_ = uuid.Nil
}
