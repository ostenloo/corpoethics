package rollcall

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/seed"
)

// AxisScores computes a position (-100..100) on each axis from a map of
// bill_id -> "yea" | "nay" | "unsure" using the spec v7 §4.2 formula:
//
//   signed value = (+1 for yea, -1 for nay) * bill.YeaDirection
//   axis score   = mean(signed value over answered bills on axis) * 100
//
// Called for BOTH readers and lawmakers so their positions are literally comparable.
// Requires at least two answered ("yea" or "nay") bills on an axis to place it.
func AxisScores(votes map[string]string, bills []seed.QuizBill) db.PoliticalPosition {
	sums := map[string]float64{}
	counts := map[string]int{}
	for _, b := range bills {
		raw, ok := votes[b.ID]
		if !ok {
			continue
		}
		var sign float64
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "yea", "yes":
			sign = 1
		case "nay", "no":
			sign = -1
		default:
			continue // "unsure" or blank contributes nothing
		}
		sums[b.Axis] += sign * float64(b.YeaDirection)
		counts[b.Axis]++
	}
	var pos db.PoliticalPosition
	if counts["economy"] >= 2 {
		v := math.Round((sums["economy"]/float64(counts["economy"]))*1000) / 10
		pos.Economy = &v
	}
	if counts["choices"] >= 2 {
		v := math.Round((sums["choices"]/float64(counts["choices"]))*1000) / 10
		pos.Choices = &v
	}
	return pos
}

// LawmakerBillVotes builds each lawmaker's bill_id -> "yea"|"nay" map from raw
// roll-call member votes (keyed by "congress|chamber|roll" -> bioguide -> vote).
func LawmakerBillVotes(bills []seed.QuizBill, votesByKey map[string]map[string]string) map[string]map[string]string {
	out := map[string]map[string]string{}
	for _, b := range bills {
		for _, vr := range b.Votes {
			key := fmt.Sprintf("%d|%s|%d", vr.Congress, vr.Chamber, vr.Roll)
			for bg, v := range votesByKey[key] {
				if v != "yea" && v != "nay" {
					continue
				}
				if out[bg] == nil {
					out[bg] = map[string]string{}
				}
				out[bg][b.ID] = v
			}
		}
	}
	return out
}

// LawmakerBillAxisScores computes lawmaker axis scores using the shared AxisScores function.
func LawmakerBillAxisScores(bills []seed.QuizBill, votesByKey map[string]map[string]string) map[string]map[string]float64 {
	byLawmaker := LawmakerBillVotes(bills, votesByKey)
	out := map[string]map[string]float64{
		"economy": {},
		"choices": {},
	}
	for bg, votes := range byLawmaker {
		pos := AxisScores(votes, bills)
		if pos.Economy != nil {
			out["economy"][bg] = *pos.Economy
		}
		if pos.Choices != nil {
			out["choices"][bg] = *pos.Choices
		}
	}
	return out
}

// ComputeCompanyPositionsFromBills recomputes company_political_positions (PAC + employee bases)
// and company_bill_votes from seed/quiz_bills.yaml (spec v7 §4.2 & §4.3).
func ComputeCompanyPositionsFromBills(ctx context.Context, d *db.DB, bills []seed.QuizBill, cycleFrom, cycleTo int, maxSD float64, log *slog.Logger) (ThresholdReport, error) {
	if maxSD <= 0 {
		maxSD = DefaultMaxSD
	}
	votesByKey := map[string]map[string]string{}
	for _, b := range bills {
		for _, vr := range b.Votes {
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

	lawmakerVotes := LawmakerBillVotes(bills, votesByKey)
	lawmakerScores := LawmakerBillAxisScores(bills, votesByKey)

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

	// Precompute per-company PAC dollar split (yea_usd / nay_usd) per bill (spec v7 §4.3).
	if err := d.ClearCompanyBillVotes(ctx); err != nil {
		return rep, err
	}
	type parentBillKey struct {
		parent uuid.UUID
		billID string
	}
	type split struct {
		yea float64
		nay float64
	}
	billSplits := map[parentBillKey]*split{}
	for _, f := range pacFlows {
		if f.TotalUSD <= 0 {
			continue
		}
		bv := lawmakerVotes[f.BioguideID]
		for billID, v := range bv {
			k := parentBillKey{parent: f.ParentID, billID: billID}
			s := billSplits[k]
			if s == nil {
				s = &split{}
				billSplits[k] = s
			}
			if v == "yea" {
				s.yea += f.TotalUSD
			} else if v == "nay" {
				s.nay += f.TotalUSD
			}
		}
	}
	billRows := 0
	for k, s := range billSplits {
		if s.yea <= 0 && s.nay <= 0 {
			continue
		}
		if err := d.UpsertCompanyBillVote(ctx, db.CompanyBillVote{
			EntityID:  k.parent,
			BillID:    k.billID,
			YeaUSD:    s.yea,
			NayUSD:    s.nay,
			CycleFrom: cycleFrom,
			CycleTo:   cycleTo,
		}); err != nil {
			return rep, err
		}
		billRows++
	}

	if log != nil {
		log.Info("company political positions computed from bills",
			"pac_stored", rep.Stored,
			"employee_stored", empRep.Stored,
			"company_bill_votes", billRows,
			"pass_sd10", rep.PassSD10,
			"pass_sd15", rep.PassSD15,
			"pass_sd20", rep.PassSD20,
			"too_few_recipients", rep.TooFewRecip,
			"max_sd", maxSD,
		)
	}
	return rep, nil
}
