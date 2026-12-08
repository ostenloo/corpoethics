package sec

import "strings"

// usStates are the jurisdictions that mean a US entity. Exhibits name a state far
// more often than they name the country.
var usStates = map[string]bool{
	"alabama": true, "alaska": true, "arizona": true, "arkansas": true,
	"california": true, "colorado": true, "connecticut": true, "delaware": true,
	"florida": true, "georgia": true, "hawaii": true, "idaho": true, "illinois": true,
	"indiana": true, "iowa": true, "kansas": true, "kentucky": true, "louisiana": true,
	"maine": true, "maryland": true, "massachusetts": true, "michigan": true,
	"minnesota": true, "mississippi": true, "missouri": true, "montana": true,
	"nebraska": true, "nevada": true, "new hampshire": true, "new jersey": true,
	"new mexico": true, "new york": true, "north carolina": true, "north dakota": true,
	"ohio": true, "oklahoma": true, "oregon": true, "pennsylvania": true,
	"rhode island": true, "south carolina": true, "south dakota": true,
	"tennessee": true, "texas": true, "utah": true, "vermont": true, "virginia": true,
	"washington": true, "west virginia": true, "wisconsin": true, "wyoming": true,
	"district of columbia": true, "puerto rico": true, "guam": true,
	"de": true, "ny": true, "ca": true, "tx": true, "fl": true, "il": true,
	"nv": true, "oh": true, "pa": true, "ma": true, "nj": true, "wa": true,
	"usa": true, "u.s.": true, "u.s.a.": true, "united states": true,
	"united states of america": true, "us": true,
}

// countries maps the country names exhibits use onto ISO-2 codes. It covers the
// jurisdictions that actually appear in EX-21 lists rather than every country.
var countries = map[string]string{
	"united states": "US", "usa": "US", "u.s.": "US", "u.s.a.": "US", "us": "US",
	"united states of america": "US",
	"canada":                   "CA", "mexico": "MX", "brazil": "BR", "argentina": "AR", "chile": "CL",
	"colombia": "CO", "peru": "PE", "united kingdom": "GB", "england": "GB",
	"scotland": "GB", "wales": "GB", "northern ireland": "GB", "uk": "GB",
	"ireland": "IE", "france": "FR", "germany": "DE", "netherlands": "NL",
	"the netherlands": "NL", "belgium": "BE", "luxembourg": "LU", "switzerland": "CH",
	"austria": "AT", "spain": "ES", "portugal": "PT", "italy": "IT", "sweden": "SE",
	"norway": "NO", "denmark": "DK", "finland": "FI", "poland": "PL",
	"czech republic": "CZ", "czechia": "CZ", "hungary": "HU", "romania": "RO",
	"greece": "GR", "turkey": "TR", "russia": "RU", "ukraine": "UA",
	"china": "CN", "hong kong": "HK", "taiwan": "TW", "japan": "JP",
	"south korea": "KR", "korea": "KR", "india": "IN", "singapore": "SG",
	"malaysia": "MY", "thailand": "TH", "vietnam": "VN", "indonesia": "ID",
	"philippines": "PH", "australia": "AU", "new zealand": "NZ",
	"south africa": "ZA", "nigeria": "NG", "kenya": "KE", "egypt": "EG",
	"israel": "IL", "united arab emirates": "AE", "uae": "AE", "saudi arabia": "SA",
	"bermuda": "BM", "cayman islands": "KY", "british virgin islands": "VG",
	"jersey": "JE", "guernsey": "GG", "isle of man": "IM", "panama": "PA",
	"barbados": "BB", "bahamas": "BS", "mauritius": "MU", "cyprus": "CY",
	"malta": "MT", "curacao": "CW", "netherlands antilles": "AN",
}

// countryFromJurisdiction reads the ISO-2 country out of an exhibit's jurisdiction
// column. It returns "" when the text is not a recognisable place, which is also how
// the parser tells a real row from a heading.
func countryFromJurisdiction(s string) string {
	s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	s = strings.Trim(s, " .,;()")
	if s == "" {
		return ""
	}
	// "Delaware, U.S." and "Delaware, United States" are the common forms.
	parts := strings.Split(s, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		p := strings.Trim(strings.TrimSpace(parts[i]), " .")
		if code, ok := countries[p]; ok {
			return code
		}
		if usStates[p] {
			return "US"
		}
	}
	if code, ok := countries[s]; ok {
		return code
	}
	if usStates[s] {
		return "US"
	}
	return ""
}

// sicToNAICS maps an SEC SIC code onto the NAICS prefix used by
// seed/naics_map.yaml, so a registrant's industry can be compared with the industry
// an enforcement record states (5.3).
//
// It is a sector-level mapping: the crosswalk only ever compares the first two
// digits, so a finer mapping would not change any decision.
func sicToNAICS(sic string) string {
	if len(sic) < 2 {
		return ""
	}
	switch {
	case sic >= "0100" && sic < "1000":
		return "11" // agriculture, forestry, fishing
	case sic >= "1000" && sic < "1500":
		return "21" // mining and extraction
	case sic >= "1500" && sic < "1800":
		return "23" // construction
	case sic >= "2000" && sic < "2100":
		return "311" // food manufacturing
	case sic >= "2100" && sic < "2300":
		return "31" // tobacco, textiles
	case sic >= "2300" && sic < "2400":
		return "3152" // apparel
	case sic >= "2400" && sic < "2800":
		return "32" // lumber, paper, printing
	case sic == "2834" || sic == "2835" || sic == "2836":
		return "3254" // pharmaceuticals
	case sic >= "2800" && sic < "3400":
		return "32" // chemicals, plastics, rubber, stone
	case sic >= "3570" && sic < "3580":
		return "3341" // computers and electronics
	case sic >= "3600" && sic < "3700":
		return "3341" // electronic equipment
	case sic >= "3700" && sic < "3720":
		return "3361" // motor vehicles
	case sic >= "3400" && sic < "4000":
		return "33" // other durable manufacturing
	case sic >= "4000" && sic < "4500":
		return "48" // transportation
	case sic >= "4500" && sic < "4600":
		return "4811" // air transportation
	case sic >= "4600" && sic < "4800":
		return "48" // pipelines, other transport
	case sic >= "4800" && sic < "4830":
		return "5173" // telecommunications
	case sic >= "4830" && sic < "4900":
		return "51" // broadcasting and media
	case sic >= "4900" && sic < "5000":
		return "22" // utilities
	case sic >= "5000" && sic < "5200":
		return "42" // wholesale
	case sic >= "5400" && sic < "5500":
		return "445" // food and beverage retail
	case sic >= "5300" && sic < "5400":
		return "452" // general merchandise retail
	case sic >= "5200" && sic < "6000":
		return "44" // other retail
	case sic >= "6020" && sic < "6100":
		return "5221" // banks
	case sic >= "6300" && sic < "6420":
		return "5241" // insurance carriers
	case sic >= "6500" && sic < "6600":
		return "53" // real estate
	case sic >= "6000" && sic < "6800":
		return "52" // other finance
	case sic >= "7370" && sic < "7380":
		return "5112" // software and data processing
	case sic >= "7000" && sic < "7100":
		return "72" // accommodation
	case sic >= "5810" && sic < "5820":
		return "7225" // restaurants
	case sic >= "7200" && sic < "7400":
		return "54" // services
	case sic >= "7800" && sic < "8000":
		return "71" // entertainment
	case sic >= "8000" && sic < "8100":
		return "62" // health care
	default:
		return ""
	}
}
