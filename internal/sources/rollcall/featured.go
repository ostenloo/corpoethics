package rollcall

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
)

// FeaturedChainsSettingKey is the settings key where nightly featured chains live.
const FeaturedChainsSettingKey = "featured_chains"

// RebuildFeaturedChains selects up to `limit` (default 10) qualifying brands for
// GET /v1/featured_chains (spec v3 Home) and persists them in settings.
//
// Qualification rules:
//   - Chain to ultimate parent has depth >= 2
//   - No step on the chain is flagged as a conflict
//   - Every edge is agreed by >= 2 sources OR the brand is in a reviewed golden-set entry
//   - Ultimate parent has >= 1 incident and a different name from the brand
//   - Ranked by parent brand count, then parent incident count
func RebuildFeaturedChains(ctx context.Context, d *db.DB, maxDepth, limit int, goldenPath string) ([]db.FeaturedChain, error) {
	if maxDepth <= 0 {
		maxDepth = 12
	}
	if limit <= 0 {
		limit = 10
	}
	reviewedBrands := loadReviewedGoldenBrands(goldenPath)

	scanLimit := limit * 200
	if scanLimit < 2000 {
		scanLimit = 2000
	}
	cands, err := d.CandidateFeaturedBrands(ctx, scanLimit)
	if err != nil {
		return nil, err
	}

	out := make([]db.FeaturedChain, 0, limit)
	seenParents := map[string]int{}
	for _, c := range cands {
		if len(out) >= limit {
			break
		}
		// Keep variety on the home card: at most 2 featured brands per parent.
		if seenParents[c.ParentID.String()] >= 2 {
			continue
		}
		lineage, err := d.Lineage(ctx, c.BrandID, maxDepth)
		if err != nil || len(lineage) < 2 {
			continue
		}
		inGolden := reviewedBrands[resolve.Normalize(c.BrandName)]
		valid := true
		for _, step := range lineage {
			if step.Conflict {
				valid = false
				break
			}
			if !inGolden && len(step.Sources) < 2 {
				valid = false
				break
			}
		}
		if !valid {
			continue
		}

		steps := make([]db.FeaturedChainStep, 0, len(lineage)+1)
		steps = append(steps, db.FeaturedChainStep{
			EntityID: c.BrandID,
			Slug:     c.BrandSlug,
			Name:     c.BrandName,
			Role:     "Brand",
			Link:     linkLabel(lineage[0].Relation),
		})
		for i, st := range lineage {
			role := "Subsidiary"
			if i == len(lineage)-1 {
				role = "Parent company"
			}
			link := ""
			if i < len(lineage)-1 {
				link = linkLabel(lineage[i+1].Relation)
			}
			steps = append(steps, db.FeaturedChainStep{
				EntityID: st.ID,
				Slug:     st.Slug,
				Name:     st.Name,
				Role:     role,
				Link:     link,
			})
		}
		top := lineage[len(lineage)-1]
		out = append(out, db.FeaturedChain{
			BrandID:       c.BrandID,
			BrandSlug:     c.BrandSlug,
			BrandName:     c.BrandName,
			ParentID:      top.ID,
			ParentSlug:    top.Slug,
			ParentName:    top.Name,
			IncidentCount: c.IncidentCount,
			Chain:         steps,
		})
		seenParents[c.ParentID.String()]++
	}

	if err := d.SetSetting(ctx, FeaturedChainsSettingKey, out); err != nil {
		return out, err
	}
	return out, nil
}

func linkLabel(rel string) string {
	switch rel {
	case db.RelBrandOf:
		return "brand of"
	case db.RelProductOf:
		return "made by"
	default:
		return "owned by"
	}
}

func loadReviewedGoldenBrands(path string) map[string]bool {
	out := map[string]bool{}
	if path == "" {
		path = "testdata/golden/ownership_chains.json"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var rows []struct {
		Reviewed bool   `json:"reviewed"`
		Input    string `json:"input"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return out
	}
	for _, r := range rows {
		if r.Reviewed && strings.TrimSpace(r.Input) != "" {
			out[resolve.Normalize(r.Input)] = true
		}
	}
	return out
}
