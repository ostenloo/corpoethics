package titles

import (
	"strings"
	"testing"
)

func TestRewrite(t *testing.T) {
	cases := []struct {
		name string
		in   Input
		want string
		typ  string
	}{
		{"echo mine cleanup (spec example)", Input{Source: "echo",
			Title:   "EPA enforcement: HAYSTACK MINES SITE BNSF RAILWAY EE/CA AOC",
			Summary: "EPA administrative - formal action concluded as \"Final Order No Penalty\" (June 2025)."},
			"Cleanup order at a former mine site", "epa.cleanup"},
		{"an AOC for effluent is a water case, not a cleanup", Input{Source: "echo", Title: "EPA enforcement: Pilot Travel Centers AOC",
			Summary: "Resolves Clean Water Act 301 violations for exceeding permitted effluent limits at 20 fueling stations."},
			"Water pollution violation at a fuel station", "epa.water"},
		{"an AOC for hazardous waste", Input{Source: "echo", Title: "EPA enforcement: Union Tank Car AOC",
			Summary: "Union Tank Car failed to meet the conditions for exemption for a large quantity generator that accumulates hazardous waste."},
			"Hazardous waste violation", "epa.hazwaste"},
		{"a bare AOC falls back to an order", Input{Source: "echo", Title: "EPA enforcement: ACME CORP AOC"},
			"EPA order to fix an environmental violation", "epa.other"},
		{"echo truck stop tanks", Input{Source: "echo", Title: "EPA enforcement: PILOT TRAVEL CENTER #412 UST"},
			"Fuel tank violation at a fuel station", "epa.ust"},
		{"echo wastewater", Input{Source: "echo", Title: "EPA enforcement: Cross Gates Wastewater Treatment Plant Administrative Order",
			Summary: "an unauthorized bypass"}, "Water pollution violation at a wastewater plant", "epa.water"},
		{"echo pesticide product", Input{Source: "echo", Title: "EPA enforcement: Procter & Gamble Distributing LLC [Zevo Flying Insect Trap] (COVID-19)"},
			"Pesticide product violation", "epa.pesticide"},
		{"echo livestock", Input{Source: "echo", Title: "EPA enforcement: Garrelts Livestock Feeders LLP"},
			"Livestock waste violation at a farm", "epa.livestock"},
		{"echo fallback with penalty", Input{Source: "echo", Title: "EPA enforcement: GLAZER ENTERPRISES",
			Summary: "EPA administrative - formal action concluded as \"Final Order With Penalty\" with $12500 assessed (March 1985)."},
			"EPA fine for an environmental violation", "epa.other"},
		{"whd back wages", Input{Source: "whd", Title: "Wage and Hour findings against C & C Car Wash, LLC.",
			Summary: "The Wage and Hour Division found 4 violation(s) at C & C Car Wash, LLC., with $3560 assessed, affecting 3 employees.",
			Quote:   "case_id=1; findings=wage; bw_atp_amt=2900; ee_violtd_cnt=3"},
			"Unpaid wages owed to 3 workers", "whd.back_wages"},
		{"whd no workers", Input{Source: "whd", Title: "Wage and Hour findings against Anytime Dumpsters, LLC",
			Summary: "The Wage and Hour Division found 1 violation(s) at Anytime Dumpsters, LLC."},
			"A wage and hour violation", "whd.violations"},
		{"whd child labor", Input{Source: "whd", Title: "Child labor findings against Burger Place LLC",
			Summary: "The Wage and Hour Division found child labor violations at Burger Place LLC involving 12 minors."},
			"Child labor violations involving 12 minors", "whd.child_labor"},
		{"osha", Input{Source: "osha", Title: "OSHA citations at ACME PLANT",
			Summary: "OSHA cited ACME PLANT for 3 violation(s) with $9000 in penalties after an inspection opened May 2024."},
			"Workplace safety citations (3 violations)", "osha.citations"},
		{"openfda drug sterility", Input{Source: "openfda", Title: "Drug recall: Normal Saline 10 mL/10 mL Syringe",
			Summary: "Trinity Care Solutions recalled a drug product (Class II): Lack of assurance of sterility (May 2023)."},
			"Drug recall over sterility concerns", "fda.drug"},
		{"openfda food class I", Input{Source: "openfda", Title: "Food recall: Paneer 8 oz",
			Summary: "X recalled a food product (Class I): Potential Listeria monocytogenes contamination (May 2023)."},
			"Serious food recall over possible listeria", "fda.food"},
		{"cpsc", Input{Source: "cpsc", Title: "Kidde Recalls Combination Smoke/CO Alarms Due to Alarm Failure"},
			"Combination Smoke/CO Alarms recalled over alarm failure risk", "cpsc.recall"},
		{"cpsc trailing", Input{Source: "cpsc", Title: "Linon Home Décor Recalls Dressers Due to Tip-Over Hazard; Sold Exclusively at Wayfair.com (Recall Alert)"},
			"Dressers recalled over tip-over hazard", "cpsc.recall"},
		{"cpsc rule", Input{Source: "cpsc", Title: "Miracle Botanicals Recalls Essential Oils Due to Failure to Meet Child Resistant Packaging Requirement"},
			"Essential Oils recalled for breaking a federal safety rule", "cpsc.recall"},
		{"nhtsa", Input{Source: "nhtsa", Title: "NHTSA safety recall 23V830000: AIR BAGS",
			Summary: "Ford Motor Company is recalling certain 2025 Navigator vehicles."},
			"Vehicle recall for faulty air bags", "nhtsa.air_bags"},
		{"nhtsa camera", Input{Source: "nhtsa", Title: "NHTSA safety recall 26V531000: BACK OVER PREVENTION: SENSING SYSTEM: CAMERA"},
			"Vehicle recall for faulty rearview camera", "nhtsa.rearview_camera"},
		{"cpr guilty antitrust", Input{Source: "cpr", Title: "Maxzone Vehicle Lighting Corp.: USA v. Maxzone Vehicle Lighting Corp.",
			Summary: "Maxzone Vehicle Lighting Corp. pleaded guilty in a federal antitrust case with payments of $43.0 million (November 2011)."},
			"Pleaded guilty in a federal price-fixing case", "doj.price_fixing"},
		{"cpr declined fcpa", Input{Source: "cpr", Title: "Newmont Mining Corp.: federal fcpa case (declination)",
			Summary: "Newmont Mining Corp. was not prosecuted in a federal fcpa case (June 2017)."},
			"Federal foreign bribery case declined", "doj.foreign_bribery"},
		{"cpr dpa tax", Input{Source: "cpr", Title: "X: USA v. X",
			Summary: "X entered a deferred prosecution agreement in a federal fraud - tax case (May 2014)."},
			"Deferred prosecution deal in a federal tax fraud case", "doj.tax_fraud"},
		{"sanctions ofac", Input{Source: "opensanctions", Title: "Sanctions listing (US OFAC Specially Designated Nationals (SDN) List): Petrogat FZE"},
			"Placed on the U.S. Treasury sanctions list", "sanctions.ofac"},
		{"sanctions export", Input{Source: "opensanctions", Title: "Sanctions listing (US BIS Denied Persons List): RICHARD G. SHIH"},
			"Placed on an export blacklist (US BIS Denied Persons)", "sanctions.export"},
		{"hhs", Input{Source: "hhs_ocr", Title: "Health data breach affecting 12500 individuals: Some Clinic",
			Summary: "Hacking/IT Incident on a network server."},
			"Health data hack affecting 12,500 people", "hhs.breach"},
		{"wikipedia passthrough", Input{Source: "wikipedia", Title: "Pfizer Nigeria Trovafloxacin lawsuit settlement (2011) (part 1/2)"},
			"Pfizer Nigeria Trovafloxacin lawsuit settlement (2011)", ""},
		{"agency pr lead", Input{Source: "agency_pr", Title: "U.S. Attorney Announces $7.5 Million Settlement With Diagnostic Testing Facility"},
			"$7.5 Million Settlement With Diagnostic Testing Facility", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Rewrite(c.in)
			if got.Title != c.want {
				t.Errorf("title = %q, want %q", got.Title, c.want)
			}
			if c.typ != "" && got.Type != c.typ {
				t.Errorf("type = %q, want %q", got.Type, c.typ)
			}
		})
	}
}

func TestWrittenTitlesNeverShareAType(t *testing.T) {
	a := Rewrite(Input{Source: "wikipedia", Title: "Tesla injury policy criticism"})
	b := Rewrite(Input{Source: "wikipedia", Title: "Tesla defamation lawsuits against critics"})
	if a.Type == b.Type {
		t.Fatalf("distinct written titles share type %q", a.Type)
	}
}

func TestTitlesStayOnOneLine(t *testing.T) {
	long := Rewrite(Input{Source: "agency_pr", Title: strings.Repeat("Company Charged With Very Long Fraud Scheme ", 6)})
	if n := len([]rune(long.Title)); n > 90 {
		t.Fatalf("title is %d runes, want at most 90", n)
	}
	if !strings.HasSuffix(long.Title, "…") {
		t.Fatalf("a cut title should end with an ellipsis: %q", long.Title)
	}
}

func TestCutTitlesNeverEndOnAConnector(t *testing.T) {
	got := Rewrite(Input{Source: "opensanctions",
		Title: "Sanctions listing (Israel Terrorists Organizations and Unauthorized Associations): Anda"})
	if strings.HasSuffix(got.Title, " and)") || strings.Contains(got.Title, " and)") {
		t.Fatalf("title ends on a connector: %q", got.Title)
	}
}

func TestEmptyInputFallsBack(t *testing.T) {
	got := Rewrite(Input{Source: "echo", Title: "EPA enforcement: "})
	if got.Title == "" || got.Type == "" {
		t.Fatalf("empty echo input gave %+v", got)
	}
}
