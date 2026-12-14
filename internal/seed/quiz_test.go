package seed_test

import (
	"testing"

	"github.com/ostenloo/corpoethics/internal/seed"
)

func TestQuizSeedsMeetV3CountsAndBalanceRules(t *testing.T) {
	s, err := seed.Load("../../seed")
	if err != nil {
		t.Fatalf("load seeds: %v", err)
	}

	wantVal := map[string]int{seed.QuizShort: 5, seed.QuizMedium: 8, seed.QuizLong: 10}
	for list, want := range wantVal {
		got := len(s.ValueQuestionsForList(list, nil))
		if list == seed.QuizLong {
			if got < want {
				t.Errorf("values list %q has %d questions, want at least %d", list, got, want)
			}
		} else if got != want {
			t.Errorf("values list %q has %d questions, want %d", list, got, want)
		}
	}

	wantPol := map[string]int{seed.QuizShort: 6, seed.QuizMedium: 12, seed.QuizLong: 20}
	for list, want := range wantPol {
		got := len(s.PoliticsStatementsForList(list))
		if got != want {
			t.Errorf("politics list %q has %d statements, want %d", list, got, want)
		}
	}

	if err := seed.ValidatePoliticsBalance(s.QuizPolitics.Statements); err != nil {
		t.Fatalf("balance rules failed: %v", err)
	}
	if len(s.QuizPolitics.Reserve) == 0 {
		t.Error("expected reserve statements in seed/quiz_politics.yaml")
	}
}

func TestValidatePoliticsBalanceRejectsUnbalancedList(t *testing.T) {
	bad := []seed.QuizPoliticsStatement{
		{ID: "a", Axis: "economy", AgreeDirection: 1, Lean: "a", Lists: []string{"short"}},
		{ID: "b", Axis: "economy", AgreeDirection: 1, Lean: "b", Lists: []string{"short"}},
	}
	if err := seed.ValidatePoliticsBalance(bad); err == nil {
		t.Fatal("expected balance error for +2/-0 on economy")
	}

	badLean := []seed.QuizPoliticsStatement{
		{ID: "a", Axis: "economy", AgreeDirection: 1, Lean: "a", Lists: []string{"short"}},
		{ID: "b", Axis: "economy", AgreeDirection: -1, Lean: "a", Lists: []string{"short"}},
	}
	if err := seed.ValidatePoliticsBalance(badLean); err == nil {
		t.Fatal("expected balance error for lean a=2, b=0")
	}
}
