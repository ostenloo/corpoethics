# Coverage report — v1 data on `fedora`

Generated 2026-12-08 from `ce coverage` against the live database. This is v2
milestone M0 task 0.4's deliverable: what the system actually knows, with no
hard-coded target (spec v1 §8.3).

Scoring version `2026.12.2`.

## The graph

| | |
| --- | --- |
| Entities | **281,765** — 217,049 companies, 63,287 brands, 1,429 funds |
| Ownership edges | **176,213** — Wikidata 118,780 · SEC EX-21 55,601 · Open Food Facts 1,832 |
| Closure pairs | **154,448** |
| Entities carrying a score | 280348 |

Funds are identified but never walked as ancestors, so an index fund holding shares
never becomes a company's parent (spec v1 §5.2).

The entity count is down from 1,304,291 earlier in the day. That earlier figure was
an artefact: a loader bug created an entity for every QID appearing in a Wikidata
ownership edge, so patent titles and branch post offices were stored as companies.
The fix (edge endpoints must already exist) plus a cleanup removed ~1.02M of them and
took the closure from 23.9M pairs to 154,448.

## Incidents

**235694 live incidents** (0 merged away as duplicates), 0 ratings.

| Issue | Source | Incidents |
| --- | --- | --- |
| consumer.product_safety | openfda | 68,202 |
| env.pollution | echo | 136,453 |
| hr.conflict_sanctions | opensanctions | 25,478 |
| consumer.product_safety | cpsc | 2,090 |
| consumer.fraud_deception | cpr | 830 |
| env.pollution | cpr | 886 |
| gov.bribery_corruption | cpr | 519 |
| gov.antitrust | cpr | 316 |
| consumer.product_safety | cpr | 295 |
| hr.conflict_sanctions | cpr | 215 |
| gov.tax_avoidance | cpr | 145 |
| env.deforestation_biodiversity | cpr | 128 |
| gov.securities_fraud | cpr | 78 |
| labor.worker_safety | cpr | 59 |

Political money: **1,133 rows across 560 companies, $97.9M** (FEC 2026 cycle).

**Every incident links to the record it came from.** `ce coverage` reports zero
incidents without an evidence row, which is a v1 acceptance criterion.

## Issue coverage: 11 of 21 leaf issues

Each covered issue reports `good` for about **39,330 ultimate parents**, far above
the 500 the v2 acceptance criteria ask for. The ~1,280 `thin` entities per issue are
ones whose membership in a US source's universe is only inferred.

| Issue | Coverage | Source |
| --- | --- | --- |
| env.pollution | **good** | EPA ECHO, CPR |
| consumer.product_safety | **good** | openFDA, CPSC, CPR |
| consumer.fraud_deception | **good** | CPR (criminal only) |
| gov.bribery_corruption | **good** | CPR |
| gov.antitrust | **good** | CPR |
| gov.securities_fraud | **good** | CPR |
| gov.tax_avoidance | **good** | CPR (criminal tax fraud) |
| env.deforestation_biodiversity | **good** | CPR (wildlife crime) |
| hr.conflict_sanctions | **good** | CPR, OpenSanctions |
| labor.worker_safety | **good** | CPR (workplace-safety crime) |
| politics.party_contributions | **good** | FEC |
| labor.wage_theft | none | WHD — running, rate-limited |
| labor.forced_child_labor | none | WHD — running, rate-limited |
| labor.union_busting | none | NLRB — adapter built, not yet run |
| env.climate | none | GHGRP — adapter built, not yet run |
| labor.discrimination | none | EEOC releases (M3) |
| consumer.privacy_data | none | FTC, HHS OCR (M3) |
| consumer.predatory_finance | none | CFPB (M3) |
| hr.supply_chain_abuse | none | Wikirate (M2 P1) |
| animals.welfare | none | Wikipedia (M3) |
| politics.lobbying | none | Senate LDA returns 503 |

An issue with no source reports `coverage: "none"` and `score: null`, never a clean
score. That holds for all ten uncovered issues.

### Path to the v2 bar

v2 asks for **16 of 21** issues at `good` for at least 500 ultimate parents. From 11:

- WHD finishing → **13** (wage theft, forced and child labor)
- NLRB running → **14** (union busting)
- GHGRP running → **15** (climate)
- One of Wikirate (supply chain) or the M3 agency releases (privacy, discrimination,
  predatory finance) → **16**

So the bar is reachable with work already built or specified; the binding constraint
is DOL's rate limit, not missing code.

## Resolution

| Match status | Parties |
| --- | --- |
| `auto` | **26,656** |
| `needs_review` | 45,607 |
| `unmatched` | 193,630 |

Only `auto` and `confirmed` matches count toward scores. The large unmatched figure
is expected: EPA and openFDA name hundreds of thousands of small local operators that
are genuinely not in a consumer ownership graph, and the spec's rule is that an
unmatched party is stored but not scored rather than guessed at.

**Open review queue: 46,687 items** — 45,607 party matches, 608 ownership cycles,
298 ownership conflicts, 140 identifier clashes, 34 dedupe pairs. The party-match
queue is the one that needs volume review (spec v2 §E.1 targets 300/hour).

## Source freshness

Fresh: `cpr`, `echo`, `openfda`, `cpsc`, `opensanctions`, `wikidata`, `sec`,
`off`, `fec`.

Not yet run: `osha` (running now), `whd` (resumable walk at offset 178,000),
`ghgrp`.

Disabled: `gleif`, `lda` (503), `nhtsa` (bulk file retired), `bcorp`.

Phase 2: `wikipedia`, `agency_pr`, `nlrb`, `wikirate`, `violation_tracker`.

## What this report cannot tell you yet

The golden sets are drafted but unreviewed, so `ce eval` fails by design and the
accuracy bars (≥95% exact ownership chains, ≥98% automatic party-match precision) are
**unmeasured**. Coverage breadth is not the same as accuracy, and until those labels
are reviewed these numbers describe how much data is present, not how much of it is
right.
