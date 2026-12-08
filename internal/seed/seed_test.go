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
	// The Corporate Prosecution Registry's crime codes reach further than spec 6.1's
	// prose suggests: it carries Fraud - Tax, Wildlife, OSHA / Workplace Safety and
	// FDCA / Food cases as well as the fraud and pollution ones the spec names. Those
	// issues are listed against cpr because we hold real convictions on them, and
	// reporting coverage "none" for an issue we have data on would be the worse error.
	// TestEveryEmittedIssueIsClaimedInTheSeed in internal/sources/cpr keeps the two
	// in step.
	for _, covered := range []string{
		"gov.tax_avoidance", "env.deforestation_biodiversity",
		"labor.worker_safety", "consumer.product_safety",
	} {
		found := false
		for _, src := range sources[covered] {
			if src == "cpr" {
				found = true
			}
		}
		if !found {
			t.Errorf("issue %s does not list cpr, though the registry adapter emits it", covered)
		}
	}

	// Issues with no structured incident source must stay uncovered, not quietly claim a source.
	// (env.climate is populated via GHGRP metric ratings rather than universal incident coverage,
	// so non-reporters keep coverage "none" instead of receiving a clean score.)
	for _, uncovered := range []string{
		"consumer.privacy_data", "consumer.predatory_finance", "hr.supply_chain_abuse",
		"animals.welfare", "labor.discrimination", "env.climate",
	} {
		if len(sources[uncovered]) != 0 {
			t.Errorf("issue %s claims incident sources %v, but should stay uncovered until a source is added", uncovered, sources[uncovered])
		}
	}
	// Phase 2 structured incident sources wired in M2.
	for issue, want := range map[string]string{
		"labor.union_busting":     "nlrb",
		"hr.conflict_sanctions":   "opensanctions",
		"consumer.product_safety": "cpsc",
	} {
		found := false
		for _, src := range sources[issue] {
			if src == want {
				found = true
			}
		}
		if !found {
			t.Errorf("issue %s does not list M2 source %s (have %v)", issue, want, sources[issue])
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
