# Source notes

What each source's endpoint actually is, what its terms allow, how hard it can be
hit, and what surprised us. Required by spec 8.3.

Every endpoint below was probed on **2026-12-07** unless noted. A source whose row
says *unconfirmed* has an adapter built to its documented shape but has not answered
a live request yet, because it needs a credential we do not hold.

## At a glance

| Source | Status | Credential | Notes |
| --- | --- | --- | --- |
| wikidata | confirmed | none | QLever moved host; meters query time per IP |
| sec | confirmed | contact in User-Agent | EX-21 found via the typed filing index |
| off | confirmed | none | Tab-separated, 211 columns, multi-GB |
| osha | **unconfirmed** | `DOL_API_KEY` | DOL retired the open CSV catalog |
| whd | **unconfirmed** | `DOL_API_KEY` | same catalog as OSHA |
| echo | confirmed | none | REST caps result sets; use the bulk zip |
| openfda | confirmed | none (key raises limits) | `skip` ceiling at 25,000 |
| cpr | confirmed | none | One CSV, 5,312 rows |
| fec | confirmed | `FEC_API_KEY` | `schedule_b` embeds the recipient's party |
| gleif | confirmed reachable | none | Adapter not built in v1 |
| cpsc | confirmed reachable | none | Adapter not built in v1 |
| nhtsa | partly broken | none | Flat file is gone; API works |
| lda | **unreachable** | unknown | Returns 503 |
| bcorp | not probed | data.world account | Adapter not built in v1 |

---

## Ownership and identity

### wikidata — CC0-1.0, weekly

**The endpoint moved.** `https://qlever.cs.uni-freiburg.de/api/wikidata` now answers
`308` to **`https://qlever.dev/api/wikidata`**, which is what the adapter uses.
`https://query.wikidata.org/sparql` (WDQS) is the fallback.

Two quirks that shaped the adapter:

1. **QLever does not pre-declare the Wikidata prefixes.** A query using bare `wd:` or
   `wdt:` fails to parse outright, where WDQS would have accepted it. Every query in
   `internal/sources/wikidata/queries.go` declares its own `PREFIX` block.
2. **QLever meters query time per client IP: 30 seconds of query time per 60-second
   window.** Past the budget it answers `429` with a body saying `Please retry in 29s`.
   A full harvest runs far past that, so waiting is the normal path, not an error. The
   adapter parses the advised delay out of the body (or `Retry-After`) and sleeps;
   it does **not** fail over to WDQS on a 429, because WDQS's limits are stricter. All
   nine harvest queries were verified live against the budget
   (`CE_LIVE_SOURCES=1 go test ./internal/sources/wikidata/`).

Deprecated-rank statements are skipped: Wikidata marks superseded claims that way,
and a stale parent is exactly what the consensus pass exists to avoid.

Asset managers and funds are harvested into `kind = 'fund'`, which keeps them out of
the ownership closure (spec 5.2).

### sec — public domain, quarterly

- Ticker map: `https://www.sec.gov/files/company_tickers.json`. A JSON **object keyed
  by row number**, not an array.
- Registrant facts: `https://data.sec.gov/submissions/CIK##########.json`. Carries
  `sic`, `lei`, `website`, `tickers` and `stateOfIncorporation` as well as the filing
  list, which is where the industry code comes from.
- **EDGAR requires a `User-Agent` with a contact address** and asks for no more than
  10 requests a second. Set `SEC_USER_AGENT` to something like
  `corpoethics (you@example.com)`. The adapter limits itself to 8 req/s per host.

**Finding the EX-21 is the fiddly part.** Exhibit file names differ for every filer
(`wmtexhibit21fy26.htm`, `a20251231exhibit211.htm`, …), so the adapter reads the
filing's `{accession}-index.html`, whose document table types each file, and follows
the row whose Type is `EX-21`.

Real EX-21 tables carry more than names: Walmart's FY26 exhibit has
`Subsidiary | Organized or Incorporated | Percent of Equity Securities Owned | Name
Under Which Doing Business`. That gives jurisdictions, genuine partial stakes (71% of
Walmex, 84% of Flipkart) and **brand aliases from the DBA column** (Sam's West, Inc.
does business as Sam's Club). The parser reads all four.

Exhibits the rules cannot read are logged to `docs/ex21-unparsed.csv` and skipped;
phase 2 adds an LLM fallback over exactly those files (spec 5.1).

`SEC_MAX_REGISTRANTS` bounds a run. The full walk is about 12,000 registrants at
three requests each, so an unbounded first pass takes roughly an hour.

### off (Open Food Facts) — ODbL-1.0, monthly

`https://static.openfoodfacts.org/data/en.openfoodfacts.org.products.csv.gz`
`302`-redirects to `https://openfoodfacts-ds.s3.eu-west-3.amazonaws.com/…`.

- **It is tab-separated despite the `.csv` name**, with **211 columns**. The adapter
  addresses columns by name (`code`, `product_name`, `brands`, `brand_owner`,
  `categories_tags`, `countries_tags`).
- Several gigabytes compressed. The adapter streams it twice: once to count products
  per brand so the five-product threshold can be applied, once to emit the barcodes.
- **ODbL puts share-alike terms on any derived database.** The licence and the
  attribution string are stored in the `sources` table and returned by the API with
  every record from this source. If Corpoethics ever publishes a bulk export, that
  export inherits ODbL.
- `brand_owner` is often empty. A brand owner that matches nothing in the graph is
  **not** created as a company; the edge is rejected and the brand stands alone.

---

## Incidents

### osha and whd (Department of Labor) — public domain, weekly

**This is the one real gap in v1, and it needs a credential only Austin can get.**

DOL retired the open enforcement data catalog. Every old path now redirects:

```
https://enforcedata.dol.gov/views/data_catalogs.php        -> 301 -> data.dol.gov
https://enfxfr.dol.gov/data_catalog/OSHA/osha_inspection_*  -> 301 -> data.dol.gov
```

`https://data.dol.gov/` and `https://dataportal.dol.gov/` are JavaScript apps with no
public dataset index. The data now lives behind the Open Data Portal API:

```
https://apiprod.dol.gov/v4/get/{agency}/{endpoint}/json
```

That route **exists** — it answers `401` ("The API key is either incorrect or missing
from your query"), not `404` — and needs a free key sent as `X-API-KEY`.

**What is needed:** register for a key at the DOL Open Data Portal and set
`DOL_API_KEY`. Then confirm the dataset identifiers, which could not be enumerated
without a key. The adapter takes them from the environment so no code change is
needed:

| Variable | Default (from the retired catalog) |
| --- | --- |
| `DOL_OSHA_AGENCY` | `osha` |
| `DOL_OSHA_INSPECTION_DATASET` | `osha_inspection` |
| `DOL_OSHA_VIOLATION_DATASET` | `osha_violation` |
| `DOL_WHD_AGENCY` | `whd` |
| `DOL_WHD_DATASET` | `whd_whisard` |

Column names are read with fallbacks (`estab_name` / `establishment_name` /
`company_name`), and the portal's row wrapper is tried under `data`, `results`,
`records`, `rows` and `items`, so a rename degrades a field rather than the run.

Two mapping decisions worth knowing:

- **An OSHA inspection becomes an incident only if it produced violations.** An
  inspection that found nothing is not something a company did.
- **A WHD compliance action can produce two incidents**, one for wage theft and one
  for child labor, because they are different issues the user weights separately.
  Folding child labor into a wage-theft row would hide it. A child labor finding
  (`flsa_cl_minor_cnt > 0`, a child-labor penalty, or a child-labor violation count)
  sets `ForcedOrChildLabor`, which the rubric scores at level 5.

`DOL_MAX_ROWS` (default 200,000) bounds a run; the tables hold millions of rows.

### echo (EPA) — public domain, weekly

**The REST service refuses broad queries.**
`https://echodata.epa.gov/echo/case_rest_services.get_cases?output=JSON&p_fy=2025`
answers with `"Rows Returned would be 314321. Queryset Limit would be exceeded"`.

So the adapter uses the bulk download:
`https://echo.epa.gov/files/echodownloads/case_downloads.zip` (~80 MB, 22 CSVs).
Two of them matter:

- `CASE_ENFORCEMENTS.csv` — 137,365 cases. `ACTIVITY_ID` is the key.
- `CASE_DEFENDANTS.csv` — the respondent names, joined on `ACTIVITY_ID`.

`ENF_OUTCOME_DESC` has a small, stable vocabulary that maps cleanly onto our status
enum. Two things to know:

- `Combined With Another Case(s)` and `Superseded by Another Enforcement Action` are
  **bookkeeping rows pointing at a different case**. Loading them would double-count
  the real enforcement, so they are skipped.
- A `Unilateral Administrative Order Without Adjudication` is exactly that — no
  adjudication — so it is recorded as `charged`, not `adjudicated`.

ICIS exports are fixed-width padded and carry mojibake apostrophes
(`Speedy�s Truck Stop`); names are trimmed and repaired on the way in.

A case that names no respondent is dropped rather than stored unattributable.

### openfda (FDA) — public domain, weekly

`https://api.fda.gov/{food,drug,device}/enforcement.json`. No key needed; a free key
raises the rate limit. The adapter limits itself to 3 req/s.

- Pages with `limit` (max 1,000) and `skip`, but **`skip` cannot exceed 25,000** —
  past that the API wants a search key instead. The adapter windows by `report_date`
  from the last successful run, so a weekly refresh never reaches the ceiling.
- A search with no results answers **`404`**, which is the normal end of a page walk
  rather than a failure.
- `recall_number` is the stable record id. Dates are `YYYYMMDD` strings.

**A recall is a corrective action, not a finding of fault**, so it is never recorded
as an admission of wrongdoing: FDA-mandated recalls are `adjudicated`, firm-initiated
ones `settled`. And `classification` (Class I/II/III) is the FDA's assessment of
*risk*, not of realised harm, so it never sets the deaths or injuries facts. A recall
with no penalty is therefore a level-1 signal, which is correct: it is weaker evidence
than a willful safety violation.

### cpr (Corporate Prosecution Registry) — public records, monthly

The download link on `/downloads/` is
**`https://corporate-prosecution-registry.com/media/corp-crime.csv`** (a data
dictionary sits at `/data-dictionary/`). 5,312 rows, every federal corporate criminal
resolution since 1990. Credit the Registry (Brandon L. Garrett and Jon Ashley, Duke
Law / UVA Law); the attribution string is in `seed/sources.yaml`.

Rich schema: `COMPANY`, `DISPOSITION_TYPE`, `PRIMARY_CRIME_CODE`, `JURISDICTION`,
`NAICS`, `TICKER`, `DATE`, `CASE_ID`, `TOTAL_PAYMENT` and the payment components.

Both vocabularies are small and were enumerated from the live file.
`DISPOSITION_TYPE` has 11 values (`plea` 3,627; `dismissal` 743; `NP` 372; `DP` 346;
`trial` 91; `declination` 47; `acq` 43; blank 39; `other` 2; `pardon` 1;
`comp_dism` 1). `PRIMARY_CRIME_CODE` has 26.

**Nineteen of the 26 crime codes map to an issue; the other seven are dropped.**
`Other`, `False Statements`, `Obstruction of Justice`, `Immigration`, `Gambling` and
`Controlled Substances / Drugs / Meth Act` are real convictions with no honest home
in the v1 taxonomy, and inventing a mapping would mislead. That drops roughly 22% of
rows, which the run reports as rejections. Spec priority 1: when in doubt, drop it.

Two mappings are judgement calls worth revisiting: **Money Laundering** and **Bank
Secrecy Act** both go to `gov.bribery_corruption` as the nearest available code, and
**Wildlife** goes to `env.deforestation_biodiversity`.

The registry publishes the dataset rather than a page per case, so evidence rows
carry the dataset URL plus the case's own `CASE_ID` — which satisfies "URL or record
ID" in spec 8.3.

### fec (OpenFEC) — public domain, monthly

`https://api.open.fec.gov/v1/`. Needs a free api.data.gov key in `FEC_API_KEY`;
`DEMO_KEY` works for a handful of requests an hour. Roughly 1,000 requests an hour
with a registered key.

- `GET /v1/committees/?organization_type=C` lists **5,663 corporate PACs**.
- **`GET /v1/schedules/schedule_b/` embeds `recipient_committee.party`** on every
  disbursement. That is the whole reason this is one request per PAC per cycle rather
  than a three-way join through candidate records.
- Deep paging uses keyset indexes (`last_index`, `last_disbursement_date`), not page
  numbers, and `last_index` comes back as a **number for some endpoints and a string
  for others**.

`connected_organization_name` is usually empty, so the company is recovered from the
PAC's own name by stripping committee boilerplate
(`OSCAR HEALTH, INC. POLITICAL ACTION COMMITTEE` → `OSCAR HEALTH, INC.`). The longest
matching suffix wins, so `… EMPLOYEES POLITICAL ACTION COMMITTEE` loses the
`EMPLOYEES` too. A PAC that matches no company in the graph is **rejected, not
invented**: the first run after an ownership harvest will match far more than a run
before one.

`FEC_MAX_COMMITTEES` (default 1,500) bounds a run.

Contributions are aggregated to one row per (company, cycle, party). Storing millions
of individual contributions would buy nothing the API serves.

---

## Probed but not built in v1

These were reachable but their adapters are the ones spec 8.4 says to cut first.

- **gleif** — `https://goldencopy.gleif.org/api/v2/golden-copies/publishes` answers
  `200`. CC0. The Level 2 "direct parent" and "ultimate parent" relationship files
  are the authority ranked second, below SEC EX-21.
- **cpsc** — `https://www.saferproducts.gov/RestWebServices/Recall?format=json`
  answers `200`. Product safety; openFDA already covers the issue.
- **bcorp** — the data.world export needs an account, so it was not probed. Positive
  signals and the alternatives tie-break work without it; only the B Corp rating is
  missing.

## Broken or unreachable

- **nhtsa** — the flat file is **gone**: `https://static.nhtsa.gov/odi/ffdd/rcl/FLAT_RCL.zip`
  answers `404`, as does `RCL.zip`, and the nhtsa.gov document path answers `403`.
  The REST API works —
  `https://api.nhtsa.gov/recalls/recallsByVehicle?make=ford&model=f-150&modelYear=2020`
  answers `200` — but it is per-vehicle, so a bulk harvest needs a make/model/year
  walk. Worth it only after the sources above are in.
- **lda (Senate lobbying)** — `https://lda.senate.gov/api/v1/filings/` answers **503**
  with and without an `Accept: application/json` header. Either the service is down or
  it now blocks unregistered clients. Spec 8.4 lists LDA as the first thing to cut, so
  it was. The consequence: `politics.lobbying` has no v1 source in practice and
  returns `coverage: "none"`, even though `seed/issues.yaml` lists `lda` against it.
  **Re-probe before trusting the lobbying numbers.**

## Phase 2

Registered in `seed/sources.yaml` with `enabled: false`, so they appear on
`/v1/meta/sources` without being scheduled: `nlrb`, `opensanctions`, `wikirate`,
`wikipedia`, `agency_pr`, `violation_tracker`.

**Violation Tracker (Good Jobs First) is licensed only. Do not scrape it.** A licence
request went to Philip Mattera on 2026-12-07. If it is granted, its parent matches
come in as `identifier`-tier matches and it adds many agencies v1 lacks.

## Re-probing

`go test ./internal/sources/... -run Live` with `CE_LIVE_SOURCES=1` checks the live
endpoints. Only Wikidata has a live check today; the rest are covered by recorded
fixtures in `testdata/raw/` so the normal test run never touches the network.

When an endpoint changes, update the constant in the adapter, re-record the fixture,
and add a line here with the date.
