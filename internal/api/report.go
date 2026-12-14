package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/report"
	"github.com/ostenloo/corpoethics/internal/seed"
	"github.com/ostenloo/corpoethics/internal/sources/rollcall"
)

const topIncidentsPerItem = 5

// handleReport serves the complete spec v3 report payload with all precomputed
// balance steps (GET /v1/profiles/{id}/report). Public via share link.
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

	payload, asOf, used, err := s.computeReport(ctx, profile, reportOpts{withAlternatives: s.quizCfg.Report.EnableAlternatives})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respondStruct(w, r, http.StatusOK, asOf, used, payload)
}

// handleMap serves the alignment map payload (GET /v1/profiles/{id}/map), derived
// from the same computation as handleReport so the map and report always agree.
func (s *Server) handleMap(w http.ResponseWriter, r *http.Request) {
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

	// The map draws owners and the reader's own position; it shows no swaps at all
	// (spec-v4 D1), so it does not pay for them.
	payload, asOf, used, err := s.computeReport(ctx, profile, reportOpts{withAlternatives: false})
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respondStruct(w, r, http.StatusOK, asOf, used, report.BuildMap(payload))
}

func (s *Server) respondStruct(w http.ResponseWriter, r *http.Request, status int, asOf *time.Time, sources []string, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, status, asOf, sources, m)
}

// categoryLabel names the shelf a product sits on, for the payload's category field.
//
// A brand carries up to three category tags (off.topCategories), and nothing records
// which of them is the real one, so taking cats[0] -- the code that happens to sort
// first -- labelled Doritos "Cereal and breakfast": its tags are grocery.cereal,
// grocery.produce and grocery.snacks, and cereal sorts first. One tag is a shelf;
// three sibling tags are not, so name the shelf they share rather than guessing
// between them, and name nothing when they share nothing. The reader sees this
// string in one place, the "no alternatives found for X" line, where a vaguer label
// beats a wrong one.
//
// The tags themselves are over-broad -- Doritos is tagged produce because OFF files
// its salsa under `en:vegetables-based-foods` -- and fixing that is a separate job
// in internal/sources/off/categories.go that needs a re-ingest.
func categoryLabel(cats []db.Category) (code, name string) {
	if len(cats) == 0 {
		return "", ""
	}
	if len(cats) == 1 {
		return cats[0].Code, cats[0].Name
	}
	parent, parentName := cats[0].ParentCode, cats[0].ParentName
	if parent == nil || parentName == nil {
		return "", ""
	}
	for _, c := range cats[1:] {
		if c.ParentCode == nil || *c.ParentCode != *parent {
			return "", ""
		}
	}
	return *parent, *parentName
}

// reportOpts says how much of the computation to run.
//
// Resolving alternatives means pulling every entity that shares a category with one
// of the reader's products -- the union of a brand's sibling categories runs to tens
// of thousands of entities, 42,771 before dedupe for a brand tagged with
// grocery.cereal, grocery.produce and grocery.snacks -- and carrying that set
// through UltimateParentsOfMany, GetEntities, ScoresForEntities (about thirteen
// score rows apiece) and CompanyPoliticalPositionsForEntities, to rank them in Go
// and keep five. It dominates the request: ~3s against ~6ms for the whole public
// map. Callers that do not show swaps must not pay for it.
type reportOpts struct {
	withAlternatives bool
}

func (s *Server) computeReport(ctx context.Context, profile db.Profile, opts reportOpts) (report.Payload, *time.Time, []string, error) {
	used := map[string]bool{}
	memo := newReportMemo()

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
		return report.Payload{}, nil, nil, err
	}
	tops, err := s.db.UltimateParentsOfMany(ctx, named)
	if err != nil {
		return report.Payload{}, nil, nil, err
	}

	var matched []resolvedItem
	var unmatched []string
	allIDSet := map[uuid.UUID]bool{}
	for _, it := range profile.Items {
		if it.EntityID == nil {
			unmatched = append(unmatched, it.RawInput)
			continue
		}
		entity, ok := entities[*it.EntityID]
		if !ok {
			unmatched = append(unmatched, it.RawInput)
			continue
		}
		ult, ok := tops[entity.ID]
		if !ok {
			ult = entity.ID
		}
		matched = append(matched, resolvedItem{item: it, entity: entity, ultimate: ult})
		allIDSet[entity.ID] = true
		allIDSet[ult] = true
	}

	// Resolve category candidates per item in batched queries.
	type candPool struct {
		catCode string
		catName string
		peers   []uuid.UUID
	}
	itemPools := make([]candPool, len(matched))
	for i, ri := range matched {
		cats, err := memo.categories(ri.entity.ID, func() ([]db.Category, error) {
			return s.db.CategoriesForEntity(ctx, ri.entity.ID)
		})
		if err != nil {
			return report.Payload{}, nil, nil, err
		}
		if len(cats) == 0 && ri.ultimate != ri.entity.ID {
			cats, err = memo.categories(ri.ultimate, func() ([]db.Category, error) {
				return s.db.CategoriesForEntity(ctx, ri.ultimate)
			})
			if err != nil {
				return report.Payload{}, nil, nil, err
			}
		}
		if len(cats) == 0 {
			continue
		}
		// The category itself still names the product's shelf in the payload, so it is
		// resolved either way; only the peers behind it are expensive.
		code, name := categoryLabel(cats)
		itemPools[i] = candPool{catCode: code, catName: name}
		if !opts.withAlternatives {
			continue
		}
		codes := make([]string, len(cats))
		for j, c := range cats {
			codes[j] = c.Code
		}
		peers, err := memo.peers(codes, func() ([]uuid.UUID, error) {
			return s.db.EntitiesInCategories(ctx, codes)
		})
		if err != nil {
			return report.Payload{}, nil, nil, err
		}
		itemPools[i].peers = peers
		for _, pid := range peers {
			allIDSet[pid] = true
		}
	}

	allIDs := make([]uuid.UUID, 0, len(allIDSet))
	for id := range allIDSet {
		allIDs = append(allIDs, id)
	}

	// Resolve ultimate parents for candidate peers too.
	peerTops, err := s.db.UltimateParentsOfMany(ctx, allIDs)
	if err != nil {
		return report.Payload{}, nil, nil, err
	}
	for _, ult := range peerTops {
		if !allIDSet[ult] {
			allIDSet[ult] = true
			allIDs = append(allIDs, ult)
		}
	}

	allEntities, err := s.db.GetEntities(ctx, allIDs)
	if err != nil {
		return report.Payload{}, nil, nil, err
	}
	scores, err := s.db.ScoresForEntities(ctx, allIDs)
	if err != nil {
		return report.Payload{}, nil, nil, err
	}
	polPositions, err := s.db.CompanyPoliticalPositionsForEntities(ctx, allIDs)
	if err != nil {
		return report.Payload{}, nil, nil, err
	}
	asOf, err := s.db.NewestComputedAt(ctx, allIDs)
	if err != nil {
		return report.Payload{}, nil, nil, err
	}
	issues, err := s.db.ListIssues(ctx)
	if err != nil {
		return report.Payload{}, nil, nil, err
	}
	issueLabels := map[string]string{}
	for _, iss := range issues {
		issueLabels[iss.Code] = iss.Name
	}

	// User political position (use stored position if present, otherwise derive from answers).
	var you db.PoliticalPosition
	if profile.PoliticalPosition != nil {
		you = *profile.PoliticalPosition
	} else if len(profile.PoliticsAnswers) > 0 {
		you = rollcall.UserPosition(s.seeds.QuizPolitics.Statements, profile.PoliticsAnswers)
	}

	mode := report.NormalizeMode(profile.Mode)
	length := ""
	if profile.Length != nil {
		length = *profile.Length
	}

	// Precompute weighted issue count for the 70% candidate coverage rule (spec v3 step 10).
	weightedIssues := 0
	for _, w := range profile.IssueWeights {
		if w > 0 {
			weightedIssues++
		}
	}

	prodInputs := make([]report.ProductInput, 0, len(matched))
	for i, ri := range matched {
		usage := "weekly"
		if ri.item.Usage != nil && *ri.item.Usage != "" {
			usage = *ri.item.Usage
		}

		lineage, err := memo.lineage(ri.entity.ID, func() ([]db.LineageStep, error) {
			return s.db.Lineage(ctx, ri.entity.ID, s.scoring.Rollup.MaxDepth)
		})
		if err != nil {
			return report.Payload{}, nil, nil, err
		}
		for _, step := range lineage {
			for _, src := range step.Sources {
				used[src] = true
			}
		}

		linNodes := make([]report.LineageNode, 0, len(lineage)+1)
		linNodes = append(linNodes, report.LineageNode{
			EntityID: ri.entity.ID,
			Slug:     ri.entity.Slug,
			Name:     ri.entity.Name,
			Kind:     string(ri.entity.Kind),
		})
		for _, step := range lineage {
			linNodes = append(linNodes, report.LineageNode{
				EntityID: step.ID,
				Slug:     step.Slug,
				Name:     step.Name,
				Kind:     step.Kind,
				Relation: step.Relation,
				Conflict: step.Conflict,
			})
		}

		// Top incidents for the controlling group.
		scope, err := memo.scope(ri.ultimate, func() (reportScope, error) {
			ids, wts, err := s.scopeEntities(ctx, ri.ultimate, "group")
			return reportScope{ids: ids, weights: wts}, err
		})
		if err != nil {
			return report.Payload{}, nil, nil, err
		}
		incRows, err := memo.incidents(ri.ultimate, func() ([]db.Incident, error) {
			return s.db.IncidentsForEntities(ctx, scope.ids, db.IncidentFilter{Limit: topIncidentsPerItem})
		})
		if err != nil {
			return report.Payload{}, nil, nil, err
		}
		chips := make([]report.IncidentChip, 0, len(incRows))
		issueSince := map[string]int{}
		for _, inc := range incRows {
			used[inc.SourceName] = true
			var srcURL *string
			if len(inc.Evidence) > 0 && inc.Evidence[0].URL != "" {
				u := inc.Evidence[0].URL
				srcURL = &u
			}
			yr := inc.AnnouncedOn.Year()
			for _, iss := range inc.Issues {
				if yr > 0 && (issueSince[iss] == 0 || yr < issueSince[iss]) {
					issueSince[iss] = yr
				}
			}
			chips = append(chips, report.IncidentChip{
				ID:           inc.ID,
				Title:        inc.Title,
				Status:       inc.Status,
				StatusPhrase: s.statusPhrase(inc.Status),
				Agency:       inc.Agency,
				Year:         yr,
				PenaltyUSD:   inc.PenaltyUSD,
				SourceURL:    srcURL,
				SourceName:   inc.SourceName,
				Issues:       inc.Issues,
			})
		}

		ultEnt := allEntities[ri.ultimate]
		ultName := ultEnt.Name
		ultSlug := ultEnt.Slug
		if ultName == "" {
			ultName = ri.entity.Name
			ultSlug = ri.entity.Slug
		}

		groupScores := scores[ri.ultimate]
		// Spec v7 §6.1: only issues with actual evidence (non-dismissed incident or
		// metric/rating row) contribute to a company's Values match; absence of
		// records is never scored as clean.
		evidenceScores := make([]db.IssueScore, 0, len(groupScores))
		issueScoreMap := map[string]float64{}
		issueIncMap := map[string]int{}
		for _, sc := range groupScores {
			if !report.HasEvidence(sc) {
				continue
			}
			evidenceScores = append(evidenceScores, sc)
			if sc.DisplayScore != nil {
				issueScoreMap[sc.IssueCode] = *sc.DisplayScore
			}
			issueIncMap[sc.IssueCode] = sc.IncidentCount
		}
		personal := s.scoring.PersonalScore(profile.IssueWeights, evidenceScores)

		ownerPos := polPositions[ri.ultimate]
		ownerIn := report.CompanyInput{
			EntityID:    ri.ultimate,
			Slug:        ultSlug,
			Name:        ultName,
			ValuesScore: personal.Score,
			Economy:     posPtr(ownerPos, "economy"),
			Choices:     posPtr(ownerPos, "choices"),
		}
		if ownerIn.Economy != nil || ownerIn.Choices != nil {
			used["rollcall"] = true
			used["fec"] = true
		}

		// Candidate alternatives: share category, different ultimate parent,
		// coverage != none on >= 70% of user's weighted issues, NO "beats by >= 10" filter.
		pool := itemPools[i]
		seenUlt := map[uuid.UUID]bool{ri.ultimate: true}
		var candInputs []report.CompanyInput
		for _, peerID := range pool.peers {
			pUlt := peerTops[peerID]
			if pUlt == uuid.Nil {
				pUlt = peerID
			}
			if seenUlt[pUlt] {
				continue
			}
			seenUlt[pUlt] = true

			pScores := scores[pUlt]
			if weightedIssues > 0 {
				pByIssue := make(map[string]db.IssueScore, len(pScores))
				for _, sc := range pScores {
					pByIssue[sc.IssueCode] = sc
				}
				covered := 0
				for code, w := range profile.IssueWeights {
					if w <= 0 {
						continue
					}
					if sc, ok := pByIssue[code]; ok && sc.Coverage != db.CoverageNone && sc.DisplayScore != nil {
						covered++
					}
				}
				if float64(covered)/float64(weightedIssues) < s.scoring.Alternatives.MinCoverageShare {
					continue
				}
			}
			pPersonal := s.scoring.PersonalScore(profile.IssueWeights, pScores)
			pEnt := allEntities[pUlt]
			if pEnt.Name == "" {
				continue
			}
			pPos := polPositions[pUlt]
			candInputs = append(candInputs, report.CompanyInput{
				EntityID:    pUlt,
				Slug:        pEnt.Slug,
				Name:        pEnt.Name,
				ValuesScore: pPersonal.Score,
				Economy:     posPtr(pPos, "economy"),
				Choices:     posPtr(pPos, "choices"),
			})
		}

		prodInputs = append(prodInputs, report.ProductInput{
			ItemID:        ri.item.RawInput,
			Label:         ri.entity.Name,
			Usage:         usage,
			CategoryCode:  pool.catCode,
			CategoryName:  pool.catName,
			Lineage:       linNodes,
			Incidents:     chips,
			Owner:         ownerIn,
			Candidates:    candInputs,
			IssueScores:   issueScoreMap,
			IssueIncCount: issueIncMap,
			IssueSinceYr:  issueSince,
		})
	}

	swapMinGain := 5
	if s.narrative != nil && s.narrative.MinSwapGain > 0 {
		swapMinGain = s.narrative.MinSwapGain
	}

	// Spec v7 §4.3 & §6.1: load precomputed company bill vote splits and checked-source catalog.
	ultIDs := make([]uuid.UUID, 0, len(matched))
	seenUltID := map[uuid.UUID]bool{}
	for _, ri := range matched {
		if !seenUltID[ri.ultimate] {
			seenUltID[ri.ultimate] = true
			ultIDs = append(ultIDs, ri.ultimate)
		}
	}
	companyBills, _ := s.db.CompanyBillVotesForEntities(ctx, ultIDs)

	casesByID := make(map[string]seed.QuizCase, len(s.seeds.QuizCases))
	for _, c := range s.seeds.QuizCases {
		casesByID[c.ID] = c
	}
	srcMeta := make(map[string]seed.SourceSeed, len(s.seeds.Sources))
	for _, src := range s.seeds.Sources {
		srcMeta[src.Name] = src
	}
	checkedSources := map[string][]report.CheckedSource{}
	for issueCode, srcNames := range s.seeds.IssueSources() {
		for _, name := range srcNames {
			sm := srcMeta[name]
			checkedSources[issueCode] = append(checkedSources[issueCode], report.CheckedSource{
				Name:        name,
				Attribution: sm.Attribution,
				URL:         sm.HomepageURL,
			})
		}
	}

	payload := report.Compute(report.ComputeInput{
		ProfileID:      profile.ID,
		Mode:           mode,
		Length:         length,
		UpdatedAt:      profile.UpdatedAt,
		ScoringVersion: s.scoring.Version,
		Balance:        profile.FitPoliticsWeight,
		IssueWeights:   profile.IssueWeights,
		IssueLabels:    issueLabels,
		You:            you,
		Products:       prodInputs,
		Unmatched:      unmatched,
		SwapMinGain:    swapMinGain,
		Narrative:      s.narrative,
		V7: report.V7Input{
			QuizVersion:    profile.QuizVersion,
			ValuesAnswers:  profile.ValuesAnswers,
			ValuesTop:      profile.ValuesTop,
			ValuesCases:    profile.ValuesCases,
			IssueCopy:      s.seeds.QuizIssueByCode(),
			CasesByID:      casesByID,
			PoliticsAnswer: profile.PoliticsAnswers,
			BillsByID:      s.seeds.QuizBillByID(),
			CompanyBills:   companyBills,
			CheckedSources: checkedSources,
		},
	})

	usedList := make([]string, 0, len(used))
	for src := range used {
		usedList = append(usedList, src)
	}
	sort.Strings(usedList)
	return payload, asOf, usedList, nil
}

func (s *Server) statusPhrase(status string) string {
	if s.narrative != nil {
		return s.narrative.StatusPhrase(status)
	}
	return status
}

func posPtr(m map[string]db.CompanyPoliticalPosition, axis string) *float64 {
	if m == nil {
		return nil
	}
	p, ok := m[axis]
	if !ok {
		return nil
	}
	v := p.Position
	return &v
}

// handleAlternatives returns ranked category alternatives for one entity
// (GET /v1/entities/{id}/alternatives). Kept for backwards compatibility.
func (s *Server) handleAlternatives(w http.ResponseWriter, r *http.Request) {
	entity, ok := s.resolveEntity(w, r)
	if !ok {
		return
	}
	id := entity.ID
	weights, err := parseWeightsQuery(r.URL.Query().Get("weights"))
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}
	ctx := r.Context()
	if len(weights) == 0 {
		if pidStr := r.URL.Query().Get("profile_id"); pidStr != "" {
			if pid, err := uuid.Parse(pidStr); err == nil {
				if prof, err := s.db.GetProfile(ctx, pid); err == nil {
					weights = prof.IssueWeights
				}
			}
		}
	}
	if len(weights) == 0 {
		badRequest(w, r, "weights or profile_id query parameter is required")
		return
	}
	if err := s.validateWeights(weights); err != nil {
		badRequest(w, r, err.Error())
		return
	}

	ult, err := s.db.UltimateParent(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	cats, err := s.db.CategoriesForEntity(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if len(cats) == 0 && ult != id {
		cats, err = s.db.CategoriesForEntity(ctx, ult)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
	}
	if len(cats) == 0 {
		s.respond(w, r, http.StatusOK, nil, nil, map[string]any{"alternatives": []any{}})
		return
	}
	codes := make([]string, len(cats))
	for i, c := range cats {
		codes[i] = c.Code
	}
	peers, err := s.db.EntitiesInCategories(ctx, codes)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	tops, err := s.db.UltimateParentsOfMany(ctx, peers)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	idSet := map[uuid.UUID]bool{ult: true}
	for _, p := range peers {
		u := tops[p]
		if u == uuid.Nil {
			u = p
		}
		idSet[u] = true
	}
	ids := make([]uuid.UUID, 0, len(idSet))
	for x := range idSet {
		ids = append(ids, x)
	}
	scores, err := s.db.ScoresForEntities(ctx, ids)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	ents, err := s.db.GetEntities(ctx, ids)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	own := s.scoring.PersonalScore(weights, scores[ult])
	var alts []map[string]any
	seen := map[uuid.UUID]bool{ult: true}
	for _, p := range peers {
		u := tops[p]
		if u == uuid.Nil {
			u = p
		}
		if seen[u] {
			continue
		}
		seen[u] = true
		ps := s.scoring.PersonalScore(weights, scores[u])
		if ps.Score == nil {
			continue
		}
		if own.Score != nil && *ps.Score-*own.Score < s.scoring.Alternatives.MinScoreGain {
			continue
		}
		e := ents[u]
		alts = append(alts, map[string]any{
			"entity_id": u,
			"slug":      e.Slug,
			"name":      e.Name,
			"kind":      e.Kind,
			"score":     *ps.Score,
		})
	}
	sort.Slice(alts, func(i, j int) bool {
		return alts[i]["score"].(float64) > alts[j]["score"].(float64)
	})
	if len(alts) > s.scoring.Alternatives.Limit {
		alts = alts[:s.scoring.Alternatives.Limit]
	}
	if alts == nil {
		alts = []map[string]any{}
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{"alternatives": alts})
}

func parseWeightsQuery(raw string) (map[string]float64, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	out := map[string]float64{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}
