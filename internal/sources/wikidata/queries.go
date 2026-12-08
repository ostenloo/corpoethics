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
func entityQuery(classQID string) string {
	return fmt.Sprintf(`%s
SELECT DISTINCT ?item ?itemLabel ?official ?countryCode ?website ?revenue ?revenueDate
                ?employees ?employeesDate ?cik ?lei ?opencorporates ?dissolved WHERE {
  ?item wdt:P31/wdt:P279* wd:%s .
  { ?item wdt:P749 ?anyParent } UNION { ?item wdt:P127 ?anyOwner } UNION
  { ?item wdt:P355 ?anySub }    UNION { ?item wdt:P1830 ?anyOwned } UNION
  { ?item wdt:P1716 ?anyBrand } UNION { ?item wdt:P176 ?anyMaker }
  ?item rdfs:label ?itemLabel .
  FILTER(LANG(?itemLabel) = "en")
  OPTIONAL { ?item wdt:P1448 ?official . FILTER(LANG(?official) = "en") }
  OPTIONAL { ?item wdt:P17 ?country . ?country wdt:P297 ?countryCode }
  OPTIONAL { ?item wdt:P856 ?website }
  OPTIONAL { ?item p:P2139 ?revSt . ?revSt ps:P2139 ?revenue .
             OPTIONAL { ?revSt pq:P585 ?revenueDate } }
  OPTIONAL { ?item p:P1128 ?empSt . ?empSt ps:P1128 ?employees .
             OPTIONAL { ?empSt pq:P585 ?employeesDate } }
  OPTIONAL { ?item wdt:P5531 ?cik }
  OPTIONAL { ?item wdt:P1278 ?lei }
  OPTIONAL { ?item wdt:P1320 ?opencorporates }
  OPTIONAL { ?item wdt:P576 ?dissolved }
}
ORDER BY ?item`, prefixes, classQID)
}

// edgeQuery harvests one ownership property as statements, so the start and end dates
// (P580/P582) and the stake (P1107) come across as qualifiers. Deprecated-rank
// statements are skipped: Wikidata marks superseded claims that way, and a stale
// parent is exactly what the consensus pass is trying to avoid (5.1, 5.2).
func edgeQuery(prop ownershipProp) string {
	return fmt.Sprintf(`%s
SELECT ?child ?childLabel ?parent ?parentLabel ?start ?end ?stake WHERE {
  ?child p:%s ?st .
  ?st ps:%s ?parent .
  ?st wikibase:rank ?rank .
  FILTER(?rank != wikibase:DeprecatedRank)
  OPTIONAL { ?st pq:P580 ?start }
  OPTIONAL { ?st pq:P582 ?end }
  OPTIONAL { ?st pq:P1107 ?stake }
  ?child rdfs:label ?childLabel .
  FILTER(LANG(?childLabel) = "en")
  ?parent rdfs:label ?parentLabel .
  FILTER(LANG(?parentLabel) = "en")
}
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
SELECT DISTINCT ?item ?itemLabel ?countryCode ?website ?lei WHERE {
  %s
  ?item rdfs:label ?itemLabel .
  FILTER(LANG(?itemLabel) = "en")
  OPTIONAL { ?item wdt:P17 ?country . ?country wdt:P297 ?countryCode }
  OPTIONAL { ?item wdt:P856 ?website }
  OPTIONAL { ?item wdt:P1278 ?lei }
}
ORDER BY ?item`, prefixes, union)
}
