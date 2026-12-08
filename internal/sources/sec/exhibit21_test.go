package sec

import (
	"os"
	"testing"
)

// TestParseWalmartExhibit21 reads a recorded exhibit with a full header: subsidiary,
// jurisdiction, percent owned and the name it does business under. Tests never hit
// the network (spec 8.2).
func TestParseWalmartExhibit21(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/raw/sec/wmt_ex21_fy26.htm")
	if err != nil {
		t.Skipf("fixture missing: %v", err)
	}
	subs, err := ParseExhibit21(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(subs) < 10 {
		t.Fatalf("parsed %d subsidiaries, want at least 10", len(subs))
	}

	byName := map[string]Subsidiary{}
	for _, s := range subs {
		byName[s.Name] = s
	}

	// A wholly owned US subsidiary with a brand name in the DBA column.
	east, ok := byName["Wal-Mart Stores East, LP"]
	if !ok {
		t.Fatalf("Wal-Mart Stores East, LP not parsed; got %v", names(subs))
	}
	if east.StakePct == nil || *east.StakePct != 100 {
		t.Errorf("stake = %v, want 100", east.StakePct)
	}
	if countryFromJurisdiction(east.Jurisdiction) != "US" {
		t.Errorf("jurisdiction %q did not resolve to US", east.Jurisdiction)
	}
	if len(east.DBA) != 1 || east.DBA[0] != "Walmart" {
		t.Errorf("DBA = %v, want [Walmart]", east.DBA)
	}

	// A genuine partial holding must keep its percentage: 71% of Walmex.
	walmex, ok := byName["Wal-Mart de Mexico, S.A.B. de C.V."]
	if !ok {
		t.Fatal("Wal-Mart de Mexico not parsed")
	}
	if walmex.StakePct == nil || *walmex.StakePct != 71 {
		t.Errorf("Walmex stake = %v, want 71", walmex.StakePct)
	}
	if got := countryFromJurisdiction(walmex.Jurisdiction); got != "MX" {
		t.Errorf("Walmex country = %q, want MX", got)
	}

	// A row carrying a footnote marker keeps its name clean.
	if _, ok := byName["Walmart Chile S.A."]; !ok {
		t.Errorf("Walmart Chile S.A. not parsed cleanly; got %v", names(subs))
	}

	// Headings and footnote prose must not become companies.
	for _, s := range subs {
		for _, bad := range []string{"Subsidiary", "Organized or Incorporated",
			"Percent of Equity", "The following list", "Name Under Which"} {
			if s.Name == bad {
				t.Errorf("header row %q was parsed as a subsidiary", bad)
			}
		}
	}
	// "Sam's Club" appears only as a DBA, never as a subsidiary row.
	if _, ok := byName["Sam's Club"]; ok {
		t.Error("the DBA column leaked into the subsidiary list")
	}
	if sams, ok := byName["Sam's West, Inc."]; !ok || len(sams.DBA) == 0 || sams.DBA[0] != "Sam's Club" {
		t.Errorf("Sam's West DBA = %v, want [Sam's Club]", sams.DBA)
	}
}

// TestParseCocaColaExhibit21 covers a differently shaped exhibit from another filer,
// so the rules are not tuned to one registrant's HTML.
func TestParseCocaColaExhibit21(t *testing.T) {
	raw, err := os.ReadFile("../../../testdata/raw/sec/ko_ex21.htm")
	if err != nil {
		t.Skipf("fixture missing: %v", err)
	}
	subs, err := ParseExhibit21(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(subs) < 5 {
		t.Fatalf("parsed %d subsidiaries, want at least 5; got %v", len(subs), names(subs))
	}
	withCountry := 0
	for _, s := range subs {
		if countryFromJurisdiction(s.Jurisdiction) != "" {
			withCountry++
		}
		if len(s.Name) < 3 {
			t.Errorf("implausibly short name %q", s.Name)
		}
	}
	if withCountry*2 < len(subs) {
		t.Errorf("only %d of %d rows resolved a jurisdiction", withCountry, len(subs))
	}
	t.Logf("parsed %d subsidiaries, %d with a resolved jurisdiction", len(subs), withCountry)
}

func TestParseLinesFallback(t *testing.T) {
	// The plain-text exhibit shape, which some filers still use.
	text := `
Exhibit 21.1
Subsidiaries of the Registrant

Acme Beverages, Inc. — Delaware
Acme Logistics LLC — Texas
Acme Europe B.V. — Netherlands
(1) Held through an intermediate holding company.
`
	subs, err := parseLines(text)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(subs) != 3 {
		t.Fatalf("parsed %d rows, want 3: %v", len(subs), names(subs))
	}
	if countryFromJurisdiction(subs[2].Jurisdiction) != "NL" {
		t.Errorf("Acme Europe country = %q, want NL", subs[2].Jurisdiction)
	}
}

func TestParseExhibit21RejectsJunk(t *testing.T) {
	// An exhibit with nothing recognisable must report that rather than inventing
	// subsidiaries; the run logs it to docs/ex21-unparsed.csv.
	if _, err := ParseExhibit21([]byte("<html><body><p>See attached.</p></body></html>")); err == nil {
		t.Error("an exhibit with no rows should return an error")
	}
}

func TestParseExhibit21IncorporationHeadersAndSpacerColumns(t *testing.T) {
	// Workiva-style header with "Place of Incorporation" and empty spacer columns.
	workiva := `<html><body><table>
		<tr><td>LEGAL ENTITY NAME</td><td></td><td></td><td>PLACE OF INCORPORATION</td></tr>
		<tr><td>Applied Materials Canada, Inc.</td><td></td><td>(1)</td><td>Canada</td></tr>
		<tr><td>Applied Ventures, LLC</td><td></td><td></td><td>Delaware</td></tr>
	</table></body></html>`
	subs, err := ParseExhibit21([]byte(workiva))
	if err != nil {
		t.Fatalf("workiva parse: %v", err)
	}
	if len(subs) != 2 || subs[0].Name != "Applied Materials Canada, Inc." || subs[0].Jurisdiction != "Canada" {
		t.Errorf("workiva subs = %+v", subs)
	}

	// Headerless table with zero-width-space spacer column and indented rows.
	indented := `<html><body><table>
		<tr><td></td><td></td></tr>
		<tr><td>Parent Holdings, Inc.</td><td>&#8203;</td><td>Delaware</td><td>100</td></tr>
		<tr><td></td><td>Sub One LLC</td><td>&#8203;</td><td>Hawaii</td><td>100</td></tr>
		<tr><td>Subsidiaries:</td><td>&#8203;</td><td>&#8203;</td></tr>
		<tr><td></td><td></td><td>Sub Two Corp.</td><td>New York</td><td>80</td></tr>
	</table></body></html>`
	subs, err = ParseExhibit21([]byte(indented))
	if err != nil {
		t.Fatalf("indented parse: %v", err)
	}
	if len(subs) != 3 {
		t.Fatalf("indented parsed %d subs, want 3: %+v", len(subs), subs)
	}
	if subs[2].Name != "Sub Two Corp." || subs[2].Jurisdiction != "New York" || subs[2].StakePct == nil || *subs[2].StakePct != 80 {
		t.Errorf("third sub = %+v", subs[2])
	}
}

func TestCountryFromJurisdiction(t *testing.T) {
	cases := map[string]string{
		"Delaware, U.S.":    "US",
		"Delaware":          "US",
		"Arkansas, U.S.":    "US",
		"Mexico":            "MX",
		"Canada":            "CA",
		"Singapore":         "SG",
		"South Africa":      "ZA",
		"Cayman Islands":    "KY",
		"England and Wales": "",
		"Subsidiary":        "",
		"":                  "",
	}
	for in, want := range cases {
		if got := countryFromJurisdiction(in); got != want {
			t.Errorf("countryFromJurisdiction(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSICToNAICSSector(t *testing.T) {
	cases := map[string]string{
		"2080": "311",  // beverages -> food manufacturing
		"5331": "452",  // variety stores -> general merchandise
		"6021": "5221", // national commercial banks
		"7372": "5112", // prepackaged software
		"3711": "3361", // motor vehicles
		"4813": "5173", // telephone communications
		"":     "",
	}
	for sic, want := range cases {
		if got := sicToNAICS(sic); got != want {
			t.Errorf("sicToNAICS(%q) = %q, want %q", sic, got, want)
		}
	}
}

func names(subs []Subsidiary) []string {
	out := make([]string, 0, len(subs))
	for _, s := range subs {
		out = append(out, s.Name)
	}
	if len(out) > 15 {
		return out[:15]
	}
	return out
}
