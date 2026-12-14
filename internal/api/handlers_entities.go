package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
)

var slugRe = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func validSlug(s string) bool {
	return len(s) > 0 && len(s) <= 120 && slugRe.MatchString(s)
}

// resolveEntity reads the {id} path parameter (either a UUID or a URL slug) and loads
// the entity in one round trip.
func (s *Server) resolveEntity(w http.ResponseWriter, r *http.Request) (db.Entity, bool) {
	raw := chi.URLParam(r, "id")
	if id, err := uuid.Parse(raw); err == nil {
		e, err := s.db.GetEntity(r.Context(), id)
		if err != nil {
			s.serverError(w, r, err)
			return db.Entity{}, false
		}
		return e, true
	}
	if !validSlug(raw) {
		badRequest(w, r, "id must be a UUID or slug")
		return db.Entity{}, false
	}
	e, err := s.db.GetEntityBySlug(r.Context(), raw)
	if err != nil {
		s.serverError(w, r, err)
		return db.Entity{}, false
	}
	return e, true
}

// resolveEntityID reads the {id} path parameter (either a UUID or a URL slug) and
// returns the entity's UUID.
func (s *Server) resolveEntityID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	raw := chi.URLParam(r, "id")
	if id, err := uuid.Parse(raw); err == nil {
		return id, true
	}
	if !validSlug(raw) {
		badRequest(w, r, "id must be a UUID or slug")
		return uuid.Nil, false
	}
	id, err := s.db.EntityIDBySlug(r.Context(), raw)
	if err != nil {
		s.serverError(w, r, err)
		return uuid.Nil, false
	}
	return id, true
}

// handleEntity serves the entity card (GET /v1/entities/{id}): identifiers, size,
// country, categories and positive signals.
func (s *Server) handleEntity(w http.ResponseWriter, r *http.Request) {
	entity, ok := s.resolveEntity(w, r)
	if !ok {
		return
	}
	id := entity.ID
	ctx := r.Context()

	identifiers, err := s.db.IdentifiersForEntity(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	categories, err := s.db.CategoriesForEntity(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	ratings, err := s.db.RatingsForEntities(ctx, []uuid.UUID{id})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	ultimate, err := s.db.UltimateParent(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	corrs, err := s.db.CorrectionsForTargets(ctx, "entity", []uuid.UUID{id})
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	dto := entityDTO(entity)
	applyEntityCorrections(dto, corrs[id])

	payload := map[string]any{
		"entity":      dto,
		"identifiers": identifiers,
		"categories":  categories,
		// Positive signals are returned in their own block and are never netted
		// against harms (6.6).
		"positive_signals":   orEmptyRatings(ratings[id]),
		"ultimate_parent_id": ultimate,
	}
	s.respond(w, r, http.StatusOK, &entity.UpdatedAt, sourcesForEntity(identifiers), payload)
}

// entityDTO is the public shape of an entity.
func entityDTO(e db.Entity) map[string]any {
	return map[string]any{
		"id": e.ID, "slug": e.Slug, "kind": e.Kind, "name": e.Name,
		"wikidata_qid": e.WikidataQID, "country": e.Country, "website": e.Website,
		"description": e.Description, "revenue_usd": e.RevenueUSD,
		"revenue_year": e.RevenueYear, "employees": e.Employees,
		"employees_year": e.EmployeesYear, "is_public": e.IsPublic,
		"dissolved_on": e.DissolvedOn, "industry_code": e.IndustryCode,
	}
}

// sourcesForEntity names the sources behind an entity card, for the attribution list.
func sourcesForEntity(identifiers map[string][]string) []string {
	out := []string{"wikidata"}
	if _, ok := identifiers[db.SchemeCIK]; ok {
		out = append(out, "sec")
	}
	if _, ok := identifiers[db.SchemeLEI]; ok {
		out = append(out, "gleif")
	}
	if _, ok := identifiers[db.SchemeOFFOwner]; ok {
		out = append(out, "off")
	}
	return out
}

// handleLineage serves the chain up to the ultimate parent
// (GET /v1/entities/{id}/lineage), with minority owners listed separately and a
// conflict flag per rung (5.2).
func (s *Server) handleLineage(w http.ResponseWriter, r *http.Request) {
	entity, ok := s.resolveEntity(w, r)
	if !ok {
		return
	}
	id := entity.ID
	ctx := r.Context()

	chain, err := s.db.Lineage(ctx, id, s.scoring.Rollup.MaxDepth)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	minority, err := s.db.MinorityOwners(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	ultimate, err := s.db.UltimateParent(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	used := map[string]bool{}
	for _, step := range chain {
		for _, src := range step.Sources {
			used[src] = true
		}
	}
	s.respond(w, r, http.StatusOK, nil, keys(used), map[string]any{
		"entity_id":          id,
		"lineage":            chain,
		"minority_owners":    minority,
		"ultimate_parent_id": ultimate,
		"has_conflict":       anyConflict(chain),
	})
}

func anyConflict(chain []db.LineageStep) bool {
	for _, s := range chain {
		if s.Conflict {
			return true
		}
	}
	return false
}

// handleSubsidiaries pages the descendants of an entity
// (GET /v1/entities/{id}/subsidiaries?depth=).
func (s *Server) handleSubsidiaries(w http.ResponseWriter, r *http.Request) {
	id, ok := s.resolveEntityID(w, r)
	if !ok {
		return
	}
	limit, err := readLimit(r)
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}
	depth := s.scoring.Rollup.MaxDepth
	if raw := r.URL.Query().Get("depth"); raw != "" {
		d, err := strconv.Atoi(raw)
		if err != nil || d < 1 {
			badRequest(w, r, "depth must be a positive integer")
			return
		}
		if d < depth {
			depth = d
		}
	}

	var after *uuid.UUID
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		var c struct {
			After uuid.UUID `json:"a"`
		}
		if err := decodeCursor(cursor, &c); err != nil {
			badRequest(w, r, err.Error())
			return
		}
		after = &c.After
	}

	// One extra row tells us whether another page exists without a second query.
	rows, err := s.db.Subsidiaries(r.Context(), id, depth, after, limit+1)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var next *string
	if len(rows) > limit {
		rows = rows[:limit]
		cursor, err := encodeCursor(map[string]any{"a": rows[len(rows)-1].ID})
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		next = &cursor
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"entity_id": id, "depth": depth,
		"subsidiaries": rows, "next_cursor": next,
	})
}

// parseYearParam validates the optional ?year= query parameter (integer 1-9999).
func parseYearParam(raw string) (*int, error) {
	if raw == "" {
		return nil, nil
	}
	if strings.HasPrefix(raw, "+") {
		return nil, errors.New("year must be an integer between 1 and 9999")
	}
	y, err := strconv.Atoi(raw)
	if err != nil || y < 1 || y > 9999 {
		return nil, errors.New("year must be an integer between 1 and 9999")
	}
	return &y, nil
}

// handleIncidents serves incidents with evidence, parties and the points breakdown
// (GET /v1/entities/{id}/incidents?issue=&status=&since=&scope=own|group&window=&sort=&company=&year=).
func (s *Server) handleIncidents(w http.ResponseWriter, r *http.Request) {
	id, ok := s.resolveEntityID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()

	limit, err := readLimit(r)
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}

	scope := q.Get("scope")
	if scope == "" {
		scope = "group"
	}
	if scope != "own" && scope != "group" {
		badRequest(w, r, "scope must be own or group")
		return
	}

	filter := db.IncidentFilter{Limit: limit + 1}
	if issues := q["issue"]; len(issues) > 0 {
		filter.Issues = issues
	} else if issue := q.Get("issue"); issue != "" {
		filter.Issues = strings.Split(issue, ",")
	}
	if st := q.Get("status"); st != "" {
		if !validStatus(st) {
			badRequest(w, r, "status must be one of allegation, charged, settled, "+
				"adjudicated, admitted, dismissed, overturned")
			return
		}
		filter.Status = &st
	}
	if since := q.Get("since"); since != "" {
		t, err := time.Parse("2006-01-02", since)
		if err != nil {
			badRequest(w, r, "since must be a date, YYYY-MM-DD")
			return
		}
		filter.Since = &t
	}
	// The company explorer's parameters (spec v3): a ten-year window, a penalty sort,
	// a filter to one company in the group, or a single calendar year. Any of them
	// switches to the explorer path, which pages by offset and reports totals; without
	// them the response is unchanged.
	window, sortBy, company := q.Get("window"), q.Get("sort"), q.Get("company")
	if company == "" {
		company = q.Get("entity_id")
	}
	if window != "" && window != "10y" && window != "all" {
		badRequest(w, r, "window must be 10y or all")
		return
	}
	if sortBy != "" && sortBy != "newest" && sortBy != "penalty" {
		badRequest(w, r, "sort must be newest or penalty")
		return
	}
	year, err := parseYearParam(q.Get("year"))
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}
	if window != "" || sortBy != "" || company != "" || year != nil {
		s.explorerIncidents(w, r, id, scope, limit, filter, window, sortBy, company, year)
		return
	}

	if cursor := q.Get("cursor"); cursor != "" {
		var c db.IncidentCursor
		if err := decodeCursor(cursor, &c); err != nil {
			badRequest(w, r, err.Error())
			return
		}
		filter.Cursor = &c
	}

	entityIDs, weights, err := s.scopeEntities(ctx, id, scope)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	incidents, err := s.db.IncidentsForEntities(ctx, entityIDs, filter)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var next *string
	if len(incidents) > limit {
		incidents = incidents[:limit]
		last := incidents[len(incidents)-1]
		cursor, err := encodeCursor(db.IncidentCursor{AnnouncedOn: last.AnnouncedOn, ID: last.ID})
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		next = &cursor
	}

	asOf := time.Now()
	incIDs := make([]uuid.UUID, 0, len(incidents))
	for _, in := range incidents {
		incIDs = append(incIDs, in.ID)
	}
	corrs, err := s.db.CorrectionsForTargets(ctx, "incident", incIDs)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	used := map[string]bool{}
	out := make([]map[string]any, 0, len(incidents))
	for _, in := range incidents {
		used[in.SourceName] = true
		dto := s.incidentDTO(in, weights, asOf)
		s.applyIncidentCorrections(dto, in, weights, asOf, corrs[in.ID])
		var who *uuid.UUID
		for _, p := range in.Parties {
			if p.EntityID != nil {
				if _, ok := weights[*p.EntityID]; ok {
					who = p.EntityID
					break
				}
			}
		}
		addPlainFields(dto, in, who, "", "")
		out = append(out, dto)
	}

	s.respond(w, r, http.StatusOK, nil, keys(used), map[string]any{
		"entity_id": id, "scope": scope,
		"incidents": out, "next_cursor": next,
	})
}

// incidentDTO renders an incident with the points it contributes, broken into the
// factors that produced them, so any number the API returns can be traced back to
// its rubric rule, its legal status and its age (6.3).
func (s *Server) incidentDTO(in db.Incident, weights map[uuid.UUID]float64, asOf time.Time) map[string]any {
	statusMult := s.scoring.StatusMultiplier(in.Status)
	recency := s.scoring.Recency(in.AnnouncedOn, asOf)
	base := s.scoring.SeverityPoints[in.Severity]
	sourceFactor := 1.0
	sourceVerified := true
	if in.SourceVerified != nil {
		sourceVerified = *in.SourceVerified
	}
	if in.Via != nil && *in.Via == "wikipedia" && !sourceVerified {
		sourceFactor = 0.5
	}
	points := base * statusMult * recency * sourceFactor

	// The roll-up weight depends on which entity in the chain was named.
	weight := 1.0
	for _, p := range in.Parties {
		if p.EntityID == nil {
			continue
		}
		if w, ok := weights[*p.EntityID]; ok {
			if w < weight {
				weight = w
			}
		}
		if p.Role == db.RoleFranchisee && s.scoring.Rollup.Franchise < weight {
			weight = s.scoring.Rollup.Franchise
		}
	}

	dto := map[string]any{
		"id": in.ID, "title": in.Title, "summary": in.Summary,
		"status": in.Status, "severity": in.Severity,
		"severity_basis": in.SeverityBasis,
		"occurred_from":  in.OccurredFrom, "occurred_to": in.OccurredTo,
		"announced_on": in.AnnouncedOn,
		"penalty_usd":  in.PenaltyUSD, "affected_count": in.AffectedCount,
		"agency": in.Agency, "jurisdiction": in.Jurisdiction, "country": in.Country,
		"extraction": in.Extraction, "confidence": in.Confidence,
		"source_verified": sourceVerified,
		"source":          in.SourceName,
		"issues":          orEmpty(in.Issues),
		"parties":         in.Parties,
		"evidence":        in.Evidence,
		"points": map[string]any{
			"total":             round(points * weight),
			"severity_points":   base,
			"status_multiplier": statusMult,
			"recency_factor":    round(recency),
			"rollup_weight":     weight,
		},
	}
	if in.Via != nil && *in.Via != "" {
		dto["via"] = *in.Via
	}
	return dto
}

// scopeEntities turns a scope into the entity set to search, plus the roll-up weight
// each one carries for this ancestor.
func (s *Server) scopeEntities(ctx context.Context, id uuid.UUID, scope string) ([]uuid.UUID, map[uuid.UUID]float64, error) {
	weights := map[uuid.UUID]float64{id: 1}
	if scope == "own" {
		return []uuid.UUID{id}, weights, nil
	}
	descendants, err := s.db.DescendantsOf(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]uuid.UUID, 0, len(descendants)+1)
	ids = append(ids, id)
	for _, d := range descendants {
		ids = append(ids, d.ID)
		// A pre-acquisition incident is discounted; the per-incident date decides,
		// so the weight here is the best case for the descendant.
		weights[d.ID] = s.scoring.Rollup.Controlled
	}
	return ids, weights, nil
}

// handleScores serves per-issue scores and, with ?profile=, the personal score
// (GET /v1/entities/{id}/scores?profile=).
func (s *Server) handleScores(w http.ResponseWriter, r *http.Request) {
	entity, ok := s.resolveEntity(w, r)
	if !ok {
		return
	}
	id := entity.ID
	ctx := r.Context()

	ultimate, err := s.db.UltimateParent(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	// A brand or product shows its own incidents and the group score of its
	// ultimate controlling parent, because that is where the money goes (6.5).
	ids := []uuid.UUID{id}
	if ultimate != id {
		ids = append(ids, ultimate)
	}
	scores, err := s.db.ScoresForEntities(ctx, ids)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	asOf, err := s.db.NewestComputedAt(ctx, ids)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	payload := map[string]any{
		"entity_id":          id,
		"ultimate_parent_id": ultimate,
		"own_scores":         orEmptyScores(scores[id]),
		"group_scores":       orEmptyScores(scores[ultimate]),
	}

	if profileID := r.URL.Query().Get("profile"); profileID != "" {
		pid, err := uuid.Parse(profileID)
		if err != nil {
			badRequest(w, r, "profile must be a UUID")
			return
		}
		profile, err := s.db.GetProfile(ctx, pid)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		personal := s.scoring.PersonalScore(profile.IssueWeights, scores[ultimate])
		payload["personal"] = personal
	}

	s.respond(w, r, http.StatusOK, asOf, nil, payload)
}

// handlePolitical serves PAC flows by party and lobbying spend by issue
// (GET /v1/entities/{id}/political). It reports amounts; it never scores a direction
// unless a profile states one (6.7).
func (s *Server) handlePolitical(w http.ResponseWriter, r *http.Request) {
	id, ok := s.resolveEntityID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	var cycle *int
	if raw := r.URL.Query().Get("cycle"); raw != "" {
		c, err := strconv.Atoi(raw)
		if err != nil {
			badRequest(w, r, "cycle must be a year")
			return
		}
		cycle = &c
	}

	ultimate, err := s.db.UltimateParent(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	ids := []uuid.UUID{id}
	if ultimate != id {
		ids = append(ids, ultimate)
	}

	flows, err := s.db.PoliticalForEntities(ctx, ids, cycle)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	var prefs *db.PoliticalPrefs
	if profileID := r.URL.Query().Get("profile"); profileID != "" {
		pid, err := uuid.Parse(profileID)
		if err != nil {
			badRequest(w, r, "profile must be a UUID")
			return
		}
		profile, err := s.db.GetProfile(ctx, pid)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		prefs = profile.PoliticalPrefs
	}

	summary := score.SummarizePolitical(flows, prefs)
	s.respond(w, r, http.StatusOK, nil, []string{"fec", "lda"}, map[string]any{
		"entity_id": id, "ultimate_parent_id": ultimate,
		"flows": flows, "summary": summary,
	})
}

func validStatus(s string) bool {
	switch s {
	case db.StatusAllegation, db.StatusCharged, db.StatusSettled,
		db.StatusAdjudicated, db.StatusAdmitted, db.StatusDismissed, db.StatusOverturned:
		return true
	}
	return false
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		if k != "" {
			out = append(out, k)
		}
	}
	return out
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func orEmptyScores(s []db.IssueScore) []db.IssueScore {
	if s == nil {
		return []db.IssueScore{}
	}
	return s
}

func orEmptyRatings(s []db.Rating) []db.Rating {
	if s == nil {
		return []db.Rating{}
	}
	return s
}

func round(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}
