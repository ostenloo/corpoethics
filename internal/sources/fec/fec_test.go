package fec

import (
	"testing"
	"time"
)

func TestCompanyPrefersFECsOwnConnectedOrg(t *testing.T) {
	// The bulk committee master states the sponsoring organisation, so it is used
	// rather than guessed at from the PAC's registered name.
	c := committee{
		Name:         "HALLMARK CARDS, INC. PAC (HALLPAC)",
		ConnectedOrg: "HALLMARK CARDS, INC.",
	}
	if got := c.Company(); got != "HALLMARK CARDS, INC." {
		t.Errorf("Company() = %q, want the connected organisation", got)
	}
}

func TestCompanyIgnoresPlaceholderConnectedOrg(t *testing.T) {
	for _, placeholder := range []string{"NONE", "none", "N/A", "NA", "Not Applicable"} {
		c := committee{
			Name:         "AMAZON.COM SERVICES LLC SEPARATE SEGREGATED FUND (AMAZON PAC)",
			ConnectedOrg: placeholder,
		}
		if got := c.Company(); got != "AMAZON.COM SERVICES LLC" {
			t.Errorf("Company(ConnectedOrg=%q) = %q, want AMAZON.COM SERVICES LLC", placeholder, got)
		}
	}
}

func TestCompanyFallsBackToStrippedPACName(t *testing.T) {
	cases := map[string]string{
		"OSCAR HEALTH, INC. POLITICAL ACTION COMMITTEE":                                                            "OSCAR HEALTH, INC.",
		"TYSON FOODS INC PAC":                                                                                      "TYSON FOODS INC",
		"GENERAL MILLS INC EMPLOYEES POLITICAL ACTION COMMITTEE":                                                   "GENERAL MILLS INC",
		"ACME CORP GOOD GOVERNMENT FUND":                                                                           "ACME CORP",
		"AMAZON.COM SERVICES LLC SEPARATE SEGREGATED FUND (AMAZON PAC)":                                            "AMAZON.COM SERVICES LLC",
		"THE COCA-COLA COMPANY NONPARTISAN COMMITTEE FOR GOOD GOVERNMENT":                                          "THE COCA-COLA COMPANY",
		"PIVOTAL HEALTH TECHNOLOGIES, INC. POLITICAL ACTION COMMITTEE (PIVOTAL HEALTH POLITICAL ACTION COMMITTEE)": "PIVOTAL HEALTH TECHNOLOGIES, INC.",
		"A COMPANY WITH NO SUFFIX":                                                                                 "A COMPANY WITH NO SUFFIX",
	}
	for in, want := range cases {
		if got := (committee{Name: in}).Company(); got != want {
			t.Errorf("Company(%q) = %q, want %q", in, got, want)
		}
	}
}

// Money spent attacking a party's candidate is not money given to that party.
// Counting 24A or 24N as support would invert the fact the report shows.
func TestOppositionSpendingIsNotCountedAsSupport(t *testing.T) {
	for _, code := range []string{"24A", "24N"} {
		if supportTypes[code] {
			t.Errorf("transaction type %s counts as support; it is spending against a candidate", code)
		}
	}
	for _, code := range []string{"24K", "24C", "24E", "24F", "24Z"} {
		if !supportTypes[code] {
			t.Errorf("transaction type %s should count as support", code)
		}
	}
}

func TestNormalizeParty(t *testing.T) {
	cases := map[string]string{
		"REP": "REP", "rep": "REP", "RMD": "REP",
		"DEM": "DEM", "DFL": "DEM", "DMD": "DEM",
		"LIB": "LIB", "GRE": "GRE",
		"": "", "UNK": "", "NON": "", "NPA": "",
	}
	for in, want := range cases {
		if got := normalizeParty(in); got != want {
			t.Errorf("normalizeParty(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCurrentCycleIsTheEvenYear(t *testing.T) {
	cases := map[string]int{
		"2026-12-08": 2026, "2025-01-01": 2026, "2024-06-30": 2024, "2027-03-01": 2028,
	}
	for in, want := range cases {
		d, err := time.Parse("2006-01-02", in)
		if err != nil {
			t.Fatal(err)
		}
		if got := currentCycle(d); got != want {
			t.Errorf("currentCycle(%s) = %d, want %d", in, got, want)
		}
	}
}

func TestAtToleratesShortRows(t *testing.T) {
	// A handful of bulk rows carry stray pipes in free text, so a row can come out
	// shorter than the schema. Reading past the end must give "" rather than panic.
	f := []string{"C00000059", "HALLMARK"}
	if got := at(f, 13); got != "" {
		t.Errorf("at(short row, 13) = %q, want empty", got)
	}
	if got := at(f, 0); got != "C00000059" {
		t.Errorf("at(f,0) = %q", got)
	}
}
