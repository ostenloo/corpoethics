// Package titles rewrites raw source titles into short plain-language titles for the
// company page (spec v3, "Company page"). A raw ECHO title such as
// "EPA enforcement: HAYSTACK MINES SITE BNSF … EE/CA AOC" becomes "Cleanup order at a
// former mine site"; the raw title is kept by the caller for the expanded detail.
//
// Rewriting is template based and deterministic: each source has a small set of
// patterns keyed on words that appear in its titles, summaries and record quotes.
// When nothing matches, the fallback is a generic but still plain sentence for the
// source, never the raw record text. Titles written by people or by the extraction
// model (agency press releases, Wikipedia) are already plain and pass through with
// light cleanup.
package titles

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Input is what the rewriter reads from one incident.
type Input struct {
	Source  string // sources.name: echo, whd, osha, openfda, cpsc, nhtsa, cpr, ...
	Title   string
	Summary string
	Quote   string // the first evidence quote, which for structured sources holds the record fields
	Agency  string
}

// Result is a plain title plus a short type key. Rows from the same company with the
// same issue and type collapse together on the company page ("+N similar at X").
type Result struct {
	Title string `json:"title"`
	Type  string `json:"type"`
}

// Rewrite returns the plain title and type for one incident.
func Rewrite(in Input) Result {
	var r Result
	switch in.Source {
	case "echo":
		r = echo(in)
	case "whd":
		r = whd(in)
	case "osha":
		r = osha(in)
	case "openfda":
		r = openFDA(in)
	case "cpsc":
		r = cpsc(in)
	case "nhtsa":
		r = nhtsa(in)
	case "cpr", "violation_tracker":
		r = cpr(in)
	case "opensanctions":
		r = sanctions(in)
	case "hhs_ocr":
		r = hhsOCR(in)
	case "nlrb":
		r = Result{Title: "Unfair labor practice charge", Type: "nlrb.ulp"}
	default:
		r = passthrough(in)
	}
	r.Title = finish(r.Title)
	if r.Title == "" {
		r.Title = finish(in.Title)
	}
	if r.Type == "" {
		r.Type = in.Source + ".other"
	}
	return r
}

// finish trims, collapses whitespace, capitalizes the first letter and caps the length
// at a single line.
func finish(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, " .;:,-")
	if s == "" {
		return ""
	}
	if len([]rune(s)) > 90 {
		s = cutWords(s, 88) + "…"
	}
	rs := []rune(s)
	rs[0] = unicode.ToUpper(rs[0])
	return string(rs)
}

func cutWords(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	cut := string(rs[:n])
	if i := strings.LastIndexByte(cut, ' '); i > n/2 {
		cut = cut[:i]
	}
	cut = strings.TrimRight(cut, " ,;:-(")
	// Never end on a connector word ("… Organizations and").
	for {
		i := strings.LastIndexByte(cut, ' ')
		if i < 0 || !danglingWords[strings.ToLower(cut[i+1:])] {
			break
		}
		cut = strings.TrimRight(cut[:i], " ,;:-(")
	}
	return cut
}

var danglingWords = map[string]bool{
	"and": true, "or": true, "of": true, "the": true, "for": true, "a": true, "an": true,
	"to": true, "in": true, "on": true, "at": true, "by": true, "with": true, "&": true,
}

// has reports whether any of the patterns occurs in s (case-insensitive regexps).
func has(s string, re *regexp.Regexp) bool { return re.MatchString(s) }

func rx(p string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + p) }

// ---------------------------------------------------------------- EPA ECHO

// Order matters: the first rule that matches wins. Each rule names what kind of
// action it was; the facility phrase is added separately.
var echoRules = []struct {
	re    *regexp.Regexp
	title string
	typ   string
}{
	// Strong cleanup signals only. "AOC" (an administrative order on consent) is used
	// for every kind of case, so it never decides the type on its own.
	{rx(`\bEE/CA\b|\bRD/RA\b|\bRI/FS\b|\bPRP'?S?\b|superfund|cercla|removal action|remedial|cost recovery|\bNPL\b|\bUAO\b|section 106`), "Cleanup order", "epa.cleanup"},
	{rx(`oil spill|\bSPCC\b|\bSEEP\b|\bFRP\b|oil pollution|discharge of oil`), "Oil spill rules violation", "epa.oil"},
	{rx(`\bCAFO\b(?:[^/]|$)|feedlot|feeders?\b|livestock|dairy farm|hog farm|poultry farm|swine|cattle`), "Livestock waste violation", "epa.livestock"},
	{rx(`\bRMP\b|112\(r\)|risk management plan|chemical accident|ammonia release|chemical release`), "Chemical accident rules violation", "epa.chemical_accident"},
	{rx(`asbestos|\bNESHAP\b`), "Asbestos rules violation", "epa.asbestos"},
	{rx(`lead[- ]based paint|\bRRP\b|renovation, repair|lead paint|lead disclosure`), "Lead paint rules violation", "epa.lead_paint"},
	{rx(`pesticide|\bFIFRA\b|insecticide|herbicide|disinfect|antimicrobial|insect trap|\bCOVID-19\b|sanitiz|repellent|rodenticide`), "Pesticide product violation", "epa.pesticide"},
	{rx(`\bUSTs?\b|underground storage tank|leaking tank|fuel tank`), "Fuel tank violation", "epa.ust"},
	{rx(`drinking water|water system|\bPWS\b|\bSDWA\b|mobile home|trailer park|\bMHP\b|water supply|water association|water district|underground injection|\bUIC\b|injection well`), "Drinking water violation", "epa.drinking_water"},
	{rx(`wastewater|\bWWTP\b|\bPOTW\b|sewage|sewer|\bNPDES\b|storm ?water|discharge permit|treatment plant|lagoon|\bCWA\b|clean water|wetland|dredg|fill material|\b404\b`), "Water pollution violation", "epa.water"},
	{rx(`hazardous waste|\bRCRA\b|\bTSDF?\b|solvent|used oil|waste oil|\bPCBs?\b|\bTSCA\b`), "Hazardous waste violation", "epa.hazwaste"},
	{rx(`\bCAA\b|clean air|emission|refrigerant|\bCFCs?\b|ozone|\bHFCs?\b|defeat device|tamper|aftermarket|air permit|\bTitle V\b|smokestack|opacity|\bMACT\b`), "Air pollution violation", "epa.air"},
	{rx(`\bEPCRA\b|toxic release|\bTRI\b|right[- ]to[- ]know|\b313\b`), "Toxic chemical reporting violation", "epa.reporting"},
	{rx(`mine\b|mines\b|mining|smelter|tailings`), "Mining pollution violation", "epa.mining"},
	// A named site with no other program signal is almost always a cleanup case.
	{rx(`\bSITE\b`), "Cleanup order", "epa.cleanup"},
}

// Facility phrases, matched against the case name. The first match wins.
var echoPlaces = []struct {
	re    *regexp.Regexp
	place string
}{
	{rx(`\bmines?\b|mining|tailings|smelter`), "a former mine site"},
	{rx(`refiner`), "a refinery"},
	{rx(`airport|air base|\bAFB\b`), "an airport"},
	{rx(`rail ?yard|railroad|railway|\bBNSF\b|union pacific|\bCSX\b|norfolk southern`), "a rail yard"},
	{rx(`power (plant|station)|generating station|steam electric|energy center|power co`), "a power plant"},
	{rx(`truck stop|travel (center|plaza)|gas station|service station|fuel stop|food mart|\bmart\b|\bmarts\b|convenience|\b76\b`), "a fuel station"},
	{rx(`landfill|dump\b|disposal`), "a landfill"},
	{rx(`wastewater|\bWWTP\b|\bPOTW\b|treatment (plant|facility|works)|sewage|lagoon`), "a wastewater plant"},
	{rx(`chemical|chemicals|petrochem|plastics`), "a chemical plant"},
	{rx(`dairy|creamery|cheese|foods?\b|meat|poultry|packing|bakery|brewery|bottling|beverage|snack|cannery`), "a food plant"},
	{rx(`feeders?\b|feedlot|livestock|cattle|swine|hog|farms?\b|ranch|finisher|\bCAFO\b`), "a farm"},
	{rx(`mobile home|trailer|\bMHP\b|\bRV park\b|apartments?|housing|homes\b`), "a housing site"},
	{rx(`school|university|college|academy`), "a school"},
	{rx(`hospital|medical center|clinic|health`), "a hospital"},
	{rx(`church|chapel|temple|mosque|synagogue|ministr`), "a church"},
	{rx(`city of|town of|village of|county|borough|township|\bcity\b|municipal|public works|utilities|water (district|association|authority|department)`), "a public utility"},
	{rx(`pipeline`), "a pipeline"},
	{rx(`terminal|port\b|harbor|marine|shipyard|vessel|\bM/V\b`), "a marine terminal"},
	{rx(`oil|gas|petroleum|well\b|wells\b|energy|exploration|drilling`), "an oil and gas site"},
	{rx(`steel|aluminum|aluminium|metal|foundry|forge|rolled products|wire|plating|finishing|coatings?|paint`), "a metal plant"},
	{rx(`paper|pulp|lumber|wood|sawmill|timber`), "a paper or wood plant"},
	{rx(`plant|factory|manufactur|mill\b|works\b|industries|industrial`), "a factory"},
	{rx(`warehouse|distribution|logistics|trucking|transport|freight`), "a warehouse"},
	{rx(`construction|contractor|builders|development|homes|properties|realty`), "a construction site"},
	{rx(`auto|motors|car wash|collision|body shop|tire`), "an auto shop"},
}

func echoPlace(s string) string {
	for _, p := range echoPlaces {
		if has(s, p.re) {
			return p.place
		}
	}
	return ""
}

var echoCaseNameRe = rx(`^EPA enforcement(?: case)?:?\s*`)

func echo(in Input) Result {
	name := echoCaseNameRe.ReplaceAllString(in.Title, "")
	hay := name + " \n " + in.Summary
	place := echoPlace(name)
	for _, rule := range echoRules {
		if !has(hay, rule.re) {
			continue
		}
		title := rule.title
		// The mine phrase only belongs to cleanup or mining cases.
		if place == "a former mine site" && rule.typ != "epa.cleanup" && rule.typ != "epa.mining" {
			place = ""
		}
		if rule.typ == "epa.cleanup" && place == "" {
			place = "a contaminated site"
		}
		if rule.typ == "epa.livestock" && place == "" {
			place = "a farm"
		}
		if rule.typ == "epa.mining" {
			return Result{Title: "Pollution violation at a mine", Type: rule.typ}
		}
		if place != "" {
			title += " at " + place
		}
		return Result{Title: title, Type: rule.typ}
	}
	kind := "Environmental violation"
	if has(in.Summary+" "+in.Quote, rx(`Judicial`)) {
		kind = "Environmental lawsuit by the EPA"
	} else if has(in.Summary+" "+in.Quote, rx(`with penalty|penalty assessed|assessed`)) {
		kind = "EPA fine for an environmental violation"
	} else if has(name+" "+in.Summary+" "+in.Quote, rx(`administrative order|compliance order|Unilateral Administrative|\bAOC\b|order on consent`)) {
		kind = "EPA order to fix an environmental violation"
	}
	if place != "" && place != "a former mine site" {
		kind += " at " + place
	}
	return Result{Title: kind, Type: "epa.other"}
}

// ---------------------------------------------------------------- DOL WHD and OSHA

var (
	whdViolRe     = rx(`found (\d+) violation`)
	whdEmpRe      = rx(`affecting (\d+) employee`)
	whdBackRe     = rx(`bw_atp_amt=([\d.e+]+)`)
	whdMinorRe    = rx(`flsa_cl_minor_cnt=(\d+)`)
	whdMinorsSumm = rx(`(\d+) minors?`)
	whdFindingsRe = rx(`findings=([a-z_]+)`)
)

func whd(in Input) Result {
	hay := in.Title + " " + in.Summary + " " + in.Quote
	if has(in.Title, rx(`child labor`)) || findingsKind(in.Quote) == "child" {
		n := firstInt(whdMinorsSumm, in.Summary)
		if n == 0 {
			n = firstInt(whdMinorRe, in.Quote)
		}
		if n > 0 {
			return Result{Title: fmt.Sprintf("Child labor violations involving %s", plural(n, "minor", "minors")), Type: "whd.child_labor"}
		}
		return Result{Title: "Child labor violations", Type: "whd.child_labor"}
	}
	workers := firstInt(whdEmpRe, in.Summary)
	back := firstFloat(whdBackRe, in.Quote)
	viol := firstInt(whdViolRe, in.Summary)
	switch {
	case has(hay, rx(`\bH-?2A\b|farmworker|migrant`)):
		return Result{Title: "Farmworker pay and housing violations", Type: "whd.farmworker"}
	case back > 0 && workers > 0:
		return Result{Title: fmt.Sprintf("Unpaid wages owed to %s", plural(workers, "worker", "workers")), Type: "whd.back_wages"}
	case back > 0:
		return Result{Title: "Unpaid wages owed to workers", Type: "whd.back_wages"}
	case workers > 0:
		return Result{Title: fmt.Sprintf("Pay violations affecting %s", plural(workers, "worker", "workers")), Type: "whd.violations"}
	case viol == 1:
		return Result{Title: "A wage and hour violation", Type: "whd.violations"}
	case viol > 1:
		return Result{Title: fmt.Sprintf("%d wage and hour violations", viol), Type: "whd.violations"}
	}
	return Result{Title: "Wage and hour violations", Type: "whd.violations"}
}

func findingsKind(quote string) string {
	m := whdFindingsRe.FindStringSubmatch(quote)
	if m == nil {
		return ""
	}
	if strings.Contains(m[1], "child") {
		return "child"
	}
	return m[1]
}

var oshaCountRe = rx(`for (\d+) violation`)

func osha(in Input) Result {
	hay := in.Summary + " " + in.Quote
	switch {
	case has(hay, rx(`fatal|death|died|killed`)):
		return Result{Title: "Safety violations after a worker death", Type: "osha.fatality"}
	case has(hay, rx(`amputat|injur|hospitali`)):
		return Result{Title: "Safety violations after a worker injury", Type: "osha.injury"}
	case has(hay, rx(`willful|repeat`)):
		return Result{Title: "Willful or repeat safety violations", Type: "osha.willful"}
	}
	if n := firstInt(oshaCountRe, in.Summary); n > 0 {
		return Result{Title: fmt.Sprintf("Workplace safety citations (%s)", plural(n, "violation", "violations")), Type: "osha.citations"}
	}
	return Result{Title: "Workplace safety citations", Type: "osha.citations"}
}

// ---------------------------------------------------------------- recalls

var fdaReasons = []struct {
	re     *regexp.Regexp
	reason string
}{
	{rx(`listeria`), "possible listeria"},
	{rx(`salmonella`), "possible salmonella"},
	{rx(`e\.? ?coli|\bSTEC\b|O157`), "possible E. coli"},
	{rx(`botulinum|botulism`), "possible botulism"},
	{rx(`undeclared|allergen|milk|peanut|tree nut|soy\b|wheat|egg\b|sesame|shellfish|almond|cashew|walnut|pecan|sulfite|gluten`), "an undeclared allergen"},
	{rx(`steril`), "sterility concerns"},
	{rx(`cgmp|good manufacturing|manufacturing practice`), "manufacturing problems"},
	{rx(`nitrosamine|ndma|ndea|benzene|impurit`), "a harmful impurity"},
	{rx(`subpotent|superpotent|potency|strength|dissolution|assay`), "the wrong strength"},
	{rx(`foreign (material|matter|object|body)|fragment|metal|glass|plastic pieces|wood`), "foreign material"},
	{rx(`mold|fung|yeast`), "mold"},
	{rx(`contamina|bacteria|microbial|pseudomonas|burkholderia`), "contamination"},
	{rx(`label|mislabel|misbrand|missing (the )?(lot|expir)`), "a labeling error"},
	{rx(`software`), "a software fault"},
	{rx(`unapproved|without (an )?approv|not approved|unlicensed`), "being sold without approval"},
	{rx(`temperature|storage condition|refrigerat`), "improper storage"},
	{rx(`lead\b|arsenic|cadmium|heavy metal`), "toxic metals"},
	{rx(`device malfunction|malfunction|fail|defect|crack|break|leak`), "a defect"},
}

var fdaKindRe = rx(`^(drug|device|food|biologic|veterinary|animal (food|drug)|tobacco|cosmetic)s? recall`)
var fdaClassRe = rx(`\(Class (I{1,3})\)`)

func openFDA(in Input) Result {
	kind := "Product"
	if m := fdaKindRe.FindStringSubmatch(in.Title); m != nil {
		kind = strings.ToLower(m[1])
	}
	reasonText := in.Summary
	if i := strings.Index(reasonText, "):"); i >= 0 {
		reasonText = reasonText[i+2:]
	}
	reason := ""
	for _, r := range fdaReasons {
		if has(reasonText, r.re) {
			reason = r.reason
			break
		}
	}
	title := kind + " recall"
	if class := fdaClassRe.FindStringSubmatch(in.Summary); class != nil && class[1] == "I" {
		title = "Serious " + kind + " recall"
	}
	if reason != "" {
		title += " over " + reason
	}
	typ := "fda." + strings.ReplaceAll(kind, " ", "_")
	return Result{Title: title, Type: typ}
}

var (
	cpscRecallsRe  = rx(`^(.+?)\s+(?:Recalls?|Recalling|Expands Recall of|Announces Recall of)\s+(?:to Repair |to Replace |for Repair )?(.+?)\s+(?:Due to|Because of|Over|After)\s+(.+)$`)
	cpscRecalledRe = rx(`^(.+?)\s+Recalled\s+(?:Due to|Because of|Over)\s+(.+)$`)
	cpscTrailRe    = rx(`\s*(;.*|\(Recall Alert\)|; Sold .*|; Made by .*|; Distributed by .*|; Imported by .*)$`)
)

func cpsc(in Input) Result {
	t := strings.TrimSpace(in.Title)
	for i := 0; i < 3; i++ {
		t = cpscTrailRe.ReplaceAllString(t, "")
	}
	product, hazard := "", ""
	if m := cpscRecallsRe.FindStringSubmatch(t); m != nil {
		product, hazard = m[2], m[3]
	} else if m := cpscRecalledRe.FindStringSubmatch(t); m != nil {
		product, hazard = m[1], m[2]
		// "Baby Bath Seats/Chairs Recalled Due to Drowning Hazard; Made by Lexibook"
	}
	if product == "" {
		return Result{Title: "Product recall", Type: "cpsc.recall"}
	}
	product = strings.TrimSpace(product)
	hazard = strings.ToLower(strings.TrimSpace(hazard))
	hazard = strings.TrimPrefix(hazard, "risk of ")
	hazard = strings.TrimPrefix(hazard, "the risk of ")
	title := capFirst(product) + " recalled"
	if strings.HasPrefix(hazard, "failure to meet") || strings.HasPrefix(hazard, "violation of") {
		return Result{Title: title + " for breaking a federal safety rule", Type: "cpsc.recall"}
	}
	if i := strings.Index(hazard, " hazard"); i > 0 {
		hazard = hazard[:i+len(" hazard")]
	}
	if hazard != "" {
		title += " over " + hazard + " risk"
		title = strings.Replace(title, " hazards risk", " hazards", 1)
		title = strings.Replace(title, " hazard risk", " hazard", 1)
		title = strings.Replace(title, " risk risk", " risk", 1)
	}
	return Result{Title: title, Type: "cpsc.recall"}
}

var nhtsaComponents = []struct {
	re   *regexp.Regexp
	name string
}{
	{rx(`^AIR ?BAGS`), "air bags"},
	{rx(`^SEAT ?BELTS`), "seat belts"},
	{rx(`^BACK ?OVER PREVENTION|REARVIEW|CAMERA`), "rearview camera"},
	{rx(`^SERVICE BRAKES|^PARKING BRAKE`), "brakes"},
	{rx(`^STEERING`), "steering"},
	{rx(`^SUSPENSION`), "suspension"},
	{rx(`^FUEL SYSTEM`), "fuel system"},
	{rx(`^POWER ?TRAIN`), "powertrain"},
	{rx(`^ENGINE`), "engine"},
	{rx(`TRACTION BATTERY|HIGH VOLTAGE`), "high-voltage battery"},
	{rx(`^ELECTRICAL SYSTEM`), "electrical system"},
	{rx(`^TIRES`), "tires"},
	{rx(`^WHEELS`), "wheels"},
	{rx(`^SEATS`), "seats"},
	{rx(`^CHILD SEAT`), "child seats"},
	{rx(`^LATCHES|LOCKS|LINKAGES`), "door latches"},
	{rx(`^EXTERIOR LIGHTING|LIGHTING`), "lights"},
	{rx(`^VISIBILITY|WINDSHIELD|WIPER`), "visibility equipment"},
	{rx(`^STRUCTURE`), "body structure"},
	{rx(`^VEHICLE SPEED CONTROL`), "speed control"},
	{rx(`FORWARD COLLISION|AUTOMATIC EMERGENCY BRAKING|LANE`), "driver-assist system"},
	{rx(`^EQUIPMENT`), "equipment"},
	{rx(`^HYBRID`), "hybrid system"},
	{rx(`^COMMUNICATION`), "communication system"},
}

var nhtsaCompRe = rx(`^NHTSA safety recall [^:]+:\s*(.+)$`)

func nhtsa(in Input) Result {
	comp := ""
	if m := nhtsaCompRe.FindStringSubmatch(in.Title); m != nil {
		comp = strings.TrimSpace(m[1])
	}
	name := ""
	for _, c := range nhtsaComponents {
		if comp != "" && has(comp, c.re) {
			name = c.name
			break
		}
	}
	what := "Vehicle"
	if has(in.Summary, rx(`\b(tires?)\b`)) && name == "tires" {
		what = "Tire"
	} else if has(in.Summary, rx(`motorcycle`)) {
		what = "Motorcycle"
	} else if has(in.Summary, rx(`\b(bus|buses|motor ?coach)\b`)) {
		what = "Bus"
	} else if has(in.Summary, rx(`\btrailers?\b`)) {
		what = "Trailer"
	} else if has(in.Summary, rx(`\btrucks?\b`)) && !has(in.Summary, rx(`pickup`)) {
		what = "Truck"
	}
	if name == "" {
		return Result{Title: what + " safety recall", Type: "nhtsa.recall"}
	}
	if what == "Tire" {
		return Result{Title: "Tire safety recall", Type: "nhtsa.tires"}
	}
	return Result{Title: fmt.Sprintf("%s recall for faulty %s", what, name), Type: "nhtsa." + strings.ReplaceAll(name, " ", "_")}
}

// ---------------------------------------------------------------- prosecutions

var cprOutcomes = []struct {
	re    *regexp.Regexp
	title string
}{
	{rx(`pleaded guilty|plea agreement|guilty plea`), "Pleaded guilty in a federal %s case"},
	{rx(`convicted`), "Convicted in a federal %s case"},
	{rx(`deferred prosecution`), "Deferred prosecution deal in a federal %s case"},
	{rx(`non-prosecution`), "Non-prosecution deal in a federal %s case"},
	{rx(`acquitted`), "Acquitted in a federal %s case"},
	{rx(`dismissed`), "Federal %s case dismissed"},
	{rx(`not prosecuted|declin`), "Federal %s case declined"},
	{rx(`pardon`), "Pardoned in a federal %s case"},
	{rx(`charged|indicted`), "Charged in a federal %s case"},
	{rx(`settled|settlement`), "Settled a federal %s case"},
}

var cprCrimes = []struct {
	re    *regexp.Regexp
	label string
}{
	{rx(`fraud - health care|health care fraud`), "health care fraud"},
	{rx(`fraud - securities|securities fraud`), "securities fraud"},
	{rx(`fraud - accounting|accounting fraud`), "accounting fraud"},
	{rx(`fraud - tax|tax fraud|tax evasion`), "tax fraud"},
	{rx(`fraud - general|fraud\b`), "fraud"},
	{rx(`act to prevent pollution from ships|apps\b`), "ship pollution"},
	{rx(`environmental`), "environmental"},
	{rx(`wildlife`), "wildlife"},
	{rx(`antitrust|price[- ]fixing|bid[- ]rigging`), "price-fixing"},
	{rx(`\bfcpa\b|foreign corrupt`), "foreign bribery"},
	{rx(`bribery`), "bribery"},
	{rx(`kickback`), "kickbacks"},
	{rx(`money laundering`), "money laundering"},
	{rx(`bank secrecy`), "money laundering controls"},
	{rx(`import ?/ ?export|export control|sanction`), "export control"},
	{rx(`osha|workplace safety|mine safety`), "workplace safety"},
	{rx(`fdca|pharma`), "drug safety"},
	{rx(`\bfood\b`), "food safety"},
}

var cprCaseRe = rx(`in a federal (.+?) case`)

func cpr(in Input) Result {
	crime := ""
	hay := strings.ToLower(in.Summary + " " + in.Title)
	if m := cprCaseRe.FindStringSubmatch(hay); m != nil {
		hay = m[1] + " " + hay
	}
	for _, c := range cprCrimes {
		if has(hay, c.re) {
			crime = c.label
			break
		}
	}
	if crime == "" {
		crime = "criminal"
	}
	typ := "doj." + strings.ReplaceAll(strings.ReplaceAll(crime, " ", "_"), "-", "_")
	for _, o := range cprOutcomes {
		if has(in.Summary, o.re) {
			return Result{Title: fmt.Sprintf(o.title, crime), Type: typ}
		}
	}
	return Result{Title: fmt.Sprintf("Federal %s case", crime), Type: typ}
}

// ---------------------------------------------------------------- sanctions and breaches

var (
	sanctionsListRe = rx(`^Sanctions listing \((.+?)\):`)
	parenRe         = regexp.MustCompile(`\s*\([^)]*\)`)
)

func sanctions(in Input) Result {
	list := ""
	if m := sanctionsListRe.FindStringSubmatch(in.Title); m != nil {
		list = strings.TrimSpace(parenRe.ReplaceAllString(m[1], ""))
	}
	switch {
	case list == "":
		return Result{Title: "Listed on a sanctions list", Type: "sanctions.listing"}
	case has(list, rx(`OFAC`)):
		return Result{Title: "Placed on the U.S. Treasury sanctions list", Type: "sanctions.ofac"}
	case has(list, rx(`Entity List|Denied Persons|BIS\b|Consolidated Screening|Unverified List|Strategic High-Tech|export`)):
		return Result{Title: "Placed on an export blacklist (" + shortList(list) + ")", Type: "sanctions.export"}
	case has(list, rx(`debar|exclusion|World Bank|Development Bank|ineligib`)):
		return Result{Title: "Barred from contracts (" + shortList(list) + ")", Type: "sanctions.debarment"}
	}
	return Result{Title: "Placed on a sanctions list (" + shortList(list) + ")", Type: "sanctions.listing"}
}

func shortList(list string) string {
	list = strings.TrimSuffix(strings.TrimSpace(list), " List")
	return cutWords(list, 48)
}

var hhsCountRe = rx(`affecting ([\d,]+) individuals`)

func hhsOCR(in Input) Result {
	n := 0
	if m := hhsCountRe.FindStringSubmatch(in.Title); m != nil {
		n, _ = strconv.Atoi(strings.ReplaceAll(m[1], ",", ""))
	}
	what := "Health data breach"
	switch {
	case has(in.Summary+in.Title, rx(`hacking|ransomware|IT incident`)):
		what = "Health data hack"
	case has(in.Summary+in.Title, rx(`theft|stolen`)):
		what = "Health data theft"
	case has(in.Summary+in.Title, rx(`unauthorized access|disclosure`)):
		what = "Health data exposed"
	}
	if n > 0 {
		return Result{Title: fmt.Sprintf("%s affecting %s", what, humanCount(n, "person", "people")), Type: "hhs.breach"}
	}
	return Result{Title: what, Type: "hhs.breach"}
}

// ---------------------------------------------------------------- written titles

var (
	partSuffixRe = rx(`\s*\(part \d+/\d+\)\s*$`)
	agencyLeadRe = rx(`^(U\.S\. Attorney('s Office)? Announces|Justice Department Announces|Department of Justice Announces)\s+`)
)

func passthrough(in Input) Result {
	t := partSuffixRe.ReplaceAllString(in.Title, "")
	t = agencyLeadRe.ReplaceAllString(t, "")
	// Written titles each describe a distinct event, so they never collapse
	// together: the type is unique to the title.
	typ := in.Source + ".item"
	switch {
	case has(t+" "+in.Summary, rx(`recall`)):
		typ = in.Source + ".recall"
	case has(t+" "+in.Summary, rx(`class action|lawsuit|sued|suit\b`)):
		typ = in.Source + ".lawsuit"
	case has(t+" "+in.Summary, rx(`fine|fined|penalt`)):
		typ = in.Source + ".fine"
	case has(t+" "+in.Summary, rx(`settle`)):
		typ = in.Source + ".settlement"
	}
	return Result{Title: t, Type: typ + ":" + strings.ToLower(strings.Join(strings.Fields(t), " "))}
}

// ---------------------------------------------------------------- helpers

func firstInt(re *regexp.Regexp, s string) int {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func firstFloat(re *regexp.Regexp, s string) float64 {
	m := re.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	f, _ := strconv.ParseFloat(m[1], 64)
	return f
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return humanCount(n, one, many)
}

func humanCount(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	s := strconv.Itoa(n)
	if n >= 1000 {
		var b strings.Builder
		pre := len(s) % 3
		if pre > 0 {
			b.WriteString(s[:pre])
		}
		for i := pre; i < len(s); i += 3 {
			if b.Len() > 0 {
				b.WriteByte(',')
			}
			b.WriteString(s[i : i+3])
		}
		s = b.String()
	}
	return s + " " + many
}

func capFirst(s string) string {
	rs := []rune(s)
	if len(rs) == 0 {
		return s
	}
	rs[0] = unicode.ToUpper(rs[0])
	return string(rs)
}
