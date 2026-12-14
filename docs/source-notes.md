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
| osha | confirmed, **impractical** | `DOL_API_KEY` | API works; rate limit makes a full pass take days |
| whd | confirmed, **slow** | `DOL_API_KEY` | same portal and limit; walk is resumable |
| echo | confirmed | none | REST caps result sets; use the bulk zip |
| openfda | confirmed | none (key raises limits) | `skip` ceiling at 25,000 |
| cpr | confirmed | none | One CSV, 5,312 rows |
| fec | confirmed, **loaded** | none (bulk) | key metered at 60/hour, so bulk files are used instead |
| gleif | confirmed | none | Golden Copy RR 2.1 CSV zip (~23.5 MB, CC0); authority #2 (M2) |
| cpsc | confirmed | none | SaferProducts JSON REST API, 200 OK keyless (M2) |
| ghgrp | confirmed | none | EPA Envirofacts JSON tables; 2023 latest year (M2) |
| opensanctions | confirmed | none | `sanctions/targets.simple.csv`, CC BY-NC 4.0 (M2) |
| nlrb | portal-only | none | No static bulk URL; export CSV via Advanced Data Search |
| wikirate | confirmed | `WIKIRATE_API_KEY` + `WIKIRATE_PUBLISHABLE_KEY` | PostgREST API at `https://data.wikirate.org/rest/v1/` (CC BY 4.0) |
| bcorp | confirmed | via Wikirate | B Lab B Corp Certification Status (`metric_id=13660491`, 4,712 records) |
| nhtsa | confirmed | none | Keyless REST API (`models` + `recallsByVehicle`); flat file retired |
| hhs_ocr | portal-only | none | JSF PrimeFaces portal; export CSV (`HHS_OCR_CSV_PATH` / `HHS_OCR_CSV_URL`) |
| lda | confirmed | optional `LDA_API_KEY` | Migrated to `https://lda.gov/api/v1/filings/` (15 req/min keyless, 120 req/min w/ free key) |
| bcorp | not probed | data.world account | Use Wikirate B Lab metric once key is configured |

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

**Status 2026-12-08: the API is confirmed working and the data is practically out of
reach. It needs a quota increase from DOL, which only Austin can request.**

DOL retired the open enforcement data catalog. Every old path still redirects:

```
https://enforcedata.dol.gov/views/data_catalogs.php        -> 200 but a JS shell
https://enfxfr.dol.gov/data_catalog/OSHA/osha_inspection_*  -> 301 -> data.dol.gov
https://www.osha.gov/opengov/data-downloads                 -> 403
https://www.dol.gov/agencies/whd/data                       -> 403
```

There is no bulk file left. The data lives behind the Open Data Portal API, and
probing it with a real key on 2026-12-08 turned up four things its shape does not
suggest. Each one broke the adapter as originally written.

**1. The key is a query parameter here, not a header.**

```
GET /v4/get/osha/inspection/json?limit=1000&X-API-KEY=<key>   -> 200
GET /v4/get/osha/inspection/json?limit=1000   (key as header)  -> 401
GET /v4/datasets                               (key as header)  -> 200
```

The catalog accepts the header form; the data endpoint does not, and says "the API
key is either incorrect or missing from your query". Other parameter names
(`api_key`, `apikey`, `key`) answer 400.

**2. The dataset identifiers are the agency's own short names.**

`GET /v4/datasets` (paged, 45 datasets) lists every dataset with its agency and the
`api_url` that addresses it. The ones that matter:

| Agency | `api_url` | Rows | Notes |
| --- | --- | --- | --- |
| `osha` | `inspection` | millions | No fatality column |
| `osha` | `violation` | millions | `viol_type` W/R/S drives the rubric |
| `osha` | `accident_injury` | — | Where fatalities live; wired as `DOL_OSHA_INJURY_DATASET` |
| `whd` | `enforcement` | ~hundreds of thousands | One row per compliance action |

The retired CSV names the adapter defaulted to (`osha_inspection`, `whd_whisard`) do
not exist. `ce sources` prints the live catalog through `dol.Catalog`.

MSHA also publishes `violation`, `accident` and `inspection` datasets through the same
portal. Mine safety is a real worker-safety source v2 could add; it is not wired.

**3. There is no ordering and no filtering, so there is no incremental refresh.**

```
?sort=open_date&sort_by=desc  -> 500
?sort=activity_nr             -> 500
?filter_object={...}          -> 500
?$filter=... / ?where=... / ?order=...  -> 400
?fields=activity_nr,estab_name -> 200
```

`sort` and `filter_object` answer **500** while unknown parameters answer **400**, so
they are recognised parameters whose handling is broken server-side — a DOL bug, not a
syntax problem. Offsets are not in date order either:

| offset | first `open_date` |
| --- | --- |
| 0 | 1978-08-18 |
| 1,000,000 | 2004-06-14 |
| 2,000,000 | 1976-04-29 |
| 4,000,000 | 1991-10-22 |

So a bounded run holds an arbitrary slice of history rather than the recent part, and
there is no watermark to resume from. A complete pass is the only correct option.
`fields` does work and is used to narrow responses to the mapped columns.

**4. The rate limit makes a complete pass take days.**

`limit` caps at 1,000 (10,000 answers 413, 50,000 answers 400). Roughly ten requests
in quick succession trip a 429 that persists for tens of minutes; no `X-RateLimit`
headers are returned, so the exact allowance is unpublished. Observed throughput is
about 1,000 rows and then a long wait.

OSHA's inspection table alone needs 4,000–8,000 requests. At the observed rate that is
**days, not hours**.

Because of this the walk is **resumable**: the offset reached is persisted per dataset
in `settings` under `dol_offset:<agency>/<dataset>`, so each scheduled run continues
where the last stopped instead of re-reading page one forever, and the table fills in
across nights. `dol.ResetWalk` clears a position. `DOL_RATE_PER_SEC` (default 1) and
`DOL_MAX_ROWS` (default 0 = unlimited) tune a run; a capped run logs that it is
explicitly incomplete.

**What Austin needs to do:** ask DOL to raise this key's quota (the Open Data Portal
support address, citing the dataset sizes). Until then OSHA and WHD fill in slowly and
`labor.worker_safety`, `labor.wage_theft` and `labor.forced_child_labor` stay partial.

**Mapping notes.**

- An OSHA inspection becomes an incident only if it produced violations. An
  inspection that found nothing is not something a company did.
- A citation is recorded `adjudicated` once the case is closed and `charged` while it
  is open; the dataset's own status fields are not reliable enough to distinguish a
  contested citation from a settled one.
- Fatalities are not in the inspection table, so without `accident_injury` the rubric
  can never reach level 5 on a death.
- A WHD compliance action can produce two incidents, one for wage theft and one for
  child labor, because they are different issues the user weights separately. A child
  labor finding (`flsa_cl_minor_cnt`, `flsa_cl_violtn_cnt` or `flsa_cl_cmp_assd_amt`)
  sets `ForcedOrChildLabor`, which the rubric scores at level 5.
- **The civil-money-penalty column is `cmp_assd`, not `cmp_assd_amt`.** The adapter
  was looking for the longer name and silently dropping every WHD penalty, which fed
  the rubric a smaller number than the record states. Confirmed against live columns.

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
  past that the API wants a search key instead. As of M2, `Fetch` partitions full
  backfills into 1-year `report_date` windows (with automatic bisection if any single
  window exceeds 25,000 rows), so `food`, `drug`, and `device` backfills never hit the
  ceiling; weekly refreshes query only the trailing 7-day overlap window. Optional
  `OPENFDA_API_KEY` raises rate limits.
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

### fec — public domain, monthly

**Bulk files, not the API.** Confirmed and loaded 2026-12-08.

The OpenFEC API is the obvious route and it does one thing beautifully:
`GET /v1/schedules/schedule_b/` embeds `recipient_committee.party` on every
disbursement, so party attribution needs no join. But the key is metered. The key
issued for this project reports:

```
x-ratelimit-limit: 60        (per hour)
x-ratelimit-remaining: 44
```

Walking 5,663 corporate PACs needs about 11,000 requests, which is **roughly 190
hours**. The first run against the API lost almost every committee to 429s.

FEC's bulk downloads cover the same ground in 10 MB:

| File | Size | Entry | Carries |
| --- | --- | --- | --- |
| `cm<yy>.zip` | 0.8 MB | `cm.txt` | Committee master: `CMTE_ID`, `CMTE_NM`, `ORG_TP`, **`CONNECTED_ORG_NM`**, `CMTE_PTY_AFFILIATION` |
| `cn<yy>.zip` | 0.3 MB | `cn.txt` | Candidate master: `CAND_ID` -> `CAND_PTY_AFFILIATION` |
| `pas2<yy>.zip` | 9.3 MB | `itpas2.txt` | PAC -> candidate transactions: `CMTE_ID`, `CAND_ID`, `OTHER_ID`, `TRANSACTION_TP`, `TRANSACTION_AMT` |

Base: `https://www.fec.gov/files/bulk-downloads/<cycle>/`. Column order is published
separately as `<name>_header_file.csv` and is pinned in the readers; the files
themselves are **pipe-delimited with no header row**. Keyless and unmetered, so
`FEC_API_KEY` is no longer needed for this source at all.

The bulk route is also more accurate. `CONNECTED_ORG_NM` — the sponsoring
organisation, stated by the filer — is **populated in the bulk file and empty in the
API listing**, so the company name comes from FEC rather than from stripping
boilerplate off the PAC's name. `ORG_TP = 'C'` is what marks a corporate PAC rather
than a union, trade association or ideological committee: 1,738 of them in the 2026
cycle.

**Opposition spending is excluded.** Transaction types `24A` (independent expenditure
opposing a candidate) and `24N` (communication cost against) are not counted:
money spent attacking a party's candidate is not money given to that party, and
counting it as support would invert the fact the report shows. Counted as support:
`24K`, `24C`, `24E`, `24F`, `24Z`.

Contributions are aggregated to one row per (company, cycle, party). Storing millions
of individual contributions would buy nothing the API serves.

**First real run:** 1,738 corporate PACs and 8,981 candidates read, 2,420 aggregates
built in 21 seconds, **557 rows loaded across 273 companies totalling $62.4M**. The
1,863 rejected aggregates are PACs whose company is not in the ownership graph yet;
that number falls as the SEC walk and a clean Wikidata harvest land.

---

## Phase 2 structured sources (M2)

Probed on **2026-12-08**.

### ghgrp (EPA Greenhouse Gas Reporting Program) — public domain, monthly

Confirmed keyless via EPA Envirofacts JSON REST endpoints:

- `https://data.epa.gov/efservice/pub_dim_facility/year/{year}/rows/{start}:{end}/JSON`
  — facility metadata including `facility_id`, `facility_name`, `parent_company` (e.g.
  `"PUGET HOLDINGS LLC (100%)"`), `state`, `city`, and `naics_code`.
- `https://data.epa.gov/efservice/pub_facts_sector_ghg_emission/year/{year}/rows/{start}:{end}/JSON`
  — annual CO2e emissions (`co2e_emission`, metric tonnes) per `facility_id` and sector.

Probing on 2026-12-08 showed years `2024` and `2025` returning 0 rows; **`2023` is the
latest populated reporting year** (overridable via `GHGRP_YEAR`).

- `parent_company` strings can list multiple co-owners separated by `;` with ownership
  percentages in parentheses (`"ALPHA CORP (60%); BETA LLC (40%)"`). The adapter parses
  each owner share, multiplies facility emissions by that share, and aggregates total
  CO2e tonnes per `(parent_company, year)`.
- Stored in `ratings` with `basis = 'metric'`, `issue_code = 'env.climate'`,
  `metric = 'ghgrp_co2e_tonnes'`, `unit = 'tCO2e'`, `higher_is_better = false`.
- During scoring (spec v2 §B.2), raw tonnes are normalized per $B revenue (or
  employees/10,000 fallback) and ranked by industry percentile. Companies without GHGRP
  facilities remain `coverage = 'none'` for `env.climate` rather than receiving a clean
  score.
- **First real run (2026-12-08):** 6 JSON pages fetched in 11.7s, **440 parent-year
  records loaded across 428 matched entities** (2,515 unmatched municipal/university/LLC
  parent strings rejected cleanly).

### cpsc (Consumer Product Safety Commission) — public domain, weekly

Confirmed keyless via the SaferProducts REST API:

- `https://www.saferproducts.gov/RestWebServices/Recall?format=json&RecallDateStart=YYYY-MM-DD`
  (returns JSON array of recalls with `RecallID`, `RecallNumber`, `RecallDate`, `Title`,
  `Description`, `URL`, `Manufacturers`, `Importers`, `Retailers`, `Injuries`, `Hazards`).
- Windowed by `RecallDateStart` (defaulting to a 5-year backfill on first run and
  incremental from `last_success_at` thereafter).
- Maps to `consumer.product_safety`. Status is `settled` (voluntary corrective action,
  consistent with `openfda`); injury/death counts parsed from `Injuries[].Name` feed the
  severity rubric honestly without fabricating harm from hazard descriptions alone.
- **Live quirk (2026-12-08):** SaferProducts intermittently answers a single year window
  with a 442-byte JSON stub (`"RecallID": 0`, `"Title": "Error retrieving Recalls: The
  underlying provider failed on Open."`). The adapter skips `RecallID == 0` rows without
  failing the run; **first real run loaded 2,090 recalls**.

### opensanctions — CC-BY-NC-4.0, weekly

Confirmed keyless bulk download:

- `https://data.opensanctions.org/datasets/latest/sanctions/targets.simple.csv` (updated
  daily; CC BY-NC 4.0 non-commercial license).
- The adapter filters to corporate schemas (`Company`, `Organization`, `LegalEntity`,
  `PublicBody`) and drops individuals, vessels, and aircraft.
- Matches entities by LEI / registration identifiers when present, falling back to name
  + country.
- Maps to `hr.conflict_sanctions` with `status = 'adjudicated'` and rubric fact
  `SanctionsListing = true` (severity 4, `4:sanctions_listing`).
- **First real run (2026-12-08):** 83.6 MB CSV downloaded and **25,478 corporate
  sanctions listings loaded in 8.3s** (0 rejected).

### nlrb (National Labor Relations Board) — public domain, manual/configured CSV

Probed on 2026-12-08: NLRB does not publish a static unauthenticated bulk CSV URL.
Bulk C-Case (unfair labor practice) exports are generated from the NLRB Advanced Data
Search portal (`https://www.nlrb.gov/reports/nlrb-case-activity-reports/advanced-data-search`)
or community mirrors.

- The adapter (`internal/sources/nlrb`) reads `NLRB_CSV_PATH` (local file) or
  `NLRB_CSV_URL` (HTTP download), filters to `C` (unfair labor practice) cases, maps
  dispositions to `adjudicated` / `settled` / `charged` / `dismissed`, and attaches to
  `labor.union_busting`.
- Kept `enabled: false` in `seed/sources.yaml` until `NLRB_CSV_URL` or `NLRB_CSV_PATH`
  is configured on `fedora`. Because `nlrb` has `last_success_at = NULL`,
  `labor.union_busting` remains `coverage = 'none'` until a real run succeeds.

### wikirate and bcorp — CC-BY-4.0, monthly

Confirmed 2026-12-10 via Wikirate's PostgREST API at `https://data.wikirate.org/rest/v1/`:

- Requires headers `apikey: $WIKIRATE_PUBLISHABLE_KEY`, `x-api-token: $WIKIRATE_API_KEY`,
  `Accept-Profile: api`, and a non-default `User-Agent` (note `wikirate.org/*.json` stays
  behind Cloudflare).
- `v1_companies` provides `company_identifiers` (`wikidata` QID, `legal_entity_identifier`,
  `sec_central_index_key`), enabling deterministic identifier-tier entity resolution.
- **`wikirate`** ingests published-method benchmarks (`basis = 'rating'`):
  - `15519369`: Fashion Transparency Index (0–10, `hr.supply_chain_abuse`, 1,447 answers)
  - `8171094`: WBA Corporate Human Rights Benchmark UNGP Score (0–26, `hr.supply_chain_abuse`, 392 answers)
  - `171845`: CDP Disclosure Score (0–100, `env.climate`, 283 answers)
- **`bcorp`** ingests `13660491` (`B Lab :: B Corp Certification Status`, 4,712 records,
  `"Certified"` / `"De-certified"`) with `basis = 'certification'` so it feeds positive
  signals without ever offsetting harms (spec v2 §B.1, §B.2).

### gleif (GLEIF Level 2 Golden Copy RR 2.1) — CC0-1.0, weekly

Confirmed 2026-12-08 via `https://goldencopy.gleif.org/api/v2/golden-copies/publishes/latest`:

- `data.rr.full_file.csv.url` resolves to the latest daily RR 2.1 relationship CSV zip
  (~23.5 MB compressed, ~495k rows).
- Emits direct `ACTIVE` legal-entity relationships (`IS_DIRECTLY_CONSOLIDATED_BY` and
  `IS_INTERNATIONAL_BRANCH_OF` → `subsidiary`) between entities already identified by
  LEI in the graph (`CreateIfMissing: false`).
- Skips `IS_ULTIMATELY_CONSOLIDATED_BY` (so `RebuildClosure` computes transitive ultimate
  parents without shortcut conflicts) and skips fund relationships (`IS_FUND-MANAGED_BY`,
  `IS_SUBFUND_OF`, `IS_FEEDER_TO`) per spec 5.2.
- Slots in at `ownership_authority: 30` (authority #2: SEC EX-21 > GLEIF > Wikidata > OFF).
- **First real run (2026-12-08):** 23.5 MB zip downloaded and streamed in 8.1s; **1,392
  LEI-to-LEI direct ownership edges loaded** across entities in the graph (128,518 rows
  whose child or parent LEI is not yet in the graph skipped without inventing shells);
  ownership closure grew to 153,176 pairs.

## Probed but not built yet

These were reachable but deferred:

- **bcorp** — the data.world export needs an account (and ServiceNow acquired data.world
  in 2025). Plan per spec v2 §B.1 is to pull B Corp certification status (yes/no + date)
  from Wikirate once its API key is configured.

### nhtsa (National Highway Traffic Safety Administration) — public domain, weekly

Confirmed 2026-12-08 via keyless NHTSA Recalls REST API (bulk `FLAT_RCL.zip` remains 404):

- `https://api.nhtsa.gov/products/vehicle/models?modelYear={year}&issueType=r&make={MAKE}`
  returns only models with recalls in that year.
- `https://api.nhtsa.gov/recalls/recallsByVehicle?make={MAKE}&model={MODEL}&modelYear={year}`
  returns campaign details (`Manufacturer`, `NHTSACampaignNumber`, `ReportReceivedDate`
  in **`DD/MM/YYYY`** format, `Component`, `Summary`, `Consequence`).
- Walks ~37 major consumer vehicle makes in our ownership graph (overridable via
  `NHTSA_MAKES` / `NHTSA_YEARS`) and deduplicates by `NHTSACampaignNumber`.
- **First real run (2026-12-08, 2024–2026):** 36 automaker files fetched in 3m44s;
  **496 deduplicated vehicle recall campaigns loaded** (`0` rejected).

### hhs_ocr (HHS Office for Civil Rights Breach Portal) — public domain, monthly

Probed 2026-12-08: `https://ocrportal.hhs.gov/ocr/breach/breach_report.jsf` uses a
stateful JSF PrimeFaces web session with no static bulk CSV URL. The adapter
(`internal/sources/hhsocr`) reads `HHS_OCR_CSV_PATH` or `HHS_OCR_CSV_URL`, filters to
breaches affecting ≥ 500 individuals, and maps to `consumer.privacy_data` with
`AffectedCount` feeding the severity rubric. Kept `enabled: false` until a CSV export
is configured; non-healthcare companies stay `coverage: none` for `consumer.privacy_data`.

### agency_pr (DOJ, FTC, SEC, CFPB, EEOC press releases) — public domain, daily

Confirmed 2026-12-08 (1 req/s per host):
- DOJ: `https://www.justice.gov/api/v1/press_releases.json?pagesize=50&sort=date&direction=DESC` (50 rows)
- FTC: `https://www.ftc.gov/feeds/press-release.xml` (10 rows)
- SEC: `https://www.sec.gov/news/pressreleases.rss` (25 rows)
- CFPB: `https://www.consumerfinance.gov/about-us/newsroom/feed/` (25 rows)
- EEOC: `https://www.eeoc.gov/rss/newsroom` (note: `/newsroom/rss.xml` returns 404; `/rss/newsroom` is the live feed)

### wikipedia — CC-BY-SA-4.0, weekly

Confirmed 2026-12-08 via MediaWiki `action=parse` (`https://en.wikipedia.org/w/api.php`,
1 req/s). First 10-company test fetch (`Boeing`, `Nestlé`, `Amazon_(company)`,
`Meta_Platforms`, `ExxonMobil`, `Wells_Fargo`, `Tyson_Foods`, `Walmart`, `Uber`,
`Shell_plc`) queued 34 controversy sections with numbered external citation URLs.

### lda (Federal Lobbying Disclosures — lda.gov) — public domain, quarterly

Confirmed 2026-12-10: `lda.senate.gov` retired (503) and Congress migrated lobbying
disclosure data to **`https://lda.gov/api/v1/filings/`** (>2M filings, keyless 200 OK).

- Max `page_size=25`; supports `filing_year`, `filing_amount_reported_min`, and
  `filing_dt_posted_after` (used for quarterly incremental refreshes).
- Rate limits: 15 req/min anonymous (`0.23 req/s`), or 120 req/min (`1.8 req/s`) with a
  free API key from `https://lda.gov/api/register/` (`LDA_API_KEY`).
- Deduplicates amended filings by keeping only the latest `dt_posted` per
  `(client, registrant, year, period)`, skips government clients, splits multi-issue
  filing amounts evenly across distinct LDA general issue codes, and stores rows in
  `political_flows` (`channel = 'lobbying'`).

## Broken or unreachable

None currently enabled.

## Phase 2 deferred / licensed

Registered in `seed/sources.yaml` with `enabled: false`, so they appear on
`/v1/meta/sources` without being scheduled: `nlrb`, `wikirate`, `wikipedia`,
`agency_pr`, `violation_tracker`.

**Violation Tracker (Good Jobs First) is licensed only. Do not scrape it.** A licence
request went to Philip Mattera on 2026-12-07. If it is granted, its parent matches
come in as `identifier`-tier matches and it adds many agencies v1 lacks.

## Re-probing

`go test ./internal/sources/... -run Live` with `CE_LIVE_SOURCES=1` checks the live
endpoints. Only Wikidata has a live check today; the rest are covered by recorded
fixtures in `testdata/raw/` so the normal test run never touches the network.

When an endpoint changes, update the constant in the adapter, re-record the fixture,
and add a line here with the date.

---

### rollcall (Voteview + congress-legislators) — public domain / CC0, weekly

- **Roll-call bulk CSVs:** `https://voteview.com/static/data/out/rollcalls/HS<congress>_rollcalls.csv`, `.../votes/HS<congress>_votes.csv`, `.../members/HS<congress>_members.csv` (UCLA Voteview, public domain / CC0, keyless).
- **Legislator FEC crosswalk:** `https://unitedstates.github.io/congress-legislators/legislators-current.yaml` and `legislators-historical.yaml` (CC0 / public domain, keyless). Maps `bioguide_id` to `fec` candidate IDs (`H`/`S` prefixes) so FEC corporate PAC disbursements (`pac_candidate_flows`) join directly onto congressional roll-call votes (`member_votes`).
- **Placement threshold:** Ultimate parents receive a position on an axis only with ≥ 3 distinct lawmakers with mapped votes across the current and previous FEC cycles and a 200-iteration dollar-weighted bootstrap standard deviation ≤ `POLITICS_MAX_SD` (default 15 points).


---

## Spec v6 sources (probed and run 2026-12-14)

### Baseline vs. post-ingest consumer coverage (2026-12-14)

- Consumer-reachable ultimate parents: **43,907 → 44,277** (total reach **46,356 → 46,755**).
- `gov.tax_avoidance`: `with_any` **15 → 523** (`sec_xbrl_tax: 620m`, `distinct_scores 3 → 55`).
- `env.pollution`: `with_any` **441 → 611** (`tri: 914m`, `distinct_scores 38 → 75`).
- `consumer.privacy_data`: `with_any` **76 → 271** (`ca_breach: 303`, `distinct_scores 64 → 97`).
- `consumer.predatory_finance`: `with_any` **1 → 74** (`cfpb: 663m`, `distinct_scores 3 → 33`, `score_iqr 40.5`).
- `consumer.fraud_deception`: `with_any` **103 → 169** (`cfpb: 555m`, `distinct_scores 11 → 33`).
- `politics (PAC positions)`: 2 axes = **453**; `politics (employee positions)`: 2 axes = **611**, 1 axis = **161** (`employee_stored = 1,712` total axis rows).

### `fec_indiv` — FEC bulk individual contributions (by employer)

- **Probed:** 2026-12-14. `302` redirect to S3 (`cm`, `cn`, `ccl`, `indiv` zips).
- **Endpoint:** `https://www.fec.gov/files/bulk-downloads/<cycle>/indiv<yy>.zip`, `ccl<yy>.zip`, `cm<yy>.zip`, `cn<yy>.zip`.
- **Auth / Limits:** Keyless, public domain. Rate-limited to 2 req/s.
- **First run (2024 + 2026 cycles):** 8 files, **97,361** aggregate records loaded, top **500** unmatched employers queued to `review_queue`, `conflicting_chain_matches=744`, duration 22m18s. Produced **611** consumer parents on both political axes (1,712 total employee-basis axis rows).
- **Notes:** Streams `itcont.txt` line-by-line (never loads whole cycle into memory). Drops `MEMO_CD = X`, non-`IND` rows, and stoplist employers in `seed/fec_employer_stoplist.yaml`. Hashes `NAME + ZIP_CODE` in memory only to count distinct contributors and discards hashes before emitting; no PII is stored in the database.

### `fec_corp` — FEC corporate contributions to super PACs

- **Probed:** 2026-12-14. `cm<yy>.zip` + `indiv<yy>.zip` (`ORG`/`CORP` receipts to `CMTE_TP = O` committees).
- **Endpoint:** `https://www.fec.gov/files/bulk-downloads/<cycle>/cm<yy>.zip` and `indiv<yy>.zip`.
- **Auth / Limits:** Keyless, public domain.
- **First run (2024 + 2026 cycles):** **291** corporate super PAC records loaded into `political_flows` (`channel = corp_superpac`).

### `lda203` — LD-203 lobbyist and registrant contributions

- **Probed:** 2026-12-14. `GET` returns `200 OK` (HEAD returns `405`); 38,886 filings in 2024.
- **Endpoint:** `https://lda.gov/api/v1/contributions/`.
- **Auth / Limits:** Uses `LDA_API_KEY` (`Authorization: Token <key>`); 15 req/min keyless, 120 req/min with key.
- **First run (`LDA_MAX_PAGES=50`):** 100 pages fetched, **32** in-house registrant aggregates loaded (`conflicting_chain_matches=3`). Outside lobbying/law firm contributions skipped.

### `cfpb` — CFPB Consumer Complaint Database

- **Probed:** 2026-12-14. `200 OK` on `https://files.consumerfinance.gov/ccdb/complaints.csv.zip`.
- **Auth / Limits:** Keyless, public domain.
- **First run (2023–2025):** **3,207** company-year-issue metric rows loaded (`conflicting_chain_matches=120`, 5m17s). Consumer coverage: `consumer.predatory_finance` **1 → 74**, `consumer.fraud_deception` **103 → 169**.

### `tri` — EPA Toxics Release Inventory (TRI)

- **Probed:** 2026-12-14. `GET` returns `200 OK` (HEAD returns `500`); live header for standardized parent is `17. STANDARD PARENT CO NAME`.
- **Endpoint:** `https://data.epa.gov/efservice/downloads/tri/mv_tri_basic_download/<year>_US/csv` (or `TRI_CSV_PATH` / `TRI_CSV_URL_TEMPLATE`).
- **Auth / Limits:** Keyless, public domain.
- **First run (2023–2025):** 3 files (~184 MB), **2,285** parent-year records loaded (`conflicting_chain_matches=95`, 3m47s). Consumer coverage: `env.pollution` **441 → 611** (`273` parents with metrics).

### `fsis` — USDA FSIS meat, poultry and egg recalls

- **Probed:** 2026-12-14. `https://www.fsis.usda.gov/fsis/api/recall/v/1` returned **403 Access Denied** (`server: AkamaiGHost`).
- **Notes:** Blocked by Akamai WAF for automated requests; not bypassed. Adapter supports `FSIS_JSON_PATH` for manual browser download if needed.

### `sec_xbrl_tax` — SEC EDGAR XBRL effective tax rates

- **Probed:** 2026-12-14. `200 OK` (`1.43 GB` `companyfacts.zip`).
- **Endpoint:** `https://www.sec.gov/Archives/edgar/daily-index/xbrl/companyfacts.zip` (or `SEC_XBRL_PATH` / `SEC_XBRL_URL`).
- **Auth / Limits:** Keyless, public domain; sends `SEC_USER_AGENT`.
- **First run:** **1,957** public companies loaded (`conflicting_chain_matches=32`, 4m39s). Consumer coverage: `gov.tax_avoidance` **15 → 523**.

### `ca_breach` — California AG Data Breach Notices

- **Probed:** 2026-12-14. `200 OK` (`353 KB` CSV).
- **Endpoint:** `https://oag.ca.gov/privacy/databreach/list-export` (or `CA_BREACH_CSV_PATH` / `CA_BREACH_CSV_URL`).
- **Auth / Limits:** Keyless, public records.
- **First run:** **5,500** breach notices loaded (`status=ok`, 1m30s). Consumer coverage: `consumer.privacy_data` **76 → 271**.

### `sec_lit` — SEC Litigation Releases

- **Probed:** 2026-12-14. `200 OK` on RSS and paged HTML listing (`?page=N`, 100 rows/page, 2-column Drupal table: `Date`, `Respondents` with `release-view__respondents`).
- **Endpoint:** RSS `https://www.sec.gov/enforcement-litigation/litigation-releases/rss` and paged listing `https://www.sec.gov/enforcement-litigation/litigation-releases?page=N`.
- **Auth / Limits:** Keyless, public domain; sends `SEC_USER_AGENT`.
- **Notes:** Parser updated to match the live 2-column Drupal table. Structured listing/RSS parsing only; releases without structured corporate respondents are skipped and counted via `sources.Skip`.

### `ftc` — FTC Cases and Proceedings

- **Probed:** 2026-12-14. `https://www.ftc.gov/legal-library/browse/cases-proceedings` returned an automated-request WAF block page (`PWH-Alert@ftc.gov`).
- **Notes:** Not bypassed. Adapter supports `FTC_HTML_PATH` for manual exports if needed.

### `opensanctions` (`us_cbp_forced_labor` extension)

- **Probed:** 2026-12-14. `307 → 200 OK` on both `sanctions` (85 MB) and `us_cbp_forced_labor` (16.7 KB).
- **Auth / Limits:** CC BY-NC 4.0 (non-commercial use).
- **First run:** 2 files, **25,568** records loaded (`conflicting_chain_matches=13`, 1m07s). Consumer coverage: `hr.conflict_sanctions` **81 → 92**.

### `fda_compliance` — FDA Data Dashboard Compliance Actions

- **Endpoint:** Manual CSV export from `https://datadashboard.fda.gov/ora/cd/complianceactions.htm` (`FDA_COMPLIANCE_CSV_PATH` or `FDA_COMPLIANCE_CSV_URL`).
- **Auth / Limits:** Public domain; `schedule: manual`.
- **Export steps:** Open the FDA Data Dashboard Compliance Actions page, export the CSV dataset, set `FDA_COMPLIANCE_CSV_PATH=/path/to/export.csv`, and run `ce ingest fda_compliance`.
- **Notes:** Warning letters -> `allegation`; injunctions and seizures -> `adjudicated`; issue `consumer.product_safety`; party keyed with `fei`.
