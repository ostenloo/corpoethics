package fec

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

func TestFECCorpSuperPACContributions(t *testing.T) {
	dir := t.TempDir()

	// cm.txt: col 0=CMTE_ID, col 1=CMTE_NM, col 9=CMTE_TP ('O' = super PAC), col 10=CMTE_PTY_AFFILIATION
	cmContent := strings.Join([]string{
		"C00999001|FAIRSHAKE SUPER PAC||||||||O|REP||||",
		"C00999002|REGULAR PAC||||||||Q|DEM||||",
	}, "\n") + "\n"

	// indiv rows: col 0=CMTE_ID, col 6=ENTITY_TP, col 7=NAME, col 14=AMT, col 18=MEMO_CD
	indivContent := strings.Join([]string{
		"C00999001||||||CORP|COINBASE INC.|||||||1000000||||||1",
		"C00999001||||||ORG|COINBASE INC.|||||||500000||||||2",
		// Individual to super PAC must be ignored by fec_corp
		"C00999001||||||IND|DOE, JANE|||||||250000||||||3",
		// Contribution to non-super PAC (type Q) must be ignored
		"C00999002||||||CORP|COINBASE INC.|||||||100000||||||4",
	}, "\n") + "\n"

	cmPath := writeZipFixture(t, dir, "cm24.zip", "cm.txt", cmContent)
	indivPath := writeZipFixture(t, dir, "indiv24.zip", "itcont.txt", indivContent)

	src := &CorpSource{
		Base:   &sources.Base{},
		Log:    slog.New(slog.NewTextHandler(io.Discard, nil)),
		Cycles: []int{2024},
	}
	batch := sources.RawBatch{
		Files: []sources.RawFile{
			{Tag: "committees|2024", Path: cmPath},
			{Tag: "indiv|2024", Path: indivPath},
		},
	}

	var recs []sources.PoliticalRecord
	for rec, err := range src.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse error: %v", err)
		}
		recs = append(recs, rec.(sources.PoliticalRecord))
	}

	if len(recs) != 1 {
		t.Fatalf("expected 1 corporate super PAC record, got %d: %+v", len(recs), recs)
	}
	r := recs[0]
	if r.Channel != db.ChannelCorpSuperPAC || r.AmountUSD != 1500000 {
		t.Fatalf("unexpected record: %+v", r)
	}
	if r.RecipientCommitteeID == nil || *r.RecipientCommitteeID != "C00999001" {
		t.Fatalf("expected recipient committee C00999001, got %v", r.RecipientCommitteeID)
	}
	if r.Entity.CreateIfMissing || r.Entity.AllowFuzzy {
		t.Fatalf("fec_corp must be lookup-only")
	}
}
