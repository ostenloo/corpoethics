# Corpoethics data ingestion spec (v6)

Dec 14, 2026 · @Austin

## Summary and scope

Widen and deepen the data behind the quiz and report before the quiz is redesigned. The redesigned quiz will only ask about what the data can support, so this spec comes first. It does three things, in order:

1. **Measure.** Add a coverage report that says, per issue, how much evidence exists for the companies readers actually buy from. Run it before and after every change below.
2. **Repair.** Get the existing sources that are stalled or disabled back into a working state.
3. **Add.** Ingest new sources, starting with the ones that fill issues with no baseline source and the ones that widen political coverage.

**For:** a coding agent working in the corpoethics Go backend (`internal/`, `cmd/ce`, `migrations/`, `seed/`).

**Read first:** `internal/sources/source.go` (the `Source` contract), `internal/sources/records.go` (record types), `internal/sources/registry/registry.go`, `internal/sources/fec/fec.go`, `internal/sources/ghgrp/ghgrp.go` (the metric pattern), `internal/sources/hhsocr/hhsocr.go` (the portal-export pattern), `docs/source-notes.md`, `seed/sources.yaml`, `seed/issues.yaml`, `config/scoring.yaml`.

**Out of scope:** the quiz redesign itself, report and map UI, and LLM extraction. The ownership-accuracy problem (37.7% exact chains on the golden set) is a separate workstream, but every new source here depends on it, so section 6 lists what this spec needs from it.

### Constraints carried over

- Every adapter implements `sources.Source`: Fetch writes raw files, Parse never touches the network, Load is idempotent on `(source, source_record_id)`.
- Every new source gets a row in `seed/sources.yaml` (license, attribution, homepage, cron, max staleness, phase) and a section in `docs/source-notes.md` **before** its adapter runs in production. The notes record the probed endpoint, the date probed, rate limits, credentials and surprises, the way the existing notes do.
- Licenses must allow non-commercial public display with attribution. Share-alike sources (CC BY-SA, ODbL) are allowed but must be flagged in the notes.
- No LLM calls. Sources that only exist as prose (press releases) are either parsed with deterministic rules or deferred.
- Party resolution for incident and metric sources is **lookup-only** (`CreateIfMissing: false`). A new source must never create companies from unverified names. Unmatched names with material weight go to `ReviewRecord`, as existing sources do.
- Follow existing status conventions: recalls and statutory breach disclosures are `settled`; agency complaints that are not yet resolved are `charged`; warning letters and other advisory actions are `allegation`; court judgments and consent judgments are `adjudicated`.
- Store no individual's name in the database. Sources that list people (FEC individual contributions, LD-203) are aggregated to the employer or registrant during Parse. The raw files are public records and stay in the raw store as usual.

---

## 1. Measure: consumer coverage report

The current `good`/`thin`/`none` coverage counts are not a usable signal for the quiz. About 81k entities and 39k parents are `good` on almost every issue, because membership in the covered U.S. universe qualifies, whether or not any evidence exists. That is how worker safety (about 270 incidents) became a Short-quiz question.

Add `ce coverage consumer`, which reports evidence density among the companies readers actually name.

### 1.1 The consumer set

The **consumer-reachable parents** are the distinct ultimate parents (via `ownership_closure`) of:

- every entity with at least one category tag in `entity_categories`, and
- every entity matched in any saved profile's `profile_items` (by `entity_id`), and
- every company on the public political map.

Write the set to a materialized view `consumer_parents (entity_id, reach_count)`, where `reach_count` is how many tagged or matched descendants reach that parent. Refresh it in the existing nightly job after the ownership consensus refresh.

### 1.2 Per-issue metrics

For each leaf issue, over the consumer set:

| Column | Meaning |
| --- | --- |
| `parents` | Size of the consumer set |
| `with_incident_10y` | Parents with at least one non-dismissed incident on this issue announced in the last 10 years |
| `with_metric` | Parents with a metric or rating row for this issue |
| `with_any` | Parents with either |
| `distinct_scores` | Number of distinct rounded display scores among parents with a score |
| `score_iqr` | Interquartile range of display scores |
| `weighted_with_any` | Share of `reach_count` covered, so big brand owners count more |
| `sources` | Incident and metric counts per source for these parents |

Also report, for politics: consumer parents with a PAC position on 0, 1 and 2 axes, and (after section 3.1) with an employee-giving position.

### 1.3 Output

- Print a table and write `docs/coverage-consumer-YYYY-MM-DD.md` with the same columns.
- Add the same aggregates to `GET /v1/meta/coverage` under a new `consumer` key. Do not remove existing fields.
- **Acceptance:** the report runs in under 5 minutes on production data, and running it twice without a data change gives identical output.

The redesigned quiz will use `with_any` and `score_iqr` to decide which issues it can ask about. Thresholds are set in that spec, not here.

---

## 2. Repair existing sources

### 2.1 OSHA (and WHD)

**State:** 0 OSHA incidents. The DOL Open Data Portal works, but `limit` caps at 1,000 rows, roughly ten requests trip a long 429, and there is no working sort or filter. The resumable walk is persisted at `dol_offset:osha/inspection` (850,000 as of Dec 10).

**Austin:** request a quota increase for the key from DOL Open Data Portal support, citing the inspection and violation table sizes.

**Agent:**

1. Add `ce sources progress`, printing each resumable walk's offset, estimated total, and estimated completion at the observed rate.
2. Emit OSHA incidents from completed pages as the walk progresses, rather than only after the violations table is complete, by joining each inspection page against the violations seen so far and re-emitting when later violation pages arrive. Idempotent upserts make the re-emit safe. **Constraint:** an inspection with no violations seen yet emits nothing, same as today.
3. Wire `accident_injury` (already named as `DOL_OSHA_INJURY_DATASET`) into the join so `Facts.Deaths` and `Facts.SeriousInjuries` are set. Without it the rubric can never reach level 5 on a death.
4. Record OSHA runs as `partial` (an existing `source_runs.status` value) rather than `failed` while the walk is incomplete, so the source metadata shows progress.

**Acceptance:** after one week of nightly runs at the current quota, OSHA has non-zero incidents and `ce sources progress` shows a credible completion date.

### 2.2 NLRB and HHS OCR

**State:** both have data from manual portal exports (181,917 and 8,121 incidents) and are disabled in the scheduler because there is no bulk URL.

**Agent:**

1. Add a `manual` schedule mode: the source stays enabled, the scheduler skips it, and its staleness is measured from the newest raw file rather than the last scheduled run.
2. Have `ce sources` list manual sources whose newest file is older than `max_staleness`, with the export steps from `docs/source-notes.md` printed beside them.
3. Set both sources to `enabled: true, schedule: manual` in `seed/sources.yaml`.

**Austin:** re-export both monthly. The command above tells you when.

### 2.3 Scoring dependency (not ingestion, but blocking)

New sources will not change which quiz questions appear while `good` coverage comes from universe membership. Open a separate change, owned by the quiz redesign spec, that makes question availability read section 1's `with_any` instead of the `good` count. Do not change the coverage rule in this spec.

---

## 3. New political sources

### 3.1 `fec_indiv`: employee and executive giving by employer (priority 1)

**Why:** company positions currently come only from corporate PAC money, which places 453 companies on both axes. Employees' and executives' itemized contributions carry an employer field and cover companies with no PAC.

**Data:** FEC bulk "contributions by individuals" files, `indiv<yy>.zip` under the same bulk root the `fec` adapter uses. Since 2015 the file holds individual contributions over $200 (cycle-to-date to candidate committees, calendar-year-to-date to PACs and parties). Columns follow the published header file; this adapter reads `CMTE_ID`, `ENTITY_TP`, `NAME` (only to drop it), `EMPLOYER`, `OCCUPATION`, `TRANSACTION_DT`, `TRANSACTION_AMT`, `SUB_ID`. Also fetch `ccl<yy>.zip` (candidate–committee linkage) to map principal campaign committees to candidate IDs. Public domain, keyless.

**Size:** each cycle's file is several GB. Stream it; never load a whole cycle into memory. Use the same two cycles as `fec` (current and previous even year, overridable by `FEC_CYCLES`).

**Parse:**

1. Keep rows with `ENTITY_TP = IND` and a non-empty employer. Drop non-employer values: `SELF-EMPLOYED`, `SELF`, `RETIRED`, `NOT EMPLOYED`, `NONE`, `N/A`, `HOMEMAKER`, `STUDENT`, `INFORMATION REQUESTED` (and variants with `PER BEST EFFORTS`). Keep the list in `seed/fec_employer_stoplist.yaml`.
2. Normalize the employer with the resolver's existing name normalizer.
3. Aggregate in memory by `(normalized employer, cycle, candidate ID)` for rows whose committee is a candidate's principal committee, and by `(normalized employer, cycle, recipient party)` for all rows. Count distinct contributors per employer using a hash of `NAME + ZIP_CODE` that is discarded after Parse.
4. Emit one record per aggregate. Never emit a row-level record.

**Resolution:** lookup-only by name and alias, no fuzzy match. Additionally, only resolve employers with at least **25 distinct contributors** in the cycle, so a single executive's giving is never presented as a company's. Write the top 500 unmatched employers by dollars to `ReviewRecord` once per run.

**Schema (new migration):**

- Extend `political_flows.channel` to allow `employee_contrib`.
- Add `employee_candidate_flows`, the same shape as `pac_candidate_flows` plus `contributors int NOT NULL`.
- Add `basis text NOT NULL DEFAULT 'pac'` to `company_political_positions` and include it in the primary key. Compute an `employee` basis position with the same method as PAC positions (dollar-weighted lawmaker means, at least three mapped recipients per axis, bootstrap SD cap).
- Roll employee flows up to ultimate parents through `ownership_closure`, as PAC flows are.

**Display:** the report and map keep using the `pac` basis until a product decision is made (section 7, question 1). Entity pages may show employee giving as a separate, labeled fact: "People who list this company as their employer gave…".

**Acceptance:** for a fixture of five companies with known giving, the aggregates match a hand count from the raw file; no person's name or name hash appears in any table; the consumer coverage report shows the count of consumer parents with an employee-basis position.

### 3.2 `fec_corp`: corporate contributions to super PACs (priority 2)

**Why:** direct corporate treasury money, unlike PAC giving.

**Data:** the same bulk files. During the probe, confirm which file carries contributions from organizations (entity type `ORG` or `CORP`) to independent-expenditure-only committees (committee type `O` in `cm<yy>`). Record the finding in the source notes before building.

**Parse and load:** aggregate by `(contributor name, cycle, recipient committee)`. Resolve contributors lookup-only. Emit `PoliticalRecord` with a new channel `corp_superpac`. Keep the recipient committee ID on the record so the UI can name it.

**Acceptance:** a known corporate super PAC contribution from the current cycle appears with the right amount and recipient.

### 3.3 `lda203`: lobbyist and registrant contributions (priority 3)

**Data:** `https://lda.gov/api/v1/contributions/` (LD-203 reports). Same key and rate limit as the existing `lda` adapter (15 requests per minute keyless, 120 with a key).

**Scope:** only registrants that lobby for themselves (registrant and client are the same organization). Contributions by outside lobbying firms are not attributed to their clients. Aggregate per registrant and cycle, emit `PoliticalRecord` with channel `lobbyist_contrib`.

**Acceptance:** a company with an in-house lobbying registration shows its LD-203 totals; an outside firm's contributions are not attached to any client.

---

## 4. New value sources

Each subsection gives the data, the mapping, and acceptance. All schedules are weekly unless noted. All entity references are lookup-only.

### 4.1 `cfpb`: consumer complaints (priority 1)

**Fills:** `consumer.predatory_finance` (16 incidents today), `consumer.fraud_deception`.

**Data:** the CFPB Consumer Complaint Database full CSV zip, linked from the database page, or the complaint API for incremental pulls. Public domain, keyless. Confirm column names in the probe; the expected ones are `Date received`, `Product`, `Sub-product`, `Issue`, `Company`, `Company response to consumer`, `Timely response?`, `Complaint ID`.

**Mapping:** this is a **metric**, not incidents. A complaint is an unverified claim, and the CFPB itself warns that a low count does not mean little harm.

- Aggregate per company and calendar year: total complaints, complaints whose response was "Closed with monetary relief", and untimely responses.
- Emit three `RatingRecord`s per company-year: `cfpb_complaints`, `cfpb_monetary_relief`, `cfpb_untimely` (basis `metric`, `HigherIsBetter: false`). `cfpb_complaints` and `cfpb_monetary_relief` target `consumer.predatory_finance` when the product is a loan, card, mortgage, debt collection or credit reporting product, and `consumer.fraud_deception` otherwise. Split the counts by that product mapping before emitting.
- Let the existing metric pipeline size-normalize and rank by industry, as for GHGRP.
- Use the last three complete years.

**Resolution:** the `Company` field is CFPB's normalized name for the company. Resolve lookup-only by name and alias; add a `cfpb_name` identifier scheme so a confirmed match sticks.

**Acceptance:** the five largest U.S. banks resolve; consumer coverage for `consumer.predatory_finance` rises from near zero.

### 4.2 `tri`: Toxics Release Inventory (priority 1)

**Fills:** `env.pollution` (adds a metric beside ECHO enforcement).

**Data:** EPA TRI Basic Data Files (one CSV per reporting year). Confirm the URL and column names in the probe; expected columns include the facility's parent company name, its standardized parent company name, the foreign parent name, NAICS, and total on-site and off-site releases. Since the parent-company rule took effect on Dec 20, 2022, facilities must report their highest-level parent and use EPA's standardized parent names, so prefer the standardized name.

**Mapping:** aggregate total releases (pounds) per standardized parent per year. Emit `RatingRecord` metric `tri_total_releases_lbs`, `HigherIsBetter: false`, issue `env.pollution`, last three reporting years. Treat a parent field of `NA` or blank as unattributed and skip it.

**Resolution:** lookup-only. Use parent DUNS as a hint where present, stored as a `duns` identifier scheme on a confirmed match.

**Acceptance:** a fixture of three facilities under one parent aggregates to one record per year; consumer coverage for `env.pollution` gains `with_metric` parents.

### 4.3 `fsis`: USDA meat, poultry and egg recalls (priority 1)

**Fills:** `consumer.product_safety` for the grocery category, which is where most consumer entities are.

**Data:** `GET https://www.fsis.usda.gov/fsis/api/recall/v/1`. JSON, GET only, keyless. The endpoint returns the full dataset on each request, so Fetch stores the whole response and Parse diffs nothing; idempotent upserts handle repeats. Field names are in FSIS's Recall API documentation PDF; confirm them in the probe.

**Mapping:** one `IncidentRecord` per recall (skip public health alerts that are not recalls). Status `settled`, matching openFDA, CPSC and NHTSA recalls. Issue `consumer.product_safety`. Facts: set `SeriousInjuries` or `Deaths` only when the record states them; recall class alone does not set severity facts. Map Class I to a `class_i` tag in the summary so the evidence shows it. Party: the recalling establishment, with the FSIS establishment number as a key.

**Acceptance:** re-running over the same response adds no rows; a known recall resolves to its brand owner where the establishment matches a known entity.

### 4.4 `sec_xbrl_tax`: effective tax rates (priority 1)

**Fills:** `gov.tax_avoidance` with a real signal for public companies (145 criminal cases today).

**Data:** `https://www.sec.gov/Archives/edgar/daily-index/xbrl/companyfacts.zip`, republished nightly. Public domain, keyless; send the same contact User-Agent the `sec` adapter uses.

**Mapping:** for each CIK, over the last three fiscal years from 10-K facts:

- `cash_tax_rate` = sum of `IncomeTaxesPaidNet` ÷ sum of `IncomeLossFromContinuingOperationsBeforeIncomeTaxesExtraordinaryItemsNoncontrollingInterest` (fall back to `IncomeLossFromContinuingOperationsBeforeIncomeTaxesMinorityInterestAndIncomeLossFromEquityMethodInvestments` if the first is absent).
- Emit only when three-year pretax income is positive and both concepts exist for all three years.
- Emit `RatingRecord` metric `cash_effective_tax_rate`, `HigherIsBetter: true`, issue `gov.tax_avoidance`, with `Value` as a fraction and the window's last fiscal year as `Year`.
- Clamp the stored value to the range −1 to 1 and log companies outside it.

**Resolution:** by CIK, which the `sec` adapter already stores as an identifier.

**Caveat for the UI:** a low rate can be legitimate (credits, prior losses, foreign income). Entity pages must show the number as "cash taxes paid ÷ pretax income, last three years", never as "avoids taxes".

**Acceptance:** spot-check five large companies against their 10-K cash-paid and pretax figures.

### 4.5 `ca_breach`: California data-breach notices (priority 2)

**Fills:** `consumer.privacy_data` for consumer companies (HHS covers mostly health providers).

**Data:** the California Attorney General's full breach list CSV ("Download Full Data Breach List (CSV)" on `oag.ca.gov/privacy/databreach/list`). Columns are organization name, breach dates and reported date. No affected count.

**Mapping:** one `IncidentRecord` per notice, status `settled` (same as HHS breach disclosures), issue `consumer.privacy_data`, `AnnouncedOn` = reported date, `OccurredFrom`/`OccurredTo` from breach dates. No severity facts, so the rubric default applies. Dedupe with `hhs_ocr` by `(resolved entity, breach month)`. **Caveat:** California notes that the notifying organization may not be the one that was breached (a bank notifying about a merchant's breach, for example). Put that note in the evidence text.

**Acceptance:** a fixture with two notices from the same company yields two incidents; a notice that matches an HHS record dedupes to one.

### 4.6 `sec_lit`: SEC litigation releases (priority 2)

**Fills:** `gov.securities_fraud` (78 CPR cases today).

**Data:** RSS at `https://www.sec.gov/enforcement-litigation/litigation-releases/rss` for new releases, and the paged listing at `/enforcement-litigation/litigation-releases` for backfill. Same User-Agent as `sec`.

**Mapping:** parse the release number, date, respondents and linked documents. A respondent that resolves lookup-only to a company becomes a party; individuals are skipped. Status `charged` when the only linked document is a complaint, `adjudicated` when a final or consent judgment is linked. Issue `gov.securities_fraud`; add `gov.securities_fraud` only, even when the release mentions other topics. A release number with an `AAER-` companion marks an accounting case; put that in the summary.

**Rule:** no free-text extraction. If respondents cannot be read from the listing's structured column, skip the release and count it in the run log.

**Acceptance:** backfill of the last five years completes, and the skip count is reported.

### 4.7 `ftc`: FTC cases and proceedings (priority 3)

**Fills:** `consumer.privacy_data`, `consumer.fraud_deception`, `gov.antitrust`.

**Data:** the FTC Legal Library "Cases and Proceedings" listing and case pages (HTML, no bulk file). Crawl politely (1 request per second, honoring `robots.txt`).

**Mapping:** from each case page, read the title, case number, type of action (federal or administrative), dates and topic tags. Issue by tag: privacy and data security → `consumer.privacy_data`; competition → `gov.antitrust`; otherwise `consumer.fraud_deception`. Status `adjudicated` when an order or stipulated judgment is posted, otherwise `charged`. Penalty or redress only when it appears in a structured field; never parse it from prose.

**Acceptance:** 20 hand-checked cases map to the right issue and status.

### 4.8 Forced-labor lists via OpenSanctions (priority 3)

**Fills:** `labor.forced_child_labor`, `hr.supply_chain_abuse`.

**Data:** the existing `opensanctions` adapter reads only `sanctions/targets.simple.csv`. OpenSanctions also publishes CBP's Withhold Release Orders and Findings as dataset `us_cbp_forced_labor`. In the probe, check whether it also carries DHS's UFLPA Entity List; if not, parse the list from its Federal Register appendix in a separate `uflpa` adapter.

**Mapping:** extend the adapter with a configurable dataset list. WRO and Finding entries become incidents with `ForcedOrChildLabor: true`, status `charged` for WROs and `adjudicated` for Findings, issue `labor.forced_child_labor`. License stays CC BY-NC 4.0.

**Caveat:** most listed entities are foreign suppliers, not consumer brands. Expect little consumer coverage until supplier-to-brand links exist (section 5).

### 4.9 FDA compliance actions (priority 3)

**Fills:** `consumer.product_safety`.

**Data:** the FDA Data Dashboard's Compliance Actions dataset (warning letters, injunctions, seizures). Its API needs credentials from FDA's OII Unified Logon; the dashboard also offers a dataset download. Start with the download, as a `manual` source (section 2.2) if it cannot be fetched by script.

**Mapping:** warning letters → `allegation`; injunctions and seizures → `adjudicated`. Party by firm name and FEI number (add a `fei` identifier scheme).

---

## 5. Researched and deferred

Recorded so they are not re-researched. Each needs a decision or a precondition first.

| Source | Would fill | Why deferred |
| --- | --- | --- |
| EEOC litigation | `labor.discrimination` | No structured, company-level dataset found. Resolutions are in EEOC's Explore dashboard and press releases. Probe the dashboard export before deciding. |
| USDA APHIS inspection reports | `animals.welfare` | Search tool only, no bulk export. Licensees are mostly breeders, exhibitors and research labs, with little consumer reach. |
| USAspending contracts | New factual signal (government dependence) | Not an issue in the taxonomy. Needs a product decision on whether and how to show it. |
| WARN Act layoff notices | New "job cuts" issue | Published separately by each state, in different formats. Needs a taxonomy decision and a state-by-state survey. |
| Open Supply Hub | Supplier-to-brand links, unlocking section 4.8 | CC BY-SA 4.0. Free accounts can download up to 5,000 production locations; more costs money and the API is paid. Revisit with a small, brand-scoped download. |
| MSHA (mine safety) | `labor.worker_safety` | Same DOL portal and quota problem as OSHA, with little consumer reach. |
| OpenSecrets | Political | API registrations closed in April 2025, and its data was non-commercial share-alike. FEC direct (3.1–3.2) replaces it. |
| Good Jobs First Violation Tracker | Many issues | Declined earlier for cost. |

---

## 6. What this spec needs from the ownership workstream

- Every new source resolves to companies and then rolls up through `ownership_closure`. A wrong chain attributes CFPB complaints or TRI releases to the wrong brand owner.
- Until the golden-set exact-chain rate improves, new sources must log, per run, how many matched records roll up through a chain flagged as conflicting. The consumer coverage report shows the same count per issue.

---

## 7. Open questions for Austin

1. **Employee giving and positions.** Should the map and report ever use the employee-basis position (section 3.1), or only show it as a separate fact? Options: keep PAC only; show both side by side; fall back to employee basis when a company has no PAC position.
2. **Complaint metrics in scores.** CFPB complaints are unverified claims. Should they feed the Values score, or only appear as evidence on entity pages?
3. **Tax rate in scores.** Same question for the cash effective tax rate, given that low rates can be legitimate.
4. **New issues.** Do layoffs (WARN) or government contracting (USAspending) belong in the taxonomy at all?

---

## 8. Order of work

1. Section 1 (coverage report), then run it and save the baseline.
2. Section 2.2 (manual schedule mode), then 2.1 (OSHA progress and partial emits).
3. Section 3.1 (`fec_indiv`), 4.1 (`cfpb`), 4.2 (`tri`), 4.3 (`fsis`), 4.4 (`sec_xbrl_tax`). Rerun the coverage report after each.
4. Sections 3.2, 4.5, 4.6.
5. Sections 3.3, 4.7, 4.8, 4.9.

For each source: write the source notes from a live probe, add the seed row, build the adapter with a fixture test under `testdata/raw/<source>/`, run it against production, then rerun the coverage report and append the before-and-after numbers to the source's notes.

## 9. Verification

```sh
go test ./internal/sources/... ./internal/db/... ./internal/score/...
ce coverage consumer            # before and after each source
ce sources                      # staleness, including manual sources
ce sources progress             # resumable walks
```

- Each adapter's tests cover: idempotent re-run, a row that fails to resolve, and the source's specific edge case (FEC stoplist employers, CFPB product mapping, TRI blank parent, FSIS public-health alert, XBRL negative pretax income, CA notifier ≠ breached company, SEC release without structured respondents).
- No migration in this spec may hold an `ACCESS EXCLUSIVE` lock on `entities` for longer than a second. New columns on large tables are added without a default that forces a rewrite, then backfilled in batches. (See the migration 0015 outage write-up in `docs/status-2026-12-10.md`.)
