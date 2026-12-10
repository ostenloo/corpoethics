package api_test

import (
	"net/http"
	"testing"
)

// The company explorer summary (spec v3): tiles, companies in the group with their
// ten-year counts (brands roll into their company), and per-issue histograms.
func TestExplorerSummary(t *testing.T) {
	h := newHarness(t)
	parent := h.ids["Big Snacks Inc."].String()
	sub := h.ids["Big Snacks Manufacturing LLC"].String()

	code, body, _ := h.get("/v1/entities/" + parent + "/explorer")
	if code != http.StatusOK {
		t.Fatalf("explorer = %d: %v", code, body)
	}
	years, _ := body["years"].([]any)
	if len(years) != 10 {
		t.Fatalf("years has %d entries, want 10", len(years))
	}

	stats := body["stats"].(map[string]any)
	if n := stats["incidents_10y"].(float64); n != 4 {
		t.Errorf("incidents_10y = %v, want 4", n)
	}
	if p := stats["penalties_usd"].(float64); p != 2750000 {
		t.Errorf("penalties_usd = %v, want 2750000", p)
	}
	recent := stats["most_recent"].(map[string]any)
	if recent["title"] == "" || recent["raw_title"] == "" {
		t.Errorf("most_recent lacks titles: %v", recent)
	}
	if mc, ok := stats["most_common"].(map[string]any); !ok || mc["count"].(float64) != 1 {
		t.Errorf("most_common = %v, want an issue with one incident", stats["most_common"])
	}

	companies := body["companies"].([]any)
	if len(companies) != 2 {
		t.Fatalf("companies = %d, want the parent and its subsidiary (the brand is not a company)", len(companies))
	}
	first := companies[0].(map[string]any)
	if first["id"] != sub || first["incidents_10y"].(float64) != 3 {
		t.Errorf("first company = %v, want the subsidiary with 3 incidents", first)
	}
	if first["brand_count"].(float64) != 1 {
		t.Errorf("subsidiary brand_count = %v, want 1", first["brand_count"])
	}
	// The SEC edge's date is a filing date, so no acquisition date is claimed.
	if first["acquired_on"] != nil {
		t.Errorf("acquired_on = %v, want null for an SEC-only edge", first["acquired_on"])
	}
	self := companies[1].(map[string]any)
	if self["is_self"] != true || self["incidents_10y"].(float64) != 1 {
		t.Errorf("self row = %v", self)
	}
	if body["brand_count"].(float64) != 1 || body["subsidiary_count"].(float64) != 1 {
		t.Errorf("counts = %v brands, %v subsidiaries", body["brand_count"], body["subsidiary_count"])
	}

	issues := body["issues"].([]any)
	if len(issues) != 4 {
		t.Fatalf("issues = %d, want 4", len(issues))
	}
	for _, raw := range issues {
		row := raw.(map[string]any)
		bars := row["years"].([]any)
		sum := 0.0
		for _, b := range bars {
			sum += b.(float64)
		}
		if len(bars) != 10 || sum != row["count_10y"].(float64) {
			t.Errorf("issue %v: %d bars summing to %v, count_10y %v", row["issue"], len(bars), sum, row["count_10y"])
		}
	}

	if code, _, _ := h.get("/v1/entities/big-snacks-inc/explorer"); code != http.StatusOK {
		t.Errorf("slug explorer = %d, want 200", code)
	}
	if code, _, _ := h.get("/v1/entities/BAD_SLUG!/explorer"); code != http.StatusBadRequest {
		t.Errorf("bad id = %d, want 400", code)
	}
	if code, _, _ := h.get("/v1/entities/no-such-slug/explorer"); code != http.StatusNotFound {
		t.Errorf("missing slug = %d, want 404", code)
	}
}

// The explorer path of /incidents: window, sort, company filter, offset paging,
// totals and the plain-language fields.
func TestIncidentsExplorerMode(t *testing.T) {
	h := newHarness(t)
	parent := h.ids["Big Snacks Inc."].String()
	sub := h.ids["Big Snacks Manufacturing LLC"].String()
	base := "/v1/entities/" + parent + "/incidents?scope=group"

	code, body, _ := h.get(base + "&window=10y&sort=penalty&limit=2")
	if code != http.StatusOK {
		t.Fatalf("explorer incidents = %d: %v", code, body)
	}
	if body["total"].(float64) != 4 || body["total_all"].(float64) != 4 {
		t.Errorf("total = %v, total_all = %v, want 4 and 4", body["total"], body["total_all"])
	}
	list := body["incidents"].([]any)
	if len(list) != 2 {
		t.Fatalf("page 1 has %d incidents, want 2", len(list))
	}
	firstPen := list[0].(map[string]any)["penalty_usd"].(float64)
	secondPen := list[1].(map[string]any)["penalty_usd"].(float64)
	if firstPen != 2000000 || secondPen != 450000 {
		t.Errorf("penalty order = %v, %v; want 2000000 then 450000", firstPen, secondPen)
	}
	for _, raw := range list {
		in := raw.(map[string]any)
		for _, k := range []string{"plain_title", "raw_title", "incident_type", "group_key"} {
			if s, _ := in[k].(string); s == "" {
				t.Errorf("incident lacks %s: %v", k, in)
			}
		}
		ge, ok := in["group_entity"].(map[string]any)
		if !ok || ge["name"] == "" {
			t.Errorf("incident lacks group_entity: %v", in)
		}
	}
	cursor, _ := body["next_cursor"].(string)
	if cursor == "" {
		t.Fatal("no next_cursor after a full page")
	}
	_, body, _ = h.get(base + "&window=10y&sort=penalty&limit=2&cursor=" + cursor)
	page2 := body["incidents"].([]any)
	if len(page2) != 2 || body["next_cursor"] != nil {
		t.Errorf("page 2 = %d incidents, next %v; want 2 and no more", len(page2), body["next_cursor"])
	}

	// Company filter: only the subsidiary's incidents (its brand would count too).
	_, body, _ = h.get(base + "&window=all&company=" + sub)
	if body["total"].(float64) != 3 || body["total_all"].(float64) != 4 {
		t.Errorf("company filter total = %v of %v, want 3 of 4", body["total"], body["total_all"])
	}
	for _, raw := range body["incidents"].([]any) {
		if raw.(map[string]any)["group_entity"].(map[string]any)["id"] != sub {
			t.Errorf("company filter leaked %v", raw)
		}
	}
	counts := body["year_counts"].([]any)
	sum := 0.0
	for _, c := range counts {
		sum += c.(map[string]any)["count"].(float64)
	}
	if sum != 3 {
		t.Errorf("year_counts sum to %v, want 3", sum)
	}

	// Issue filter combines with the window.
	_, body, _ = h.get(base + "&window=10y&issue=env.pollution")
	if body["total"].(float64) != 1 {
		t.Errorf("issue filter total = %v, want 1", body["total"])
	}

	// Validation.
	for _, bad := range []string{
		base + "&window=5y",
		base + "&sort=oldest",
		base + "&company=not-a-uuid",
		base + "&company=" + h.ids["Honest Crisps Co."].String(),
	} {
		if code, _, _ := h.get(bad); code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", bad, code)
		}
	}

	// Without the explorer parameters the old shape is served, with the plain
	// fields added.
	_, body, _ = h.get(base)
	if _, ok := body["total"]; ok {
		t.Error("legacy request gained explorer totals")
	}
	for _, raw := range body["incidents"].([]any) {
		if s, _ := raw.(map[string]any)["plain_title"].(string); s == "" {
			t.Errorf("legacy incident lacks plain_title: %v", raw)
		}
	}
}
