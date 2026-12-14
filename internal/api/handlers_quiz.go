package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/quiz"
	"github.com/ostenloo/corpoethics/internal/sources/rollcall"
)

type quizCaseDTO struct {
	ID          string `json:"id"`
	Headline    string `json:"headline"`
	StatusLabel string `json:"status_label"`
	SourceURL   string `json:"source_url"`
	Kind        string `json:"kind"`
}

type quizIssueDTO struct {
	IssueCode string      `json:"issue_code"`
	Label     string      `json:"label"`
	Plain     string      `json:"plain"`
	Rank      int         `json:"rank"`
	Lists     []string    `json:"lists"`
	Case      quizCaseDTO `json:"case"`
}

type quizBillDTO struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Plain string   `json:"plain"`
	Topic string   `json:"topic"`
	Axis  string   `json:"axis"`
	Lists []string `json:"lists"`
}

func (s *Server) availableQuizIssues(ctx context.Context) ([]db.QuizIssueAvailability, error) {
	rows, err := s.db.ListQuizIssueAvailability(ctx)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		s.availMu.Lock()
		s.lastGoodAvailability = rows
		s.availMu.Unlock()
		return rows, nil
	}
	// Spec v7 §2.1: if the table is empty, fall back to the last non-empty result.
	s.availMu.RLock()
	cached := s.lastGoodAvailability
	s.availMu.RUnlock()
	return cached, nil
}

// handleQuiz returns the v4 quiz definition: gated issues with seed-selected
// active case cards, and real congressional bills (GET /v1/quiz?seed=<n>, spec v7 §5.3).
func (s *Server) handleQuiz(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	seedVal := 1
	if raw := r.URL.Query().Get("seed"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			seedVal = n
		}
	}

	availRows, err := s.availableQuizIssues(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	activeCases, err := quiz.ActiveCases(ctx, s.db, s.seeds.QuizCases, time.Now().UTC())
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	issueCopy := s.seeds.QuizIssueByCode()
	valIssues := []quizIssueDTO{}
	valCounts := map[string]int{"short": 0, "medium": 0, "long": 0}
	for _, av := range availRows {
		if !av.Available || av.Rank <= 0 {
			continue
		}
		c, ok := quiz.SelectCaseForSeed(activeCases, av.IssueCode, seedVal)
		if !ok {
			continue
		}
		cp := issueCopy[av.IssueCode]
		label := cp.Label
		if label == "" {
			label = av.IssueCode
		}
		lists := s.quizCfg.ListsForRank(av.Rank)
		if len(lists) == 0 {
			continue
		}
		for _, l := range lists {
			valCounts[l]++
		}
		valIssues = append(valIssues, quizIssueDTO{
			IssueCode: av.IssueCode,
			Label:     label,
			Plain:     cp.Plain,
			Rank:      av.Rank,
			Lists:     lists,
			Case: quizCaseDTO{
				ID:          c.ID,
				Headline:    c.Headline,
				StatusLabel: c.StatusLabel,
				SourceURL:   c.SourceURL,
				Kind:        c.Kind,
			},
		})
	}

	politicsAvailable := false
	if srcs, err := s.db.ListSources(ctx); err == nil {
		for _, src := range srcs {
			if src.Name == "rollcall" && src.LastSuccessAt != nil {
				politicsAvailable = true
				break
			}
		}
	}

	polBills := []quizBillDTO{}
	polCounts := map[string]int{"short": 0, "medium": 0, "long": 0}
	if politicsAvailable {
		for _, b := range s.seeds.QuizBills {
			if len(b.Votes) == 0 {
				continue
			}
			polBills = append(polBills, quizBillDTO{
				ID:    b.ID,
				Title: b.Title,
				Plain: b.Plain,
				Topic: b.Topic,
				Axis:  b.Axis,
				Lists: b.Lists,
			})
			for _, l := range b.Lists {
				polCounts[l]++
			}
		}
	}

	valuesAvail := len(valIssues) > 0
	polAvail := politicsAvailable && len(polBills) > 0
	modes := []string{}
	if valuesAvail {
		modes = append(modes, "values")
	}
	if polAvail {
		modes = append(modes, "politics")
	}
	if valuesAvail && polAvail {
		modes = append(modes, "both")
	}

	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"quiz_version": 4,
		"seed":         seedVal,
		"modes":        modes,
		"values": map[string]any{
			"available": valuesAvail,
			"issues":    valIssues,
			"counts":    valCounts,
		},
		"politics": map[string]any{
			"available": polAvail,
			"bills":     polBills,
			"counts":    polCounts,
		},
	})
}

// handleFeaturedChains returns up to 10 qualifying brand ownership chains for the
// home page hero carousel (GET /v1/featured_chains, spec v3).
func (s *Server) handleFeaturedChains(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var chains []db.FeaturedChain
	found, err := s.db.GetSetting(ctx, rollcall.FeaturedChainsSettingKey, &chains)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !found {
		chains, err = rollcall.RebuildFeaturedChains(ctx, s.db, s.scoring.Rollup.MaxDepth, 10, "")
		if err != nil {
			s.log.Warn("could not build featured chains on demand", "err", err)
			chains = []db.FeaturedChain{}
		}
	}
	if chains == nil {
		chains = []db.FeaturedChain{}
	} else {
		s.hydrateFeaturedChainSlugs(ctx, chains)
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"chains": chains,
	})
}

// hydrateFeaturedChainSlugs fills in slugs on cached featured_chains snapshots created
// before entity slugs existed, so links stay canonical even before the next rebuild.
func (s *Server) hydrateFeaturedChainSlugs(ctx context.Context, chains []db.FeaturedChain) {
	missing := map[uuid.UUID]bool{}
	for _, ch := range chains {
		if ch.BrandSlug == "" {
			missing[ch.BrandID] = true
		}
		if ch.ParentSlug == "" {
			missing[ch.ParentID] = true
		}
		for _, st := range ch.Chain {
			if st.Slug == "" {
				missing[st.EntityID] = true
			}
		}
	}
	if len(missing) == 0 {
		return
	}
	ids := make([]uuid.UUID, 0, len(missing))
	for id := range missing {
		ids = append(ids, id)
	}
	ents, err := s.db.GetEntities(ctx, ids)
	if err != nil {
		s.log.Warn("could not hydrate featured chain slugs", "err", err)
		return
	}
	for i := range chains {
		if chains[i].BrandSlug == "" {
			chains[i].BrandSlug = ents[chains[i].BrandID].Slug
		}
		if chains[i].ParentSlug == "" {
			chains[i].ParentSlug = ents[chains[i].ParentID].Slug
		}
		for j := range chains[i].Chain {
			if chains[i].Chain[j].Slug == "" {
				chains[i].Chain[j].Slug = ents[chains[i].Chain[j].EntityID].Slug
			}
		}
	}
}
