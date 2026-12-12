package off

import "testing"

func TestPrimaryBrandTakesTheFrontOfPack(t *testing.T) {
	cases := map[string]string{
		"Bovetti":              "Bovetti",
		"Nestlé,Nestle,KitKat": "Nestlé",
		"  Coca-Cola , Coke ":  "Coca-Cola",
		",,Carrefour":          "Carrefour",
		"":                     "",
		"-":                    "",
	}
	for in, want := range cases {
		if got := primaryBrand(in); got != want {
			t.Errorf("primaryBrand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeGTIN(t *testing.T) {
	cases := map[string]string{
		"0000101209159":      "0000101209159",
		"80135463":           "80135463",
		"3017620422003":      "3017620422003",
		"123":                "", // too short to be a barcode
		"abc":                "",
		"00001-012091 59":    "0000101209159",
		"123456789012345678": "", // too long
	}
	for in, want := range cases {
		if got := normalizeGTIN(in); got != want {
			t.Errorf("normalizeGTIN(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrimaryCountry(t *testing.T) {
	cases := map[string]string{
		"en:france":                "FR",
		"en:united-states":         "US",
		"en:switzerland,en:france": "CH",
		"en:atlantis":              "",
		"":                         "",
	}
	for in, want := range cases {
		if got := primaryCountry(in); got != want {
			t.Errorf("primaryCountry(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMapCategories(t *testing.T) {
	cases := []struct {
		tags string
		want string
	}{
		{"en:breakfasts,en:spreads,en:sweet-spreads,en:chocolate-spreads", "grocery.chocolate"},
		{"en:beverages,en:hot-beverages,en:coffees", "grocery.coffee_tea"},
		{"en:dairies,en:cheeses", "grocery.dairy"},
		{"en:snacks,en:salty-snacks,en:chips-and-fries", "grocery.snacks"},
		{"en:baby-foods,en:baby-milks", "grocery.baby_food"},
		{"en:pet-foods,en:dog-food", "grocery.pet_food"},
		{"en:cleaning-products,en:laundry-detergents", "household.cleaning"},
		{"en:unclassifiable-things", ""},
	}
	for _, c := range cases {
		got := mapCategories(c.tags)
		if c.want == "" {
			if len(got) != 0 {
				t.Errorf("mapCategories(%q) = %v, want none", c.tags, got)
			}
			continue
		}
		if len(got) == 0 || got[0] != c.want {
			t.Errorf("mapCategories(%q) = %v, want %q first", c.tags, got, c.want)
		}
	}
}

// Baby food must win over the generic milk and dairy rules: a parent choosing infant
// formula is not shopping the dairy aisle.
func TestSpecificCategoriesWinOverGeneric(t *testing.T) {
	got := mapCategories("en:baby-foods,en:baby-milks,en:dairies")
	if len(got) == 0 || got[0] != "grocery.baby_food" {
		t.Errorf("mapCategories = %v, want grocery.baby_food first", got)
	}
}

func TestTopCategoriesIsDeterministicAndCapped(t *testing.T) {
	m := map[string]int{"a": 5, "b": 9, "c": 5, "d": 1, "e": 20}
	got := topCategories(m)
	if len(got) != 3 {
		t.Fatalf("got %d categories, want 3", len(got))
	}
	if got[0] != "e" || got[1] != "b" {
		t.Errorf("topCategories = %v, want e and b first", got)
	}
	// Ties break on the code, so repeated runs agree.
	if got[2] != "a" {
		t.Errorf("tie broke to %q, want a", got[2])
	}
}

func TestCategoryCodesAreInTheSeedTree(t *testing.T) {
	// Every code the rules can emit must exist in seed/categories.yaml, or the
	// entity_categories insert fails on its foreign key.
	seeded := map[string]bool{}
	for _, code := range []string{
		"grocery.chocolate", "grocery.coffee_tea", "grocery.cereal", "grocery.snacks",
		"grocery.soft_drinks", "grocery.beer_wine", "grocery.dairy", "grocery.meat",
		"grocery.produce", "grocery.baby_food", "grocery.pet_food",
		"household.cleaning", "household.paper", "household.personal", "household.otc_health",
	} {
		seeded[code] = true
	}
	for _, rule := range categoryRules {
		if !seeded[rule.Code] {
			t.Errorf("category rule emits %q, which is not in seed/categories.yaml", rule.Code)
		}
	}
}

func TestCategoryRulesOverMatchGroupTags(t *testing.T) {
	// Real categories_tags from the 2026-12-08 dump. Open Food Facts lists a
	// product's whole ancestor chain, so a bag of corn chips carries the grouping
	// tag en:cereals-and-potatoes, and mapCategories' substring test reads that as
	// breakfast cereal. These assertions document the defect rather than endorse it:
	// the `want` lists are what the rules do today, and the fix described on
	// mapCategories should change them.
	cases := []struct {
		name string
		tags string
		want []string
	}{
		{
			name: "corn chips are filed as cereal",
			tags: "en:plant-based-foods-and-beverages,en:plant-based-foods,en:snacks," +
				"en:cereals-and-potatoes,en:cereals-and-their-products,en:salty-snacks," +
				"en:appetizers,en:chips-and-fries,en:crisps,en:corns-and-their-products," +
				"en:corn-chips",
			want: []string{"grocery.cereal", "grocery.snacks"},
		},
		{
			name: "branded salsa is filed as produce",
			tags: "en:plant-based-foods-and-beverages,en:plant-based-foods," +
				"en:fruits-and-vegetables-based-foods,en:vegetable-based-foods-and-beverages," +
				"en:condiments,en:vegetables-based-foods,en:tomatoes-and-their-products," +
				"en:sauces,en:tomato-sauces",
			want: []string{"grocery.produce"},
		},
		{
			name: "fortified cereal is filed as over-the-counter health",
			tags: "en:plant-based-foods-and-beverages,en:plant-based-foods,en:breakfasts," +
				"en:cereals-and-potatoes,en:cereals-and-their-products,en:breakfast-cereals," +
				"en:extruded-cereals," +
				"en:breakfast-cereals-puffed-cereals-wholemeal-fortified-with-vitamins-and-chemical-elements",
			want: []string{"grocery.cereal", "household.otc_health"},
		},
		{
			// The loose keywords are not all noise, which is why deleting them is
			// not the fix: these two shelves are reached only through them.
			name: "canned vegetables are reached only by the loose keyword",
			tags: "en:plant-based-foods-and-beverages,en:plant-based-foods," +
				"en:fruits-and-vegetables-based-foods,en:canned-foods,en:canned-vegetables",
			want: []string{"grocery.produce"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := mapCategories(tc.tags)
			if len(got) != len(tc.want) {
				t.Fatalf("mapCategories = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("mapCategories = %v, want %v", got, tc.want)
				}
			}
		})
	}
}
