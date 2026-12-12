package api

import (
	"testing"

	"github.com/ostenloo/corpoethics/internal/db"
)

func TestCategoryLabel(t *testing.T) {
	grocery, groceryName := "grocery", "Groceries"
	household := "household"
	cat := func(code, name string, parent, parentName *string) db.Category {
		return db.Category{Code: code, Name: name, ParentCode: parent, ParentName: parentName}
	}

	cases := []struct {
		name     string
		cats     []db.Category
		wantCode string
		wantName string
	}{
		{
			name: "no tags name nothing",
		},
		{
			name:     "one tag names its own shelf",
			cats:     []db.Category{cat("grocery.snacks", "Snacks and chips", &grocery, &groceryName)},
			wantCode: "grocery.snacks",
			wantName: "Snacks and chips",
		},
		{
			// Doritos, as tagged today. Alphabetical order used to make this
			// "Cereal and breakfast", which is the shelf it is least likely to be on.
			name: "sibling tags name the shelf they share",
			cats: []db.Category{
				cat("grocery.cereal", "Cereal and breakfast", &grocery, &groceryName),
				cat("grocery.produce", "Produce", &grocery, &groceryName),
				cat("grocery.snacks", "Snacks and chips", &grocery, &groceryName),
			},
			wantCode: "grocery",
			wantName: "Groceries",
		},
		{
			// Cheerios: grocery and household share no parent, so there is nothing
			// true left to say. The report falls back to "this category".
			name: "tags across two roots name nothing",
			cats: []db.Category{
				cat("grocery.cereal", "Cereal and breakfast", &grocery, &groceryName),
				cat("household.otc_health", "Over-the-counter health", &household, nil),
			},
			wantCode: "",
			wantName: "",
		},
		{
			name: "a root tag alongside its own child names nothing",
			cats: []db.Category{
				cat("grocery", "Groceries", nil, nil),
				cat("grocery.snacks", "Snacks and chips", &grocery, &groceryName),
			},
			wantCode: "",
			wantName: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, name := categoryLabel(tc.cats)
			if code != tc.wantCode || name != tc.wantName {
				t.Errorf("categoryLabel = (%q, %q), want (%q, %q)",
					code, name, tc.wantCode, tc.wantName)
			}
		})
	}
}
