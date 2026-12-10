package extract

import (
	"regexp"
	"slices"
)

// Deterministic checks on the issue codes an extraction model picked (spec v3:
// "Incidents must be categorized correctly; a wildfire damages verdict is not product
// safety"). The model reads one section at a time and sometimes files an event under
// the nearest-sounding issue: a utility wildfire verdict as product safety because the
// word "safety" appears, or an injury-reporting story as wage theft. These rules only
// remove or swap a code when the text plainly says what kind of event it was; they
// never invent an issue for text that names none.

const (
	issueProductSafety = "consumer.product_safety"
	issuePollution     = "env.pollution"
	issueWageTheft     = "labor.wage_theft"
	issueWorkerSafety  = "labor.worker_safety"
	issueAntitrust     = "gov.antitrust"
)

var (
	// Events that harm the public or the environment through a company's operations,
	// not through something it sold.
	reEnvDisaster = regexp.MustCompile(`(?i)wild ?fires?|bush ?fires?|forest fires?|grass ?fires?|camp fire|refinery (fire|explosion|blast|leak)|(plant|facility|refinery|pipeline|well|rig) (explosion|blast|fire|leak|rupture)|chemical (leak|release|spill)|gas leak|oil spill|spill(ed)? (oil|crude|chemicals?)|derail(ed|ment)|dam (collapse|failure|disaster|breach)|tailings dam|toxic (cloud|plume|release)|blowout`)
	// Operational or conduct matters with no product in them at all.
	reNotProduct = regexp.MustCompile(`(?i)airspace|route (revocation|licen[cs]e)s?|landing slots?|lockdown party|mass shooting|shooting lawsuit|signal intrusion|grand jury.*(lewd|obscen)|notorious market`)
	// Words that mean a product really is involved, so the code stays.
	reProduct = regexp.MustCompile(`(?i)recall|defect|design flaw|faulty|malfunction|contaminat|adulterat|tainted|unsafe (product|food|drug|device|toy)|side effects?|implant|mesh|vehicle|\bcars?\b|aircraft|airliner|\b7[0-9]7\b|\bMAX\b|airbag|air bag|battery|batteries|charger|toy|food|drug|medic|vaccine|device|appliance|e-cigarette|vape|supplement|cosmetic|formula|labell?ing|ingredient`)

	reAntitrust    = regexp.MustCompile(`(?i)antitrust|anti-trust|competition|competitor|anticompetitive|anti-competitive|cartel|price[- ]?fix|bid[- ]?rig|collu|monopol|dominan|merger|acqui|takeover|market (power|share|abuse|allocation)|exclusive (deal|dealing|contract)|tying|restraint of trade|sherman act|clayton act|\bFTC\b|competition (authority|commission|bureau)|\bCMA\b|\bCADE\b|\bSAMR\b|no-poach|wage[- ]fix|wage suppression|rigg(ing|ed)|libor|euribor|benchmark rate|patent (pool|settlement)|pay[- ]for[- ]delay|unfair commercial|unfair competition|patent abuse|abuse of|price (maintenance|dumping|gouging)|dumping|forex|manipulat|conspira|subsid|inter-?state commerce|procurement|exclusiv|corner(ed|ing)|state aid|poach|coordinat|digital markets|gatekeeper|\bACCC\b|pricing|prices|consent decree`)
	reWages        = regexp.MustCompile(`(?i)wage|overtime|\bpay\b|paid|payroll|salar|tip(s|ping|ped)?\b|payouts?|gratuit|\bhours\b|compensat|back pay|minimum wage|hours worked|off[- ]the[- ]clock|meal (and rest )?breaks?|rest breaks?|deduction|misclassif|severance|bonus|commission|earnings|underpa`)
	reWorkerSafety = regexp.MustCompile(`(?i)worker|employee|staff|workplace|on the job|job site|jobsite|\bOSHA\b|\bHSE\b|labou?r|injur|fatal|death|died|killed|accident|explosion|crew|miner|factory|warehouse|refiner|plant\b|site\b|ergonomic|heat`)
)

// ReconcileIssues returns the issue codes an incident should carry given its title
// and summary. It preserves order, drops duplicates, and returns the input unchanged
// when no rule applies.
func ReconcileIssues(title, summary string, issues []string) []string {
	text := title + " \n " + summary
	out := make([]string, 0, len(issues)+1)
	add := func(code string) {
		if !slices.Contains(out, code) {
			out = append(out, code)
		}
	}
	for _, code := range issues {
		add(code)
	}

	// Product safety needs a product. An environmental disaster caused by operations
	// (a utility wildfire, a refinery fire, a derailment) moves to pollution; plain
	// conduct with no product at all loses the code.
	if slices.Contains(out, issueProductSafety) && !reProduct.MatchString(text) {
		switch {
		case reEnvDisaster.MatchString(text):
			out = replaceCode(out, issueProductSafety, issuePollution)
		case reNotProduct.MatchString(text) && len(out) > 1:
			out = removeCode(out, issueProductSafety)
		}
	}

	// Wage theft needs money owed to workers. A safety or conduct story that never
	// mentions pay loses the code when another issue still describes it.
	if slices.Contains(out, issueWageTheft) && len(out) > 1 && !reWages.MatchString(text) {
		out = removeCode(out, issueWageTheft)
	}

	// Antitrust needs a competition matter. A trespass or contract suit that the model
	// filed under antitrust loses the code even when it was the only one: no issue is
	// better than the wrong one, and the incident stays visible on the company page.
	if slices.Contains(out, issueAntitrust) && !reAntitrust.MatchString(text) {
		out = removeCode(out, issueAntitrust)
	}

	// Worker safety needs workers. Dropped only when another issue remains.
	if slices.Contains(out, issueWorkerSafety) && len(out) > 1 && !reWorkerSafety.MatchString(text) {
		out = removeCode(out, issueWorkerSafety)
	}
	return out
}

func replaceCode(codes []string, from, to string) []string {
	out := make([]string, 0, len(codes))
	for _, c := range codes {
		if c == from {
			c = to
		}
		if !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
}

func removeCode(codes []string, code string) []string {
	out := make([]string, 0, len(codes))
	for _, c := range codes {
		if c != code {
			out = append(out, c)
		}
	}
	return out
}
