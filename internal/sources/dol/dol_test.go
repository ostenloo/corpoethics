package dol

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// The DOL Open Data Portal needs a key, so these fixtures are written from the
// published dataset schemas rather than recorded from a live call. They exist to pin
// the record mapping and the rubric inputs; docs/source-notes.md records that the
// endpoint names and column names still need confirming against a real key.
func writeFixture(t *testing.T, name string, rows []map[string]any) sources.RawFile {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name+".json")
	body, err := json.Marshal(map[string]any{"data": rows})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return sources.RawFile{ID: 1, Path: path}
}

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestOSHAEmitsOnlyInspectionsWithViolations(t *testing.T) {
	inspections := writeFixture(t, "insp", []map[string]any{
		{"activity_nr": "100", "estab_name": "Acme Packing Co", "open_date": "2026-03-02",
			"site_state": "IA", "naics_code": "311615", "close_case_date": "2026-06-01"},
		{"activity_nr": "200", "estab_name": "Clean Shop Inc", "open_date": "2026-04-01",
			"site_state": "TX", "naics_code": "3361"},
	})
	inspections.Tag = "inspections"
	violations := writeFixture(t, "viol", []map[string]any{
		{"activity_nr": "100", "viol_type": "W", "current_penalty": "145000",
			"nr_instances": "2", "issuance_date": "2026-05-12", "gravity": "10"},
		{"activity_nr": "100", "viol_type": "S", "current_penalty": "15000",
			"nr_instances": "1", "issuance_date": "2026-05-12"},
	})
	violations.Tag = "violations"

	s := &OSHA{Base: &sources.Base{RunID: 1}, Log: discard()}
	batch := sources.RawBatch{RunID: 1, Files: []sources.RawFile{inspections, violations}}

	var recs []sources.IncidentRecord
	for rec, err := range s.Parse(context.Background(), batch) {
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		recs = append(recs, rec.(sources.IncidentRecord))
	}
	if len(recs) != 1 {
		t.Fatalf("got %d incidents, want 1: an inspection with no violations is not an incident", len(recs))
	}
	r := recs[0]
	if r.ID != "100" {
		t.Errorf("record id = %q, want the activity number 100", r.ID)
	}
	if !r.Facts.OSHAWillfulOrRepeat {
		t.Error("a willful violation was not flagged for the rubric")
	}
	if !r.Facts.OSHASerious {
		t.Error("a serious violation was not flagged")
	}
	if r.Facts.PenaltyUSD == nil || *r.Facts.PenaltyUSD != 160000 {
		t.Errorf("penalty = %v, want the 160000 sum of both citations", r.Facts.PenaltyUSD)
	}
	if r.Status != db.StatusAdjudicated {
		t.Errorf("status = %q, want adjudicated for a closed case", r.Status)
	}
	if got := r.AnnouncedOn.Format("2006-01-02"); got != "2026-05-12" {
		t.Errorf("announced_on = %s, want the citation issuance date 2026-05-12", got)
	}
	if len(r.Issues) != 1 || r.Issues[0] != "labor.worker_safety" {
		t.Errorf("issues = %v, want [labor.worker_safety]", r.Issues)
	}
	if r.Parties[0].NAICS != "311615" {
		t.Errorf("party NAICS = %q, want 311615 for industry disambiguation", r.Parties[0].NAICS)
	}
	if len(r.Evidence) == 0 || !r.Evidence[0].Verified {
		t.Fatal("no verified evidence")
	}

	// A willful violation is a level-4 finding whatever the penalty (6.2).
	cfg, err := score.LoadConfig("../../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if level, basis := cfg.Severity(r.Facts); level != 4 {
		t.Errorf("severity = %d (%s), want 4 for a willful violation", level, basis)
	}
}

func TestOSHAOpenCaseIsOnlyCharged(t *testing.T) {
	inspections := writeFixture(t, "insp", []map[string]any{
		{"activity_nr": "300", "estab_name": "Pending Co", "open_date": "2026-09-01", "site_state": "OH"},
	})
	inspections.Tag = "inspections"
	violations := writeFixture(t, "viol", []map[string]any{
		{"activity_nr": "300", "viol_type": "S", "current_penalty": "9000", "issuance_date": "2026-10-01"},
	})
	violations.Tag = "violations"

	s := &OSHA{Base: &sources.Base{RunID: 1}, Log: discard()}
	for rec, err := range s.Parse(context.Background(), sources.RawBatch{
		Files: []sources.RawFile{inspections, violations}}) {
		if err != nil {
			t.Fatal(err)
		}
		r := rec.(sources.IncidentRecord)
		if r.Status != db.StatusCharged {
			t.Errorf("status = %q, want charged while the case is open", r.Status)
		}
	}
}

func TestWHDSplitsWageTheftFromChildLabor(t *testing.T) {
	actions := writeFixture(t, "actions", []map[string]any{
		{"case_id": "WH-1", "legal_name": "Packing Partners LLC", "trade_nm": "Packing Partners",
			"findings_start_date": "2025-01-01", "findings_end_date": "2026-02-01",
			"case_violtn_cnt": "12", "bw_atp_amt": "250000", "cmp_assd_amt": "50000",
			"ee_violtd_cnt": "90", "flsa_cl_minor_cnt": "34",
			"flsa_cl_cmp_assd_amt": "1500000", "st_cd": "NE", "naic_cd": "311615"},
		{"case_id": "WH-2", "legal_name": "Just Wages Inc", "findings_end_date": "2026-03-01",
			"case_violtn_cnt": "3", "bw_atp_amt": "12000", "st_cd": "KS", "naic_cd": "7225"},
	})
	actions.Tag = "actions"

	s := &WHD{Base: &sources.Base{RunID: 1}, Log: discard()}
	byID := map[string]sources.IncidentRecord{}
	for rec, err := range s.Parse(context.Background(), sources.RawBatch{
		Files: []sources.RawFile{actions}}) {
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		r := rec.(sources.IncidentRecord)
		byID[r.ID] = r
	}
	if len(byID) != 3 {
		t.Fatalf("got %d incidents, want 3 (one action with both findings, one with wages only)", len(byID))
	}

	wage, ok := byID["WH-1|wage"]
	if !ok {
		t.Fatal("no wage-theft incident for WH-1")
	}
	if len(wage.Issues) != 1 || wage.Issues[0] != "labor.wage_theft" {
		t.Errorf("WH-1 wage issues = %v", wage.Issues)
	}
	// Back wages plus civil money penalties are what the action cost.
	if wage.Facts.PenaltyUSD == nil || *wage.Facts.PenaltyUSD != 300000 {
		t.Errorf("wage penalty = %v, want 300000", wage.Facts.PenaltyUSD)
	}
	if wage.Facts.AffectedCount == nil || *wage.Facts.AffectedCount != 90 {
		t.Errorf("affected = %v, want 90 employees", wage.Facts.AffectedCount)
	}
	if wage.Facts.ForcedOrChildLabor {
		t.Error("the wage-theft incident must not claim a child labor finding")
	}

	child, ok := byID["WH-1|child"]
	if !ok {
		t.Fatal("no child-labor incident for WH-1")
	}
	if len(child.Issues) != 1 || child.Issues[0] != "labor.forced_child_labor" {
		t.Errorf("child issues = %v", child.Issues)
	}
	if !child.Facts.ForcedOrChildLabor {
		t.Error("child labor was not flagged for the rubric")
	}
	if child.Facts.AffectedCount == nil || *child.Facts.AffectedCount != 34 {
		t.Errorf("minors = %v, want 34", child.Facts.AffectedCount)
	}

	// A child labor finding is a level-5 incident whatever the penalty (6.2).
	cfg, err := score.LoadConfig("../../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if level, _ := cfg.Severity(child.Facts); level != 5 {
		t.Errorf("child labor severity = %d, want 5", level)
	}

	// The action with no child labor findings produces only the wage incident.
	if _, exists := byID["WH-2|child"]; exists {
		t.Error("an action with no child labor findings produced a child labor incident")
	}
	if _, exists := byID["WH-2|wage"]; !exists {
		t.Error("WH-2 produced no wage incident")
	}
}

func TestPortalPayloadShapes(t *testing.T) {
	// The portal has wrapped its rows under different keys; all of them must read.
	for _, body := range []string{
		`{"data":[{"a":"1"}]}`,
		`{"results":[{"a":"1"}]}`,
		`{"records":[{"a":"1"}]}`,
		`[{"a":"1"}]`,
	} {
		got, err := rows([]byte(body))
		if err != nil || len(got) != 1 {
			t.Errorf("rows(%s) = %v, %v; want one row", body, got, err)
		}
	}
	if _, err := rows([]byte(`{"message":"The API key is missing"}`)); err == nil {
		t.Error("an error document should not parse as rows")
	}
}

func TestFieldFallbacksTolerateRenames(t *testing.T) {
	row := map[string]any{"ESTAB_NAME": "Upper Case Co", "current_penalty": 1234.5}
	if got := field(row, "estab_name"); got != "Upper Case Co" {
		t.Errorf("field fell through on an upper-case column: %q", got)
	}
	if got := fieldFloat(row, "penalty_current", "current_penalty"); got == nil || *got != 1234.5 {
		t.Errorf("fieldFloat = %v, want 1234.5 from the second name", got)
	}
	if got := field(row, "missing_entirely"); got != "" {
		t.Errorf("field(missing) = %q, want empty", got)
	}
}
