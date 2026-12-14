package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/titles"
)

// explorerYears is the window the company page summarizes: this calendar year and
// the nine before it, so the issue charts always have ten bars.
const explorerYears = 10

// explorerSince is January 1 of the first year in the ten-year window.
func explorerSince(now time.Time) time.Time {
	return time.Date(now.Year()-explorerYears+1, 1, 1, 0, 0, 0, 0, time.UTC)
}

// plainTitle rewrites an incident's raw source title (spec v3: titles are rewritten by
// template, with the raw title kept for the expanded detail).
func plainTitle(in db.Incident) titles.Result {
	quote := ""
	if len(in.Evidence) > 0 {
		quote = in.Evidence[0].Quote
	}
	agency := ""
	if in.Agency != nil {
		agency = *in.Agency
	}
	return titles.Rewrite(titles.Input{
		Source: in.SourceName, Title: in.Title, Summary: in.Summary, Quote: quote, Agency: agency,
	})
}

// addPlainFields adds the explorer's display fields to an incident DTO. groupEntity
// is the company in the group the incident happened at, when known.
func addPlainFields(dto map[string]any, in db.Incident, groupEntity *uuid.UUID, groupSlug, groupName string) {
	pt := plainTitle(in)
	dto["plain_title"] = pt.Title
	dto["raw_title"] = in.Title
	dto["incident_type"] = pt.Type
	primary := ""
	if len(in.Issues) > 0 {
		primary = in.Issues[0]
	}
	who := ""
	if groupEntity != nil {
		who = groupEntity.String()
		if groupName != "" {
			ge := map[string]any{"id": *groupEntity, "name": groupName}
			if groupSlug != "" {
				ge["slug"] = groupSlug
			}
			dto["group_entity"] = ge
		}
	}
	// Rows from the same company, issue and incident type collapse together.
	dto["group_key"] = strings.Join([]string{who, primary, pt.Type}, "|")
}

// companyMember is one company row of "Companies in the group".
type companyMember struct {
	ID           uuid.UUID  `json:"id"`
	Slug         string     `json:"slug,omitempty"`
	Name         string     `json:"name"`
	Kind         string     `json:"kind"`
	IsSelf       bool       `json:"is_self"`
	Depth        int        `json:"depth"`
	ParentID     *uuid.UUID `json:"parent_id"`
	ParentName   *string    `json:"parent_name"`
	Description  *string    `json:"description"`
	IndustryCode *string    `json:"industry_code"`
	BrandCount   int        `json:"brand_count"`
	AcquiredOn   *time.Time `json:"acquired_on"`
	Incidents10y int        `json:"incidents_10y"`
}

// groupLayout is the page entity's group: every member, and for each member the
// company it rolls into (a brand rolls into its nearest company ancestor).
type groupLayout struct {
	self    db.Entity
	members []db.GroupMember
	byID    map[uuid.UUID]db.GroupMember
	owner   map[uuid.UUID]uuid.UUID // member or self -> the company row it counts under
}

func (s *Server) loadGroup(ctx context.Context, self db.Entity) (*groupLayout, error) {
	members, err := s.db.GroupMembers(ctx, self.ID)
	if err != nil {
		return nil, err
	}
	g := &groupLayout{self: self, members: members,
		byID: map[uuid.UUID]db.GroupMember{}, owner: map[uuid.UUID]uuid.UUID{self.ID: self.ID}}
	for _, m := range members {
		g.byID[m.ID] = m
	}
	for _, m := range members {
		cur := m
		for i := 0; cur.Kind == "brand" && cur.ParentID != nil && i < 64; i++ {
			if *cur.ParentID == self.ID {
				cur = db.GroupMember{ID: self.ID, Kind: string(self.Kind)}
				break
			}
			p, ok := g.byID[*cur.ParentID]
			if !ok {
				break
			}
			cur = p
		}
		if cur.Kind == "brand" {
			cur = db.GroupMember{ID: self.ID}
		}
		g.owner[m.ID] = cur.ID
	}
	return g, nil
}

// companySet is a company row and the brands that count under it.
func (g *groupLayout) companySet(company uuid.UUID) []uuid.UUID {
	out := []uuid.UUID{company}
	for id, owner := range g.owner {
		if owner == company && id != company {
			if m, ok := g.byID[id]; ok && m.Kind == "brand" {
				out = append(out, id)
			}
		}
	}
	return out
}

func (g *groupLayout) allIDs() []uuid.UUID {
	out := make([]uuid.UUID, 0, len(g.members)+1)
	out = append(out, g.self.ID)
	for _, m := range g.members {
		out = append(out, m.ID)
	}
	return out
}

// handleExplorer serves the company page's summary in one call
// (GET /v1/entities/{id}/explorer): the four summary tiles, the companies in the
// group with ten-year incident counts, and per-issue incidents by year.
func (s *Server) handleExplorer(w http.ResponseWriter, r *http.Request) {
	self, ok := s.resolveEntity(w, r)
	if !ok {
		return
	}
	id := self.ID
	ctx := r.Context()
	ultimate, err := s.db.UltimateParent(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	g, err := s.loadGroup(ctx, self)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	ids := g.allIDs()
	now := time.Now().UTC()
	since := explorerSince(now)

	// Per-issue, per-year counts over all years; the ten-year bars come from these.
	years := make([]int, explorerYears)
	for i := range years {
		years[i] = since.Year() + i
	}
	iyc, err := s.db.GroupIssueYearCounts(ctx, ids)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	type issueRow struct {
		Issue    string `json:"issue"`
		Years    []int  `json:"years"`
		Count10y int    `json:"count_10y"`
		CountAll int    `json:"count_all"`
	}
	byIssue := map[string]*issueRow{}
	for _, c := range iyc {
		row := byIssue[c.Issue]
		if row == nil {
			row = &issueRow{Issue: c.Issue, Years: make([]int, explorerYears)}
			byIssue[c.Issue] = row
		}
		row.CountAll += c.Count
		if k := c.Year - since.Year(); k >= 0 && k < explorerYears {
			row.Years[k] += c.Count
			row.Count10y += c.Count
		}
	}
	issues := make([]issueRow, 0, len(byIssue))
	for _, row := range byIssue {
		issues = append(issues, *row)
	}
	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Count10y != issues[j].Count10y {
			return issues[i].Count10y > issues[j].Count10y
		}
		if issues[i].CountAll != issues[j].CountAll {
			return issues[i].CountAll > issues[j].CountAll
		}
		return issues[i].Issue < issues[j].Issue
	})

	// Totals over distinct incidents.
	yearCounts10, err := s.db.GroupIncidentYearCounts(ctx, ids, db.GroupIncidentFilter{Since: &since})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	incidents10y := 0
	for _, y := range yearCounts10 {
		incidents10y += y.Count
	}
	allCounts, err := s.db.GroupIncidentYearCounts(ctx, ids, db.GroupIncidentFilter{})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	incidentsAll := 0
	for _, y := range allCounts {
		incidentsAll += y.Count
	}
	penalties, penalized, err := s.db.GroupPenaltyTotal(ctx, ids)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	// Companies in the group: the page entity and every non-brand descendant, each
	// carrying its own incidents and its brands' incidents from the last ten years.
	entCounts, err := s.db.GroupEntityIncidentCounts(ctx, ids, since)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	entIssueCounts, err := s.db.GroupEntityIssueCounts(ctx, ids, since)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	companyIDs := []uuid.UUID{self.ID}
	for _, m := range g.members {
		if m.Kind != "brand" {
			companyIDs = append(companyIDs, m.ID)
		}
	}
	brandCounts, err := s.db.BrandCounts(ctx, companyIDs)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	rolled := map[uuid.UUID]int{}
	for eid, n := range entCounts {
		rolled[g.owner[eid]] += n
	}
	nameOf := func(id uuid.UUID) string {
		if id == self.ID {
			return self.Name
		}
		return g.byID[id].Name
	}
	slugOf := func(id uuid.UUID) string {
		if id == self.ID {
			return self.Slug
		}
		return g.byID[id].Slug
	}
	companies := make([]companyMember, 0, len(companyIDs))
	companies = append(companies, companyMember{
		ID: self.ID, Slug: self.Slug, Name: self.Name, Kind: string(self.Kind), IsSelf: true,
		Description: self.Description, IndustryCode: self.IndustryCode,
		BrandCount: brandCounts[self.ID], Incidents10y: rolled[self.ID],
	})
	subsidiaryCount := 0
	for _, m := range g.members {
		if m.Kind == "brand" {
			continue
		}
		subsidiaryCount++
		c := companyMember{
			ID: m.ID, Slug: m.Slug, Name: m.Name, Kind: m.Kind, Depth: m.Depth, ParentID: m.ParentID,
			Description: m.Description, IndustryCode: m.IndustryCode,
			BrandCount: brandCounts[m.ID], AcquiredOn: m.AcquiredOn, Incidents10y: rolled[m.ID],
		}
		if m.ParentID != nil {
			if n := nameOf(*m.ParentID); n != "" {
				c.ParentName = &n
			}
		}
		companies = append(companies, c)
	}
	sort.SliceStable(companies, func(i, j int) bool {
		if companies[i].Incidents10y != companies[j].Incidents10y {
			return companies[i].Incidents10y > companies[j].Incidents10y
		}
		if companies[i].IsSelf != companies[j].IsSelf {
			return companies[i].IsSelf
		}
		return strings.ToLower(companies[i].Name) < strings.ToLower(companies[j].Name)
	})

	// Most common issue in the last ten years, and the company most of it comes from.
	var mostCommon map[string]any
	if len(issues) > 0 && issues[0].Count10y > 0 {
		top := issues[0]
		perCompany := map[uuid.UUID]int{}
		for k, n := range entIssueCounts {
			if k.IssueCode == top.Issue {
				perCompany[g.owner[k.EntityID]] += n
			}
		}
		var best uuid.UUID
		bestN := 0
		for cid, n := range perCompany {
			if n > bestN || (n == bestN && cid.String() < best.String()) {
				best, bestN = cid, n
			}
		}
		mostCommon = map[string]any{"issue": top.Issue, "count": top.Count10y}
		if bestN > 0 {
			mostCommon["top_company"] = map[string]any{
				"id": best, "slug": slugOf(best), "name": nameOf(best), "count": bestN,
				"share": float64(bestN) / float64(top.Count10y),
			}
		}
	}

	// Most recent incident anywhere in the group.
	var mostRecent map[string]any
	recent, err := s.db.GroupIncidents(ctx, ids, db.GroupIncidentFilter{Limit: 1})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if len(recent) > 0 {
		in := recent[0]
		pt := plainTitle(in.Incident)
		mostRecent = map[string]any{
			"id": in.ID, "announced_on": in.AnnouncedOn.Format("2006-01-02"),
			"title": pt.Title, "raw_title": in.Title, "issues": orEmpty(in.Issues),
			"company": map[string]any{"id": in.GroupEntityID, "slug": in.GroupEntitySlug, "name": in.GroupEntityName},
		}
	}

	updated, err := s.db.LatestSourceRun(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	s.respond(w, r, http.StatusOK, updated, nil, map[string]any{
		"entity_id":          id,
		"ultimate_parent_id": ultimate,
		"since":              since.Format("2006-01-02"),
		"years":              years,
		"stats": map[string]any{
			"incidents_10y":       incidents10y,
			"incidents_all":       incidentsAll,
			"penalties_usd":       penalties,
			"penalized_incidents": penalized,
			"most_common":         mostCommon,
			"most_recent":         mostRecent,
		},
		"companies":        companies,
		"company_count":    len(companies),
		"subsidiary_count": subsidiaryCount,
		"brand_count":      brandCounts[self.ID],
		"issues":           issues,
		"data_updated":     updated,
	})
}

// explorerIncidents is the explorer path of GET /v1/entities/{id}/incidents: offset
// pages in newest or penalty order, optionally limited to one company in the group
// (with its brands) or one announcement year, plus the totals and per-year counts
// across all matching years.
func (s *Server) explorerIncidents(w http.ResponseWriter, r *http.Request, id uuid.UUID, scope string,
	limit int, filter db.IncidentFilter, window, sortBy, company string, year *int) {
	ctx := r.Context()
	self, err := s.db.GetEntity(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if sortBy == "" {
		sortBy = "newest"
	}
	if window == "" {
		window = "all"
	}

	var set []uuid.UUID
	weights := map[uuid.UUID]float64{id: 1}
	var g *groupLayout
	if scope == "own" {
		set = []uuid.UUID{id}
	} else {
		g, err = s.loadGroup(ctx, self)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		set = g.allIDs()
		for _, m := range g.members {
			weights[m.ID] = s.scoring.Rollup.Controlled
		}
	}
	base := set
	if company != "" {
		cid, err := uuid.Parse(company)
		if err != nil {
			badRequest(w, r, "company must be a UUID")
			return
		}
		inGroup := cid == id
		if g != nil {
			_, inGroup = g.owner[cid]
		}
		if !inGroup {
			badRequest(w, r, "company must be this entity or one of the companies it controls")
			return
		}
		if g != nil {
			set = g.companySet(cid)
		} else {
			set = []uuid.UUID{cid}
		}
	}

	f := db.GroupIncidentFilter{Issues: filter.Issues, Status: filter.Status, Since: filter.Since,
		Year: year, Sort: sortBy, Limit: limit + 1}
	if window == "10y" {
		since := explorerSince(time.Now().UTC())
		if f.Since == nil || f.Since.Before(since) {
			f.Since = &since
		}
	}
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		var c struct {
			O int `json:"o"`
		}
		if err := decodeCursor(cursor, &c); err != nil || c.O < 0 {
			badRequest(w, r, "cursor is not valid for this listing")
			return
		}
		f.Offset = c.O
	}

	rows, err := s.db.GroupIncidents(ctx, set, f)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var next *string
	if len(rows) > limit {
		rows = rows[:limit]
		cursor, err := encodeCursor(map[string]any{"o": f.Offset + limit})
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		next = &cursor
	}

	// Year counts and totals stay across all matching years (ignoring f.Year) so
	// accordion headers remain visible while paging inside one year.
	yearCounts, err := s.db.GroupIncidentYearCounts(ctx, set, f)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	total := 0
	for _, y := range yearCounts {
		total += y.Count
	}
	// The unfiltered total for the same window: the M in "N of M shown".
	allCounts, err := s.db.GroupIncidentYearCounts(ctx, base, db.GroupIncidentFilter{Since: f.Since})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	totalAll := 0
	for _, y := range allCounts {
		totalAll += y.Count
	}

	incIDs := make([]uuid.UUID, 0, len(rows))
	for _, in := range rows {
		incIDs = append(incIDs, in.ID)
	}
	corrs, err := s.db.CorrectionsForTargets(ctx, "incident", incIDs)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	asOf := time.Now()
	used := map[string]bool{}
	out := make([]map[string]any, 0, len(rows))
	for _, in := range rows {
		used[in.SourceName] = true
		dto := s.incidentDTO(in.Incident, weights, asOf)
		s.applyIncidentCorrections(dto, in.Incident, weights, asOf, corrs[in.ID])
		who := in.GroupEntityID
		addPlainFields(dto, in.Incident, &who, in.GroupEntitySlug, in.GroupEntityName)
		out = append(out, dto)
	}

	payload := map[string]any{
		"entity_id": id, "scope": scope, "window": window, "sort": sortBy,
		"incidents": out, "next_cursor": next,
		"total": total, "total_all": totalAll, "year_counts": yearCounts,
	}
	if f.Since != nil {
		payload["since"] = f.Since.Format("2006-01-02")
	}
	if company != "" {
		payload["company"] = company
	}
	if year != nil {
		payload["year"] = *year
	}
	s.respond(w, r, http.StatusOK, nil, keys(used), payload)
}
