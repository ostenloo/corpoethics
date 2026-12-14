package report

import (
	"fmt"
	"math"
	"sort"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/seed"
)

// HasEvidence reports whether an entity_issue_scores row reflects actual evidence
// (at least one non-dismissed incident or a metric/rating row) rather than
// universe-membership absence (spec v7 §6.1).
func HasEvidence(sc db.IssueScore) bool {
	if sc.IncidentCount > 0 {
		return true
	}
	if sc.RatingComponent != nil {
		return true
	}
	switch sc.Basis {
	case db.BasisMetric, db.BasisRating, db.BasisBlend:
		return true
	}
	return false
}

// ValuesBase records how many of the reader's matched products had evidence on
// at least one weighted issue (spec v7 §6.1).
type ValuesBase struct {
	MatchedProducts int `json:"matched_products"`
	TotalProducts   int `json:"total_products"`
}

// OwnershipGroup groups products that share an ultimate parent (spec v7 §6.2.1).
type OwnershipGroup struct {
	ParentID   uuid.UUID       `json:"parent_id"`
	ParentSlug string          `json:"parent_slug,omitempty"`
	ParentName string          `json:"parent_name"`
	Products   []ProductReport `json:"products"`
}

// YourValueItem is one row in "What you care about" (spec v7 §6.2.2).
type YourValueItem struct {
	IssueCode   string  `json:"issue_code"`
	Label       string  `json:"label"`
	Plain       string  `json:"plain,omitempty"`
	Weight      float64 `json:"weight"`
	AnswerLabel string  `json:"answer_label"` // "a lot" | "somewhat" | "not much"
	IsTop       bool    `json:"is_top,omitempty"`
	CaseID      string  `json:"case_id,omitempty"`
	Headline    string  `json:"headline,omitempty"`
	StatusLabel string  `json:"status_label,omitempty"`
	SourceURL   string  `json:"source_url,omitempty"`
}

// OnRecordEntry is one (parent, issue) evidence finding in "What's on record for your companies" (spec v7 §6.2.3).
type OnRecordEntry struct {
	ParentID      uuid.UUID     `json:"parent_id"`
	ParentSlug    string        `json:"parent_slug,omitempty"`
	ParentName    string        `json:"parent_name"`
	Products      []string      `json:"products"`
	IssueCode     string        `json:"issue_code"`
	IssueLabel    string        `json:"issue_label"`
	RecordCount   int           `json:"record_count"`
	HasMetric     bool          `json:"has_metric,omitempty"`
	DisplayScore  *int          `json:"display_score,omitempty"`
	TopIncident   *IncidentChip `json:"top_incident,omitempty"`
	ReaderWeight  float64       `json:"reader_weight"`
	sortWeight    float64
}

// ParentRef is a lightweight reference to a parent company with no records found.
type ParentRef struct {
	EntityID uuid.UUID `json:"entity_id"`
	Slug     string    `json:"slug,omitempty"`
	Name     string    `json:"name"`
	Products []string  `json:"products"`
}

// CheckedSource describes a data source checked for an issue ("What we checked", §6.1).
type CheckedSource struct {
	Name        string `json:"name"`
	Attribution string `json:"attribution"`
	URL         string `json:"url"`
}

// BillBreakdownRow shows how a company's PAC funded lawmakers on one bill the reader answered (§4.3).
type BillBreakdownRow struct {
	BillID    string  `json:"bill_id"`
	BillTitle string  `json:"bill_title"`
	YourVote  string  `json:"your_vote"` // "yea" | "nay"
	YeaPct    int     `json:"yea_pct"`
	YeaUSD    float64 `json:"yea_usd"`
	NayUSD    float64 `json:"nay_usd"`
}

// CompanyBillBreakdown groups bill vote breakdowns for one placed company.
type CompanyBillBreakdown struct {
	EntityID uuid.UUID          `json:"entity_id"`
	Slug     string             `json:"slug,omitempty"`
	Name     string             `json:"name"`
	Bills    []BillBreakdownRow `json:"bills"`
}

// V7Input carries the extra spec v7 inputs used to build the 6 mirror sections.
type V7Input struct {
	QuizVersion    int16
	ValuesAnswers  map[string]int
	ValuesTop      []string
	ValuesCases    map[string]string
	IssueCopy      map[string]seed.QuizIssueCopy
	CasesByID      map[string]seed.QuizCase
	PoliticsAnswer map[string]any
	BillsByID      map[string]seed.QuizBill
	CompanyBills   map[uuid.UUID][]db.CompanyBillVote
	CheckedSources map[string][]CheckedSource
}

// MirrorSections holds all spec v7 §6.2 report sections.
type MirrorSections struct {
	QuizVersion      int16                      `json:"quiz_version"`
	ValuesBase       ValuesBase                 `json:"values_base"`
	OwnershipGroups  []OwnershipGroup           `json:"ownership_groups"`
	YourValues       []YourValueItem            `json:"your_values"`
	OnRecord         []OnRecordEntry            `json:"on_record"`
	NoRecordsParents []ParentRef                `json:"no_records_parents"`
	Gaps             []string                   `json:"gaps"`
	BillBreakdowns   []CompanyBillBreakdown     `json:"bill_breakdowns,omitempty"`
	CheckedSources   map[string][]CheckedSource `json:"checked_sources,omitempty"`
}

// BuildMirrorSections constructs the spec v7 §6.2 report sections from computed products & inputs.
func BuildMirrorSections(in ComputeInput, products []ProductReport, v7 V7Input) MirrorSections {
	qv := v7.QuizVersion
	if qv == 0 {
		qv = 3
	}
	ms := MirrorSections{
		QuizVersion:      qv,
		ValuesBase:       ValuesBase{TotalProducts: len(products)},
		OwnershipGroups:  []OwnershipGroup{},
		YourValues:       []YourValueItem{},
		OnRecord:         []OnRecordEntry{},
		NoRecordsParents: []ParentRef{},
		Gaps:             []string{},
		CheckedSources:   v7.CheckedSources,
	}

	// 1. Who's behind your stuff (group products by ultimate parent).
	groupMap := map[uuid.UUID]*OwnershipGroup{}
	var groupOrder []uuid.UUID
	for _, p := range products {
		if p.Owner.Values != nil {
			ms.ValuesBase.MatchedProducts++
		}
		pid := p.Owner.EntityID
		g := groupMap[pid]
		if g == nil {
			g = &OwnershipGroup{
				ParentID:   pid,
				ParentSlug: p.Owner.Slug,
				ParentName: p.Owner.Name,
			}
			groupMap[pid] = g
			groupOrder = append(groupOrder, pid)
		}
		g.Products = append(g.Products, p)
	}
	for _, pid := range groupOrder {
		ms.OwnershipGroups = append(ms.OwnershipGroups, *groupMap[pid])
	}
	sort.Slice(ms.OwnershipGroups, func(i, j int) bool {
		if len(ms.OwnershipGroups[i].Products) != len(ms.OwnershipGroups[j].Products) {
			return len(ms.OwnershipGroups[i].Products) > len(ms.OwnershipGroups[j].Products)
		}
		return ms.OwnershipGroups[i].ParentName < ms.OwnershipGroups[j].ParentName
	})

	// 2. What you care about (issues in weight order, with answer label and case).
	topSet := map[string]bool{}
	for _, code := range v7.ValuesTop {
		topSet[code] = true
	}
	for code, w := range in.IssueWeights {
		label := in.IssueLabels[code]
		plain := ""
		if cp, ok := v7.IssueCopy[code]; ok {
			if cp.Label != "" {
				label = cp.Label
			}
			plain = cp.Plain
		}
		if label == "" {
			label = code
		}
		ansLabel := "not much"
		switch {
		case w >= 0.75:
			ansLabel = "a lot"
		case w >= 0.25:
			ansLabel = "somewhat"
		}
		item := YourValueItem{
			IssueCode:   code,
			Label:       label,
			Plain:       plain,
			Weight:      w,
			AnswerLabel: ansLabel,
			IsTop:       topSet[code],
		}
		if cid, ok := v7.ValuesCases[code]; ok {
			item.CaseID = cid
			if c, ok := v7.CasesByID[cid]; ok {
				item.Headline = c.Headline
				item.StatusLabel = c.StatusLabel
				item.SourceURL = c.SourceURL
			}
		}
		ms.YourValues = append(ms.YourValues, item)
	}
	sort.Slice(ms.YourValues, func(i, j int) bool {
		if ms.YourValues[i].Weight != ms.YourValues[j].Weight {
			return ms.YourValues[i].Weight > ms.YourValues[j].Weight
		}
		return ms.YourValues[i].Label < ms.YourValues[j].Label
	})

	// 3. What's on record for your companies (only parents & weighted issues with real evidence).
	type parentIssueKey struct {
		parent uuid.UUID
		issue  string
	}
	seenPI := map[parentIssueKey]bool{}
	parentHasRecord := map[uuid.UUID]bool{}
	parentProducts := map[uuid.UUID][]string{}
	parentMaxUsage := map[uuid.UUID]int{}
	for _, p := range in.Products {
		pid := p.Owner.EntityID
		parentProducts[pid] = append(parentProducts[pid], p.Label)
		if uw := UsageWeight(p.Usage); uw > parentMaxUsage[pid] {
			parentMaxUsage[pid] = uw
		}
	}

	// Track per-issue product counts for gap sentences (section 4).
	issueProductCount := map[string]int{}
	issueHighUseCount := map[string]int{}
	highUseTotal := 0
	for _, p := range in.Products {
		if UsageWeight(p.Usage) >= 3 { // daily or weekly
			highUseTotal++
		}
	}

	for _, p := range in.Products {
		pid := p.Owner.EntityID
		for code, w := range in.IssueWeights {
			if w <= 0 {
				continue
			}
			scVal, hasScore := p.IssueScores[code]
			incCnt := p.IssueIncCount[code]
			if !hasScore && incCnt <= 0 {
				continue
			}
			issueProductCount[code]++
			if UsageWeight(p.Usage) >= 3 {
				issueHighUseCount[code]++
			}
			parentHasRecord[pid] = true

			pk := parentIssueKey{parent: pid, issue: code}
			if seenPI[pk] {
				continue
			}
			seenPI[pk] = true

			var topInc *IncidentChip
			for i := range p.Incidents {
				for _, iss := range p.Incidents[i].Issues {
					if iss == code {
						cp := p.Incidents[i]
						topInc = &cp
						break
					}
				}
				if topInc != nil {
					break
				}
			}
			var disp *int
			if hasScore {
				v := int(math.Round(scVal))
				disp = &v
			}
			lbl := in.IssueLabels[code]
			if cp, ok := v7.IssueCopy[code]; ok && cp.Label != "" {
				lbl = cp.Label
			}
			if lbl == "" {
				lbl = code
			}
			ms.OnRecord = append(ms.OnRecord, OnRecordEntry{
				ParentID:     pid,
				ParentSlug:   p.Owner.Slug,
				ParentName:   p.Owner.Name,
				Products:     parentProducts[pid],
				IssueCode:    code,
				IssueLabel:   lbl,
				RecordCount:  incCnt,
				HasMetric:    incCnt == 0 && hasScore,
				DisplayScore: disp,
				TopIncident:  topInc,
				ReaderWeight: w,
				sortWeight:   w * float64(parentMaxUsage[pid]),
			})
		}
	}
	sort.Slice(ms.OnRecord, func(i, j int) bool {
		if ms.OnRecord[i].sortWeight != ms.OnRecord[j].sortWeight {
			return ms.OnRecord[i].sortWeight > ms.OnRecord[j].sortWeight
		}
		if ms.OnRecord[i].RecordCount != ms.OnRecord[j].RecordCount {
			return ms.OnRecord[i].RecordCount > ms.OnRecord[j].RecordCount
		}
		return ms.OnRecord[i].ParentName < ms.OnRecord[j].ParentName
	})

	for _, g := range ms.OwnershipGroups {
		if !parentHasRecord[g.ParentID] {
			names := make([]string, 0, len(g.Products))
			for _, pr := range g.Products {
				names = append(names, pr.Label)
			}
			ms.NoRecordsParents = append(ms.NoRecordsParents, ParentRef{
				EntityID: g.ParentID,
				Slug:     g.ParentSlug,
				Name:     g.ParentName,
				Products: names,
			})
		}
	}

	// 4. Where your values and your stuff disagree (at most 3 template sentences, only from issues with evidence).
	type gapCand struct {
		code  string
		label string
		w     float64
		count int
		high  int
		score float64
	}
	var gapCands []gapCand
	for code, cnt := range issueProductCount {
		w := in.IssueWeights[code]
		if w < 0.5 || cnt == 0 {
			continue
		}
		lbl := in.IssueLabels[code]
		if cp, ok := v7.IssueCopy[code]; ok && cp.Label != "" {
			lbl = cp.Label
		}
		if lbl == "" {
			lbl = code
		}
		gapCands = append(gapCands, gapCand{
			code:  code,
			label: lbl,
			w:     w,
			count: cnt,
			high:  issueHighUseCount[code],
			score: w * float64(cnt+issueHighUseCount[code]),
		})
	}
	sort.Slice(gapCands, func(i, j int) bool {
		if gapCands[i].score != gapCands[j].score {
			return gapCands[i].score > gapCands[j].score
		}
		return gapCands[i].code < gapCands[j].code
	})
	for _, g := range gapCands {
		if len(ms.Gaps) >= 3 {
			break
		}
		carePhrase := "bothers you"
		if g.w >= 0.75 {
			carePhrase = "bothers you a lot"
		}
		var sent string
		if g.high >= 2 && highUseTotal >= g.high {
			sent = fmt.Sprintf("%s %s, and %d of your %d most-used products come from companies with %s records.",
				g.label, carePhrase, g.high, highUseTotal, g.label)
		} else if g.count == 1 {
			sent = fmt.Sprintf("%s %s, and 1 of your products comes from a company with %s records.",
				g.label, carePhrase, g.label)
		} else {
			sent = fmt.Sprintf("%s %s, and %d of your %d products come from companies with %s records.",
				g.label, carePhrase, g.count, len(products), g.label)
		}
		ms.Gaps = append(ms.Gaps, sent)
	}

	// 5. Politics: per-bill PAC breakdown for placed companies (spec v7 §4.3).
	if len(v7.PoliticsAnswer) > 0 && len(v7.CompanyBills) > 0 {
		for _, g := range ms.OwnershipGroups {
			cbvs := v7.CompanyBills[g.ParentID]
			if len(cbvs) == 0 {
				continue
			}
			byBill := map[string]db.CompanyBillVote{}
			for _, cv := range cbvs {
				byBill[cv.BillID] = cv
			}
			var rows []BillBreakdownRow
			for billID, rawAns := range v7.PoliticsAnswer {
				ans, ok := rawAns.(string)
				if !ok || (ans != "yea" && ans != "nay") {
					continue
				}
				cv, ok := byBill[billID]
				if !ok || (cv.YeaUSD+cv.NayUSD) <= 0 {
					continue
				}
				title := billID
				if b, ok := v7.BillsByID[billID]; ok && b.Title != "" {
					title = b.Title
				}
				yeaPct := int(math.Round(100.0 * cv.YeaUSD / (cv.YeaUSD + cv.NayUSD)))
				rows = append(rows, BillBreakdownRow{
					BillID:    billID,
					BillTitle: title,
					YourVote:  ans,
					YeaPct:    yeaPct,
					YeaUSD:    cv.YeaUSD,
					NayUSD:    cv.NayUSD,
				})
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i].BillTitle < rows[j].BillTitle })
			if len(rows) > 0 {
				ms.BillBreakdowns = append(ms.BillBreakdowns, CompanyBillBreakdown{
					EntityID: g.ParentID,
					Slug:     g.ParentSlug,
					Name:     g.ParentName,
					Bills:    rows,
				})
			}
		}
	}

	return ms
}
