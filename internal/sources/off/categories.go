package off

import "strings"

// countryByName maps the country slugs in countries_tags onto ISO-2 codes. It covers
// the markets that actually dominate the export.
var countryByName = map[string]string{
	"united states": "US", "united states of america": "US", "usa": "US",
	"france": "FR", "germany": "DE", "spain": "ES", "italy": "IT",
	"united kingdom": "GB", "switzerland": "CH", "belgium": "BE",
	"netherlands": "NL", "austria": "AT", "poland": "PL", "portugal": "PT",
	"canada": "CA", "mexico": "MX", "brazil": "BR", "argentina": "AR",
	"australia": "AU", "new zealand": "NZ", "japan": "JP", "china": "CN",
	"india": "IN", "russia": "RU", "sweden": "SE", "norway": "NO",
	"denmark": "DK", "finland": "FI", "ireland": "IE", "romania": "RO",
	"czech republic": "CZ", "hungary": "HU", "greece": "GR", "turkey": "TR",
	"morocco": "MA", "tunisia": "TN", "algeria": "DZ", "south africa": "ZA",
	"thailand": "TH", "vietnam": "VN", "indonesia": "ID", "israel": "IL",
	"luxembourg": "LU", "serbia": "RS", "bulgaria": "BG", "croatia": "HR",
}

// categoryRules map Open Food Facts category tags onto the consumer categories in
// seed/categories.yaml. The first matching rule wins, so the more specific rules come
// first: a chocolate spread is chocolate, not a generic snack.
var categoryRules = []struct {
	Keywords []string
	Code     string
}{
	{[]string{"baby-food", "baby-milk", "infant-formula", "baby-formula"}, "grocery.baby_food"},
	{[]string{"pet-food", "dog-food", "cat-food", "petfood"}, "grocery.pet_food"},
	{[]string{"chocolate", "cocoa", "candies", "candy", "confectioner", "sweets"}, "grocery.chocolate"},
	{[]string{"coffee", "teas", "tea-", "-tea", "infusion"}, "grocery.coffee_tea"},
	{[]string{"breakfast-cereal", "cereals", "mueslis", "granola", "porridge", "breakfasts"}, "grocery.cereal"},
	{[]string{"beers", "wines", "spirits", "alcoholic-beverages", "ciders", "whisk"}, "grocery.beer_wine"},
	{[]string{"sodas", "soft-drink", "carbonated-drinks", "energy-drinks", "colas", "lemonade"}, "grocery.soft_drinks"},
	{[]string{"dairies", "cheeses", "yogurts", "milks", "butters", "eggs", "creams"}, "grocery.dairy"},
	{[]string{"meats", "poultry", "sausages", "hams", "beef", "chicken", "charcuterie", "seafood", "fishes"}, "grocery.meat"},
	{[]string{"fresh-vegetables", "fresh-fruits", "legumes", "fruits", "vegetables"}, "grocery.produce"},
	{[]string{"chips", "crisps", "snacks", "biscuits", "cookies", "crackers", "popcorn"}, "grocery.snacks"},
	{[]string{"cleaning", "detergent", "laundry", "dishwash", "household-cleaning"}, "household.cleaning"},
	{[]string{"toilet-paper", "paper-towel", "tissues", "napkins"}, "household.paper"},
	{[]string{"cosmetic", "shampoo", "soap", "deodorant", "toothpaste", "skin-care",
		"hair-care", "body-care", "personal-care", "makeup"}, "household.personal"},
	{[]string{"medicament", "medicine", "supplement", "vitamin", "dietary-supplement",
		"food-supplement"}, "household.otc_health"},
}

// mapCategories turns a product's categories_tags into our category codes.
func mapCategories(tags string) []string {
	if tags == "" {
		return nil
	}
	lower := strings.ToLower(tags)
	seen := map[string]bool{}
	var out []string
	for _, rule := range categoryRules {
		for _, kw := range rule.Keywords {
			if strings.Contains(lower, kw) {
				if !seen[rule.Code] {
					seen[rule.Code] = true
					out = append(out, rule.Code)
				}
				break
			}
		}
	}
	return out
}
