package fec

import (
	"testing"
	"time"
)

func TestPACNamePrefersConnectedOrganization(t *testing.T) {
	got := pacName(committee{
		Name:             "SOME HOLDING CO POLITICAL ACTION COMMITTEE",
		ConnectedOrgName: "Some Holding Company",
	})
	if got != "Some Holding Company" {
		t.Errorf("pacName = %q, want the connected organization name", got)
	}
}

func TestPACNameStripsCommitteeBoilerplate(t *testing.T) {
	cases := map[string]string{
		"OSCAR HEALTH, INC. POLITICAL ACTION COMMITTEE":                                                            "OSCAR HEALTH, INC.",
		"PIVOTAL HEALTH TECHNOLOGIES, INC. POLITICAL ACTION COMMITTEE (PIVOTAL HEALTH POLITICAL ACTION COMMITTEE)": "PIVOTAL HEALTH TECHNOLOGIES, INC.",
		"TYSON FOODS INC PAC": "TYSON FOODS INC",
		"GENERAL MILLS INC EMPLOYEES POLITICAL ACTION COMMITTEE": "GENERAL MILLS INC",
		"ACME CORP GOOD GOVERNMENT FUND":                         "ACME CORP",
		"A COMPANY WITH NO SUFFIX":                               "A COMPANY WITH NO SUFFIX",
	}
	for in, want := range cases {
		if got := pacName(committee{Name: in}); got != want {
			t.Errorf("pacName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCurrentCycleIsTheEvenYear(t *testing.T) {
	cases := map[string]int{
		"2026-12-07": 2026,
		"2025-01-01": 2026,
		"2024-06-30": 2024,
		"2027-03-01": 2028,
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

func TestLastIndexAcceptsBothJSONShapes(t *testing.T) {
	// OpenFEC returns last_index as a number for some endpoints and a string for
	// others; both have to page correctly.
	if got := asString(float64(12345)); got != "12345" {
		t.Errorf("asString(number) = %q, want 12345", got)
	}
	if got := asString("12345"); got != "12345" {
		t.Errorf("asString(string) = %q, want 12345", got)
	}
	if got := asString(nil); got != "" {
		t.Errorf("asString(nil) = %q, want empty", got)
	}
}
