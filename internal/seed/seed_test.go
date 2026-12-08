package seed_test

import (
	"testing"

	"github.com/ostenloo/corpoethics/internal/seed"
)

// TestSeedsLoad is the guard on the YAML: a malformed file, a duplicate issue code or
// an issue claiming an unregistered source fails here rather than at bootstrap.
func TestSeedsLoad(t *testing.T) {
	s, err := seed.Load("../../seed")
	if err != nil {
		t.Fatalf("load seeds: %v", err)
	}
	if len(s.Issues) < 7 {
		t.Errorf("issue groups = %d, want the 7 groups in spec 6.1", len(s.Issues))
	}
	codes := s.IssueCodes()
	if len(codes) < 20 {
		t.Errorf("issue codes = %d, want at least 20", len(codes))
	}
	// The v1 sources the spec names for each covered group must be wired up.
	sources := s.IssueSources()
	for issue, want := range map[string]string{
		"labor.worker_safety":          "osha",
		"labor.wage_theft":             "whd",
		"env.pollution":                "echo",
		"consumer.product_safety":      "openfda",
		"gov.bribery_corruption":       "cpr",
		"politics.party_contributions": "fec",
		"politics.lobbying":            "lda",
	} {
		found := false
		for _, s := range sources[issue] {
			if s == want {
				found = true
			}
		}
		if !found {
			t.Errorf("issue %s does not list source %s (have %v)", issue, want, sources[issue])
		}
	}
	// Issues with no v1 source must stay uncovered, not quietly claim a source.
	for _, uncovered := range []string{
		"consumer.privacy_data", "hr.supply_chain_abuse", "animals.welfare",
		"gov.tax_avoidance", "labor.union_busting", "env.climate",
	} {
		if len(sources[uncovered]) != 0 {
			t.Errorf("issue %s claims v1 sources %v, but the spec has no v1 source for it", uncovered, sources[uncovered])
		}
	}
	if len(s.Categories) < 10 {
		t.Errorf("category groups = %d, want the ~40 consumer categories of spec 6.8", len(s.Categories))
	}
}

func TestNAICSLongestPrefixWins(t *testing.T) {
	s, err := seed.Load("../../seed")
	if err != nil {
		t.Fatalf("load seeds: %v", err)
	}
	// 311615 (poultry processing) must land on food manufacturing, not the bare
	// "31" sector, when the more specific key exists.
	key, entry, ok := s.IndustryForNAICS("311615")
	if !ok {
		t.Fatal("311615 did not match any NAICS entry")
	}
	if key != "311" {
		t.Errorf("311615 matched %q, want the longer prefix 311", key)
	}
	if len(entry.Wikidata) == 0 {
		t.Error("NAICS entry has no Wikidata industry QIDs to compare against")
	}
	if _, _, ok := s.IndustryForNAICS("99"); ok {
		t.Error("unknown NAICS 99 should not match")
	}
}
