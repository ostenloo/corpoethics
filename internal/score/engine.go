package score

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
)

// batchSize is how many entities are scored per round trip. Each batch costs four
// queries regardless of size, so this trades memory for query count.
const batchSize = 200

// Runner computes and stores scores. Now is injectable so tests get a fixed clock
// and golden numbers stay stable.
type Runner struct {
	DB           *db.DB
	Cfg          *Config
	IssueSources map[string][]string
	IssueCodes   []string
	Log          *slog.Logger
	Now          func() time.Time
}

// NewRunner builds a runner with the real clock.
func NewRunner(d *db.DB, cfg *Config, issueSources map[string][]string, issueCodes []string, log *slog.Logger) *Runner {
	return &Runner{
		DB: d, Cfg: cfg, IssueSources: issueSources, IssueCodes: issueCodes,
		Log: log, Now: time.Now,
	}
}

// RescoreAll recomputes every entity that has any score row, plus every entity named
// on an incident. It is the nightly job (5.7).
func (r *Runner) RescoreAll(ctx context.Context) (int, error) {
	ids, err := r.DB.EntitiesWithScores(ctx)
	if err != nil {
		return 0, err
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		seen[id] = true
	}
	// An entity scored for the first time has no score row yet.
	kinds, err := r.DB.AllScorableEntities(ctx)
	if err != nil {
		return 0, err
	}
	for _, id := range kinds {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return r.Rescore(ctx, ids)
}

// Rescore recomputes the given entities and then refreshes the display percentiles.
// Percentiles are global by (issue, industry), so they are recomputed whenever any
// score changes.
func (r *Runner) Rescore(ctx context.Context, ids []uuid.UUID) (int, error) {
	active, err := r.activeSources(ctx)
	if err != nil {
		return 0, fmt.Errorf("load active sources: %w", err)
	}
	total := 0
	for start := 0; start < len(ids); start += batchSize {
		end := min(start+batchSize, len(ids))
		n, err := r.rescoreBatch(ctx, ids[start:end], active)
		if err != nil {
			return total, err
		}
		total += n
	}
	if err := r.DB.RecomputeDisplayScores(ctx, r.Cfg.Blend.IncidentWeight, r.Cfg.Blend.RatingWeight); err != nil {
		return total, fmt.Errorf("recompute display scores: %w", err)
	}
	return total, nil
}

// activeSources returns the set of sources that have completed at least one
// successful run. A source that has never run cannot have checked any company, so
// its issues must report coverage "none" rather than a clean score (6.4).
func (r *Runner) activeSources(ctx context.Context) (map[string]bool, error) {
	srcs, err := r.DB.ListSources(ctx)
	if err != nil {
		return nil, err
	}
	active := make(map[string]bool, len(srcs))
	for _, s := range srcs {
		if s.LastSuccessAt != nil {
			active[s.Name] = true
		}
	}
	return active, nil
}

func (r *Runner) rescoreBatch(ctx context.Context, ids []uuid.UUID, active map[string]bool) (int, error) {
	asOf := r.Now()

	descByAncestor, err := r.DB.DescendantsOfMany(ctx, ids)
	if err != nil {
		return 0, fmt.Errorf("load closure: %w", err)
	}

	// Every entity whose incidents can contribute to any score in this batch.
	needed := map[uuid.UUID]bool{}
	for _, id := range ids {
		needed[id] = true
		for _, d := range descByAncestor[id] {
			needed[d.ID] = true
		}
	}
	all := make([]uuid.UUID, 0, len(needed))
	for id := range needed {
		all = append(all, id)
	}

	inputs, err := r.DB.ScoringInputs(ctx, all)
	if err != nil {
		return 0, fmt.Errorf("load scoring inputs: %w", err)
	}
	evidence, err := r.DB.EvidenceCounts(ctx, all)
	if err != nil {
		return 0, fmt.Errorf("load evidence counts: %w", err)
	}
	facts, err := r.DB.GetEntities(ctx, ids)
	if err != nil {
		return 0, fmt.Errorf("load entity facts: %w", err)
	}
	universe, err := r.DB.UniverseFlags(ctx, ids)
	if err != nil {
		return 0, fmt.Errorf("load coverage universe: %w", err)
	}
	ratingsByEntity, err := r.DB.RatingsForEntities(ctx, ids)
	if err != nil {
		return 0, fmt.Errorf("load ratings: %w", err)
	}

	// Index the incident rows by the entity they are attached to.
	byEntity := map[uuid.UUID][]db.ScoringInput{}
	for _, in := range inputs {
		byEntity[in.EntityID] = append(byEntity[in.EntityID], in)
	}

	metricNormUpdates := map[int64]float64{}
	toStore := make([]db.IssueScore, 0, len(ids)*len(r.IssueCodes))
	for _, id := range ids {
		entity, ok := facts[id]
		if !ok {
			continue // deleted between listing and scoring
		}
		rows := r.scoreEntity(entity, descByAncestor[id], byEntity, evidence,
			ratingsByEntity[id], universe[id], active, asOf, metricNormUpdates)
		toStore = append(toStore, rows...)
	}
	if err := r.DB.UpdateRatingNormalizedValues(ctx, metricNormUpdates); err != nil {
		return 0, fmt.Errorf("store metric normalizations: %w", err)
	}
	if err := r.DB.UpsertIssueScores(ctx, toStore); err != nil {
		return 0, fmt.Errorf("store score batch: %w", err)
	}
	return len(ids), nil
}

// issueTally accumulates one (entity, issue) score.
type issueTally struct {
	own       float64
	rolled    float64
	incidents map[uuid.UUID]bool
	evidence  int
}

// scoreEntity computes every issue row for one entity: own points, points rolled up
// from controlled descendants, size normalization and coverage (6.3, 6.4).
func (r *Runner) scoreEntity(
	e db.Entity,
	descendants []db.Descendant,
	byEntity map[uuid.UUID][]db.ScoringInput,
	evidence map[db.EntityIssueKey]int,
	ratings []db.Rating,
	universe db.Universe,
	active map[string]bool,
	asOf time.Time,
	metricNormUpdates map[int64]float64,
) []db.IssueScore {
	tallies := map[string]*issueTally{}
	tally := func(issue string) *issueTally {
		if t, ok := tallies[issue]; ok {
			return t
		}
		t := &issueTally{incidents: map[uuid.UUID]bool{}}
		tallies[issue] = t
		return t
	}

	// The entity's own incidents count in full, except a franchisee's: a franchise
	// operator's violation is linked to the brand but discounted, wherever in the
	// chain the brand sits (5.3, 6.3).
	for _, in := range byEntity[e.ID] {
		w := r.Cfg.RollupWeight(in.Role, in.AnnouncedOn, nil)
		if w == 0 {
			continue
		}
		p := w * r.Cfg.Points(in.Severity, in.Status, in.AnnouncedOn, asOf) * sourceVerificationFactor(in.Via, in.SourceVerified)
		t := tally(in.IssueCode)
		t.own += p
		t.rolled += p
		t.incidents[in.IncidentID] = true
	}
	t0 := db.EntityIssueKey{EntityID: e.ID}
	for issue, t := range tallies {
		t0.IssueCode = issue
		t.evidence += evidence[t0]
	}

	// Controlled descendants roll up, each weighted by role and acquisition date.
	for _, d := range descendants {
		if d.ID == e.ID {
			continue
		}
		for _, in := range byEntity[d.ID] {
			w := r.Cfg.RollupWeight(in.Role, in.AnnouncedOn, d.AcquiredOn)
			if w == 0 {
				continue
			}
			p := r.Cfg.Points(in.Severity, in.Status, in.AnnouncedOn, asOf) * sourceVerificationFactor(in.Via, in.SourceVerified)
			t := tally(in.IssueCode)
			t.rolled += w * p
			t.incidents[in.IncidentID] = true
			t.evidence += evidence[db.EntityIssueKey{EntityID: d.ID, IssueCode: in.IssueCode}]
		}
	}

	divisor, sizeKnown := r.Cfg.SizeDivisor(e.RevenueUSD, e.Employees)

	// Collect non-incident signals per issue (spec v2 §B.2). Certifications
	// (basis = 'certification', e.g. B Corp) are excluded and never offset harms.
	hasMetric := map[string]bool{}
	ratingScoreByIssue := computeRatingScores(ratings)
	for _, rt := range ratings {
		if rt.Basis != db.RatingBasisMetric || rt.IssueCode == nil || rt.Value == nil {
			continue
		}
		hasMetric[*rt.IssueCode] = true
		if metricNormUpdates != nil && rt.ID > 0 && rt.NormalizedValue == nil {
			metricNormUpdates[rt.ID] = NormalizeMetric(*rt.Value, e.RevenueUSD, e.Employees, r.Cfg.SizeNorm)
		}
	}

	// Every issue in the taxonomy gets a row, so an uncovered issue is reported as
	// coverage "none" rather than being absent from the response (6.4).
	out := make([]db.IssueScore, 0, len(r.IssueCodes))
	for _, issue := range r.IssueCodes {
		t := tallies[issue]
		if t == nil {
			t = &issueTally{incidents: map[uuid.UUID]bool{}}
		}
		coverage := r.coverage(issue, universe, active, len(t.incidents), t.evidence)

		row := db.IssueScore{
			EntityID:       e.ID,
			IssueCode:      issue,
			IncidentCount:  len(t.incidents),
			EvidenceCount:  t.evidence,
			Coverage:       coverage,
			SizeUnknown:    !sizeKnown,
			Basis:          db.BasisIncidents,
			ScoringVersion: r.Cfg.Version,
		}
		if coverage != db.CoverageNone {
			own, rolled := t.own, t.rolled
			normalized := rolled / divisor
			row.OwnScore, row.RolledScore, row.Normalized = &own, &rolled, &normalized
		}

		// Attach rating or metric signal if present (spec v2 §B.2).
		rScore, hasRating := ratingScoreByIssue[issue]
		metricPresent := hasMetric[issue]
		if hasRating {
			v := rScore
			row.RatingComponent = &v
		}
		if hasRating || metricPresent {
			if coverage == db.CoverageNone {
				// With only a metric or rating, coverage is thin and the signal stands alone.
				row.Coverage = db.CoverageThin
				if metricPresent {
					row.Basis = db.BasisMetric
				} else {
					row.Basis = db.BasisRating
				}
			} else {
				row.Basis = db.BasisBlend
			}
		}

		// display_score is filled by the SQL percentile & blend pass; `none` keeps null.
		out = append(out, row)
	}
	return out
}

// MapRatingTo100 linearly maps a benchmark score onto 0–100 using its stated scale
// and direction (spec v2 §B.2). Returns false if the rating has no valid scale.
func MapRatingTo100(value, scaleMin, scaleMax float64, higherIsBetter bool) (float64, bool) {
	if scaleMax <= scaleMin {
		return 0, false
	}
	frac := (value - scaleMin) / (scaleMax - scaleMin)
	if frac < 0 {
		frac = 0
	} else if frac > 1 {
		frac = 1
	}
	if !higherIsBetter {
		frac = 1 - frac
	}
	return math.Round(frac * 100), true
}

// NormalizeMetric normalizes a raw metric (e.g. GHGRP tonnes CO2e) per $B revenue
// (or fallback employees / 10,000) before industry percentile ranking (spec v2 §B.2).
func NormalizeMetric(value float64, revenueUSD *float64, employees *int, sn SizeNorm) float64 {
	if revenueUSD != nil && *revenueUSD > 0 {
		revB := *revenueUSD / 1e9
		if revB < 0.01 {
			revB = 0.01
		}
		return value / revB
	}
	if employees != nil && *employees > 0 && sn.EmployeesPerBillion > 0 {
		revB := float64(*employees) / sn.EmployeesPerBillion
		if revB < 0.01 {
			revB = 0.01
		}
		return value / revB
	}
	return value
}

// BlendScore combines an incident component and a metric/rating component using the
// configured weights (spec v2 §B.2).
func (c *Config) BlendScore(incidentScore, ratingScore *float64) *float64 {
	switch {
	case incidentScore != nil && ratingScore != nil:
		v := math.Round(*incidentScore*c.Blend.IncidentWeight + *ratingScore*c.Blend.RatingWeight)
		return &v
	case incidentScore != nil:
		v := math.Round(*incidentScore)
		return &v
	case ratingScore != nil:
		v := math.Round(*ratingScore)
		return &v
	default:
		return nil
	}
}

// computeRatingScores averages the latest mapped 0–100 score per metric for each
// issue across basis='rating' rows. Certifications are never included.
func computeRatingScores(ratings []db.Rating) map[string]float64 {
	type key struct {
		issue  string
		metric string
	}
	type latest struct {
		year  int
		score float64
	}
	best := map[key]latest{}
	for _, r := range ratings {
		if r.Basis != db.RatingBasisRating || r.IssueCode == nil ||
			r.Value == nil || r.ScaleMin == nil || r.ScaleMax == nil {
			continue
		}
		sc, ok := MapRatingTo100(*r.Value, *r.ScaleMin, *r.ScaleMax, r.HigherIsBetter)
		if !ok {
			continue
		}
		yr := 0
		if r.Year != nil {
			yr = *r.Year
		}
		k := key{issue: *r.IssueCode, metric: r.Metric}
		if prev, exists := best[k]; !exists || yr >= prev.year {
			best[k] = latest{year: yr, score: sc}
		}
	}
	sums := map[string]float64{}
	counts := map[string]int{}
	for k, v := range best {
		sums[k.issue] += v.score
		counts[k.issue]++
	}
	out := make(map[string]float64, len(sums))
	for iss, sum := range sums {
		out[iss] = math.Round(sum / float64(counts[iss]))
	}
	return out
}

// coverage decides whether this (entity, issue) pair was actually looked at (6.4).
//
//   - none: no covering v1 source has actually succeeded yet, or nothing places the
//     entity inside a covering source's universe. The API returns a null score,
//     never 100.
//   - good: the entity is directly in the universe (a US country code or a US
//     registration identifier), so finding no incidents is real evidence; or
//     membership is inferred but corroborated by more than one evidence row.
//   - thin: membership is only inferred, so silence proves little.
func (r *Runner) coverage(issue string, u db.Universe, active map[string]bool, incidents, evidence int) string {
	hasActiveSource := false
	for _, src := range r.IssueSources[issue] {
		if active[src] {
			hasActiveSource = true
			break
		}
	}
	if !hasActiveSource {
		// An entity with verified incidents (e.g. from Wikipedia, agency press releases,
		// or a partial structured walk like WHD) gets thin coverage so real harm is
		// never hidden; companies with zero incidents stay "none" (never fake clean 100).
		if incidents > 0 {
			return db.CoverageThin
		}
		return db.CoverageNone
	}
	inferred := u.USDescendant || incidents > 0
	if !u.Direct() && !inferred {
		return db.CoverageNone
	}
	if u.Direct() {
		return db.CoverageGood
	}
	if evidence > r.Cfg.Coverage.ThinMaxEvidence {
		return db.CoverageGood
	}
	return db.CoverageThin
}

// sourceVerificationFactor applies spec v2 §A.4: Wikipedia-extracted incidents whose
// cited primary source could not be verified score at 0.5x.
func sourceVerificationFactor(via *string, verified bool) float64 {
	if via != nil && *via == "wikipedia" && !verified {
		return 0.5
	}
	return 1.0
}

// DisplayFromNormalized is the display formula applied in SQL, repeated here so unit
// tests can assert the shape: 100 minus the percentile, higher is cleaner (6.3).
func DisplayFromNormalized(percentile float64) float64 {
	return math.Round(100 - 100*percentile)
}
