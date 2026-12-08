package api

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/narrative"
	"github.com/ostenloo/corpoethics/internal/score"
)

// topIncidentsPerItem is how many incidents the report carries per product. The
// report layer needs the worst few to write about, not the whole history, which the
// incidents endpoint serves on demand.
const topIncidentsPerItem = 5

// handleReport serves everything the report UI or the report-writing model needs,
// with no extra calls (GET /v1/profiles/{id}/report, spec 7).
//
// Scores are precomputed, so this endpoint only joins and assembles.
func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	id, ok := profileID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	profile, err := s.db.GetProfile(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	_ = s.db.TouchProfileLastViewed(ctx, id)

	report, asOf, used, err := s.buildReport(ctx, profile)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, asOf, used, report)
}

// buildReport assembles the report payload.
//
// A profile commonly names several products that sit under the same parent, so every
// per-entity step is batched or memoized. Doing it per item costs one round trip each
// and is what puts the endpoint over its 500 ms budget (spec 7).
func (s *Server) buildReport(ctx context.Context, profile db.Profile) (map[string]any, *time.Time, []string, error) {
	used := map[string]bool{}

	// Resolve every item to the entity it names and the top of its chain, in two
	// batched queries rather than two per item.
	type resolvedItem struct {
		item     db.ProfileItem
		entity   db.Entity
		ultimate uuid.UUID
	}

	named := make([]uuid.UUID, 0, len(profile.Items))
	for _, it := range profile.Items {
		if it.EntityID != nil {
			named = append(named, *it.EntityID)
		}
	}
	entities, err := s.db.GetEntities(ctx, named)
	if err != nil {
		return nil, nil, nil, err
	}
	tops, err := s.db.UltimateParentsOfMany(ctx, named)
	if err != nil {
		return nil, nil, nil, err
	}

	var items []resolvedItem
	var allIDs []uuid.UUID
	for _, it := range profile.Items {
		if it.EntityID == nil {
			items = append(items, resolvedItem{item: it})
			continue
		}
		entity, ok := entities[*it.EntityID]
		if !ok {
			items = append(items, resolvedItem{item: it})
			continue
		}
		ultimate, ok := tops[entity.ID]
		if !ok {
			ultimate = entity.ID
		}
		items = append(items, resolvedItem{item: it, entity: entity, ultimate: ultimate})
		allIDs = append(allIDs, entity.ID, ultimate)
	}

	scores, err := s.db.ScoresForEntities(ctx, allIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	ratings, err := s.db.RatingsForEntities(ctx, allIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	asOf, err := s.db.NewestComputedAt(ctx, allIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	active, err := s.activeSources(ctx)
	if err != nil {
		return nil, nil, nil, err
	}

	// Memos for work that repeats whenever two items share an entity or a parent.
	memo := newReportMemo()

	// The summary is built from exactly these facts, gathered as the payload is
	// assembled, so the text can never state a number the response does not carry.
	issues, err := s.db.ListIssues(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	facts := newReportFacts(profile.IssueWeights, issues)

	type swapCandidate struct {
		product     string
		alternative string
		usageWeight float64
		itemScore   float64
		altScore    float64
	}
	var swapCandidates []swapCandidate

	var itemsOut []map[string]any
	var weightedSum, weightTotal, uncoveredWeighted float64
	dealbreakerHits := 0
	overallByIssue := map[string]*issueRollup{}

	for _, ri := range items {
		if ri.item.EntityID == nil {
			// An item the system could not resolve is reported as such rather than
			// scored against a guess.
			itemsOut = append(itemsOut, map[string]any{
				"raw_input":  ri.item.RawInput,
				"entity":     nil,
				"unresolved": true,
			})
			continue
		}

		groupScores := scores[ri.ultimate]
		personal := s.scoring.PersonalScore(profile.IssueWeights, groupScores)

		lineage, err := memo.lineage(ri.entity.ID, func() ([]db.LineageStep, error) {
			return s.db.Lineage(ctx, ri.entity.ID, s.scoring.Rollup.MaxDepth)
		})
		if err != nil {
			return nil, nil, nil, err
		}
		for _, step := range lineage {
			for _, src := range step.Sources {
				used[src] = true
			}
		}

		scope, err := memo.scope(ri.ultimate, func() (reportScope, error) {
			ids, weights, err := s.scopeEntities(ctx, ri.ultimate, "group")
			return reportScope{ids: ids, weights: weights}, err
		})
		if err != nil {
			return nil, nil, nil, err
		}
		scopeIDs, weights := scope.ids, scope.weights
		incidents, err := memo.incidents(ri.ultimate, func() ([]db.Incident, error) {
			return s.db.IncidentsForEntities(ctx, scopeIDs, db.IncidentFilter{Limit: 200})
		})
		if err != nil {
			return nil, nil, nil, err
		}
		hits := s.scoring.DealbreakerHits(profile.Dealbreakers, incidents)
		if len(hits) > 0 {
			dealbreakerHits++
		}

		now := time.Now()
		top := s.topIncidents(ctx, incidents, profile.IssueWeights, weights, now)
		for _, in := range incidents {
			used[in.SourceName] = true
		}

		flows, err := memo.political(ri.ultimate, func() ([]db.PoliticalFlow, error) {
			return s.db.PoliticalForEntities(ctx, []uuid.UUID{ri.ultimate}, nil)
		})
		if err != nil {
			return nil, nil, nil, err
		}
		if len(flows) > 0 {
			used["fec"] = true
		}
		political := score.SummarizePolitical(flows, profile.PoliticalPrefs)

		alternatives, err := memo.alternatives(ri.entity.ID, func() ([]map[string]any, error) {
			return s.alternativesFor(ctx, profile, ri.entity, ri.ultimate, groupScores, personal, active)
		})
		if err != nil {
			return nil, nil, nil, err
		}

		usageWeight := s.scoring.UsageWeight(ri.item.Usage)

		parentName := ri.entity.Name
		if top, ok := entities[ri.ultimate]; ok {
			parentName = top.Name
		} else if len(lineage) > 0 {
			parentName = lineage[len(lineage)-1].Name
		}
		byIssueFacts := make([]score2Issue, 0, len(personal.ByIssue))
		for _, wi := range personal.ByIssue {
			byIssueFacts = append(byIssueFacts, score2Issue{
				Issue: wi.Issue, Score: wi.Score, Weight: wi.Weight, Coverage: wi.Coverage,
			})
		}
		facts.addItem(usageWeight, ri.ultimate, parentName, byIssueFacts, incidents, hits, now)

		// Record candidate swaps so we can compute exact overall-score gains once
		// total usage weight is known (spec v2 §D.4).
		if personal.Score != nil {
			for _, alt := range alternatives {
				altScore, ok := alt["personal_score"].(float64)
				if !ok || altScore <= *personal.Score {
					continue
				}
				name, _ := alt["entity"].(map[string]any)["name"].(string)
				if name == "" {
					continue
				}
				swapCandidates = append(swapCandidates, swapCandidate{
					product:     ri.entity.Name,
					alternative: name,
					usageWeight: usageWeight,
					itemScore:   *personal.Score,
					altScore:    altScore,
				})
			}
		}

		if political.ToOpposedShare != nil && facts.politics == nil &&
			profile.PoliticalPrefs != nil && len(profile.PoliticalPrefs.OpposeParties) > 0 {
			facts.politics = &narrative.Politics{
				Cycle:        political.Cycle,
				OpposedShare: *political.ToOpposedShare,
				Party:        partyLabel(profile.PoliticalPrefs.OpposeParties),
			}
		}

		if personal.Score != nil {
			weightedSum += usageWeight * *personal.Score
			weightTotal += usageWeight
		}
		uncoveredWeighted += usageWeight * personal.UncoveredWeightShare

		for _, wi := range personal.ByIssue {
			ru := overallByIssue[wi.Issue]
			if ru == nil {
				ru = &issueRollup{Issue: wi.Issue, Weight: wi.Weight}
				overallByIssue[wi.Issue] = ru
			}
			if wi.Score != nil && wi.Coverage != db.CoverageNone {
				ru.sum += usageWeight * *wi.Score
				ru.weight += usageWeight
			} else {
				ru.uncovered++
			}
		}

		itemsOut = append(itemsOut, map[string]any{
			"raw_input":              ri.item.RawInput,
			"usage":                  ri.item.Usage,
			"entity":                 entityCard(ri.entity),
			"lineage":                lineage,
			"group_scores":           orEmptyScores(groupScores),
			"own_scores":             orEmptyScores(scores[ri.entity.ID]),
			"personal_score":         personal.Score,
			"uncovered_weight_share": personal.UncoveredWeightShare,
			"by_issue":               personal.ByIssue,
			"dealbreaker":            len(hits) > 0,
			"dealbreaker_issues":     orEmpty(hits),
			"top_incidents":          top,
			"political":              political,
			"positive_signals":       orEmptyRatings(ratings[ri.ultimate]),
			"alternatives":           alternatives,
		})
	}

	// The entities map is needed for parent names, so it is loaded alongside scores.
	overall := map[string]any{
		"usage_weighted":   true,
		"dealbreaker_hits": dealbreakerHits,
		"by_issue":         rollupSlice(overallByIssue),
		// New in v2 (§D.4), computed here from the precomputed scores.
		"parent_concentration": facts.Concentration(),
	}
	var overallScore *float64
	coveredShare := 0.0
	if weightTotal > 0 {
		v := round(weightedSum / weightTotal)
		overallScore = &v
		uncovered := round(uncoveredWeighted / weightTotal)
		overall["personal_score"] = v
		overall["uncovered_weight_share"] = uncovered
		coveredShare = 1 - uncovered
	} else {
		// Nothing resolved or nothing covered: the report says so rather than
		// reporting a clean score (6.4).
		overall["personal_score"] = nil
		overall["uncovered_weight_share"] = 1.0
	}

	// Compute the top 3 swaps by overall-score gain from replacing one product and
	// recomputing the usage-weighted overall score (spec v2 §D.4).
	type rankedSwap struct {
		product     string
		alternative string
		gain        float64
	}
	var rankedSwaps []rankedSwap
	if weightTotal > 0 {
		for _, sc := range swapCandidates {
			gain := (sc.usageWeight * (sc.altScore - sc.itemScore)) / weightTotal
			if gain <= 0 {
				continue
			}
			rankedSwaps = append(rankedSwaps, rankedSwap{
				product:     sc.product,
				alternative: sc.alternative,
				gain:        gain,
			})
		}
		sort.Slice(rankedSwaps, func(i, j int) bool {
			if rankedSwaps[i].gain != rankedSwaps[j].gain {
				return rankedSwaps[i].gain > rankedSwaps[j].gain
			}
			if rankedSwaps[i].product != rankedSwaps[j].product {
				return rankedSwaps[i].product < rankedSwaps[j].product
			}
			return rankedSwaps[i].alternative < rankedSwaps[j].alternative
		})
		if len(rankedSwaps) > 3 {
			rankedSwaps = rankedSwaps[:3]
		}
		if len(rankedSwaps) > 0 {
			facts.bestSwap = &narrative.Swap{
				Product:     rankedSwaps[0].product,
				Alternative: rankedSwaps[0].alternative,
				Gain:        rankedSwaps[0].gain,
			}
		}
	}

	narrativeInput := facts.Input(overallScore, coveredShare)
	summary := s.narrative.Build(narrativeInput)
	overall["issues_ok"] = narrativeInput.IssuesOK
	overall["issues_total"] = narrativeInput.IssuesTotal

	var bestSwaps []map[string]any
	for _, sw := range rankedSwaps {
		bestSwaps = append(bestSwaps, map[string]any{
			"product":     sw.product,
			"alternative": sw.alternative,
			"score_gain":  round(sw.gain),
		})
	}

	return map[string]any{
		"profile_id": profile.ID,
		"overall":    overall,
		"items":      itemsOut,
		"summary":    summary,
		"best_swaps": orEmptyMaps(bestSwaps),
	}, asOf, keys(used), nil
}

// partyLabel renders the user's opposed parties the way a sentence names them.
func partyLabel(parties []string) string {
	names := make([]string, 0, len(parties))
	for _, p := range parties {
		switch strings.ToUpper(p) {
		case "REP":
			names = append(names, "Republican candidates")
		case "DEM":
			names = append(names, "Democratic candidates")
		default:
			names = append(names, p)
		}
	}
	if len(names) == 2 {
		return names[0] + " and " + names[1]
	}
	if len(names) == 0 {
		return "parties you oppose"
	}
	return names[0]
}

func orEmptyMaps(v []map[string]any) []map[string]any {
	if v == nil {
		return []map[string]any{}
	}
	return v
}

// issueRollup accumulates one issue across every product in the profile.
type issueRollup struct {
	Issue     string
	Weight    float64
	sum       float64
	weight    float64
	uncovered int
}

func rollupSlice(m map[string]*issueRollup) []map[string]any {
	out := make([]map[string]any, 0, len(m))
	for _, ru := range m {
		entry := map[string]any{
			"issue": ru.Issue, "weight": ru.Weight,
			"uncovered_items": ru.uncovered,
		}
		if ru.weight > 0 {
			entry["score"] = round(ru.sum / ru.weight)
		} else {
			entry["score"] = nil
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i]["issue"].(string) < out[j]["issue"].(string)
	})
	return out
}

func entityCard(e db.Entity) map[string]any {
	return map[string]any{
		"id": e.ID, "name": e.Name, "kind": e.Kind,
		"country": e.Country, "website": e.Website,
	}
}

// topIncidents picks the incidents that matter most to this user: the ones carrying
// the most points on the issues they weighted, with any human corrections overlaid.
func (s *Server) topIncidents(ctx context.Context, incidents []db.Incident, weights map[string]float64, rollup map[uuid.UUID]float64, asOf time.Time) []map[string]any {
	type scored struct {
		in     db.Incident
		dto    map[string]any
		points float64
	}
	var all []scored
	for _, in := range incidents {
		dto := s.incidentDTO(in, rollup, asOf)
		points, _ := dto["points"].(map[string]any)["total"].(float64)

		// Weight by how much the user cares about the issues it touches, so a
		// company's worst incident on an issue the user ignores does not crowd out a
		// smaller one on an issue they chose.
		var userWeight float64
		for _, code := range in.Issues {
			if w := weights[code]; w > userWeight {
				userWeight = w
			}
		}
		all = append(all, scored{in: in, dto: dto, points: points * userWeight})
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].points > all[j].points })

	n := topIncidentsPerItem
	if len(all) < n {
		n = len(all)
	}
	topIDs := make([]uuid.UUID, 0, n)
	for i := 0; i < n; i++ {
		topIDs = append(topIDs, all[i].in.ID)
	}
	corrs, err := s.db.CorrectionsForTargets(ctx, "incident", topIDs)
	if err != nil {
		s.log.Warn("load incident corrections for report", "err", err)
	}

	out := make([]map[string]any, 0, n)
	for i := 0; i < n; i++ {
		if len(corrs[all[i].in.ID]) > 0 {
			s.applyIncidentCorrections(all[i].dto, all[i].in, rollup, asOf, corrs[all[i].in.ID])
		}
		out = append(out, all[i].dto)
	}
	return out
}

// alternativesFor finds substitutes for one item (6.8).
func (s *Server) alternativesFor(ctx context.Context, profile db.Profile, entity db.Entity, ultimate uuid.UUID, currentScores []db.IssueScore, current score.Personal, active map[string]bool) ([]map[string]any, error) {
	categories, err := s.db.CategoriesForEntity(ctx, entity.ID)
	if err != nil {
		return nil, err
	}
	if len(categories) == 0 {
		return []map[string]any{}, nil
	}
	codes := make([]string, 0, len(categories))
	for _, c := range categories {
		codes = append(codes, c.Code)
	}

	candidateIDs, err := s.db.EntitiesInCategories(ctx, codes)
	if err != nil {
		return nil, err
	}
	if len(candidateIDs) == 0 {
		return []map[string]any{}, nil
	}

	// Each candidate is judged on its ultimate parent's group score, because that is
	// where the money goes (6.5). The parents are resolved in one query: one per
	// candidate would make a popular category cost dozens of round trips.
	tops, err := s.db.UltimateParentsOfMany(ctx, candidateIDs)
	if err != nil {
		return nil, err
	}
	topIDs := make([]uuid.UUID, 0, len(tops))
	for cid, top := range tops {
		if cid == entity.ID {
			continue
		}
		topIDs = append(topIDs, top)
	}
	candidateScores, err := s.db.ScoresForEntities(ctx, topIDs)
	if err != nil {
		return nil, err
	}
	candidateRatings, err := s.db.RatingsForEntities(ctx, topIDs)
	if err != nil {
		return nil, err
	}
	entities, err := s.db.GetEntities(ctx, candidateIDs)
	if err != nil {
		return nil, err
	}

	coverable := s.coverableWeight(profile.IssueWeights, active)

	candidates := make([]score.Alternative, 0, len(tops))
	for cid, top := range tops {
		if cid == entity.ID {
			continue
		}
		e, ok := entities[cid]
		if !ok {
			continue
		}
		groupScores := candidateScores[top]
		personal := s.scoring.PersonalScore(profile.IssueWeights, groupScores)
		// The coverage gate asks whether enough is known about this candidate, so it
		// is measured against the weight the user put on issues a v1 source covers at
		// all. An issue with no source anywhere says nothing about the candidate, and
		// counting it would block every alternative for a user who weighted one. The
		// system-wide gap is still reported, as uncovered_weight_share (6.4, 6.8).
		personal.CoveredWeightShare = coverable.share(personal, profile.IssueWeights)
		candidates = append(candidates, score.Alternative{
			EntityID: cid, Name: e.Name, UltimateParent: top,
			Personal: personal,
			Scores:   groupScores,
			Ratings:  candidateRatings[top],
		})
	}

	ranked := s.scoring.RankAlternatives(ultimate, current.Score, currentScores,
		profile.IssueWeights, candidates)

	out := make([]map[string]any, 0, len(ranked))
	for _, alt := range ranked {
		e := entities[alt.EntityID]
		out = append(out, map[string]any{
			"entity":           entityCard(e),
			"personal_score":   round(alt.PersonalScore),
			"reason":           alt.Reason,
			"positive_signals": orEmptyRatings(alt.Ratings),
		})
	}
	return out, nil
}

// coverableWeights holds the share of a profile's weight that v1 can measure at all.
type coverableWeights struct {
	total     float64
	coverable float64
	issues    map[string]bool
}

// coverableWeight splits a profile's weight into the part with an active (ingested)
// v1 source and the part without.
func (s *Server) coverableWeight(weights map[string]float64, active map[string]bool) coverableWeights {
	issueSources := s.seeds.IssueSources()
	out := coverableWeights{issues: map[string]bool{}}
	for code, w := range weights {
		if w <= 0 {
			continue
		}
		out.total += w
		if hasActiveSource(issueSources[code], active) {
			out.coverable += w
			out.issues[code] = true
		}
	}
	return out
}

// share is the fraction of the coverable weight this candidate actually has data for.
func (c coverableWeights) share(p score.Personal, weights map[string]float64) float64 {
	if c.coverable <= 0 {
		// Nothing the user asked about is measurable in v1, so no candidate can be
		// recommended on coverage grounds.
		return 0
	}
	var covered float64
	for _, wi := range p.ByIssue {
		if !c.issues[wi.Issue] {
			continue
		}
		if wi.Score != nil && wi.Coverage != db.CoverageNone {
			covered += weights[wi.Issue]
		}
	}
	return covered / c.coverable
}

// handleAlternatives serves substitutes for one entity
// (GET /v1/entities/{id}/alternatives?profile=&category=).
func (s *Server) handleAlternatives(w http.ResponseWriter, r *http.Request) {
	id, ok := entityID(w, r)
	if !ok {
		return
	}
	ctx := r.Context()

	profileRaw := r.URL.Query().Get("profile")
	if profileRaw == "" {
		badRequest(w, r, "profile is required: alternatives are ranked by the user's own weights")
		return
	}
	pid, err := uuid.Parse(profileRaw)
	if err != nil {
		badRequest(w, r, "profile must be a UUID")
		return
	}
	profile, err := s.db.GetProfile(ctx, pid)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	entity, err := s.db.GetEntity(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	ultimate, err := s.db.UltimateParent(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	scores, err := s.db.ScoresForEntities(ctx, []uuid.UUID{ultimate})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	current := s.scoring.PersonalScore(profile.IssueWeights, scores[ultimate])

	active, err := s.activeSources(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	alts, err := s.alternativesFor(ctx, profile, entity, ultimate, scores[ultimate], current, active)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"entity_id": id, "current_personal_score": current.Score,
		"alternatives": alts,
	})
}
