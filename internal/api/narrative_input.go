package api

import (
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/narrative"
)

// reportFacts accumulates, while the report is assembled, exactly what the summary
// templates need. Collecting it here rather than re-deriving it afterwards keeps the
// summary and the payload from ever disagreeing: every number the text states is a
// field the response also carries.
type reportFacts struct {
	issueWeights map[string]float64
	issues       []db.Issue

	// perIssue is the usage-weighted score of each weighted issue across all items.
	perIssue map[string]*issueFact
	// parentShare is each ultimate parent's usage-weighted share of the products.
	parentShare map[uuid.UUID]*parentFact
	totalUsage  float64

	products    int
	dealbreaker *narrative.DealbreakerHit
	bestSwap    *narrative.Swap
	politics    *narrative.Politics
}

type issueFact struct {
	code             string
	weight           float64
	weighted         float64
	usage            float64
	covered          bool
	productsAffected int
	incidents        int
	earliestYear     int
	leadCompany      string
	leadIncident     string
	leadStatus       string
	leadPoints       float64
}

type parentFact struct {
	name  string
	usage float64
}

func newReportFacts(weights map[string]float64, issues []db.Issue) *reportFacts {
	return &reportFacts{
		issueWeights: weights,
		issues:       issues,
		perIssue:     map[string]*issueFact{},
		parentShare:  map[uuid.UUID]*parentFact{},
	}
}

// addItem folds one resolved product into the facts.
func (f *reportFacts) addItem(usageWeight float64, parent uuid.UUID, parentName string,
	byIssue []score2Issue, incidents []db.Incident, hits []string, asOf time.Time) {

	f.products++
	f.totalUsage += usageWeight

	p := f.parentShare[parent]
	if p == nil {
		p = &parentFact{name: parentName}
		f.parentShare[parent] = p
	}
	p.usage += usageWeight

	for _, wi := range byIssue {
		fact := f.perIssue[wi.Issue]
		if fact == nil {
			fact = &issueFact{code: wi.Issue, weight: wi.Weight}
			f.perIssue[wi.Issue] = fact
		}
		if wi.Score != nil && wi.Coverage != db.CoverageNone {
			fact.weighted += usageWeight * *wi.Score
			fact.usage += usageWeight
			fact.covered = true
			if *wi.Score < 50 {
				fact.productsAffected++
			}
		}
	}

	// The incidents that back the gap sentence, attributed to the issue they touch.
	for _, in := range incidents {
		year := in.AnnouncedOn.Year()
		for _, code := range in.Issues {
			fact := f.perIssue[code]
			if fact == nil {
				continue // an issue the user did not weight
			}
			fact.incidents++
			if fact.earliestYear == 0 || year < fact.earliestYear {
				fact.earliestYear = year
			}
			// The lead incident is the one carrying the most points, which is the
			// same ordering the report's top_incidents uses.
			pts := inferredPoints(in)
			if pts > fact.leadPoints {
				fact.leadPoints = pts
				fact.leadIncident = strings.TrimSuffix(in.Title, ".")
				fact.leadStatus = in.Status
				fact.leadCompany = parentName
			}
		}
	}

	if f.dealbreaker == nil && len(hits) > 0 && len(incidents) > 0 {
		// Name the incident that actually tripped it.
		for _, in := range incidents {
			if !intersects(in.Issues, hits) {
				continue
			}
			f.dealbreaker = &narrative.DealbreakerHit{
				Company:       parentName,
				IssueLabel:    f.issueLabel(firstCommon(in.Issues, hits)),
				IncidentTitle: strings.TrimSuffix(in.Title, "."),
				Status:        in.Status,
				Year:          in.AnnouncedOn.Year(),
			}
			break
		}
	}
}

// score2Issue mirrors score.WeightedIssue without importing it here, so this file
// stays about assembly rather than scoring.
type score2Issue struct {
	Issue    string
	Score    *float64
	Weight   float64
	Coverage string
}

// Input renders the accumulated facts into the narrative package's input.
func (f *reportFacts) Input(overall *float64, coveredShare float64) narrative.Input {
	in := narrative.Input{
		GroupWeights: f.groupWeights(),
		OverallScore: overall,
		CoveredShare: coveredShare,
		ProductCount: f.products,
		Dealbreaker:  f.dealbreaker,
		BestSwap:     f.bestSwap,
		Politics:     f.politics,
	}

	// issues_ok / issues_total, and the worst-scoring weighted issue.
	var worst *issueFact
	for _, fact := range f.perIssue {
		if fact.weight <= 0 {
			continue
		}
		in.IssuesTotal++
		if !fact.covered {
			in.UncoveredIssues = append(in.UncoveredIssues, f.issueLabel(fact.code))
			continue
		}
		avg := fact.weighted / fact.usage
		if avg >= 50 {
			in.IssuesOK++
			continue
		}
		if worst == nil || avg < worst.weighted/worst.usage {
			worst = fact
		}
	}
	sort.Strings(in.UncoveredIssues)

	if worst != nil && worst.incidents > 0 {
		in.Gap = &narrative.Gap{
			IssueLabel:       f.issueLabel(worst.code),
			ProductsAffected: worst.productsAffected,
			ProductsTotal:    f.products,
			IncidentCount:    worst.incidents,
			SinceYear:        worst.earliestYear,
			LeadCompany:      worst.leadCompany,
			LeadIncident:     worst.leadIncident,
			LeadStatus:       worst.leadStatus,
		}
	}

	in.ParentConcentration = f.concentration()
	return in
}

// groupWeights totals the user's weight per issue group, which picks the value type.
func (f *reportFacts) groupWeights() map[string]float64 {
	out := map[string]float64{}
	for code, w := range f.issueWeights {
		if w <= 0 {
			continue
		}
		out[topLevelIssue(code)] += w
	}
	return out
}

// concentration returns the parents holding the largest usage-weighted shares,
// capped at the few a sentence can name.
func (f *reportFacts) concentration() []narrative.ParentShare {
	if f.totalUsage <= 0 {
		return nil
	}
	out := make([]narrative.ParentShare, 0, len(f.parentShare))
	for _, p := range f.parentShare {
		if p.name == "" {
			continue
		}
		out = append(out, narrative.ParentShare{Name: p.name, Share: p.usage / f.totalUsage})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Share != out[j].Share {
			return out[i].Share > out[j].Share
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}

// Concentration is the payload form of the same figures.
func (f *reportFacts) Concentration() []map[string]any {
	shares := f.concentration()
	out := make([]map[string]any, 0, len(shares))
	for _, s := range shares {
		out = append(out, map[string]any{"name": s.Name, "share": round(s.Share)})
	}
	return out
}

// issueLabel renders an issue code as the words a sentence uses.
func (f *reportFacts) issueLabel(code string) string {
	for _, i := range f.issues {
		if i.Code == code {
			return strings.ToLower(i.Name)
		}
	}
	if i := strings.IndexByte(code, '.'); i >= 0 {
		code = code[i+1:]
	}
	return strings.ReplaceAll(code, "_", " ")
}

func topLevelIssue(code string) string {
	if i := strings.IndexByte(code, '.'); i > 0 {
		return code[:i]
	}
	return code
}

// inferredPoints ranks incidents for the lead-incident choice using the same factors
// the points breakdown reports: severity carries most of it.
func inferredPoints(in db.Incident) float64 {
	pts := float64(in.Severity)
	if in.PenaltyUSD != nil {
		pts += *in.PenaltyUSD / 1e9
	}
	return pts
}

func intersects(a, b []string) bool { return firstCommon(a, b) != "" }

func firstCommon(a, b []string) string {
	set := make(map[string]bool, len(b))
	for _, x := range b {
		set[x] = true
	}
	for _, x := range a {
		if set[x] {
			return x
		}
	}
	return ""
}
