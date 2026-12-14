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
		base + "&year=0",
		base + "&year=-1",
		base + "&year=10000",
		base + "&year=abc",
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

// Year filter on /incidents: switches to explorer mode, pages directly within one
// calendar year, preserves window/since/company/issue/sort filters, and keeps
// year_counts, total and total_all across all matching years.
func TestIncidentsExplorerYearFilter(t *testing.T) {
	h := newHarness(t)
	parent := h.ids["Big Snacks Inc."].String()
	sub := h.ids["Big Snacks Manufacturing LLC"].String()
	base := "/v1/entities/" + parent + "/incidents?scope=group"

	// Fixture incidents: two in 2025 (sub penalty 450000, parent penalty 0),
	// one in 2024 (sub penalty 2000000), one in 2023 (sub penalty 300000).
	code, body, _ := h.get(base + "&year=2025&sort=penalty&limit=1")
	if code != http.StatusOK {
		t.Fatalf("year=2025 page 1 = %d: %v", code, body)
	}
	if body["year"].(float64) != 2025 {
		t.Errorf("year = %v, want 2025", body["year"])
	}
	if body["total"].(float64) != 4 || body["total_all"].(float64) != 4 {
		t.Errorf("totals = %v/%v, want 4/4 across all matching years", body["total"], body["total_all"])
	}
	if counts := body["year_counts"].([]any); len(counts) != 3 {
		t.Errorf("year_counts has %d years, want 3 across all matching years: %v", len(counts), counts)
	}
	page1 := body["incidents"].([]any)
	if len(page1) != 1 {
		t.Fatalf("year=2025 page 1 has %d incidents, want 1", len(page1))
	}
	if pen := page1[0].(map[string]any)["penalty_usd"].(float64); pen != 450000 {
		t.Errorf("page 1 penalty_usd = %v, want 450000", pen)
	}
	cursor, _ := body["next_cursor"].(string)
	if cursor == "" {
		t.Fatal("year=2025 page 1 missing next_cursor")
	}

	code, body, _ = h.get(base + "&year=2025&sort=penalty&limit=1&cursor=" + cursor)
	if code != http.StatusOK {
		t.Fatalf("year=2025 page 2 = %d: %v", code, body)
	}
	page2 := body["incidents"].([]any)
	if len(page2) != 1 || body["next_cursor"] != nil {
		t.Errorf("year=2025 page 2 = %d incidents, next %v; want 1 and nil", len(page2), body["next_cursor"])
	}
	if page2[0].(map[string]any)["id"] == page1[0].(map[string]any)["id"] {
		t.Error("year=2025 page 2 repeated page 1 incident")
	}
	if body["total"].(float64) != 4 || body["total_all"].(float64) != 4 {
		t.Errorf("page 2 totals = %v/%v, want 4/4", body["total"], body["total_all"])
	}

	// Passing year alone (without window/sort/company) also uses the explorer path.
	code, body, _ = h.get(base + "&year=2024")
	if code != http.StatusOK {
		t.Fatalf("year=2024 alone = %d: %v", code, body)
	}
	if len(body["incidents"].([]any)) != 1 || body["next_cursor"] != nil {
		t.Errorf("year=2024 returned %d incidents, next %v; want 1 and nil", len(body["incidents"].([]any)), body["next_cursor"])
	}
	if body["total"].(float64) != 4 || body["total_all"].(float64) != 4 {
		t.Errorf("year=2024 totals = %v/%v, want 4/4", body["total"], body["total_all"])
	}

	// Preserves company filter while keeping year_counts/total for the company across all years.
	code, body, _ = h.get(base + "&window=all&company=" + sub + "&year=2025")
	if code != http.StatusOK {
		t.Fatalf("company+year = %d: %v", code, body)
	}
	if len(body["incidents"].([]any)) != 1 || body["next_cursor"] != nil {
		t.Errorf("company+year returned %d incidents, next %v; want 1 and nil", len(body["incidents"].([]any)), body["next_cursor"])
	}
	if body["total"].(float64) != 3 || body["total_all"].(float64) != 4 {
		t.Errorf("company+year totals = %v/%v, want 3/4", body["total"], body["total_all"])
	}

	// Preserves issue filter: requesting a year with no matching issue rows returns empty
	// rows and null next_cursor while keeping year_counts and total for the issue.
	code, body, _ = h.get(base + "&window=10y&issue=env.pollution&year=2025")
	if code != http.StatusOK {
		t.Fatalf("issue+year = %d: %v", code, body)
	}
	if len(body["incidents"].([]any)) != 0 || body["next_cursor"] != nil {
		t.Errorf("issue+year returned %d incidents, next %v; want 0 and nil", len(body["incidents"].([]any)), body["next_cursor"])
	}
	if body["total"].(float64) != 1 || body["total_all"].(float64) != 4 {
		t.Errorf("issue+year totals = %v/%v, want 1/4", body["total"], body["total_all"])
	}
	if counts := body["year_counts"].([]any); len(counts) != 1 || counts[0].(map[string]any)["year"].(float64) != 2023 {
		t.Errorf("issue+year year_counts = %v, want [{2023 1}]", counts)
	}

	// Preserves since filter: since=2024-01-01 keeps 2025 and 2024 (total=3), excludes 2023.
	code, body, _ = h.get(base + "&since=2024-01-01&year=2023")
	if code != http.StatusOK {
		t.Fatalf("since+year = %d: %v", code, body)
	}
	if len(body["incidents"].([]any)) != 0 || body["next_cursor"] != nil {
		t.Errorf("since+year returned %d incidents, next %v; want 0 and nil", len(body["incidents"].([]any)), body["next_cursor"])
	}
	if body["total"].(float64) != 3 || body["total_all"].(float64) != 3 {
		t.Errorf("since+year totals = %v/%v, want 3/3", body["total"], body["total_all"])
	}
}
