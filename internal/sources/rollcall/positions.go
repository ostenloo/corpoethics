package rollcall

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/seed"
)

const (
	// MinMappedRecipients is the minimum number of distinct lawmakers with mapped
	// votes a company must have funded on an axis to receive a position (spec v3).
	MinMappedRecipients = 3
	// BootstrapIterations is the number of weighted resamples used to compute position_sd.
	BootstrapIterations = 200
	// DefaultMaxSD is the default maximum bootstrap standard deviation (POLITICS_MAX_SD).
	DefaultMaxSD = 15.0
)

// DefaultMaxSDFromEnv reads POLITICS_MAX_SD (default 15.0).
func DefaultMaxSDFromEnv() float64 {
	if raw := os.Getenv("POLITICS_MAX_SD"); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v > 0 {
			return v
		}
	}
	return DefaultMaxSD
}

// UserPosition computes the user's position on each axis (-100..100) from their
// answers to political statements (spec v3). Answers are integers in [-2, 2] or
// "skip" (excluded). An axis requires at least 2 non-skipped answers to be placed.
func UserPosition(statements []seed.QuizPoliticsStatement, answers map[string]any) db.PoliticalPosition {
	byID := make(map[string]seed.QuizPoliticsStatement, len(statements))
	for _, st := range statements {
		byID[st.ID] = st
	}
	sums := map[string]float64{}
	counts := map[string]int{}
	for id, raw := range answers {
		st, ok := byID[id]
		if !ok {
			continue
		}
		val, ok := parseAnswerInt(raw)
		if !ok {
			continue // skipped
		}
		sums[st.Axis] += float64(val * st.AgreeDirection)
		counts[st.Axis]++
	}
	var pos db.PoliticalPosition
	if counts["economy"] >= 2 {
		v := math.Round(50.0 * (sums["economy"] / float64(counts["economy"])))
		pos.Economy = &v
	}
	if counts["choices"] >= 2 {
		v := math.Round(50.0 * (sums["choices"] / float64(counts["choices"])))
		pos.Choices = &v
	}
	return pos
}

func parseAnswerInt(raw any) (int, bool) {
	switch v := raw.(type) {
	case int:
		if v >= -2 && v <= 2 {
			return v, true
		}
	case int64:
		if v >= -2 && v <= 2 {
			return int(v), true
		}
	case float64:
		iv := int(math.Round(v))
		if iv >= -2 && iv <= 2 && math.Abs(v-float64(iv)) < 1e-6 {
			return iv, true
		}
	case json.Number:
		if iv, err := v.Int64(); err == nil && iv >= -2 && iv <= 2 {
			return int(iv), true
		}
	case string:
		if strings.EqualFold(strings.TrimSpace(v), "skip") || strings.TrimSpace(v) == "" {
			return 0, false
		}
		if iv, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && iv >= -2 && iv <= 2 {
			return iv, true
		}
	}
	return 0, false
}

// Distance computes the Euclidean distance between two positions on the axes both
// share, rounded to whole points. Returns (0, false) if they share no axis.
func Distance(a, b db.PoliticalPosition) (int, bool) {
	var sq float64
	shared := 0
	if a.Economy != nil && b.Economy != nil {
		d := *a.Economy - *b.Economy
		sq += d * d
		shared++
	}
	if a.Choices != nil && b.Choices != nil {
		d := *a.Choices - *b.Choices
		sq += d * d
		shared++
	}
	if shared == 0 {
		return 0, false
	}
	return int(math.Round(math.Sqrt(sq))), true
}

// Closeness converts distance in map points to 0..100 closeness: max(0, 100 - d).
func Closeness(dist int) int {
	c := 100 - dist
	if c < 0 {
		return 0
	}
	return c
}

// RecipientScore is one lawmaker's signed vote score (-100..100) and dollars received.
type RecipientScore struct {
	BioguideID string
	Score      float64
	Dollars    float64
}

// LawmakerAxisScores computes each lawmaker's average signed score (-100..100) on
// each axis from mapped roll-call votes.
// votesByKey maps "congress|chamber|roll" -> bioguide_id -> "yea"|"nay"|...
func LawmakerAxisScores(statements []seed.QuizPoliticsStatement, votesByKey map[string]map[string]string) map[string]map[string]float64 {
	// axis -> bioguide -> [sum, count]
	type acc struct {
		sum   float64
		count int
	}
	totals := map[string]map[string]*acc{
		"economy": {},
		"choices": {},
	}
	for _, st := range statements {
		for _, vr := range st.Votes {
			key := fmt.Sprintf("%d|%s|%d", vr.Congress, vr.Chamber, vr.Roll)
			mv := votesByKey[key]
			for bg, vote := range mv {
				var voteDir float64
				switch vote {
				case "yea":
					if vr.YeaMeans == "agree" {
						voteDir = 1
					} else {
						voteDir = -1
					}
				case "nay":
					if vr.YeaMeans == "agree" {
						voteDir = -1
					} else {
						voteDir = 1
					}
				default:
					continue
				}
				score := voteDir * float64(st.AgreeDirection) * 100.0
				a := totals[st.Axis][bg]
				if a == nil {
					a = &acc{}
					totals[st.Axis][bg] = a
				}
				a.sum += score
				a.count++
			}
		}
	}
	out := map[string]map[string]float64{
		"economy": {},
		"choices": {},
	}
	for axis, m := range totals {
		for bg, a := range m {
			if a.count > 0 {
				out[axis][bg] = a.sum / float64(a.count)
			}
		}
	}
	return out
}

// WeightedPositionAndSD computes the dollar-weighted mean position and a
// deterministic 200-iteration weighted bootstrap standard deviation over recipients.
func WeightedPositionAndSD(recipients []RecipientScore, seedKey uint64) (mean float64, sd float64, totalUSD float64) {
	if len(recipients) == 0 {
		return 0, 0, 0
	}
	// Sort for deterministic CDF order.
	sorted := make([]RecipientScore, len(recipients))
	copy(sorted, recipients)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].BioguideID < sorted[j].BioguideID })

	cdf := make([]float64, len(sorted))
	var wSum float64
	for i, r := range sorted {
		if r.Dollars <= 0 {
			continue
		}
		totalUSD += r.Dollars
		wSum += r.Dollars * r.Score
		cdf[i] = totalUSD
	}
	if totalUSD <= 0 {
		return 0, 0, 0
	}
	mean = wSum / totalUSD
	if len(sorted) == 1 {
		return mean, 0, totalUSD
	}

	rng := rand.New(rand.NewPCG(seedKey, 0x9e3779b97f4a7c15))
	n := len(sorted)
	samples := make([]float64, BootstrapIterations)
	for iter := 0; iter < BootstrapIterations; iter++ {
		var s float64
		for k := 0; k < n; k++ {
			u := rng.Float64() * totalUSD
			idx := sort.Search(n, func(i int) bool { return cdf[i] >= u })
			if idx >= n {
				idx = n - 1
			}
			s += sorted[idx].Score
		}
		samples[iter] = s / float64(n)
	}
	var mBoot float64
	for _, x := range samples {
		mBoot += x
	}
	mBoot /= float64(len(samples))
	var varSum float64
	for _, x := range samples {
		d := x - mBoot
		varSum += d * d
	}
	sd = math.Sqrt(varSum / float64(len(samples)))
	return mean, sd, totalUSD
}

// ThresholdReport summarizes placement threshold diagnostics (spec v3).
type ThresholdReport struct {
	Stored      int
	PassSD10    int
	PassSD15    int
	PassSD20    int
	TooFewRecip int
}

// ComputeCompanyPositions computes and persists company_political_positions for all
// ultimate parents with mapped FEC candidate flows across [cycleFrom, cycleTo].
func ComputeCompanyPositions(ctx context.Context, d *db.DB, statements []seed.QuizPoliticsStatement, cycleFrom, cycleTo int, maxSD float64, log *slog.Logger) (ThresholdReport, error) {
	if maxSD <= 0 {
		maxSD = DefaultMaxSD
	}
	votesByKey := map[string]map[string]string{}
	for _, st := range statements {
		for _, vr := range st.Votes {
			key := fmt.Sprintf("%d|%s|%d", vr.Congress, vr.Chamber, vr.Roll)
			if _, ok := votesByKey[key]; ok {
				continue
			}
			mv, err := d.MemberVotesForRollCall(ctx, vr.Congress, vr.Chamber, vr.Roll)
			if err != nil {
				return ThresholdReport{}, err
			}
			votesByKey[key] = mv
		}
	}
	lawmakerScores := LawmakerAxisScores(statements, votesByKey)

	if err := d.ClearCompanyPoliticalPositions(ctx); err != nil {
		return ThresholdReport{}, err
	}

	computeForBasis := func(basis string, flows []db.ParentLawmakerFlow) (ThresholdReport, error) {
		byParent := map[uuid.UUID][]db.ParentLawmakerFlow{}
		for _, f := range flows {
			byParent[f.ParentID] = append(byParent[f.ParentID], f)
		}
		var rep ThresholdReport
		for parentID, pFlows := range byParent {
			for _, axis := range []string{"economy", "choices"} {
				scores := lawmakerScores[axis]
				var recips []RecipientScore
				for _, f := range pFlows {
					sc, ok := scores[f.BioguideID]
					if !ok || f.TotalUSD <= 0 {
						continue
					}
					recips = append(recips, RecipientScore{
						BioguideID: f.BioguideID,
						Score:      sc,
						Dollars:    f.TotalUSD,
					})
				}
				if len(recips) < MinMappedRecipients {
					rep.TooFewRecip++
					continue
				}
				seedKey := uint64(parentID[0])<<56 | uint64(parentID[1])<<48 | uint64(parentID[2])<<40 |
					uint64(parentID[3])<<32 | uint64(len(axis))
				mean, sd, totalUSD := WeightedPositionAndSD(recips, seedKey)
				if sd <= 10 {
					rep.PassSD10++
				}
				if sd <= 15 {
					rep.PassSD15++
				}
				if sd <= 20 {
					rep.PassSD20++
				}
				if sd > maxSD {
					continue
				}
				if err := d.UpsertCompanyPoliticalPosition(ctx, db.CompanyPoliticalPosition{
					EntityID:        parentID,
					Axis:            axis,
					Basis:           basis,
					Position:        math.Round(mean*10) / 10,
					PositionSD:      math.Round(sd*10) / 10,
					RecipientsCount: len(recips),
					DollarsMapped:   totalUSD,
					CycleFrom:       cycleFrom,
					CycleTo:         cycleTo,
				}); err != nil {
					return rep, err
				}
				rep.Stored++
			}
		}
		return rep, nil
	}

	pacFlows, err := d.PACCandidateFlowsByParent(ctx, cycleFrom, cycleTo)
	if err != nil {
		return ThresholdReport{}, err
	}
	rep, err := computeForBasis(db.PoliticsBasisPAC, pacFlows)
	if err != nil {
		return rep, err
	}

	empFlows, err := d.EmployeeCandidateFlowsByParent(ctx, cycleFrom, cycleTo)
	if err != nil {
		return rep, err
	}
	empRep, err := computeForBasis(db.PoliticsBasisEmployee, empFlows)
	if err != nil {
		return rep, err
	}

	if log != nil {
		log.Info("company political positions computed",
			"pac_stored", rep.Stored,
			"employee_stored", empRep.Stored,
			"pass_sd10", rep.PassSD10,
			"pass_sd15", rep.PassSD15,
			"pass_sd20", rep.PassSD20,
			"too_few_recipients", rep.TooFewRecip,
			"max_sd", maxSD,
		)
	}
	return rep, nil
}
