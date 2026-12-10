package api

import (
	"net/http"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/seed"
	"github.com/ostenloo/corpoethics/internal/sources/rollcall"
)

// handleQuiz returns the fixed values questions and political statements for the
// v3 quiz (GET /v1/quiz). Values questions appear only when their issue_code has
// coverage: good; Politics is included only when the rollcall source has completed
// a successful run (spec v3).
func (s *Server) handleQuiz(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	goodIssues, err := s.db.GoodCoverageIssueCodes(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	// If no scores have been computed yet (e.g. fresh test DB), fall back to
	// active sources so questions for active issues are still discoverable.
	if len(goodIssues) == 0 {
		active, err := s.activeSources(ctx)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		for code, srcs := range s.seeds.IssueSources() {
			for _, src := range srcs {
				if active[src] {
					goodIssues[code] = true
					break
				}
			}
		}
	}

	valQuestions := make([]seed.QuizValueQuestion, 0, len(s.seeds.QuizValues))
	valCounts := map[string]int{"short": 0, "medium": 0, "long": 0}
	for _, q := range s.seeds.QuizValues {
		if !goodIssues[q.IssueCode] {
			continue
		}
		valQuestions = append(valQuestions, q)
		for _, l := range q.Lists {
			valCounts[l]++
		}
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

	polStatements := []seed.QuizPoliticsStatement{}
	polCounts := map[string]int{"short": 0, "medium": 0, "long": 0}
	if politicsAvailable {
		for _, st := range s.seeds.QuizPolitics.Statements {
			if len(st.Votes) == 0 {
				continue
			}
			polStatements = append(polStatements, st)
			for _, l := range st.Lists {
				polCounts[l]++
			}
		}
	}

	modes := []string{"values"}
	if politicsAvailable && len(polStatements) > 0 {
		modes = []string{"values", "politics", "both"}
	}

	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"modes": modes,
		"values": map[string]any{
			"questions": valQuestions,
			"counts":    valCounts,
		},
		"politics": map[string]any{
			"available":  politicsAvailable && len(polStatements) > 0,
			"statements": polStatements,
			"counts":     polCounts,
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
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"chains": chains,
	})
}
