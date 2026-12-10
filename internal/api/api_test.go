package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/api"
	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/dbtest"
	"github.com/ostenloo/corpoethics/internal/narrative"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/seed"
)

const adminToken = "test-admin-token"

type harness struct {
	t       *testing.T
	d       *db.DB
	server  http.Handler
	ids     map[string]uuid.UUID
	scoring *score.Config
}

var asOf = time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	d := dbtest.New(t)

	seeds, err := seed.Load("../../seed")
	if err != nil {
		t.Fatal(err)
	}
	if err := seeds.Apply(ctx, d); err != nil {
		t.Fatal(err)
	}
	scoring, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		DatabaseURL: "test", AdminToken: adminToken, RateLimitRPM: 10000,
		SeedDir: "../../seed", ScoringPath: "../../config/scoring.yaml",
	}
	narrativeCfg, err := narrative.LoadConfig("../../config/narrative.yaml")
	if err != nil {
		t.Fatal(err)
	}
	srv := api.New(api.Options{
		DB: d, Config: cfg, Scoring: scoring, Seeds: seeds, Narrative: narrativeCfg,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	h := &harness{t: t, d: d, server: srv.Handler(), ids: map[string]uuid.UUID{}, scoring: scoring}
	h.fixture(seeds, scoring)
	return h
}

// fixture builds a small but complete world: a parent, a subsidiary, a brand with a
// barcode, incidents on the subsidiary, political money, a B Corp rating, and a
// cleaner competitor in the same category.
func (h *harness) fixture(seeds *seed.Seeds, scoring *score.Config) {
	h.t.Helper()
	ctx := context.Background()

	us := "US"
	entity := func(name string, kind db.Kind, revenue *float64, industry string) uuid.UUID {
		e := db.Entity{Kind: kind, Name: name, Country: &us, RevenueUSD: revenue}
		if industry != "" {
			e.IndustryCode = &industry
		}
		id, err := h.d.InsertEntity(ctx, e)
		if err != nil {
			h.t.Fatal(err)
		}
		src, err := h.d.SourceIDByName(ctx, "wikidata")
		if err != nil {
			h.t.Fatal(err)
		}
		if err := h.d.UpsertAlias(ctx, id, name, resolve.Normalize(name), db.AliasLabel, src); err != nil {
			h.t.Fatal(err)
		}
		h.ids[name] = id
		return id
	}

	rev := func(v float64) *float64 { return &v }
	parent := entity("Big Snacks Inc.", db.KindCompany, rev(20e9), "311")
	sub := entity("Big Snacks Manufacturing LLC", db.KindCompany, rev(5e9), "311")
	brand := entity("Crunchos", db.KindBrand, nil, "311")
	rival := entity("Honest Crisps Co.", db.KindCompany, rev(2e9), "311")
	rivalBrand := entity("Honest Crisps", db.KindBrand, nil, "311")

	sec, err := h.d.SourceIDByName(ctx, "sec")
	if err != nil {
		h.t.Fatal(err)
	}
	edge := func(child, parentID uuid.UUID, relation string, from time.Time) {
		if _, err := h.d.UpsertOwnershipEdge(ctx, db.OwnershipEdge{
			ChildID: child, ParentID: parentID, Relation: relation,
			ValidFrom: &from, SourceID: sec,
			SourceRecordID: child.String() + "|" + parentID.String(),
		}); err != nil {
			h.t.Fatal(err)
		}
	}
	edge(sub, parent, db.RelSubsidiary, asOf.AddDate(-10, 0, 0))
	edge(brand, sub, db.RelBrandOf, asOf.AddDate(-8, 0, 0))
	edge(rivalBrand, rival, db.RelBrandOf, asOf.AddDate(-5, 0, 0))

	offID, err := h.d.SourceIDByName(ctx, "off")
	if err != nil {
		h.t.Fatal(err)
	}
	name := "Crunchos Original 150g"
	if err := h.d.UpsertProductCode(ctx, "00012345678905", &brand, &name, offID); err != nil {
		h.t.Fatal(err)
	}
	for _, pair := range [][2]any{{brand, "grocery.snacks"}, {rivalBrand, "grocery.snacks"},
		{rival, "grocery.snacks"}, {parent, "grocery.snacks"}} {
		if err := h.d.UpsertEntityCategory(ctx, pair[0].(uuid.UUID), pair[1].(string), offID); err != nil {
			h.t.Fatal(err)
		}
	}

	// Incidents on the subsidiary, which roll up to the parent.
	h.incident("osha", "insp-1", "labor.worker_safety", db.StatusAdjudicated, 4,
		asOf.AddDate(-1, 0, 0), sub, 450000)
	h.incident("whd", "whd-1", "labor.wage_theft", db.StatusAdjudicated, 3,
		asOf.AddDate(-2, 0, 0), sub, 2000000)
	h.incident("echo", "epa-1", "env.pollution", db.StatusSettled, 2,
		asOf.AddDate(-3, 0, 0), sub, 300000)
	// A dismissed incident: shown, but scoring zero.
	h.incident("cpr", "cpr-1", "gov.antitrust", db.StatusDismissed, 5,
		asOf.AddDate(-1, 0, 0), parent, 0)

	// Political money on the parent.
	fec, err := h.d.SourceIDByName(ctx, "fec")
	if err != nil {
		h.t.Fatal(err)
	}
	rep, dem := "REP", "DEM"
	for i, f := range []db.PoliticalFlow{
		{EntityID: parent, Cycle: 2026, Channel: db.ChannelPAC, Party: &rep, AmountUSD: 800000},
		{EntityID: parent, Cycle: 2026, Channel: db.ChannelPAC, Party: &dem, AmountUSD: 450000},
	} {
		if err := h.d.UpsertPoliticalFlow(ctx, f, fec, fmt.Sprintf("flow-%d", i)); err != nil {
			h.t.Fatal(err)
		}
	}

	// A positive signal on the rival, which is the alternatives tie-break.
	bcorp, err := h.d.SourceIDByName(ctx, "bcorp")
	if err != nil {
		h.t.Fatal(err)
	}
	v, lo, hi, year := 95.0, 0.0, 200.0, 2026
	if err := h.d.UpsertRating(ctx, db.Rating{
		EntityID: rival, Metric: "b_impact_score", Value: &v,
		ScaleMin: &lo, ScaleMax: &hi, HigherIsBetter: true, Year: &year,
	}, bcorp, "rival-bcorp"); err != nil {
		h.t.Fatal(err)
	}

	if err := h.d.RefreshConsensus(ctx); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.d.RebuildClosure(ctx, 12); err != nil {
		h.t.Fatal(err)
	}

	// Mark the sources seeded in this fixture as having succeeded so coverage sees
	// their issues as active.
	for _, srcName := range []string{"sec", "off", "osha", "whd", "echo", "cpr", "fec", "bcorp"} {
		sid, err := h.d.SourceIDByName(ctx, srcName)
		if err != nil {
			h.t.Fatal(err)
		}
		rid, err := h.d.StartRun(ctx, sid)
		if err != nil {
			h.t.Fatal(err)
		}
		if err := h.d.FinishRun(ctx, rid, sid, db.RunOK, 1, 1, 0, 0, nil); err != nil {
			h.t.Fatal(err)
		}
	}

	runner := score.NewRunner(h.d, scoring, seeds.IssueSources(), seeds.IssueCodes(),
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	runner.Now = func() time.Time { return asOf }
	all, err := h.d.AllScorableEntities(ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := runner.Rescore(ctx, all); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) incident(sourceName, recordID, issue, status string, severity int, announced time.Time, entityID uuid.UUID, penalty float64) uuid.UUID {
	h.t.Helper()
	ctx := context.Background()
	sourceID, err := h.d.SourceIDByName(ctx, sourceName)
	if err != nil {
		h.t.Fatal(err)
	}
	var p *float64
	if penalty > 0 {
		p = &penalty
	}
	id, err := h.d.UpsertIncident(ctx, db.Incident{
		Title: "Incident " + recordID, Summary: "A test incident.", Status: status,
		Severity: severity, SeverityBasis: "test", AnnouncedOn: announced,
		PenaltyUSD: p, Extraction: "structured", Confidence: 1,
		DedupeKey: recordID, SourceID: sourceID, SourceRecordID: recordID,
		Agency: strptr("Test Agency"),
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if err := h.d.SetIncidentIssues(ctx, id, []string{issue}); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.d.UpsertEvidence(ctx, db.Evidence{
		IncidentID: id, URL: "https://example.gov/record/" + recordID,
		Quote: "record_id=" + recordID, Verified: true,
	}); err != nil {
		h.t.Fatal(err)
	}
	raw := "Raw Name " + recordID
	if err := h.d.UpsertParty(ctx, db.Party{
		IncidentID: id, RawName: raw, Role: db.RoleRespondent, Status: db.MatchUnmatched,
	}); err != nil {
		h.t.Fatal(err)
	}
	if err := h.d.SetPartyMatch(ctx, id, raw, &entityID, db.MethodIdentifier, nil, db.MatchAuto); err != nil {
		h.t.Fatal(err)
	}
	return id
}

// get issues a GET and decodes the JSON body.
func (h *harness) get(path string) (int, map[string]any, http.Header) {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	var body map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			h.t.Fatalf("GET %s: body is not JSON: %v\n%s", path, err, rec.Body.String())
		}
	}
	return rec.Code, body, rec.Header()
}

func (h *harness) post(path string, payload any, headers map[string]string) (int, map[string]any) {
	h.t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		h.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	var body map[string]any
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
	}
	return rec.Code, body
}

func strptr(s string) *string { return &s }

// Every /v1 response carries as_of, scoring_version and the attribution list (spec 7).
func TestEveryResponseCarriesTheEnvelope(t *testing.T) {
	h := newHarness(t)
	brand := h.ids["Crunchos"]
	for _, path := range []string{
		"/v1/issues", "/v1/categories", "/v1/quiz", "/v1/featured_chains", "/v1/search?q=crunchos",
		"/v1/products/gtin/00012345678905",
		"/v1/entities/" + brand.String(),
		"/v1/entities/" + brand.String() + "/lineage",
		"/v1/entities/" + brand.String() + "/incidents",
		"/v1/entities/" + brand.String() + "/scores",
		"/v1/entities/" + brand.String() + "/political",
		"/v1/meta/sources", "/v1/meta/coverage",
	} {
		code, body, hdr := h.get(path)
		if code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, code)
			continue
		}
		if _, ok := body["scoring_version"]; !ok {
			t.Errorf("GET %s: no scoring_version", path)
		}
		if _, ok := body["attribution"]; !ok {
			t.Errorf("GET %s: no attribution list", path)
		}
		if _, ok := body["as_of"]; !ok {
			t.Errorf("GET %s: no as_of", path)
		}
		if hdr.Get("ETag") == "" {
			t.Errorf("GET %s: no ETag", path)
		}
		if ct := hdr.Get("Content-Type"); ct != "application/json" {
			t.Errorf("GET %s: Content-Type = %q", path, ct)
		}
	}
}

func TestETagReturns304(t *testing.T) {
	h := newHarness(t)
	path := "/v1/issues"
	_, _, hdr := h.get(path)
	etag := hdr.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag on the first response")
	}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotModified {
		t.Errorf("conditional GET = %d, want 304", rec.Code)
	}
}

func TestErrorsAreProblemJSON(t *testing.T) {
	h := newHarness(t)
	cases := []struct {
		path string
		code int
	}{
		{"/v1/entities/BAD_SLUG!", http.StatusBadRequest},
		{"/v1/entities/no-such-slug", http.StatusNotFound},
		{"/v1/entities/" + uuid.New().String(), http.StatusNotFound},
		{"/v1/search", http.StatusBadRequest},
		{"/v1/nonexistent", http.StatusNotFound},
		{"/v1/profiles/" + uuid.New().String(), http.StatusNotFound},
		{"/v1/entities/" + h.ids["Crunchos"].String() + "/incidents?status=nonsense", http.StatusBadRequest},
		{"/v1/entities/" + h.ids["Crunchos"].String() + "/incidents?limit=abc", http.StatusBadRequest},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, c.path, nil)
		rec := httptest.NewRecorder()
		h.server.ServeHTTP(rec, req)
		if rec.Code != c.code {
			t.Errorf("GET %s = %d, want %d", c.path, rec.Code, c.code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
			t.Errorf("GET %s: Content-Type = %q, want application/problem+json", c.path, ct)
		}
		var p api.Problem
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
			t.Errorf("GET %s: body is not a problem document: %v", c.path, err)
			continue
		}
		if p.Type == "" || p.Title == "" || p.Status != c.code {
			t.Errorf("GET %s: incomplete problem document %+v", c.path, p)
		}
	}
}

func TestLineageWalksToTheUltimateParent(t *testing.T) {
	h := newHarness(t)
	code, body, _ := h.get("/v1/entities/" + h.ids["Crunchos"].String() + "/lineage")
	if code != http.StatusOK {
		t.Fatalf("code = %d", code)
	}
	chain, _ := body["lineage"].([]any)
	if len(chain) != 2 {
		t.Fatalf("lineage has %d rungs, want 2: %v", len(chain), body["lineage"])
	}
	first, _ := chain[0].(map[string]any)
	if first["name"] != "Big Snacks Manufacturing LLC" {
		t.Errorf("first rung = %v, want the manufacturing subsidiary", first["name"])
	}
	if first["relation"] != "brand_of" {
		t.Errorf("relation = %v, want brand_of", first["relation"])
	}
	if sources, ok := first["sources"].([]any); !ok || len(sources) == 0 {
		t.Error("a lineage rung carries no sources: every edge must record where it came from")
	}
	if body["ultimate_parent_id"] != h.ids["Big Snacks Inc."].String() {
		t.Errorf("ultimate parent = %v, want Big Snacks Inc.", body["ultimate_parent_id"])
	}
}

func TestIncidentsCarryEvidenceAndPointsBreakdown(t *testing.T) {
	h := newHarness(t)
	code, body, _ := h.get("/v1/entities/" + h.ids["Big Snacks Inc."].String() + "/incidents?scope=group")
	if code != http.StatusOK {
		t.Fatalf("code = %d: %v", code, body)
	}
	incidents, _ := body["incidents"].([]any)
	if len(incidents) != 4 {
		t.Fatalf("group scope returned %d incidents, want 4", len(incidents))
	}
	for _, raw := range incidents {
		in, _ := raw.(map[string]any)
		evidence, _ := in["evidence"].([]any)
		if len(evidence) == 0 {
			t.Errorf("incident %v has no evidence", in["id"])
			continue
		}
		ev, _ := evidence[0].(map[string]any)
		if ev["quote_verified"] != true {
			t.Errorf("incident %v evidence is not verified", in["id"])
		}
		if ev["url"] == "" {
			t.Errorf("incident %v evidence has no URL", in["id"])
		}
		points, _ := in["points"].(map[string]any)
		for _, key := range []string{"total", "severity_points", "status_multiplier",
			"recency_factor", "rollup_weight"} {
			if _, ok := points[key]; !ok {
				t.Errorf("incident %v points breakdown is missing %s", in["id"], key)
			}
		}
		// A dismissed incident is shown but contributes nothing (6.2).
		if in["status"] == "dismissed" {
			if points["status_multiplier"].(float64) != 0 {
				t.Errorf("a dismissed incident has multiplier %v, want 0", points["status_multiplier"])
			}
			if points["total"].(float64) != 0 {
				t.Errorf("a dismissed incident scores %v, want 0", points["total"])
			}
		}
	}

	// scope=own on the parent shows only the parent's own incident.
	code, body, _ = h.get("/v1/entities/" + h.ids["Big Snacks Inc."].String() + "/incidents?scope=own")
	if code != http.StatusOK {
		t.Fatalf("code = %d", code)
	}
	own, _ := body["incidents"].([]any)
	if len(own) != 1 {
		t.Errorf("own scope returned %d incidents, want 1", len(own))
	}
}

func TestIncidentFiltersAndPagination(t *testing.T) {
	h := newHarness(t)
	base := "/v1/entities/" + h.ids["Big Snacks Inc."].String() + "/incidents?scope=group"

	_, body, _ := h.get(base + "&issue=env.pollution")
	incidents, _ := body["incidents"].([]any)
	if len(incidents) != 1 {
		t.Errorf("issue filter returned %d incidents, want 1", len(incidents))
	}

	_, body, _ = h.get(base + "&status=adjudicated")
	incidents, _ = body["incidents"].([]any)
	if len(incidents) != 2 {
		t.Errorf("status filter returned %d incidents, want 2", len(incidents))
	}

	_, body, _ = h.get(base + "&since=" + asOf.AddDate(-1, -1, 0).Format("2006-01-02"))
	incidents, _ = body["incidents"].([]any)
	if len(incidents) != 2 {
		t.Errorf("since filter returned %d incidents, want 2", len(incidents))
	}

	// Paging: a limit of 2 returns a cursor, and following it returns the rest
	// without repeating anything.
	_, body, _ = h.get(base + "&limit=2")
	first, _ := body["incidents"].([]any)
	cursor, _ := body["next_cursor"].(string)
	if len(first) != 2 || cursor == "" {
		t.Fatalf("first page has %d incidents and cursor %q", len(first), cursor)
	}
	_, body, _ = h.get(base + "&limit=2&cursor=" + cursor)
	second, _ := body["incidents"].([]any)
	seen := map[string]bool{}
	for _, raw := range append(first, second...) {
		in, _ := raw.(map[string]any)
		id, _ := in["id"].(string)
		if seen[id] {
			t.Errorf("incident %s appeared on both pages", id)
		}
		seen[id] = true
	}
	if len(seen) != 4 {
		t.Errorf("paging yielded %d distinct incidents, want 4", len(seen))
	}

	// limit is clamped rather than refused.
	_, body, _ = h.get(base + "&limit=5000")
	if _, ok := body["incidents"]; !ok {
		t.Error("an oversized limit was refused rather than clamped")
	}
}

func TestScoresRollUpAndUncoveredIssuesAreNull(t *testing.T) {
	h := newHarness(t)
	code, body, _ := h.get("/v1/entities/" + h.ids["Crunchos"].String() + "/scores")
	if code != http.StatusOK {
		t.Fatalf("code = %d: %v", code, body)
	}
	group, _ := body["group_scores"].([]any)
	if len(group) == 0 {
		t.Fatal("no group scores")
	}

	byIssue := map[string]map[string]any{}
	for _, raw := range group {
		s, _ := raw.(map[string]any)
		byIssue[s["issue"].(string)] = s
	}

	// A covered issue with incidents has a score.
	safety := byIssue["labor.worker_safety"]
	if safety["coverage"] != "good" {
		t.Errorf("labor.worker_safety coverage = %v, want good", safety["coverage"])
	}
	if safety["score"] == nil {
		t.Error("a covered issue has a null score")
	}

	// An issue no v1 source covers is null with coverage none, never 100 (6.4).
	for _, issue := range []string{"consumer.privacy_data", "animals.welfare"} {
		s := byIssue[issue]
		if s == nil {
			t.Fatalf("%s has no score row", issue)
		}
		if s["coverage"] != "none" {
			t.Errorf("%s coverage = %v, want none", issue, s["coverage"])
		}
		if s["score"] != nil {
			t.Errorf("%s score = %v, want null", issue, s["score"])
		}
	}
}

func TestPoliticsIsFactualWithoutAPreference(t *testing.T) {
	h := newHarness(t)
	code, body, _ := h.get("/v1/entities/" + h.ids["Big Snacks Inc."].String() + "/political")
	if code != http.StatusOK {
		t.Fatalf("code = %d", code)
	}
	summary, _ := body["summary"].(map[string]any)
	if summary["total_usd"].(float64) != 1250000 {
		t.Errorf("total = %v, want 1250000", summary["total_usd"])
	}
	if summary["to_opposed_parties_share"] != nil {
		t.Errorf("opposed share = %v, want null with no preference set",
			summary["to_opposed_parties_share"])
	}
	byParty, _ := summary["by_party"].(map[string]any)
	if byParty["REP"].(float64) != 800000 || byParty["DEM"].(float64) != 450000 {
		t.Errorf("by_party = %v", byParty)
	}
}

func TestProfileAndReport(t *testing.T) {
	h := newHarness(t)

	code, body := h.post("/v1/profiles", map[string]any{
		"mode":   "values",
		"length": "short",
		"issue_weights": map[string]float64{
			"labor.worker_safety":   1.0,
			"labor.wage_theft":      0.8,
			"env.pollution":         0.5,
			"consumer.privacy_data": 1.0, // no v1 source -> omitted from issue_bars
		},
		"dealbreakers": []string{"labor.worker_safety"}, // ignored in v3
		"items": []map[string]any{
			{"raw_input": "Crunchos", "usage": "daily"},
			{"raw_input": "a thing nobody sells", "usage": "rarely"},
		},
	}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create profile = %d: %v", code, body)
	}
	profile, _ := body["profile"].(map[string]any)
	profileID, _ := profile["id"].(string)
	if profileID == "" {
		t.Fatal("no profile id")
	}
	editToken, _ := body["edit_token"].(string)
	if editToken == "" {
		t.Fatal("POST /v1/profiles did not return one-time edit_token")
	}
	// Unresolved input comes back with candidates rather than being guessed at.
	unresolved, _ := body["unresolved_items"].([]any)
	if len(unresolved) != 1 {
		t.Errorf("unresolved items = %d, want 1: %v", len(unresolved), unresolved)
	}

	// GET/PATCH/DELETE without X-Edit-Token return 403.
	if code, _, _ := h.get("/v1/profiles/" + profileID); code != http.StatusForbidden {
		t.Errorf("GET profile without token = %d, want 403", code)
	}
	req := httptest.NewRequest(http.MethodPatch, "/v1/profiles/"+profileID,
		bytes.NewReader([]byte(`{"issue_weights":{"env.pollution":1}}`)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("PATCH without token = %d, want 403", rec.Code)
	}
	req = httptest.NewRequest(http.MethodDelete, "/v1/profiles/"+profileID, nil)
	rec = httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Errorf("DELETE without token = %d, want 403", rec.Code)
	}

	// GET profile WITH X-Edit-Token succeeds.
	req = httptest.NewRequest(http.MethodGet, "/v1/profiles/"+profileID, nil)
	req.Header.Set("X-Edit-Token", editToken)
	rec = httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("GET profile with token = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	// Public share link report works without edit_token.
	code, report, _ := h.get("/v1/profiles/" + profileID + "/report")
	if code != http.StatusOK {
		t.Fatalf("report = %d: %v", code, report)
	}
	if nv, _ := report["narrative_version"].(float64); nv != 3 {
		t.Errorf("narrative_version = %v, want 3", report["narrative_version"])
	}
	byBal, _ := report["by_balance"].(map[string]any)
	b0, ok := byBal["0"].(map[string]any)
	if !ok {
		t.Fatalf("by_balance missing key \"0\": %v", byBal)
	}
	overall, _ := b0["overall"].(map[string]any)
	if overall["fit"] == nil || overall["values"] == nil {
		t.Errorf("overall fit/values missing: %v", overall)
	}
	// Issue bars omit coverage: none issues (consumer.privacy_data must not appear).
	bars, _ := report["issue_bars"].([]any)
	for _, raw := range bars {
		b, _ := raw.(map[string]any)
		if b["issue"] == "consumer.privacy_data" {
			t.Error("coverage: none issue appeared in report.issue_bars")
		}
	}
	// Products & unmatched.
	products, _ := report["products"].([]any)
	if len(products) != 1 {
		t.Fatalf("report has %d matched products, want 1", len(products))
	}
	unmatched, _ := report["unmatched"].([]any)
	if len(unmatched) != 1 {
		t.Fatalf("report has %d unmatched products, want 1", len(unmatched))
	}
	// The cleaner rival under a different parent is offered as a swap.
	swaps, _ := b0["swaps"].([]any)
	if len(swaps) == 0 {
		t.Fatal("no swap card returned")
	}
	swap0, _ := swaps[0].(map[string]any)
	if swap0["kind"] != "swap" || swap0["best_name"] != "Honest Crisps Co." {
		t.Errorf("swap0 = %v, want swap to Honest Crisps Co.", swap0)
	}

	// Alignment map endpoint agrees with report.
	code, mapBody, _ := h.get("/v1/profiles/" + profileID + "/map")
	if code != http.StatusOK {
		t.Fatalf("map = %d: %v", code, mapBody)
	}
	if mapBody["profile_id"] != profileID {
		t.Errorf("map profile_id = %v, want %s", mapBody["profile_id"], profileID)
	}

	// Patching with valid X-Edit-Token updates weights.
	req = httptest.NewRequest(http.MethodPatch, "/v1/profiles/"+profileID,
		bytes.NewReader([]byte(`{"issue_weights":{"env.pollution":1}}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Edit-Token", editToken)
	rec = httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("patch = %d: %s", rec.Code, rec.Body.String())
	}

	// Delete with valid X-Edit-Token is a hard delete.
	req = httptest.NewRequest(http.MethodDelete, "/v1/profiles/"+profileID, nil)
	req.Header.Set("X-Edit-Token", editToken)
	rec = httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d, want 204", rec.Code)
	}
	if code, _, _ := h.get("/v1/profiles/" + profileID + "/report"); code != http.StatusNotFound {
		t.Errorf("after delete, GET report = %d, want 404", code)
	}
}

func TestProfileValidation(t *testing.T) {
	h := newHarness(t)
	cases := []struct {
		name    string
		payload map[string]any
	}{
		{"no weights", map[string]any{}},
		{"unknown issue code", map[string]any{
			"issue_weights": map[string]float64{"labor.not_a_real_issue": 1}}},
		{"weight above 1", map[string]any{
			"issue_weights": map[string]float64{"labor.wage_theft": 5}}},
		{"bad mode", map[string]any{
			"mode":          "astrology",
			"issue_weights": map[string]float64{"labor.wage_theft": 1}}},
		{"bad length", map[string]any{
			"length":        "epic",
			"issue_weights": map[string]float64{"labor.wage_theft": 1}}},
		{"bad usage", map[string]any{
			"issue_weights": map[string]float64{"labor.wage_theft": 1},
			"items":         []map[string]any{{"raw_input": "x", "usage": "hourly"}}}},
		{"unknown field", map[string]any{
			"issue_weights": map[string]float64{"labor.wage_theft": 1},
			"typo_field":    true}},
	}
	for _, c := range cases {
		code, _ := h.post("/v1/profiles", c.payload, nil)
		if code != http.StatusBadRequest {
			t.Errorf("%s: code = %d, want 400", c.name, code)
		}
	}
}

func TestAdminRoutesRequireTheToken(t *testing.T) {
	h := newHarness(t)

	code, _, _ := h.get("/v1/admin/review")
	if code != http.StatusUnauthorized {
		t.Errorf("unauthenticated admin GET = %d, want 401", code)
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/admin/review", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong token = %d, want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/v1/admin/review", nil)
	req.Header.Set("Authorization", "Bearer "+adminToken)
	rec = httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("valid token = %d, want 200: %s", rec.Code, rec.Body.String())
	}
}

func TestSearchRanksExactAliasFirst(t *testing.T) {
	h := newHarness(t)
	code, body, _ := h.get("/v1/search?q=Crunchos")
	if code != http.StatusOK {
		t.Fatalf("code = %d", code)
	}
	results, _ := body["results"].([]any)
	if len(results) == 0 {
		t.Fatal("no search results")
	}
	first, _ := results[0].(map[string]any)
	if first["name"] != "Crunchos" {
		t.Errorf("first result = %v, want Crunchos", first["name"])
	}
	if conf, _ := first["match_confidence"].(float64); conf < 1 {
		t.Errorf("exact alias confidence = %v, want 1", conf)
	}

	// kind filtering works, and a bad kind is a client error.
	_, body, _ = h.get("/v1/search?q=big+snacks&kind=company")
	results, _ = body["results"].([]any)
	if len(results) == 0 {
		t.Error("kind=company found nothing")
	}
	if code, _, _ := h.get("/v1/search?q=x&kind=banana"); code != http.StatusBadRequest {
		t.Errorf("bad kind = %d, want 400", code)
	}
}

func TestMetaSourcesReportsLicencesAndFreshness(t *testing.T) {
	h := newHarness(t)
	code, body, _ := h.get("/v1/meta/sources")
	if code != http.StatusOK {
		t.Fatalf("code = %d", code)
	}
	srcs, _ := body["sources"].([]any)
	if len(srcs) < 14 {
		t.Fatalf("meta/sources listed %d sources, want every seeded source", len(srcs))
	}
	names := []string{}
	for _, raw := range srcs {
		s, _ := raw.(map[string]any)
		names = append(names, s["name"].(string))
		if s["license"] == "" {
			t.Errorf("source %v has no licence", s["name"])
		}
		if s["attribution"] == "" {
			t.Errorf("source %v has no attribution text", s["name"])
		}
		if _, ok := s["stale"]; !ok {
			t.Errorf("source %v has no staleness verdict", s["name"])
		}
	}
	sort.Strings(names)
	for _, want := range []string{"cpr", "echo", "fec", "off", "openfda", "osha", "sec", "whd", "wikidata"} {
		found := false
		for _, n := range names {
			if n == want {
				found = true
			}
		}
		if !found {
			t.Errorf("source %s is missing from meta/sources", want)
		}
	}
}

func TestMetaCoverageReportsWhatIsKnown(t *testing.T) {
	h := newHarness(t)
	code, body, _ := h.get("/v1/meta/coverage")
	if code != http.StatusOK {
		t.Fatalf("code = %d", code)
	}
	for _, key := range []string{"entities_by_kind", "ownership_edges_by_source",
		"closure_pairs", "incidents_by_issue", "coverage_by_issue",
		"ultimate_parents_with_good_coverage", "party_matches_by_status",
		"open_review_by_kind", "incidents_without_evidence"} {
		if _, ok := body[key]; !ok {
			t.Errorf("meta/coverage is missing %s", key)
		}
	}
	// Every incident must link to its source record (8.3).
	if n, _ := body["incidents_without_evidence"].(float64); n != 0 {
		t.Errorf("%v incidents have no evidence row", n)
	}
}

func TestProductByGTIN(t *testing.T) {
	h := newHarness(t)
	code, body, _ := h.get("/v1/products/gtin/00012345678905")
	if code != http.StatusOK {
		t.Fatalf("code = %d: %v", code, body)
	}
	entity, _ := body["entity"].(map[string]any)
	if entity["id"] != h.ids["Crunchos"].String() {
		t.Errorf("gtin resolved to %v, want Crunchos", entity["id"])
	}
	if code, _, _ := h.get("/v1/products/gtin/99999999999999"); code != http.StatusNotFound {
		t.Errorf("unknown gtin = %d, want 404", code)
	}
}

func TestHealthAndReadiness(t *testing.T) {
	h := newHarness(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		code, _, _ := h.get(path)
		if code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", path, code)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	h.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("GET /metrics = %d, want 200", rec.Code)
	}
	if rec.Body.Len() == 0 {
		t.Error("/metrics returned nothing")
	}
}

// The report endpoint must answer in under 500 ms for a profile with 30 items on a
// warm cache (spec 7, 8.2). Scores are precomputed, so it only joins and assembles.
func TestReportMeetsItsLatencyBudget(t *testing.T) {
	h := newHarness(t)

	items := make([]map[string]any, 0, 30)
	for i := 0; i < 30; i++ {
		// Alternate between the two resolvable brands so each item does real work.
		name := "Crunchos"
		if i%2 == 1 {
			name = "Honest Crisps"
		}
		items = append(items, map[string]any{
			"raw_input": fmt.Sprintf("%s #%d", name, i), "entity_id": h.ids[name].String(),
			"usage": "weekly",
		})
	}
	code, body := h.post("/v1/profiles", map[string]any{
		"issue_weights": map[string]float64{
			"labor.worker_safety": 1, "labor.wage_theft": 1, "env.pollution": 1,
			"gov.antitrust": 0.5, "consumer.product_safety": 0.5,
		},
		"items": items,
	}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create profile = %d: %v", code, body)
	}
	profile, _ := body["profile"].(map[string]any)
	id, _ := profile["id"].(string)

	stored, _ := profile["items"].([]any)
	if len(stored) != 30 {
		t.Fatalf("profile holds %d items, want 30", len(stored))
	}

	// Warm the cache, then measure.
	if code, _, _ := h.get("/v1/profiles/" + id + "/report"); code != http.StatusOK {
		t.Fatalf("warm-up report = %d", code)
	}
	const runs = 5
	durations := make([]time.Duration, 0, runs)
	for i := 0; i < runs; i++ {
		started := time.Now()
		code, _, _ := h.get("/v1/profiles/" + id + "/report")
		elapsed := time.Since(started)
		if code != http.StatusOK {
			t.Fatalf("report = %d", code)
		}
		durations = append(durations, elapsed)
	}
	sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
	p95 := durations[len(durations)-1]
	t.Logf("report latency for 30 items: median %s, worst %s", durations[len(durations)/2], p95)
	if p95 > 500*time.Millisecond {
		t.Errorf("report p95 = %s, over the 500 ms budget", p95.Round(time.Millisecond))
	}
}

func TestRateLimitReturns429(t *testing.T) {
	h := newHarness(t)
	// A dedicated server with a tiny limit, so the shared harness stays usable.
	seeds, err := seed.Load("../../seed")
	if err != nil {
		t.Fatal(err)
	}
	scoring, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	srv := api.New(api.Options{
		DB: h.d, Config: &config.Config{DatabaseURL: "x", RateLimitRPM: 2, AdminToken: adminToken},
		Scoring: scoring, Seeds: seeds,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}).Handler()

	var got429 bool
	for i := 0; i < 10; i++ {
		req := httptest.NewRequest(http.MethodGet, "/v1/issues", nil)
		req.RemoteAddr = "203.0.113.9:1234"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			got429 = true
			if rec.Header().Get("Retry-After") == "" {
				t.Error("a 429 carries no Retry-After header")
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
				t.Errorf("429 Content-Type = %q", ct)
			}
			break
		}
	}
	if !got429 {
		t.Error("the rate limit never triggered")
	}

	// Health checks are never rate limited: a probe must not be starved by traffic.
	for i := 0; i < 10; i++ {
		req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		req.RemoteAddr = "203.0.113.9:1234"
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("/healthz = %d under load, want 200", rec.Code)
		}
	}
}

func TestSubsidiariesPaging(t *testing.T) {
	h := newHarness(t)
	code, body, _ := h.get("/v1/entities/" + h.ids["Big Snacks Inc."].String() + "/subsidiaries")
	if code != http.StatusOK {
		t.Fatalf("code = %d", code)
	}
	subs, _ := body["subsidiaries"].([]any)
	if len(subs) != 2 {
		t.Errorf("subsidiaries = %d, want 2 (the manufacturer and the brand)", len(subs))
	}

	_, body, _ = h.get("/v1/entities/" + h.ids["Big Snacks Inc."].String() + "/subsidiaries?depth=1")
	subs, _ = body["subsidiaries"].([]any)
	if len(subs) != 1 {
		t.Errorf("depth=1 returned %d, want 1", len(subs))
	}
}

// The report opens with the generated v3 summary (spec v3). Every bullet carries refs
// to payload fields, and no profile_type, alignment_band, or dealbreakers appear.
func TestReportCarriesTheGeneratedSummary(t *testing.T) {
	h := newHarness(t)

	code, body := h.post("/v1/profiles", map[string]any{
		"mode":   "values",
		"length": "short",
		"issue_weights": map[string]float64{
			"env.pollution":         1.0,
			"labor.worker_safety":   1.0,
			"labor.wage_theft":      0.33,
			"consumer.privacy_data": 0.33, // no v1 source -> omitted
		},
		"items": []map[string]any{
			{"raw_input": "Crunchos", "entity_id": h.ids["Crunchos"].String(), "usage": "daily"},
			{"raw_input": "Honest Crisps", "entity_id": h.ids["Honest Crisps"].String(), "usage": "weekly"},
			{"raw_input": "Big Snacks", "entity_id": h.ids["Big Snacks Inc."].String(), "usage": "monthly"},
		},
	}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create profile = %d: %v", code, body)
	}
	profile, _ := body["profile"].(map[string]any)
	id, _ := profile["id"].(string)

	code, report, _ := h.get("/v1/profiles/" + id + "/report")
	if code != http.StatusOK {
		t.Fatalf("report = %d: %v", code, report)
	}

	if nv, _ := report["narrative_version"].(float64); nv != 3 {
		t.Errorf("narrative_version = %v, want 3", report["narrative_version"])
	}
	byBal, _ := report["by_balance"].(map[string]any)
	step0, _ := byBal["0"].(map[string]any)
	bullets, _ := step0["summary"].([]any)
	if len(bullets) == 0 {
		t.Fatalf("summary has no bullets: %v", step0)
	}
	for i, raw := range bullets {
		b, _ := raw.(map[string]any)
		text, _ := b["text"].(string)
		if text == "" {
			t.Errorf("bullet %d has no text", i)
		}
		if strings.Contains(strings.ToLower(text), "not enough data") {
			t.Errorf("bullet %d mentions 'not enough data': %q", i, text)
		}
		refs, _ := b["refs"].([]any)
		if len(refs) == 0 {
			t.Errorf("bullet %d (%q) carries no refs", i, text)
		}
	}

	conc, _ := report["parent_concentration"].([]any)
	if len(conc) == 0 {
		t.Error("parent_concentration is empty though three products were resolved")
	} else {
		var sum float64
		for _, raw := range conc {
			p, _ := raw.(map[string]any)
			share, _ := p["share"].(float64)
			sum += share
			if p["name"] == "" {
				t.Error("a parent_concentration entry has no name")
			}
		}
		if sum <= 0 || sum > 1.01 {
			t.Errorf("parent shares sum to %v, want a fraction of 1", sum)
		}
	}
}

// A profile whose weighted issues have no data produces empty issue_bars, null overall
// values score, and never says "not enough data" (spec v3).
func TestSummaryOmitsUncoveredIssuesCleanly(t *testing.T) {
	h := newHarness(t)
	code, body := h.post("/v1/profiles", map[string]any{
		"mode": "values",
		"issue_weights": map[string]float64{
			"consumer.privacy_data": 1.0,
			"animals.welfare":       1.0,
		},
		"items": []map[string]any{
			{"raw_input": "Crunchos", "entity_id": h.ids["Crunchos"].String(), "usage": "daily"},
		},
	}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create = %d: %v", code, body)
	}
	profile, _ := body["profile"].(map[string]any)
	id, _ := profile["id"].(string)

	_, report, _ := h.get("/v1/profiles/" + id + "/report")
	bars, _ := report["issue_bars"].([]any)
	if len(bars) != 0 {
		t.Errorf("issue_bars = %v, want empty when nothing is covered", bars)
	}
	byBal, _ := report["by_balance"].(map[string]any)
	step0, _ := byBal["0"].(map[string]any)
	overall, _ := step0["overall"].(map[string]any)
	if overall["values"] != nil {
		t.Errorf("overall.values = %v, want null when nothing is covered", overall["values"])
	}
	bullets, _ := step0["summary"].([]any)
	for _, raw := range bullets {
		b, _ := raw.(map[string]any)
		if text, _ := b["text"].(string); strings.Contains(strings.ToLower(text), "not enough data") {
			t.Errorf("summary mentions 'not enough data': %q", text)
		}
	}
}

func TestQuizEndpointFiltersToGoodCoverage(t *testing.T) {
	h := newHarness(t)
	code, body, _ := h.get("/v1/quiz")
	if code != http.StatusOK {
		t.Fatalf("GET /v1/quiz = %d: %v", code, body)
	}
	values, _ := body["values"].(map[string]any)
	qs, _ := values["questions"].([]any)
	if len(qs) == 0 {
		t.Fatal("GET /v1/quiz returned no values questions")
	}
	for _, raw := range qs {
		q, _ := raw.(map[string]any)
		if q["issue_code"] == "consumer.privacy_data" || q["issue_code"] == "animals.welfare" {
			t.Errorf("uncovered issue %v appeared in /v1/quiz", q["issue_code"])
		}
	}
}

func TestEntitySlugRoutes(t *testing.T) {
	h := newHarness(t)

	code, body, _ := h.get("/v1/entities/big-snacks-inc")
	if code != http.StatusOK {
		t.Fatalf("GET /v1/entities/big-snacks-inc = %d: %v", code, body)
	}
	ent, _ := body["entity"].(map[string]any)
	if ent["id"] != h.ids["Big Snacks Inc."].String() || ent["slug"] != "big-snacks-inc" {
		t.Fatalf("entity = %v, want Big Snacks Inc. with slug big-snacks-inc", ent)
	}

	// Subroutes accept slugs as well as UUIDs.
	for _, sub := range []string{"/lineage", "/subsidiaries", "/incidents", "/explorer", "/scores", "/political"} {
		c, b, _ := h.get("/v1/entities/big-snacks-inc" + sub)
		if c != http.StatusOK {
			t.Errorf("GET /v1/entities/big-snacks-inc%s = %d: %v", sub, c, b)
		}
	}

	// Search candidates carry slug.
	code, sbody, _ := h.get("/v1/search?q=crunchos")
	if code != http.StatusOK {
		t.Fatalf("search = %d: %v", code, sbody)
	}
	results, _ := sbody["results"].([]any)
	if len(results) == 0 {
		t.Fatalf("search returned no results")
	}
	first, _ := results[0].(map[string]any)
	if first["slug"] != "crunchos" {
		t.Errorf("search candidate slug = %v, want crunchos", first["slug"])
	}
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
