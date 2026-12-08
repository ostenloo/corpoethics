// Package resolve turns free-text party and product names into entities (spec 5.3, 5.6).
package resolve

import (
	"regexp"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// legalSuffixes are stripped from the end of a name, repeatedly, so that
// "Tyson Foods, Inc." and "TYSON FOODS INCORPORATED" normalize alike.
// Keep this list additive: removing an entry changes every stored `norm`.
var legalSuffixes = map[string]bool{
	"inc": true, "incorporated": true, "llc": true, "lc": true, "llp": true,
	"lllp": true, "pllc": true, "pc": true, "plc": true, "lp": true,
	"corp": true, "corporation": true, "co": true, "company": true,
	"ltd": true, "limited": true, "gmbh": true, "mbh": true, "ag": true,
	"kgaa": true, "kg": true, "sa": true, "sas": true, "sarl": true,
	"nv": true, "bv": true, "spa": true, "srl": true, "ab": true, "as": true,
	"asa": true, "oy": true, "oyj": true, "aps": true, "pty": true, "pte": true,
	"kk": true, "sdn": true, "bhd": true, "cv": true, "ug": true, "se": true,
}

// stripMarksPool hands out per-call transformers for the `unaccent` step.
// transform.Chain carries internal mutable state and is not safe for concurrent use
// (which happens under concurrent /v1/search requests and parallel ce resolve).
var stripMarksPool = sync.Pool{
	New: func() any {
		return transform.Chain(
			norm.NFD,
			runes.Remove(runes.In(unicode.Mn)),
			norm.NFC,
		)
	},
}

// dottedAbbrev matches a run of single letters separated by periods, so that "S.A."
// collapses to "sa" and reaches the legal-suffix list instead of splitting into
// two meaningless one-letter words.
var dottedAbbrev = regexp.MustCompile(`\b(?:[a-z]\.){2,}`)

// Normalize folds a company, brand or product name to its matching key: lowercase,
// unaccented, punctuation-free, with legal suffixes stripped. It is the single
// implementation behind every stored `entity_aliases.norm` value, so a change here
// requires re-normalizing the table.
func Normalize(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	t := stripMarksPool.Get().(transform.Transformer)
	t.Reset()
	if out, _, err := transform.String(t, s); err == nil {
		s = out
	}
	stripMarksPool.Put(t)
	s = dottedAbbrev.ReplaceAllStringFunc(s, func(m string) string {
		return strings.ReplaceAll(m, ".", "")
	})
	// "&" and "+" carry meaning in company names ("Procter & Gamble"), so they become
	// words rather than vanishing into a join ("procterandgamble" vs "procter gamble").
	s = strings.ReplaceAll(s, "&", " and ")
	s = strings.ReplaceAll(s, "+", " and ")

	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteRune(' ')
		}
	}
	words := strings.Fields(b.String())

	// A leading article is noise: "The Coca-Cola Company" and "Coca-Cola Co" are one name.
	if len(words) > 1 && words[0] == "the" {
		words = words[1:]
	}
	// Strip legal suffixes from the end, repeatedly, but never strip the whole name:
	// a company literally called "Inc" keeps its only word. A trailing "and" left over
	// from "& Co." goes too ("Siemens GmbH & Co. KG" -> "siemens"), while an "and"
	// inside the name stays ("Procter & Gamble Co" -> "procter and gamble").
	for len(words) > 1 && (legalSuffixes[words[len(words)-1]] || words[len(words)-1] == "and") {
		words = words[:len(words)-1]
	}
	return strings.Join(words, " ")
}

// franchiseMarkers flag a raw name that trades under a brand it does not own (5.3).
var franchiseMarkers = []string{
	" dba ", " d b a ", " doing business as ", " t a ", " franchise", " franchisee",
}

// FranchiseBrand reports whether a raw party name is a franchisee trading under a
// brand, and returns the brand portion. "SHAH ENTERPRISES LLC DBA SUBWAY #1234"
// yields ("subway", true): the legal entity is not the brand owner (5.3).
func FranchiseBrand(rawName string) (brand string, ok bool) {
	// Normalize first, so "d/b/a", "D.B.A." and "dba" all arrive as "d b a" / "dba".
	padded := " " + Normalize(rawName) + " "
	for _, m := range franchiseMarkers {
		i := strings.Index(padded, m)
		if i < 0 {
			continue
		}
		after := strings.TrimSpace(padded[i+len(m):])
		// Trailing store numbers are not part of the brand name.
		fields := strings.Fields(after)
		for len(fields) > 0 && isAllDigits(fields[len(fields)-1]) {
			fields = fields[:len(fields)-1]
		}
		if len(fields) == 0 {
			return "", false
		}
		return strings.Join(fields, " "), true
	}
	return "", false
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}
