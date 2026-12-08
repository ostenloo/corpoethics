package resolve

import (
	"sync"
	"testing"
)

func TestNormalize(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Tyson Foods, Inc.", "tyson foods"},
		{"TYSON FOODS INCORPORATED", "tyson foods"},
		{"WAL-MART ASSOCIATES INC", "wal mart associates"},
		{"The Coca-Cola Company", "coca cola"},
		{"Procter & Gamble Co", "procter and gamble"},
		{"Nestlé S.A.", "nestle"},
		{"Société Générale", "societe generale"},
		{"Volkswagen AG", "volkswagen"},
		{"Siemens GmbH & Co. KG", "siemens"},
		{"U.S. Foods, Inc.", "us foods"},
		{"  Apple   Inc   ", "apple"},
		{"Inc", "inc"}, // never strip the only word
		{"Ltd", "ltd"}, // same
		{"3M Company", "3m"},
		{"AT&T Inc.", "at and t"},
		{"Smucker's", "smucker s"},
		{"", ""},
	}
	for _, c := range cases {
		if got := Normalize(c.in); got != c.want {
			t.Errorf("Normalize(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNormalizeIsStable(t *testing.T) {
	// Normalizing an already-normal name must be a no-op, or stored norms drift.
	for _, s := range []string{"tyson foods", "coca cola", "at and t", "3m"} {
		if got := Normalize(s); got != s {
			t.Errorf("Normalize(%q) = %q, want unchanged", s, got)
		}
	}
}

func TestFranchiseBrand(t *testing.T) {
	cases := []struct {
		in    string
		brand string
		ok    bool
	}{
		{"SHAH ENTERPRISES LLC DBA SUBWAY #1234", "subway", true},
		{"J&R FOODS INC D/B/A MCDONALDS 4471", "mcdonalds", true},
		{"BRIGHT STAR INC. doing business as Dunkin Donuts", "dunkin donuts", true},
		{"Tyson Fresh Meats Inc", "", false},
		{"WAL-MART ASSOCIATES INC", "", false},
		{"SOME LLC DBA 1234", "", false}, // nothing but a store number after dba
	}
	for _, c := range cases {
		brand, ok := FranchiseBrand(c.in)
		if ok != c.ok || brand != c.brand {
			t.Errorf("FranchiseBrand(%q) = (%q, %v), want (%q, %v)", c.in, brand, ok, c.brand, c.ok)
		}
	}
}

func TestNormalizeIsSafeConcurrently(t *testing.T) {
	inputs := []string{"Nestlé S.A.", "Société Générale", "Procter & Gamble Co", "WAL-MART ASSOCIATES INC"}
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				if got := Normalize(inputs[(id+i)%len(inputs)]); got == "" {
					t.Errorf("unexpected empty normalize output")
				}
			}
		}(g)
	}
	wg.Wait()
}
