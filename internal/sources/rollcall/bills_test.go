package rollcall

import (
	"math"
	"path/filepath"
	"testing"

	"github.com/ostenloo/corpoethics/internal/seed"
)

func TestAxisScoresReaderAndLawmakerIdentical(t *testing.T) {
	bills := []seed.QuizBill{
		{ID: "b1", Axis: "economy", YeaDirection: 1, Votes: []seed.BillVoteRef{{Congress: 117, Chamber: "house", Roll: 1}}},
		{ID: "b2", Axis: "economy", YeaDirection: -1, Votes: []seed.BillVoteRef{{Congress: 117, Chamber: "house", Roll: 2}}},
		{ID: "b3", Axis: "economy", YeaDirection: 1, Votes: []seed.BillVoteRef{{Congress: 117, Chamber: "house", Roll: 3}}},
		{ID: "c1", Axis: "choices", YeaDirection: -1, Votes: []seed.BillVoteRef{{Congress: 117, Chamber: "house", Roll: 4}}},
		{ID: "c2", Axis: "choices", YeaDirection: 1, Votes: []seed.BillVoteRef{{Congress: 117, Chamber: "house", Roll: 5}}},
	}

	// Reader votes identically to lawmaker L1: yea on b1, nay on b2, unsure on b3; yea on c1, nay on c2.
	readerVotes := map[string]string{
		"b1": "yea",
		"b2": "nay",
		"b3": "unsure",
		"c1": "yea",
		"c2": "nay",
	}
	votesByKey := map[string]map[string]string{
		"117|house|1": {"L1": "yea"},
		"117|house|2": {"L1": "nay"},
		"117|house|3": {"L1": "not_voting"},
		"117|house|4": {"L1": "yea"},
		"117|house|5": {"L1": "nay"},
	}

	rPos := AxisScores(readerVotes, bills)
	lScores := LawmakerBillAxisScores(bills, votesByKey)

	if rPos.Economy == nil || *rPos.Economy != lScores["economy"]["L1"] {
		t.Fatalf("reader economy %v != lawmaker %v", rPos.Economy, lScores["economy"]["L1"])
	}
	if rPos.Choices == nil || *rPos.Choices != lScores["choices"]["L1"] {
		t.Fatalf("reader choices %v != lawmaker %v", rPos.Choices, lScores["choices"]["L1"])
	}
	// b1 (+1*1=+1) and b2 (-1*-1=+1) -> +100; b3 unsure ignored.
	if *rPos.Economy != 100 || *rPos.Choices != -100 {
		t.Fatalf("expected (+100, -100), got (%v, %v)", *rPos.Economy, *rPos.Choices)
	}
}

func TestAxisScoresOneAnsweredBillReturnsNil(t *testing.T) {
	bills := []seed.QuizBill{
		{ID: "b1", Axis: "economy", YeaDirection: 1},
		{ID: "b2", Axis: "economy", YeaDirection: -1},
	}
	pos := AxisScores(map[string]string{"b1": "yea", "b2": "unsure"}, bills)
	if pos.Economy != nil {
		t.Fatalf("expected nil economy with only 1 answered bill, got %v", *pos.Economy)
	}
}

func TestAllYesReaderOnShortDoesNotLandAtPole(t *testing.T) {
	seeds, err := seed.Load(filepath.Join("..", "..", "..", "seed"))
	if err != nil {
		t.Fatal(err)
	}
	shortBills := []seed.QuizBill{}
	allYes := map[string]string{}
	for _, b := range seeds.QuizBills {
		for _, l := range b.Lists {
			if l == seed.QuizShort {
				shortBills = append(shortBills, b)
				allYes[b.ID] = "yea"
				break
			}
		}
	}
	pos := AxisScores(allYes, shortBills)
	if pos.Economy == nil || pos.Choices == nil {
		t.Fatalf("expected both axes placed for all-yes Short reader, got %+v", pos)
	}
	if math.Abs(*pos.Economy) >= 99 || math.Abs(*pos.Choices) >= 99 {
		t.Fatalf("all-yes Short reader landed at a pole: econ=%v choices=%v", *pos.Economy, *pos.Choices)
	}
}
