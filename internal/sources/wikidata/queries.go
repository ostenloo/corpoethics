package wikidata

import "fmt"

// prefixes are declared explicitly: QLever does not assume the Wikidata prefixes the
// way WDQS does, and a missing PREFIX is a hard parse error there.
const prefixes = `PREFIX wd: <http://www.wikidata.org/entity/>
PREFIX wdt: <http://www.wikidata.org/prop/direct/>
PREFIX p: <http://www.wikidata.org/prop/>
PREFIX ps: <http://www.wikidata.org/prop/statement/>
PREFIX pq: <http://www.wikidata.org/prop/qualifier/>
PREFIX psv: <http://www.wikidata.org/prop/statement/value/>
PREFIX wikibase: <http://wikiba.se/ontology#>
PREFIX rdfs: <http://www.w3.org/2000/01/rdf-schema#>
PREFIX skos: <http://www.w3.org/2004/02/skos/core#>
PREFIX schema: <http://schema.org/>`

// entityQuery harvests instances of one business class that carry at least one
// ownership property, with the facts scoring and display need. Keeping the ownership
// requirement in the query is what holds the harvest to companies that actually sit
// in an ownership graph rather than every business on Wikidata (5.1).
//
// Truthy predicates (wdt:P2139, wdt:P1128) and GROUP BY collapse multi-valued fields
// to one row per entity. Without this, joining full statement lists (p:P2139 ×
// p:P1128 × websites × official names) produces a Cartesian product of thousands of
// duplicate rows for a single large company.
func entityQuery(classQID string) string {
	return fmt.Sprintf(`%s
SELECT ?item ?itemLabel
       (SAMPLE(?officialRaw) AS ?official)
       (SAMPLE(?countryCodeRaw) AS ?countryCode)
       (SAMPLE(?websiteRaw) AS ?website)
       (MAX(?revenueRaw) AS ?revenue)
       (MAX(?employeesRaw) AS ?employees)
       (SAMPLE(?cikRaw) AS ?cik)
       (SAMPLE(?leiRaw) AS ?lei)
       (SAMPLE(?ocRaw) AS ?opencorporates)
       (SAMPLE(?dissolvedRaw) AS ?dissolved)
WHERE {
  {
    SELECT DISTINCT ?item WHERE {
      ?item wdt:P31/wdt:P279* wd:%s .
      { ?item wdt:P749 ?anyParent } UNION { ?item wdt:P127 ?anyOwner } UNION
      { ?item wdt:P355 ?anySub }    UNION { ?item wdt:P1830 ?anyOwned } UNION
      { ?item wdt:P1716 ?anyBrand } UNION { ?item wdt:P176 ?anyMaker }
    }
  }
  ?item rdfs:label ?itemLabel .
  FILTER(LANG(?itemLabel) = "en")
  OPTIONAL { ?item wdt:P1448 ?officialRaw . FILTER(LANG(?officialRaw) = "en") }
  OPTIONAL { ?item wdt:P17 ?country . ?country wdt:P297 ?countryCodeRaw }
  OPTIONAL { ?item wdt:P856 ?websiteRaw }
  OPTIONAL { ?item wdt:P2139 ?revenueRaw }
  OPTIONAL { ?item wdt:P1128 ?employeesRaw }
  OPTIONAL { ?item wdt:P5531 ?cikRaw }
  OPTIONAL { ?item wdt:P1278 ?leiRaw }
  OPTIONAL { ?item wdt:P1320 ?ocRaw }
  OPTIONAL { ?item wdt:P576 ?dissolvedRaw }
}
GROUP BY ?item ?itemLabel
ORDER BY ?item`, prefixes, classQID)
}

// edgeQuery harvests one ownership property as statements, so the start and end dates
// (P580/P582) and the stake (P1107) come across as qualifiers. Deprecated-rank
// statements are skipped: Wikidata marks superseded claims that way, and a stale
// parent is exactly what the consensus pass is trying to avoid (5.1, 5.2).
func edgeQuery(prop ownershipProp) string {
	return fmt.Sprintf(`%s
SELECT ?child ?childLabel ?parent ?parentLabel
       (MIN(?startRaw) AS ?start) (MAX(?endRaw) AS ?end) (SAMPLE(?stakeRaw) AS ?stake)
WHERE {
  ?child p:%s ?st .
  ?st ps:%s ?parent .
  ?st wikibase:rank ?rank .
  FILTER(?rank != wikibase:DeprecatedRank)
  OPTIONAL { ?st pq:P580 ?startRaw }
  OPTIONAL { ?st pq:P582 ?endRaw }
  OPTIONAL { ?st pq:P1107 ?stakeRaw }
  ?child rdfs:label ?childLabel .
  FILTER(LANG(?childLabel) = "en")
  ?parent rdfs:label ?parentLabel .
  FILTER(LANG(?parentLabel) = "en")
}
GROUP BY ?st ?child ?childLabel ?parent ?parentLabel
ORDER BY ?child ?parent`, prefixes, prop.PID, prop.PID)
}

// fundQuery harvests asset managers and funds. They are stored as kind `fund`, which
// keeps them out of the ownership closure: an index fund holding shares is not a
// controlling parent (5.2).
func fundQuery() string {
	var union string
	for i, class := range fundClasses {
		if i > 0 {
			union += " UNION "
		}
		union += fmt.Sprintf("{ ?item wdt:P31/wdt:P279* wd:%s }", class)
	}
	return fmt.Sprintf(`%s
SELECT ?item ?itemLabel
       (SAMPLE(?countryCodeRaw) AS ?countryCode)
       (SAMPLE(?websiteRaw) AS ?website)
       (SAMPLE(?leiRaw) AS ?lei)
WHERE {
  {
    SELECT DISTINCT ?item WHERE {
      %s
    }
  }
  ?item rdfs:label ?itemLabel .
  FILTER(LANG(?itemLabel) = "en")
  OPTIONAL { ?item wdt:P17 ?country . ?country wdt:P297 ?countryCodeRaw }
  OPTIONAL { ?item wdt:P856 ?websiteRaw }
  OPTIONAL { ?item wdt:P1278 ?leiRaw }
}
GROUP BY ?item ?itemLabel
ORDER BY ?item`, prefixes, union)
}
