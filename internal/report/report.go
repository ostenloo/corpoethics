// Package report computes the spec v3 profile report and alignment map payload
// deterministically from precomputed entity scores and political positions, with
// no LLM calls.
package report

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/narrative"
	"github.com/ostenloo/corpoethics/internal/sources/rollcall"
)

// UsageWeight returns the spec v3 usage weight (Daily 4, Weekly 3, Monthly 2, Rarely 1).
func UsageWeight(usage string) int {
	switch usage {
	case "daily":
		return 4
	case "weekly":
		return 3
	case "monthly":
		return 2
	case "rarely":
		return 1
	default:
		return 3
	}
}

// NormalizeMode normalizes mode ("values" | "politics" | "both"), defaulting to
// "values" for legacy v1/v2 profiles without mode set.
func NormalizeMode(mode *string) string {
	if mode == nil {
		return "values"
	}
	switch *mode {
	case "values", "politics", "both":
		return *mode
	default:
		return "values"
	}
}

// BalanceSteps returns the balance keys (0, 25, 50, 75, 100) to precompute for a mode
// and whether the user actually has a political position on at least one axis.
func BalanceSteps(mode string, userHasPos bool) []int {
	if !userHasPos {
		// Missing-data rule: user with no position on either axis behaves as Values mode.
		return []int{0}
	}
	switch mode {
	case "values":
		return []int{0}
	case "politics":
		return []int{100}
	default:
		return []int{0, 25, 50, 75, 100}
	}
}

// CompanyInput holds precomputed facts for one owner or candidate alternative.
type CompanyInput struct {
	EntityID    uuid.UUID
	Slug        string
	Name        string
	ValuesScore *float64 // spec v1 §6.7 personal score (0..100), nil when no weighted issue has coverage
	Economy     *float64 // company_political_positions economy (-100..100)
	Choices     *float64 // company_political_positions choices (-100..100)
}

// IncidentChip is one top incident displayed under a product card.
type IncidentChip struct {
	ID           uuid.UUID `json:"id"`
	Title        string    `json:"title"`
	Status       string    `json:"status"`
	StatusPhrase string    `json:"status_phrase"`
	Agency       *string   `json:"agency,omitempty"`
	Year         int       `json:"year"`
	PenaltyUSD   *float64  `json:"penalty_usd,omitempty"`
	SourceURL    *string   `json:"source_url,omitempty"`
	SourceName   string    `json:"source_name,omitempty"`
	Issues       []string  `json:"issues,omitempty"`
}

// LineageNode is one rung in a product's ownership chain.
type LineageNode struct {
	EntityID uuid.UUID `json:"entity_id"`
	Slug     string    `json:"slug,omitempty"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"`
	Relation string    `json:"relation,omitempty"`
	Conflict bool      `json:"conflict,omitempty"`
}

// ProductInput holds resolved inputs for one profile item.
type ProductInput struct {
	ItemID        string
	Label         string
	Usage         string
	CategoryCode  string
	CategoryName  string
	Lineage       []LineageNode
	Incidents     []IncidentChip
	Owner         CompanyInput
	Candidates    []CompanyInput
	IssueScores   map[string]float64 // only issues with coverage != "none" for this owner
	IssueIncCount map[string]int     // incident counts on covered issues for gap sentence
	IssueSinceYr  map[string]int     // earliest year of incidents on covered issue
}

// ComputeInput holds everything Compute needs to build a complete v3 report.
type ComputeInput struct {
	ProfileID      uuid.UUID
	Mode           string
	Length         string
	UpdatedAt      time.Time
	ScoringVersion string
	Balance        float64 // fit_politics_weight (0..1)
	IssueWeights   map[string]float64
	IssueLabels    map[string]string
	You            db.PoliticalPosition
	Products       []ProductInput
	Unmatched      []string
	SwapMinGain    int
	Narrative      *narrative.Config
	V7             V7Input
}

// CompanyScore is the per-company values + politics snapshot in the report payload.
type CompanyScore struct {
	EntityID  uuid.UUID `json:"entity_id"`
	Slug      string    `json:"slug,omitempty"`
	Name      string    `json:"name"`
	Values    *int      `json:"values"`
	Closeness *int      `json:"closeness"`
	Distance  *int      `json:"distance,omitempty"`
	Economy   *float64  `json:"economy,omitempty"`
	Choices   *float64  `json:"choices,omitempty"`
}

// ProductReport is one matched product in the report payload.
type ProductReport struct {
	ItemID     string         `json:"item_id"`
	Label      string         `json:"label"`
	Usage      string         `json:"usage"`
	Category   string         `json:"category,omitempty"`
	Lineage    []LineageNode  `json:"lineage"`
	Incidents  []IncidentChip `json:"incidents"`
	Owner      CompanyScore   `json:"owner"`
	Candidates []CompanyScore `json:"candidates"`
}

// IssueBar is one entry in "Your values vs. your stuff".
type IssueBar struct {
	Issue string `json:"issue"`
	Label string `json:"label"`
	Score int    `json:"score"`
}

// ParentConcentration is one entry in parent concentration.
type ParentConcentration struct {
	EntityID uuid.UUID `json:"entity_id"`
	Slug     string    `json:"slug,omitempty"`
	Name     string    `json:"name"`
	Share    float64   `json:"share"`
}

// OverallScores holds usage-weighted overall fit, values match, and political closeness.
type OverallScores struct {
	Fit       *int `json:"fit"`
	Values    *int `json:"values"`
	Closeness *int `json:"closeness"`
}

// OtherAlt is a secondary alternative listed beneath the best swap.
type OtherAlt struct {
	EntityID  uuid.UUID `json:"entity_id"`
	Slug      string    `json:"slug,omitempty"`
	Name      string    `json:"name"`
	Fit       *int      `json:"fit"`
	Values    *int      `json:"values"`
	Closeness *int      `json:"closeness"`
}

// SwapCard is one product's swap/keep/none recommendation at a balance step.
type SwapCard struct {
	ItemID       string     `json:"item_id"`
	Product      string     `json:"product"`
	Usage        string     `json:"usage"`
	Category     string     `json:"category,omitempty"`
	Kind         string     `json:"kind"` // "swap" | "keep" | "none"
	OwnerID      uuid.UUID  `json:"owner_id"`
	OwnerSlug    string     `json:"owner_slug,omitempty"`
	OwnerName    string     `json:"owner_name"`
	OwnerFit     *int       `json:"owner_fit"`
	OwnerValues  *int       `json:"owner_values"`
	OwnerClose   *int       `json:"owner_closeness"`
	BestID       *uuid.UUID `json:"best,omitempty"`
	BestSlug     string     `json:"best_slug,omitempty"`
	BestName     string     `json:"best_name,omitempty"`
	BestFit      *int       `json:"best_fit,omitempty"`
	BestValues   *int       `json:"best_values,omitempty"`
	BestClose    *int       `json:"best_closeness,omitempty"`
	Gain         int        `json:"gain"`
	FitBasis     string     `json:"fit_basis"` // "both" | "values" | "politics" | "none"
	Others       []OtherAlt `json:"others,omitempty"`
	sortPriority int
}

// BalanceStepResult holds the precomputed overall scores, swaps, and summary for one p.
type BalanceStepResult struct {
	Overall OverallScores      `json:"overall"`
	Swaps   []SwapCard         `json:"swaps"`
	Summary []narrative.Bullet `json:"summary"`
}

// Payload is the complete spec v3 report payload returned by GET /v1/profiles/{id}/report.
type Payload struct {
	ProfileID           uuid.UUID                    `json:"profile_id"`
	Mode                string                       `json:"mode"`
	EffectiveMode       string                       `json:"effective_mode"`
	Length              string                       `json:"length,omitempty"`
	UpdatedAt           time.Time                    `json:"updated_at"`
	ScoringVersion      string                       `json:"scoring_version"`
	NarrativeVersion    int                          `json:"narrative_version"`
	Balance             float64                      `json:"balance"`
	HasPoliticalPos     bool                         `json:"has_political_position"`
	You                 db.PoliticalPosition         `json:"you"`
	IssueBars           []IssueBar                   `json:"issue_bars"`
	ParentConcentration []ParentConcentration        `json:"parent_concentration"`
	Products            []ProductReport              `json:"products"`
	Unmatched           []string                     `json:"unmatched"`
	ByBalance           map[string]BalanceStepResult `json:"by_balance"`
	Mirror              *MirrorSections              `json:"mirror,omitempty"`
}

// MapProduct links a product to its owner and candidate entity IDs for /map.
type MapProduct struct {
	ID           string      `json:"id"`
	Label        string      `json:"label"`
	Owner        uuid.UUID   `json:"owner"`
	Alternatives []uuid.UUID `json:"alternatives"`
}

// MapCompany is one dot (or unplaced company) on the alignment map.
type MapCompany struct {
	EntityID uuid.UUID `json:"entity_id"`
	Slug     string    `json:"slug,omitempty"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"` // "owner" | "alternative"
	Product  string    `json:"product"`
	Economy  *float64  `json:"economy"`
	Choices  *float64  `json:"choices"`
	Distance *int      `json:"distance"`
	Values   *int      `json:"values"`
	Placed   bool      `json:"placed"`
}

// MapPayload is returned by GET /v1/profiles/{id}/map.
type MapPayload struct {
	ProfileID       uuid.UUID            `json:"profile_id"`
	Mode            string               `json:"mode"`
	HasPoliticalPos bool                 `json:"has_political_position"`
	You             db.PoliticalPosition `json:"you"`
	Products        []MapProduct         `json:"products"`
	Companies       []MapCompany         `json:"companies"`
}

// Compute builds the complete deterministic v3 report payload.
func Compute(in ComputeInput) Payload {
	swapMinGain := in.SwapMinGain
	if swapMinGain <= 0 {
		swapMinGain = 5
	}
	userHasPos := in.You.Economy != nil || in.You.Choices != nil

	effectiveMode := in.Mode
	if effectiveMode == "" {
		effectiveMode = "values"
	}
	if !userHasPos && (effectiveMode == "both" || effectiveMode == "politics") {
		effectiveMode = "values"
	}

	steps := BalanceSteps(in.Mode, userHasPos)
	balance := snapBalance(in.Balance, effectiveMode)

	products := make([]ProductReport, 0, len(in.Products))
	for _, p := range in.Products {
		ownerScore := buildCompanyScore(p.Owner, in.You)
		cands := make([]CompanyScore, 0, len(p.Candidates))
		for _, c := range p.Candidates {
			// In Politics mode, candidates also need a political position.
			if effectiveMode == "politics" && c.Economy == nil && c.Choices == nil {
				continue
			}
			cands = append(cands, buildCompanyScore(c, in.You))
		}
		// Keep up to 5 candidates with highest values match (or closeness in Politics mode).
		sort.SliceStable(cands, func(i, j int) bool {
			if effectiveMode == "politics" {
				return intOrNeg(cands[i].Closeness) > intOrNeg(cands[j].Closeness)
			}
			vi, vj := intOrNeg(cands[i].Values), intOrNeg(cands[j].Values)
			if vi != vj {
				return vi > vj
			}
			return cands[i].Name < cands[j].Name
		})
		if len(cands) > 5 {
			cands = cands[:5]
		}
		products = append(products, ProductReport{
			ItemID:     p.ItemID,
			Label:      p.Label,
			Usage:      p.Usage,
			Category:   p.CategoryName,
			Lineage:    nonNilLineage(p.Lineage),
			Incidents:  nonNilIncidents(p.Incidents),
			Owner:      ownerScore,
			Candidates: cands,
		})
	}

	// Issue bars: usage-weighted mean for each issue with w > 0 and coverage != none
	// on at least one product.
	issueBars, worstGap := computeIssueBarsAndGap(in.Products, in.IssueWeights, in.IssueLabels, in.Narrative)

	// Parent concentration: usage-weighted share per ultimate parent.
	parentConc := computeParentConcentration(in.Products)

	// Political extremes across placed owners.
	var polExtremes *narrative.PoliticsExtremes
	if userHasPos && (effectiveMode == "both" || effectiveMode == "politics") {
		for _, pr := range products {
			if pr.Owner.Distance == nil {
				continue
			}
			d := *pr.Owner.Distance
			if polExtremes == nil {
				polExtremes = &narrative.PoliticsExtremes{
					ClosestName: pr.Owner.Name, ClosestDist: d,
					FarthestName: pr.Owner.Name, FarthestDist: d,
				}
			} else {
				if d < polExtremes.ClosestDist || (d == polExtremes.ClosestDist && pr.Owner.Name < polExtremes.ClosestName) {
					polExtremes.ClosestName, polExtremes.ClosestDist = pr.Owner.Name, d
				}
				if d > polExtremes.FarthestDist || (d == polExtremes.FarthestDist && pr.Owner.Name < polExtremes.FarthestName) {
					polExtremes.FarthestName, polExtremes.FarthestDist = pr.Owner.Name, d
				}
			}
		}
	}

	narParents := make([]narrative.ParentShare, 0, len(parentConc))
	for _, pc := range parentConc {
		narParents = append(narParents, narrative.ParentShare{Name: pc.Name, Share: pc.Share})
	}

	byBalance := make(map[string]BalanceStepResult, len(steps))
	for _, stepPct := range steps {
		p := float64(stepPct) / 100.0
		key := fmt.Sprintf("%d", stepPct)
		byBalance[key] = computeBalanceStep(
			key, p, effectiveMode, userHasPos,
			products, swapMinGain, worstGap, polExtremes, narParents, in.Narrative,
			in.V7.QuizVersion >= 4,
		)
	}

	unmatched := in.Unmatched
	if unmatched == nil {
		unmatched = []string{}
	}
	narVer := 3
	if in.Narrative != nil && in.Narrative.Version > 0 {
		narVer = in.Narrative.Version
	}

	mirror := BuildMirrorSections(in, products, in.V7)

	return Payload{
		ProfileID:           in.ProfileID,
		Mode:                in.Mode,
		EffectiveMode:       effectiveMode,
		Length:              in.Length,
		UpdatedAt:           in.UpdatedAt,
		ScoringVersion:      in.ScoringVersion,
		NarrativeVersion:    narVer,
		Balance:             balance,
		HasPoliticalPos:     userHasPos,
		You:                 in.You,
		IssueBars:           issueBars,
		ParentConcentration: parentConc,
		Products:            products,
		Unmatched:           unmatched,
		ByBalance:           byBalance,
		Mirror:              &mirror,
	}
}

// BuildMap builds the alignment map payload from the computed report so the two
// pages always agree to the point.
func BuildMap(rep Payload) MapPayload {
	out := MapPayload{
		ProfileID:       rep.ProfileID,
		Mode:            rep.Mode,
		HasPoliticalPos: rep.HasPoliticalPos,
		You:             rep.You,
		Products:        make([]MapProduct, 0, len(rep.Products)),
		Companies:       []MapCompany{},
	}
	seen := map[uuid.UUID]bool{}
	for _, pr := range rep.Products {
		mp := MapProduct{
			ID:           pr.ItemID,
			Label:        pr.Label,
			Owner:        pr.Owner.EntityID,
			Alternatives: make([]uuid.UUID, 0, len(pr.Candidates)),
		}
		if !seen[pr.Owner.EntityID] {
			seen[pr.Owner.EntityID] = true
			out.Companies = append(out.Companies, toMapCompany(pr.Owner, "owner", pr.Label))
		}
		for _, c := range pr.Candidates {
			mp.Alternatives = append(mp.Alternatives, c.EntityID)
			if !seen[c.EntityID] {
				seen[c.EntityID] = true
				out.Companies = append(out.Companies, toMapCompany(c, "alternative", pr.Label))
			}
		}
		out.Products = append(out.Products, mp)
	}
	// Sort placed companies by distance ascending, unplaced last by name.
	sort.SliceStable(out.Companies, func(i, j int) bool {
		a, b := out.Companies[i], out.Companies[j]
		if a.Placed != b.Placed {
			return a.Placed
		}
		if a.Placed && a.Distance != nil && b.Distance != nil && *a.Distance != *b.Distance {
			return *a.Distance < *b.Distance
		}
		return a.Name < b.Name
	})
	return out
}

func toMapCompany(c CompanyScore, kind, product string) MapCompany {
	placed := c.Economy != nil || c.Choices != nil
	return MapCompany{
		EntityID: c.EntityID,
		Slug:     c.Slug,
		Name:     c.Name,
		Kind:     kind,
		Product:  product,
		Economy:  c.Economy,
		Choices:  c.Choices,
		Distance: c.Distance,
		Values:   c.Values,
		Placed:   placed,
	}
}

func buildCompanyScore(c CompanyInput, you db.PoliticalPosition) CompanyScore {
	cs := CompanyScore{
		EntityID: c.EntityID,
		Slug:     c.Slug,
		Name:     c.Name,
		Economy:  c.Economy,
		Choices:  c.Choices,
	}
	if c.ValuesScore != nil {
		v := int(math.Round(*c.ValuesScore))
		cs.Values = &v
	}
	if dist, ok := rollcall.Distance(you, db.PoliticalPosition{Economy: c.Economy, Choices: c.Choices}); ok {
		cl := rollcall.Closeness(dist)
		cs.Distance = &dist
		cs.Closeness = &cl
	}
	return cs
}

func computeFit(values, closeness *int, p float64) (*int, string) {
	switch {
	case values != nil && closeness != nil:
		f := int(math.Round((1.0-p)*float64(*values) + p*float64(*closeness)))
		basis := "both"
		if p == 0 {
			basis = "values"
		} else if p == 1 {
			basis = "politics"
		}
		return &f, basis
	case values != nil:
		v := *values
		return &v, "values"
	case closeness != nil:
		c := *closeness
		return &c, "politics"
	default:
		return nil, "none"
	}
}

func computeBalanceStep(
	key string,
	p float64,
	effectiveMode string,
	userHasPos bool,
	products []ProductReport,
	swapMinGain int,
	worstGap *narrative.GapSummary,
	polExtremes *narrative.PoliticsExtremes,
	narParents []narrative.ParentShare,
	narCfg *narrative.Config,
	hideOverallBelowTwo bool,
) BalanceStepResult {
	var fitSum, fitW, valSum, valW, polSum, polW float64
	var valCount int
	swaps := make([]SwapCard, 0, len(products))

	for _, pr := range products {
		uw := float64(UsageWeight(pr.Usage))
		ownerFit, basis := computeFit(pr.Owner.Values, pr.Owner.Closeness, p)
		if ownerFit != nil {
			fitSum += uw * float64(*ownerFit)
			fitW += uw
		}
		if pr.Owner.Values != nil {
			valSum += uw * float64(*pr.Owner.Values)
			valW += uw
			valCount++
		}
		if pr.Owner.Closeness != nil {
			polSum += uw * float64(*pr.Owner.Closeness)
			polW += uw
		}

		card := SwapCard{
			ItemID:      pr.ItemID,
			Product:     pr.Label,
			Usage:       pr.Usage,
			Category:    pr.Category,
			Kind:        "none",
			OwnerID:     pr.Owner.EntityID,
			OwnerSlug:   pr.Owner.Slug,
			OwnerName:   pr.Owner.Name,
			OwnerFit:    ownerFit,
			OwnerValues: pr.Owner.Values,
			OwnerClose:  pr.Owner.Closeness,
			FitBasis:    basis,
		}

		type scoredAlt struct {
			c   CompanyScore
			fit *int
		}
		var ranked []scoredAlt
		for _, c := range pr.Candidates {
			f, _ := computeFit(c.Values, c.Closeness, p)
			if f == nil {
				continue
			}
			ranked = append(ranked, scoredAlt{c: c, fit: f})
		}
		sort.SliceStable(ranked, func(i, j int) bool {
			fi, fj := *ranked[i].fit, *ranked[j].fit
			if fi != fj {
				return fi > fj
			}
			vi, vj := intOrNeg(ranked[i].c.Values), intOrNeg(ranked[j].c.Values)
			if vi != vj {
				return vi > vj
			}
			return ranked[i].c.Name < ranked[j].c.Name
		})

		if len(ranked) > 0 {
			best := ranked[0]
			bid := best.c.EntityID
			card.BestID = &bid
			card.BestSlug = best.c.Slug
			card.BestName = best.c.Name
			card.BestFit = best.fit
			card.BestValues = best.c.Values
			card.BestClose = best.c.Closeness
			if ownerFit != nil && best.fit != nil {
				card.Gain = *best.fit - *ownerFit
			}
			if ownerFit != nil && card.Gain >= swapMinGain {
				card.Kind = "swap"
				card.sortPriority = card.Gain * UsageWeight(pr.Usage)
			} else {
				card.Kind = "keep"
				card.sortPriority = card.Gain * UsageWeight(pr.Usage)
			}
			for _, o := range ranked[1:] {
				card.Others = append(card.Others, OtherAlt{
					EntityID:  o.c.EntityID,
					Slug:      o.c.Slug,
					Name:      o.c.Name,
					Fit:       o.fit,
					Values:    o.c.Values,
					Closeness: o.c.Closeness,
				})
			}
		}
		swaps = append(swaps, card)
	}

	// Sort: swap cards by gain*usage desc, then keep cards by gain*usage desc, then none cards.
	sort.SliceStable(swaps, func(i, j int) bool {
		ri, rj := kindOrder(swaps[i].Kind), kindOrder(swaps[j].Kind)
		if ri != rj {
			return ri < rj
		}
		if swaps[i].sortPriority != swaps[j].sortPriority {
			return swaps[i].sortPriority > swaps[j].sortPriority
		}
		return swaps[i].Product < swaps[j].Product
	})

	var overall OverallScores
	if fitW > 0 {
		v := int(math.Round(fitSum / fitW))
		overall.Fit = &v
	}
	if valW > 0 && (!hideOverallBelowTwo || valCount >= 2) {
		v := int(math.Round(valSum / valW))
		overall.Values = &v
	}
	if polW > 0 {
		v := int(math.Round(polSum / polW))
		overall.Closeness = &v
	}

	var bestSwap *narrative.SwapSummary
	var keeps []string
	for idx, sc := range swaps {
		if sc.Kind == "swap" && bestSwap == nil && sc.OwnerFit != nil && sc.BestFit != nil {
			bestSwap = &narrative.SwapSummary{
				Product:     sc.Product,
				Owner:       sc.OwnerName,
				FitNow:      *sc.OwnerFit,
				Alternative: sc.BestName,
				FitAlt:      *sc.BestFit,
				SwapIndex:   idx,
			}
		} else if sc.Kind == "keep" {
			keeps = append(keeps, sc.Product)
		}
	}

	var summary []narrative.Bullet
	if narCfg != nil {
		summary = narCfg.Build(narrative.Input{
			BalanceKey:          key,
			HasValues:           effectiveMode == "values" || effectiveMode == "both",
			HasPolitics:         effectiveMode == "politics" || effectiveMode == "both",
			UserHasPosition:     userHasPos,
			BestSwap:            bestSwap,
			KeepProducts:        keeps,
			Gap:                 worstGap,
			Politics:            polExtremes,
			MatchedProducts:     len(products),
			ParentConcentration: narParents,
		})
	}
	if summary == nil {
		summary = []narrative.Bullet{}
	}

	return BalanceStepResult{
		Overall: overall,
		Swaps:   swaps,
		Summary: summary,
	}
}

func kindOrder(k string) int {
	switch k {
	case "swap":
		return 0
	case "keep":
		return 1
	default:
		return 2
	}
}

func computeIssueBarsAndGap(products []ProductInput, weights map[string]float64, labels map[string]string, narCfg *narrative.Config) ([]IssueBar, *narrative.GapSummary) {
	type acc struct {
		sumWScore float64
		sumW      float64
		affected  int
		incCount  int
		sinceYr   int
	}
	byIssue := map[string]*acc{}
	for code, w := range weights {
		if w <= 0 {
			continue
		}
		for _, pr := range products {
			sc, ok := pr.IssueScores[code]
			if !ok {
				continue
			}
			a := byIssue[code]
			if a == nil {
				a = &acc{}
				byIssue[code] = a
			}
			uw := float64(UsageWeight(pr.Usage))
			a.sumWScore += uw * sc
			a.sumW += uw
			ic := pr.IssueIncCount[code]
			if ic > 0 {
				a.affected++
				a.incCount += ic
				yr := pr.IssueSinceYr[code]
				if yr > 0 && (a.sinceYr == 0 || yr < a.sinceYr) {
					a.sinceYr = yr
				}
			}
		}
	}

	bars := make([]IssueBar, 0, len(byIssue))
	for code, a := range byIssue {
		if a.sumW <= 0 {
			continue
		}
		lbl := labels[code]
		if lbl == "" {
			lbl = code
		}
		bars = append(bars, IssueBar{
			Issue: code,
			Label: lbl,
			Score: int(math.Round(a.sumWScore / a.sumW)),
		})
	}
	sort.Slice(bars, func(i, j int) bool {
		if bars[i].Score != bars[j].Score {
			return bars[i].Score < bars[j].Score
		}
		return bars[i].Issue < bars[j].Issue
	})

	gapBelow := 50
	if narCfg != nil && narCfg.GapScoreBelow > 0 {
		gapBelow = int(narCfg.GapScoreBelow)
	}
	var gap *narrative.GapSummary
	for idx, b := range bars {
		if b.Score >= gapBelow {
			break
		}
		a := byIssue[b.Issue]
		if a == nil || a.incCount == 0 {
			continue
		}
		yr := a.sinceYr
		if yr == 0 {
			yr = time.Now().Year() - 5
		}
		gap = &narrative.GapSummary{
			IssueLabel:       b.Label,
			ProductsAffected: a.affected,
			ProductsTotal:    len(products),
			IncidentCount:    a.incCount,
			SinceYear:        yr,
			BarIndex:         idx,
		}
		break
	}
	return bars, gap
}

func computeParentConcentration(products []ProductInput) []ParentConcentration {
	type pAcc struct {
		id   uuid.UUID
		slug string
		name string
		w    float64
	}
	totals := map[uuid.UUID]*pAcc{}
	var sumW float64
	for _, pr := range products {
		uw := float64(UsageWeight(pr.Usage))
		sumW += uw
		a := totals[pr.Owner.EntityID]
		if a == nil {
			a = &pAcc{id: pr.Owner.EntityID, slug: pr.Owner.Slug, name: pr.Owner.Name}
			totals[pr.Owner.EntityID] = a
		}
		a.w += uw
	}
	if sumW <= 0 {
		return []ParentConcentration{}
	}
	out := make([]ParentConcentration, 0, len(totals))
	for _, a := range totals {
		out = append(out, ParentConcentration{
			EntityID: a.id,
			Slug:     a.slug,
			Name:     a.name,
			Share:    math.Round((a.w/sumW)*100) / 100,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Share != out[j].Share {
			return out[i].Share > out[j].Share
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func snapBalance(b float64, effectiveMode string) float64 {
	if effectiveMode == "values" {
		return 0
	}
	if effectiveMode == "politics" {
		return 1
	}
	steps := []float64{0, 0.25, 0.5, 0.75, 1}
	best := 0.5
	bestDiff := 2.0
	for _, s := range steps {
		d := math.Abs(b - s)
		if d < bestDiff {
			bestDiff = d
			best = s
		}
	}
	return best
}

func intOrNeg(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

func nonNilLineage(in []LineageNode) []LineageNode {
	if in == nil {
		return []LineageNode{}
	}
	return in
}

func nonNilIncidents(in []IncidentChip) []IncidentChip {
	if in == nil {
		return []IncidentChip{}
	}
	return in
}
