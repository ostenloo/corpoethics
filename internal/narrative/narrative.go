package narrative

import (
	"fmt"
	"sort"
	"strings"
)

// Summary is what the report endpoint returns and the frontend displays. The
// frontend never composes prose of its own.
type Summary struct {
	ProfileType   string     `json:"profile_type"`
	AlignmentBand string     `json:"alignment_band"`
	Sentences     []Sentence `json:"sentences"`
	// PoliticsLine is kept separate so it is never merged into the score sentences:
	// political money is reported, not scored (spec v1 §6.7).
	PoliticsLine *Sentence `json:"politics_line,omitempty"`
	Version      string    `json:"narrative_version"`
}

// Sentence is one rendered template. Refs name the report fields it was built from,
// so the UI can link each claim to the evidence behind it.
type Sentence struct {
	Text string   `json:"text"`
	Refs []string `json:"refs"`
}

// Input is everything the templates read. It is assembled from the report payload by
// the caller, which keeps this package free of database and HTTP types and makes
// every template directly testable.
type Input struct {
	// GroupWeights is the user's total weight per issue group, which picks the value
	// type.
	GroupWeights map[string]float64

	OverallScore *float64
	CoveredShare float64
	IssuesOK     int
	IssuesTotal  int

	// Gap is the weighted issue that scores worst, when one scores badly enough.
	Gap *Gap

	// Dealbreaker is the first dealbreaker hit, if any.
	Dealbreaker *DealbreakerHit

	ProductCount        int
	ParentConcentration []ParentShare

	// BestSwap is the alternative that would raise the overall score most.
	BestSwap *Swap

	// UncoveredIssues are the weighted issues with no data at all.
	UncoveredIssues []string

	Politics *Politics
}

// Gap is the issue a report leads with when something scores badly.
type Gap struct {
	IssueLabel       string
	ProductsAffected int
	ProductsTotal    int
	IncidentCount    int
	SinceYear        int
	LeadCompany      string
	LeadIncident     string
	LeadStatus       string
}

// DealbreakerHit is a company that trips one of the user's dealbreakers.
type DealbreakerHit struct {
	Company       string
	IssueLabel    string
	IncidentTitle string
	Status        string
	Year          int
}

// ParentShare is one ultimate parent's usage-weighted share of the user's products.
type ParentShare struct {
	Name  string
	Share float64
}

// Swap is an alternative that would move the overall score.
type Swap struct {
	Product     string
	Alternative string
	Gain        float64
}

// Politics is the opted-in political-money line.
type Politics struct {
	Cycle        int
	OpposedShare float64
	Party        string
}

// Build renders the summary. Sentences appear in the fixed order of spec v2 §D.2,
// each only when its condition holds.
func (c *Config) Build(in Input) Summary {
	s := Summary{
		ProfileType:   c.profileType(in.GroupWeights),
		AlignmentBand: c.alignmentBand(in.OverallScore, in.CoveredShare),
		Version:       c.Version,
	}

	add := func(text string, refs ...string) {
		s.Sentences = append(s.Sentences, Sentence{Text: text, Refs: refs})
	}

	// 1. Always.
	add(fmt.Sprintf("Your products line up with your values on %d of the %d %s you care about.",
		in.IssuesOK, in.IssuesTotal, plural(in.IssuesTotal, "issue", "issues")),
		"overall.issues_ok", "overall.issues_total")

	// 2. The biggest gap.
	if g := in.Gap; g != nil {
		var b strings.Builder
		// Subject and verb have to agree, and "1 of your 1 product" reads badly, so
		// a single affected product gets its own phrasing.
		if g.ProductsAffected == 1 && g.ProductsTotal == 1 {
			fmt.Fprintf(&b, "Your biggest gap is %s: your one product comes from a company with %d %s %s since %d",
				g.IssueLabel, g.IncidentCount, g.IssueLabel,
				plural(g.IncidentCount, "case", "cases"), g.SinceYear)
		} else {
			subject, verb := "products", "come"
			if g.ProductsAffected == 1 {
				subject, verb = "products", "comes"
			}
			company := plural(g.ProductsAffected, "a company", "companies")
			fmt.Fprintf(&b, "Your biggest gap is %s: %d of your %d %s %s from %s with %d %s %s since %d",
				g.IssueLabel, g.ProductsAffected, g.ProductsTotal, subject, verb,
				company, g.IncidentCount, g.IssueLabel,
				plural(g.IncidentCount, "case", "cases"), g.SinceYear)
		}
		if g.LeadCompany != "" && g.LeadIncident != "" {
			fmt.Fprintf(&b, ", led by %s (%s, %s)", g.LeadCompany,
				shorten(g.LeadIncident, maxIncidentWords), c.StatusPhrase(g.LeadStatus))
		}
		b.WriteString(".")
		add(b.String(), "items[].by_issue", "items[].top_incidents")
	}

	// 3. A dealbreaker hit.
	if d := in.Dealbreaker; d != nil {
		add(fmt.Sprintf("%s hits your %s dealbreaker: %s (%s, %d).",
			d.Company, d.IssueLabel, d.IncidentTitle, c.StatusPhrase(d.Status), d.Year),
			"overall.dealbreaker_hits", "items[].dealbreaker_issues")
	}

	// 4. Parent concentration.
	if in.ProductCount >= c.MinProductsForConcentration && len(in.ParentConcentration) > 0 {
		var share float64
		names := make([]string, 0, len(in.ParentConcentration))
		for _, p := range in.ParentConcentration {
			share += p.Share
			names = append(names, p.Name)
		}
		add(fmt.Sprintf("%.0f%% of what you use most goes to %d parent %s: %s.",
			share*100, len(names), plural(len(names), "company", "companies"),
			joinList(names)),
			"overall.parent_concentration")
	}

	// 5. The best swap.
	if sw := in.BestSwap; sw != nil && sw.Gain >= c.MinSwapGain {
		add(fmt.Sprintf("Switching %s to %s would raise your score the most (+%.0f).",
			sw.Product, sw.Alternative, sw.Gain), "best_swaps")
	}

	// 6. What has no data. Stated plainly, because an uncovered issue is not a clean
	// one (spec v1 §6.4).
	if len(in.UncoveredIssues) > 0 {
		// Pronoun and verb have to agree: "it isn't" for one, "they aren't" for more.
		subject := "they aren't"
		if len(in.UncoveredIssues) == 1 {
			subject = "it isn't"
		}
		add(fmt.Sprintf("We don't have enough data on %s yet, so %s counted.",
			joinList(in.UncoveredIssues), subject),
			"items[].by_issue")
	}

	// 7. Politics, on its own line.
	if p := in.Politics; p != nil {
		s.PoliticsLine = &Sentence{
			Text: fmt.Sprintf("In %d, %.0f%% of PAC money from your companies went to %s.",
				p.Cycle, p.OpposedShare*100, p.Party),
			Refs: []string{"items[].political"},
		}
	}

	s.Sentences = c.trimToWordLimit(s.Sentences)
	return s
}

// profileType names the user's dominant value group. A group must out-weigh the next
// by the configured ratio; otherwise the type is Balanced, because naming a type on a
// near-tie would tell the reader something the answers do not support.
func (c *Config) profileType(weights map[string]float64) string {
	type gw struct {
		group  string
		weight float64
	}
	var all []gw
	for g, w := range weights {
		if w > 0 {
			all = append(all, gw{g, w})
		}
	}
	if len(all) == 0 {
		return c.BalancedType
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].weight != all[j].weight {
			return all[i].weight > all[j].weight
		}
		return all[i].group < all[j].group
	})
	if len(all) > 1 && all[0].weight < all[1].weight*c.DominanceRatio {
		return c.BalancedType
	}
	if name, ok := c.ValueTypes[all[0].group]; ok {
		return name
	}
	return c.BalancedType
}

// alignmentBand turns the overall score into a band, unless too little of what the
// user cares about has data to judge it.
func (c *Config) alignmentBand(score *float64, coveredShare float64) string {
	if score == nil || coveredShare < c.MinCoverageShare {
		return c.InsufficientBand
	}
	switch {
	case *score >= c.Bands.Aligned.MinScore:
		return c.Bands.Aligned.Label
	case *score >= c.Bands.Mixed.MinScore:
		return c.Bands.Mixed.Label
	default:
		return c.Bands.OutOfStep.Label
	}
}

// trimToWordLimit drops sentences from the end until the summary fits. The first
// sentence always survives: it is the one that always applies, and a summary with no
// sentences would be worse than a long one.
func (c *Config) trimToWordLimit(sentences []Sentence) []Sentence {
	for len(sentences) > 1 && countWords(sentences) > c.MaxWords {
		sentences = sentences[:len(sentences)-1]
	}
	return sentences
}

func countWords(sentences []Sentence) int {
	n := 0
	for _, s := range sentences {
		n += len(strings.Fields(s.Text))
	}
	return n
}

// maxIncidentWords caps the incident title quoted inside a sentence. Agency titles
// run to hundreds of characters ("Food recall: ... Ready to eat salad kit containing
// green lettuce (grown by indoors at ...") and quoting one whole makes the sentence
// unreadable.
const maxIncidentWords = 9

// shorten trims to a word boundary and drops any trailing punctuation or a truncation
// ellipsis the source already added, so the result never ends mid-word.
func shorten(s string, maxWords int) string {
	s = strings.TrimSpace(strings.TrimRight(s, ".…"))
	words := strings.Fields(s)
	if len(words) <= maxWords {
		return strings.Join(words, " ")
	}
	out := strings.Join(words[:maxWords], " ")
	// A dangling word like "of" or "at" reads worse than one word fewer.
	for len(out) > 0 {
		last := words[len(strings.Fields(out))-1]
		if !danglingWords[strings.ToLower(strings.Trim(last, "(),;:"))] {
			break
		}
		words = words[:len(strings.Fields(out))-1]
		out = strings.Join(words, " ")
	}
	out = strings.TrimRight(out, " ,;:(")
	// Close a parenthesis the trim left open, so the sentence stays balanced.
	if strings.Count(out, "(") > strings.Count(out, ")") {
		out = strings.TrimRight(out[:strings.LastIndex(out, "(")], " ,;:")
	}
	return out + "…"
}

var danglingWords = map[string]bool{
	"a": true, "an": true, "the": true, "of": true, "at": true, "in": true,
	"on": true, "by": true, "for": true, "to": true, "and": true, "or": true,
	"with": true, "from": true, "containing": true, "including": true,
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// joinList renders a list the way a sentence needs it: "a", "a and b", "a, b and c".
func joinList(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	default:
		return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
	}
}
