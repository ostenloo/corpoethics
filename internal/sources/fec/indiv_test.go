package fec

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func writeZipFixture(t *testing.T, dir, zipName, entryName, content string) string {
	t.Helper()
	p := filepath.Join(dir, zipName)
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	w, err := zw.Create(entryName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(w, content); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFECIndivAggregatesAndFiltersStoplistAndPII(t *testing.T) {
	dir := t.TempDir()

	// cm.txt: col 0 = CMTE_ID, col 10 = CMTE_PTY_AFFILIATION
	cmContent := strings.Join([]string{
		"C001||||||||||DEM||||",
		"C002||||||||||REP||||",
		"C003||||||||||DEM||||",
	}, "\n") + "\n"

	// cn.txt: col 0 = CAND_ID, col 2 = CAND_PTY_AFFILIATION
	cnContent := strings.Join([]string{
		"H0CA00001||DEM||||||||||||",
		"S0TX00002||REP||||||||||||",
	}, "\n") + "\n"

	// ccl.txt: col 0 = CAND_ID, col 3 = CMTE_ID, col 5 = CMTE_DSGN
	cclContent := strings.Join([]string{
		"H0CA00001|2024|2024|C001|H|P|1",
		"S0TX00002|2024|2024|C002|S|P|2",
	}, "\n") + "\n"

	// indiv rows (21 cols):
	// 0:CMTE_ID 6:ENTITY_TP 7:NAME 10:ZIP 11:EMPLOYER 14:AMT 18:MEMO_CD
	var indivLines []string
	// 5 companies meeting threshold (we set MinContributors=2 for the test):
	// 1. ACME CORP: 2 people -> C001 ($500+$300=$800 DEM, cand H0CA00001), 1 person -> C002 ($200 REP, cand S0TX00002)
	indivLines = append(indivLines,
		"C001||||||IND|DOE, JANE|||94105|ACME CORP|ENG|01012024|500||||||101",
		"C001||||||IND|SMITH, JOHN|||94107|ACME CORP|MGR|01022024|300||||||102",
		"C002||||||IND|DOE, JANE|||94105|ACME CORP|ENG|01032024|200||||||103",
		// Memo duplicate should be ignored
		"C001||||||IND|DOE, JANE|||94105|ACME CORP|ENG|01012024|500||||X||104",
		// Non-individual should be ignored
		"C001||||||ORG|ACME PAC|||94105|ACME CORP||01012024|5000||||||105",
		// Stoplist employers should be dropped
		"C001||||||IND|A, B|||10001|SELF-EMPLOYED||01012024|1000||||||201",
		"C001||||||IND|C, D|||10002|RETIRED||01012024|1000||||||202",
		"C001||||||IND|E, F|||10003|INFORMATION REQUESTED PER BEST EFFORTS||01012024|1000||||||203",
		// Below MinContributors (only 1 distinct person even with 2 donations)
		"C001||||||IND|LONE, WOLF|||60601|TINY SHOP INC||01012024|400||||||301",
		"C001||||||IND|LONE, WOLF|||60601|TINY SHOP INC||01022024|600||||||302",
	)
	// Add 4 more qualifying companies (2 distinct people each)
	for i, co := range []string{"BETA INC", "GAMMA LLC", "DELTA CO", "EPSILON CORP"} {
		indivLines = append(indivLines,
			fmt.Sprintf("C001||||||IND|PERSON1_%d|||1000%d|%s||01012024|250||||||40%d", i, i, co, i),
			fmt.Sprintf("C003||||||IND|PERSON2_%d|||2000%d|%s||01022024|350||||||50%d", i, i, co, i),
		)
	}

	cmPath := writeZipFixture(t, dir, "cm24.zip", "cm.txt", cmContent)
	cnPath := writeZipFixture(t, dir, "cn24.zip", "cn.txt", cnContent)
	cclPath := writeZipFixture(t, dir, "ccl24.zip", "ccl.txt", cclContent)
	indivPath := writeZipFixture(t, dir, "indiv24.zip", "itcont.txt", strings.Join(indivLines, "\n")+"\n")

	src := &IndivSource{
		Base:            &sources.Base{},
		Log:             slog.New(slog.NewTextHandler(io.Discard, nil)),
		Cycles:          []int{2024},
		MinContributors: 2,
	}
	batch := sources.RawBatch{
		Files: []sources.RawFile{
			{Tag: "committees|2024", Path: cmPath},
			{Tag: "candidates|2024", Path: cnPath},
			{Tag: "ccl|2024", Path: cclPath},
			{Tag: "indiv|2024", Path: indivPath},
		},
	}

	partyRecs := map[string]sources.PoliticalRecord{}
	candRecs := map[string]sources.EmployeeCandidateFlowRecord{}

	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		// Verify no individual name appears anywhere in record ID or Entity name.
		raw := fmt.Sprintf("%+v", rec)
		for _, pii := range []string{"DOE", "SMITH", "WOLF", "PERSON1", "PERSON2"} {
			if strings.Contains(raw, pii) {
				t.Fatalf("PII %q leaked into record: %s", pii, raw)
			}
		}
		switch r := rec.(type) {
		case sources.PoliticalRecord:
			if r.Channel != db.ChannelEmployee {
				t.Fatalf("expected channel %s, got %s", db.ChannelEmployee, r.Channel)
			}
			if r.Entity.CreateIfMissing || r.Entity.AllowFuzzy {
				t.Fatalf("fec_indiv must be lookup-only without fuzzy match")
			}
			partyRecs[r.ID] = r
		case sources.EmployeeCandidateFlowRecord:
			candRecs[r.ID] = r
		default:
			t.Fatalf("unexpected record type %T", rec)
		}
	}

	// Verify ACME totals match hand count.
	acmeDem, ok := partyRecs["fec_indiv:2024:acme:DEM"]
	if !ok || acmeDem.AmountUSD != 800 {
		t.Fatalf("expected acme DEM=800, got %+v (ok=%v)", acmeDem, ok)
	}
	acmeRep, ok := partyRecs["fec_indiv:2024:acme:REP"]
	if !ok || acmeRep.AmountUSD != 200 {
		t.Fatalf("expected acme REP=200, got %+v (ok=%v)", acmeRep, ok)
	}
	acmeCand1, ok := candRecs["fec_indiv_cand:2024:acme:H0CA00001"]
	if !ok || acmeCand1.AmountUSD != 800 || acmeCand1.Contributors != 2 {
		t.Fatalf("expected acme H0CA00001=800 (2 contributors), got %+v (ok=%v)", acmeCand1, ok)
	}

	// Verify TINY SHOP INC (below threshold) and stoplist employers were dropped.
	for id := range partyRecs {
		if strings.Contains(id, "tiny") || strings.Contains(id, "self") || strings.Contains(id, "retired") {
			t.Fatalf("unexpected employer emitted: %s", id)
		}
	}
	// Verify all 5 qualifying companies emitted party records (ACME has 2 parties, other 4 have 1 each = 6).
	if len(partyRecs) != 6 {
		t.Fatalf("expected 6 party records across 5 companies, got %d: %v", len(partyRecs), partyRecs)
	}
}
