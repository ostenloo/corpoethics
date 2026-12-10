package rollcall

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/seed"
)

// Spec v3 acceptance: "Map user position and company distances match a hand-computed
// fixture (3 statements, 2 companies) to the point."
func TestHandComputedPoliticalFixtureMatchesToThePoint(t *testing.T) {
	statements := []seed.QuizPoliticsStatement{
		{
			ID: "s1", Axis: "economy", AgreeDirection: 1, Lean: "b",
			Votes: []seed.QuizVoteRef{{Congress: 118, Chamber: "house", Roll: 1, YeaMeans: "agree"}},
		},
		{
			ID: "s2", Axis: "economy", AgreeDirection: -1, Lean: "a",
			Votes: []seed.QuizVoteRef{{Congress: 118, Chamber: "house", Roll: 2, YeaMeans: "agree"}},
		},
		{
			ID: "s3", Axis: "choices", AgreeDirection: 1, Lean: "a",
			Votes: []seed.QuizVoteRef{{Congress: 118, Chamber: "house", Roll: 3, YeaMeans: "agree"}},
		},
		{
			ID: "s4", Axis: "choices", AgreeDirection: -1, Lean: "b",
			Votes: []seed.QuizVoteRef{{Congress: 118, Chamber: "house", Roll: 4, YeaMeans: "agree"}},
		},
	}

	// User answers:
	//   economy: s1 = -1 (dir +1 => -1), s2 = +2 (dir -1 => -2) -> mean = -1.5 -> 50 * -1.5 = -75
	//   choices: s3 = +1 (dir +1 => +1), s4 = -1 (dir -1 => +1) -> mean = +1.0 -> 50 * +1.0 = +50
	user := UserPosition(statements, map[string]any{
		"s1": -1,
		"s2": 2,
		"s3": 1,
		"s4": -1,
	})
	if user.Economy == nil || *user.Economy != -75 {
		t.Fatalf("user economy = %v, want -75", user.Economy)
	}
	if user.Choices == nil || *user.Choices != 50 {
		t.Fatalf("user choices = %v, want 50", user.Choices)
	}

	// Lawmakers:
	//   L1 votes: r1=yea (+100 econ), r2=nay (+100 econ) => econ +100; r3=nay (-100), r4=yea (-100) => choices -100
	//   L2 votes: r1=nay (-100 econ), r2=yea (-100 econ) => econ -100; r3=yea (+100), r4=nay (+100) => choices +100
	//   L3 votes: r1=yea (+100 econ), r2=yea (-100 econ) => econ 0;    r3=yea (+100), r4=yea (-100) => choices 0
	votes := map[string]map[string]string{
		"118|house|1": {"L1": "yea", "L2": "nay", "L3": "yea"},
		"118|house|2": {"L1": "nay", "L2": "yea", "L3": "yea"},
		"118|house|3": {"L1": "nay", "L2": "yea", "L3": "yea"},
		"118|house|4": {"L1": "yea", "L2": "nay", "L3": "yea"},
	}
	scores := LawmakerAxisScores(statements, votes)

	// Company A gives $300 to L1 (+100, -100) and $100 to L3 (0, 0):
	//   econ = (300*100 + 100*0)/400 = +75
	//   choices = (300*-100 + 100*0)/400 = -75
	cAEcon, _, _ := WeightedPositionAndSD([]RecipientScore{
		{BioguideID: "L1", Score: scores["economy"]["L1"], Dollars: 300},
		{BioguideID: "L3", Score: scores["economy"]["L3"], Dollars: 100},
	}, 1)
	cAChoices, _, _ := WeightedPositionAndSD([]RecipientScore{
		{BioguideID: "L1", Score: scores["choices"]["L1"], Dollars: 300},
		{BioguideID: "L3", Score: scores["choices"]["L3"], Dollars: 100},
	}, 2)
	if math.Round(cAEcon) != 75 || math.Round(cAChoices) != -75 {
		t.Fatalf("Company A = (%.1f, %.1f), want (75, -75)", cAEcon, cAChoices)
	}
	// Distance(User(-75, 50), Company A(75, -75)) = sqrt(150^2 + 125^2) = sqrt(38125) = 195.25 -> 195
	distA, ok := Distance(user, db.PoliticalPosition{Economy: &cAEcon, Choices: &cAChoices})
	if !ok || distA != 195 {
		t.Errorf("distance A = %d (ok=%v), want 195", distA, ok)
	}
	if Closeness(distA) != 0 {
		t.Errorf("closeness A = %d, want 0", Closeness(distA))
	}

	// Company B gives $300 to L2 (-100, +100) and $100 to L3 (0, 0):
	//   econ = -75, choices = +75
	cBEcon, _, _ := WeightedPositionAndSD([]RecipientScore{
		{BioguideID: "L2", Score: scores["economy"]["L2"], Dollars: 300},
		{BioguideID: "L3", Score: scores["economy"]["L3"], Dollars: 100},
	}, 3)
	cBChoices, _, _ := WeightedPositionAndSD([]RecipientScore{
		{BioguideID: "L2", Score: scores["choices"]["L2"], Dollars: 300},
		{BioguideID: "L3", Score: scores["choices"]["L3"], Dollars: 100},
	}, 4)
	if math.Round(cBEcon) != -75 || math.Round(cBChoices) != 75 {
		t.Fatalf("Company B = (%.1f, %.1f), want (-75, 75)", cBEcon, cBChoices)
	}
	// Distance(User(-75, 50), Company B(-75, 75)) = 25, closeness = 75
	distB, ok := Distance(user, db.PoliticalPosition{Economy: &cBEcon, Choices: &cBChoices})
	if !ok || distB != 25 {
		t.Errorf("distance B = %d (ok=%v), want 25", distB, ok)
	}
	if Closeness(distB) != 75 {
		t.Errorf("closeness B = %d, want 75", Closeness(distB))
	}
}

func TestUserPositionRequiresAtLeastTwoNonSkippedPerAxis(t *testing.T) {
	statements := []seed.QuizPoliticsStatement{
		{ID: "e1", Axis: "economy", AgreeDirection: 1},
		{ID: "e2", Axis: "economy", AgreeDirection: -1},
		{ID: "c1", Axis: "choices", AgreeDirection: 1},
	}
	pos := UserPosition(statements, map[string]any{
		"e1": 2,
		"e2": "skip",
		"c1": 1,
	})
	if pos.Economy != nil || pos.Choices != nil {
		t.Errorf("expected nil on both axes with <2 non-skipped answers, got %+v", pos)
	}
}

func TestParseVoteviewCSVsAndLegislatorsYAML(t *testing.T) {
	dir := t.TempDir()
	rcPath := filepath.Join(dir, "rc.csv")
	_ = os.WriteFile(rcPath, []byte("congress,chamber,rollnumber,date,vote_desc\n118,House,265,2023-06-14,REINS Act\n"), 0o644)
	recs, err := parseRollCallsCSV(rcPath)
	if err != nil || len(recs) != 1 || recs[0].Chamber != "house" || recs[0].Roll != 265 {
		t.Fatalf("parseRollCallsCSV = %+v, err=%v", recs, err)
	}

	legPath := filepath.Join(dir, "leg.yaml")
	_ = os.WriteFile(legPath, []byte("- id:\n    bioguide: A000001\n    fec:\n      - H0CA01001\n"), 0o644)
	pairs, err := parseLegislatorsYAML(legPath)
	if err != nil || len(pairs) != 1 || pairs[0].bioguide != "A000001" || pairs[0].fecID != "H0CA01001" {
		t.Fatalf("parseLegislatorsYAML = %+v, err=%v", pairs, err)
	}
}
