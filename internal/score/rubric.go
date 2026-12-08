package score

import (
	"fmt"
	"math"
	"time"
)

// Facts are the structured fields a source extracted from one record. The rubric
// reads only these, so severity is reproducible from the record itself rather than
// from anyone's judgement (6.2).
type Facts struct {
	PenaltyUSD          *float64
	AffectedCount       *int
	Deaths              int
	SeriousInjuries     int
	CriminalConviction  bool // conviction or guilty plea
	ForcedOrChildLabor  bool
	OSHAWillfulOrRepeat bool
	OSHASerious         bool
	SanctionsListing    bool
}

// Severity returns the severity level and the rubric rule that set it. Severity is
// the highest rule that matches, evaluated 5 down to 1 (6.2).
func (c *Config) Severity(f Facts) (level int, basis string) {
	penalty := 0.0
	if f.PenaltyUSD != nil {
		penalty = *f.PenaltyUSD
	}
	affected := 0
	if f.AffectedCount != nil {
		affected = *f.AffectedCount
	}
	r := c.SeverityRules

	switch {
	case r.Level5.Deaths && f.Deaths > 0:
		return 5, fmt.Sprintf("5:deaths=%d", f.Deaths)
	case r.Level5.CriminalConviction && f.CriminalConviction:
		return 5, "5:criminal_conviction_or_guilty_plea"
	case r.Level5.ForcedOrChildLabor && f.ForcedOrChildLabor:
		return 5, "5:forced_or_child_labor"
	case r.Level5.PenaltyUSDMin > 0 && penalty >= r.Level5.PenaltyUSDMin:
		return 5, fmt.Sprintf("5:penalty>=%.0f", r.Level5.PenaltyUSDMin)
	case r.Level5.AffectedCountMin > 0 && affected >= r.Level5.AffectedCountMin:
		return 5, fmt.Sprintf("5:affected>=%d", r.Level5.AffectedCountMin)

	case r.Level4.OSHAWillfulOrRepeat && f.OSHAWillfulOrRepeat:
		return 4, "4:osha_willful_or_repeat"
	case f.SanctionsListing:
		return 4, "4:sanctions_listing"
	case r.Level4.SeriousInjuries && f.SeriousInjuries > 0:
		return 4, fmt.Sprintf("4:serious_injuries=%d", f.SeriousInjuries)
	case penalty >= r.Level4.PenaltyUSDMin && penalty < r.Level4.PenaltyUSDMax:
		return 4, fmt.Sprintf("4:penalty>=%.0f", r.Level4.PenaltyUSDMin)
	case affected >= r.Level4.AffectedCountMin && affected < r.Level4.AffectedCountMax:
		return 4, fmt.Sprintf("4:affected>=%d", r.Level4.AffectedCountMin)

	case f.OSHASerious && penalty >= r.Level3.OSHASeriousPenaltyMin:
		return 3, fmt.Sprintf("3:osha_serious_penalty>=%.0f", r.Level3.OSHASeriousPenaltyMin)
	case penalty >= r.Level3.PenaltyUSDMin && penalty < r.Level3.PenaltyUSDMax:
		return 3, fmt.Sprintf("3:penalty>=%.0f", r.Level3.PenaltyUSDMin)
	case affected >= r.Level3.AffectedCountMin && affected < r.Level3.AffectedCountMax:
		return 3, fmt.Sprintf("3:affected>=%d", r.Level3.AffectedCountMin)

	case penalty >= r.Level2.PenaltyUSDMin && penalty < r.Level2.PenaltyUSDMax:
		return 2, fmt.Sprintf("2:penalty>=%.0f", r.Level2.PenaltyUSDMin)

	default:
		return 1, "1:default_no_measurable_penalty"
	}
}

// StatusMultiplier discounts an incident by how far it got legally. Dismissed and
// overturned incidents score zero but are still shown (6.2).
func (c *Config) StatusMultiplier(status string) float64 {
	if m, ok := c.StatusMult[status]; ok {
		return m
	}
	// An unknown status must never score higher than an allegation.
	return c.StatusMult["allegation"]
}

// Recency is 2^(-age/H), the half-life decay measured from announced_on (6.2).
// An incident announced in the future (a data error, or a filing dated ahead) is
// treated as current rather than amplified.
func (c *Config) Recency(announcedOn, asOf time.Time) float64 {
	years := asOf.Sub(announcedOn).Hours() / (24 * 365.25)
	if years < 0 {
		years = 0
	}
	return math.Pow(2, -years/c.HalfLifeYears)
}

// Points is p_k = pts(s_k) * m_k * 2^(-a_k/H) for one incident (6.3).
func (c *Config) Points(severity int, status string, announcedOn, asOf time.Time) float64 {
	return c.SeverityPoints[severity] * c.StatusMultiplier(status) * c.Recency(announcedOn, asOf)
}

// RollupWeight is w_ed(k): how much a descendant's incident counts for an ancestor.
// A franchisee's incident and an incident predating the acquisition are both
// discounted; when both apply, the single largest discount is used rather than
// compounding two unrelated reasons into near-zero (6.3).
func (c *Config) RollupWeight(role string, incidentAnnouncedOn time.Time, acquiredOn *time.Time) float64 {
	w := c.Rollup.Controlled
	if role == "franchisee" {
		w = math.Min(w, c.Rollup.Franchise)
	}
	if acquiredOn != nil && incidentAnnouncedOn.Before(*acquiredOn) {
		w = math.Min(w, c.Rollup.PreAcquisition)
	}
	return w
}

// SizeDivisor is max(1, sqrt(revenue in $B)), with employees/10,000 standing in for
// missing revenue. With neither known the divisor is 1 and the caller flags the
// score size_unknown (6.3).
func (c *Config) SizeDivisor(revenueUSD *float64, employees *int) (divisor float64, sizeKnown bool) {
	var revB float64
	switch {
	case revenueUSD != nil && *revenueUSD > 0:
		revB = *revenueUSD / 1e9
		sizeKnown = true
	case employees != nil && *employees > 0:
		revB = float64(*employees) / c.SizeNorm.EmployeesPerBillion
		sizeKnown = true
	default:
		return c.SizeNorm.MinDivisor, false
	}
	return math.Max(c.SizeNorm.MinDivisor, math.Sqrt(revB)), sizeKnown
}
