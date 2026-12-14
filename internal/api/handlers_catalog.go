package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
)

// handleIssues serves the issue taxonomy that feeds the quiz (GET /v1/issues).
func (s *Server) handleIssues(w http.ResponseWriter, r *http.Request) {
	issues, err := s.db.ListIssues(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	// The quiz needs to know which issues actually have live data right now, so each
	// issue carries its registered v1 sources and whether at least one of them has
	// succeeded. An issue with no active source returns coverage "none" everywhere,
	// and the report says so plainly (6.4).
	active, err := s.activeSources(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	issueSources := s.seeds.IssueSources()
	type issueDTO struct {
		db.Issue
		V1Sources []string `json:"v1_sources"`
		Covered   bool     `json:"covered_in_v1"`
	}
	out := make([]issueDTO, 0, len(issues))
	for _, i := range issues {
		srcs := issueSources[i.Code]
		if srcs == nil {
			srcs = []string{}
		}
		out = append(out, issueDTO{
			Issue: i, V1Sources: srcs, Covered: hasActiveSource(srcs, active),
		})
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{"issues": out})
}

func (s *Server) activeSources(ctx context.Context) (map[string]bool, error) {
	srcs, err := s.db.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	active := make(map[string]bool, len(srcs))
	for _, src := range srcs {
		if src.LastSuccessAt != nil {
			active[src.Name] = true
		}
	}
	return active, nil
}

func hasActiveSource(srcs []string, active map[string]bool) bool {
	for _, name := range srcs {
		if active[name] {
			return true
		}
	}
	return false
}

// handleCategories serves the consumer category tree (GET /v1/categories).
func (s *Server) handleCategories(w http.ResponseWriter, r *http.Request) {
	cats, err := s.db.ListCategories(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{"categories": cats})
}

// handleCategoryEntities browses one consumer category
// (GET /v1/categories/{code}/entities).
//
// The quiz used to browse a category by searching for its label, so "Retail"
// returned any company with "Retail" in its name - BT Retail, GS Retail and other
// SEC Exhibit 21 subsidiaries - rather than retailers. This reads the category
// tags the ingest actually recorded.
func (s *Server) handleCategoryEntities(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(chi.URLParam(r, "code"))
	if code == "" {
		badRequest(w, r, "code is required")
		return
	}
	limit, err := readLimit(r)
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}
	results, err := s.db.CategoryEntities(r.Context(), code, limit)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"category": code, "results": results})
}

// handleSearch is typeahead over brands, products and companies
// (GET /v1/search?q=&kind=). It returns ranked candidates with a confidence; the
// client confirms, because the system never guesses silently (5.6).
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		badRequest(w, r, "q is required")
		return
	}
	limit, err := readLimit(r)
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}

	var kind *string
	if k := r.URL.Query().Get("kind"); k != "" {
		switch db.Kind(k) {
		case db.KindCompany, db.KindBrand, db.KindProduct, db.KindFund,
			db.KindGovernment, db.KindPerson:
			kind = &k
		default:
			badRequest(w, r, "kind must be one of company, brand, product, fund, government, person")
			return
		}
	}

	norm := resolve.Normalize(q)
	if norm == "" {
		s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
			"query": q, "results": []db.Candidate{}})
		return
	}
	results, err := s.db.SearchEntities(r.Context(), norm, kind, limit)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"query": q, "normalized": norm, "results": results})
}

// handleProductByGTIN resolves a barcode (GET /v1/products/gtin/{gtin}).
func (s *Server) handleProductByGTIN(w http.ResponseWriter, r *http.Request) {
	gtin := strings.TrimSpace(chi.URLParam(r, "gtin"))
	if gtin == "" {
		badRequest(w, r, "gtin is required")
		return
	}
	p, err := s.db.ProductByGTIN(r.Context(), gtin)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	payload := map[string]any{"gtin": p.GTIN, "product_name": p.Name}
	if p.EntityID != nil {
		payload["entity"] = map[string]any{
			"id": *p.EntityID, "slug": p.EntitySlug, "name": p.EntityName, "kind": p.EntityKind,
		}
	}
	s.respond(w, r, http.StatusOK, nil, []string{"off"}, payload)
}

// handlePoliticsMap serves the public alignment map (GET /v1/politics/map).
//
// The per-report map at /v1/profiles/{id}/map only contains the handful of companies
// in one person's quiz. A reader following "see where it sits on the alignment map"
// from a company page wants the whole field, so this returns every company placed on
// both axes, independent of any profile.
func (s *Server) handlePoliticsMap(w http.ResponseWriter, r *http.Request) {
	companies, err := s.db.AllCompanyPoliticalPositions(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, []string{"fec", "rollcall"}, map[string]any{
		"companies": companies,
		"count":     len(companies),
	})
}

// handleMetaSources reports every source with its licence, freshness and row counts
// (GET /v1/meta/sources).
func (s *Server) handleMetaSources(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	srcs, err := s.db.ListSources(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	counts, err := s.db.SourceRowCounts(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	byName := map[string]db.SourceCounts{}
	for _, c := range counts {
		byName[c.Name] = c
	}

	type sourceDTO struct {
		Name          string          `json:"name"`
		License       string          `json:"license"`
		Attribution   string          `json:"attribution"`
		Homepage      string          `json:"homepage_url"`
		Schedule      string          `json:"schedule_cron"`
		MaxStaleness  string          `json:"max_staleness"`
		Phase         int16           `json:"phase"`
		Enabled       bool            `json:"enabled"`
		LastSuccessAt any             `json:"last_success_at"`
		Stale         bool            `json:"stale"`
		Counts        db.SourceCounts `json:"counts"`
	}
	out := make([]sourceDTO, 0, len(srcs))
	stale := 0
	for _, src := range srcs {
		// A source that is not enabled in this phase is not "stale": it was never
		// expected to run.
		isStale := src.Stale && src.Enabled
		if isStale {
			stale++
		}
		out = append(out, sourceDTO{
			Name: src.Name, License: src.LicenseID, Attribution: src.Attribution,
			Homepage: src.HomepageURL, Schedule: src.ScheduleCron,
			MaxStaleness: src.MaxStaleness.String(), Phase: src.Phase,
			Enabled: src.Enabled, LastSuccessAt: src.LastSuccessAt, Stale: isStale,
			Counts: byName[src.Name],
		})
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"sources": out, "stale_count": stale})
}

// handleMetaCoverage reports what the system actually knows
// (GET /v1/meta/coverage): entity and incident counts by issue and source, and the
// golden-set pass rate when one has been recorded.
func (s *Server) handleMetaCoverage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	entities, err := s.db.CountEntitiesByKind(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	edges, err := s.db.EdgeCountsBySource(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	closure, err := s.db.ClosureSize(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	byIssue, err := s.db.IncidentCountsByIssue(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	coverage, err := s.db.CoverageByIssue(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	goodParents, err := s.db.UltimateParentsWithGoodCoverage(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	parties, err := s.db.PartyStatusCounts(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	review, err := s.db.CountOpenReviewByKind(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	noEvidence, err := s.db.IncidentsWithoutEvidence(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	// The last recorded `ce eval` result, when there is one. It is a stored setting
	// rather than a live computation: the evaluation sets are hand-labelled and run
	// in CI and on rescore (8.1).
	var golden map[string]any
	if _, err := s.db.GetSetting(ctx, "eval_results", &golden); err != nil {
		s.log.Warn("could not read stored eval results", "err", err)
	}

	// Consumer coverage aggregates (spec v6 §1.3). Log and omit if the view is not
	// yet populated rather than failing the whole endpoint.
	consumerCov, err := s.db.ConsumerCoverageReport(ctx)
	if err != nil {
		s.log.Warn("could not compute consumer coverage", "err", err)
	}

	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"entities_by_kind":                    entities,
		"ownership_edges_by_source":           edges,
		"closure_pairs":                       closure,
		"incidents_by_issue":                  byIssue,
		"coverage_by_issue":                   coverage,
		"ultimate_parents_with_good_coverage": goodParents,
		"party_matches_by_status":             parties,
		"open_review_by_kind":                 review,
		"incidents_without_evidence":          noEvidence,
		"golden_sets":                         golden,
		"consumer":                            consumerCov,
	})
}
