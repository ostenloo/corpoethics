# Corpoethics — v1 Status & Handoff for v2 Planning

**Date:** 2026-12-07  
**Repo:** `github.com/ostenloo/corpoethics` (branch `main`)  
**Host:** `fedora` (`100.71.95.25` on Tailscale; Postgres 16 running in Docker on `:5433`, API target `:8088`)  
**Reference docs:** `docs/spec-v1.md`, `docs/source-notes.md`, `api/openapi.yaml`, `README.md`

This document summarizes what is built, what can be completed cleanly in v1 without waiting on gated credentials or full golden-set sign-off, what remains blocked or deferred, and what hooks already exist in the codebase to inform **v2 planning** (Phase 2 backend + LLM extraction + frontend/report).

---

## 1. Executive Summary

The v1 backend codebase is **implemented, tested, and verified on `fedora`**:
- All Go packages pass unit + Postgres integration tests (`go test -count=1 ./...`).
- The 30-item report latency benchmark (`TestReportMeetsItsLatencyBudget`) runs in **7.4 ms median / 8.9 ms worst** against local Postgres on `fedora` (budget: `< 500 ms` p95).
- Real keyless data is loaded in Postgres on `fedora` (**1.30M entities**, **23.86M ownership closure pairs**, **208k+ incidents** across `cpr`, `openfda`, `echo`, partial `sec`, and `wikidata`), and all three Docker services (`db`, `api` on `:8088`, `worker` with 12 River schedules) are up and healthy.
- What keeps v1 from checking 100% of `docs/spec-v1.md` §8.3 is **external/human gates**, not core backend engineering:
  1. API keys for gated sources (`DOL_API_KEY` for OSHA/WHD, `FEC_API_KEY` for OpenFEC, `SEC_USER_AGENT` contact email for the full 12k-registrant SEC walk).
  2. Human review of the drafted golden sets (`testdata/golden/ownership_chains.json` and `testdata/golden/party_matches.json`) before `ce eval` passes.
  3. Tunnel exposure (Cloudflare Tunnel / Tailscale Funnel) and nightly off-machine backups.

---

## 2. What Is Built & Verified Today

### Binaries & Core Architecture
- **`cmd/api`** — `chi` HTTP server with `/v1` JSON REST API, OpenAPI 3.1 contract (`api/openapi.yaml` enforced by `TestOpenAPIMatchesTheRouter`), RFC 7807 `application/problem+json` errors, cursor pagination, `ETag`/304, per-IP token-bucket rate limiting, `/healthz`, `/readyz`, and Prometheus `/metrics`. Guaranteed LLM-free via `cmd/api/no_llm_test.go`.
- **`cmd/worker`** — Postgres-backed `riverqueue/river` worker with periodic cron schedules per enabled source, nightly ownership graph rebuild (`02:00`), nightly rescore (`02:30`), hourly staleness checks (`:15`), and a reserved `llm` queue (`LLM_MAX_CONCURRENCY`, disabled in v1).
- **`cmd/ce`** — Operational CLI: `migrate`, `seed`, `sources`, `bootstrap`, `ingest`, `backfill`, `graph`, `resolve`, `dedupe`, `rescore`, `coverage`, `review`, `eval`, `export`, and `llm` (`pause|resume|status|estimate`).

### Database & Pipeline Stages
- **Migrations (`migrations/0001`–`0008`):** Postgres 16 with `pg_trgm`, `unaccent`, `citext`. Full provenance (`sources`, `source_runs` with `skipped` count, `raw_files`), entity/identifier/alias tables, time-bounded `ownership_edges`, `ownership_consensus` materialized view, atomic `ownership_closure` table, `incidents` / `incident_issues` / `incident_evidence` / `incident_parties`, `political_flows`, `ratings`, `entity_issue_scores`, `review_queue`, `unresolved_inputs`, `profiles` / `profile_items`, `settings`, and `llm_calls`.
- **Ownership graph (`internal/graph`):** Authority order (`sec > gleif > wikidata > off`), conflict flagging to `review_queue`, minority-stake separation (`stake <= 50%`), asset-manager (`kind = 'fund'`) exclusion from closure, cycle detection/breaking, and atomic recursive CTE closure (max depth 12).
- **Entity resolution (`internal/resolve`):** Tiered resolver (reused human decisions → deterministic identifiers → exact normalized alias with country/NAICS disambiguation → `pg_trgm` fuzzy matching → `review_queue`), plus franchisee detection (`dba` → `franchisee` role weighted at `0.25`).
- **Deduplication (`internal/dedupe`):** Cross-source merge for same entity/parent + top-level issue + `announced_on` within 60 days + penalty within 5% (other candidates go to `review_queue`).
- **Scoring (`internal/score`, `config/scoring.yaml` v`2026.12.1`):**
  - Deterministic rubric (severity 1–5 → 1/3/9/27/81 pts) × status multiplier × 5-year recency half-life.
  - Chain roll-up with `0.25` discount for franchisees and pre-acquisition incidents.
  - Size normalization (`max(1, sqrt(revenue_$B))`, fallback `employees / 10,000`, `size_unknown` flag) and industry-percentile 0–100 display scores.
  - **Active-source coverage gate:** Coverage checks whether at least one covering source has actually completed a successful run (`last_success_at IS NOT NULL`). Un-run or uncovered issues always return `coverage: "none"` and `score: null` (never 100).
  - Batched score persistence (`pgx.Batch`), rescoring ~1k entities in ~450 ms on `fedora`.
  - Personalized weighted score, dealbreaker flagging (`severity >= 4` & `adjudicated|admitted|settled`), factual/directional political flows, and up to 3 category alternatives with machine-generated reasons.

### HTTP API Surface Ready for a Frontend (`api/openapi.yaml`)
All endpoints specified in `docs/spec-v1.md` §7 are implemented and integration-tested:
- **Catalog/Search:** `GET /v1/issues`, `GET /v1/categories`, `GET /v1/search?q=&kind=`, `GET /v1/products/gtin/{gtin}`
- **Entities:** `GET /v1/entities/{id}`, `/lineage`, `/subsidiaries`, `/incidents`, `/scores`, `/political`, `/alternatives`
- **Profiles & Report:** `POST /v1/profiles`, `PATCH /v1/profiles/{id}`, `GET /v1/profiles/{id}/report`, `DELETE /v1/profiles/{id}`
- **Meta & Admin:** `GET /v1/meta/sources`, `GET /v1/meta/coverage`, `GET/POST /v1/admin/review`, `POST /v1/admin/sources/{name}/run`

---

## 3. Data Source & Issue Coverage Matrix

### Source Status (as of 2026-12-07 on `fedora`)

| Source | Role | Adapter Built? | Live Status | Records / Notes |
| --- | --- | --- | --- | --- |
| `cpr` | Incidents (criminal) | Yes | **Ingested (`ok`)** | Full CSV (5,312 rows; ~78% mapped to issues, ~22% deliberately skipped) |
| `openfda` | Incidents (recalls) | Yes | **Ingested (`ok`)** | **68,203** food/drug/device recalls loaded (1m0s; note 25k `skip` ceiling on initial backfill) |
| `echo` | Incidents (EPA) | Yes | **Ingested (`ok`)** | **136,453** federal enforcement cases loaded (43s, 0 rejected) |
| `wikidata` | Ownership graph | Yes | **Ingested (`ok`)** | **1,734,459** records loaded in 7m32s (0 rejected) after fixing Cartesian product with `GROUP BY` + 100k page size. Note: `P127` / `P176` edge queries currently pull non-business Wikidata items (e.g. post offices, weather stations, museum artifacts) — worth scoping `?child` in v2 |
| `sec` | Ownership (EX-21) | Yes | **Partial (`ok`)** | 60-registrant smoke run (1,086 companies, 1,026 edges); parser improved for Workiva/Toppan tables; full ~12k run takes ~1 hr and needs `SEC_USER_AGENT` email |
| `off` | Grocery brands/GTINs | Yes | **Ready to run** | Keyless; multi-GB `.csv.gz` download + 2 streaming passes (~10–20 min on `fedora`) |
| `osha` | Worker safety | Yes | **Blocked on key** | Needs free `DOL_API_KEY` + live dataset-name confirmation (DOL retired open CSVs) |
| `whd` | Wage theft, child labor | Yes | **Blocked on key** | Same DOL Open Data Portal key (`DOL_API_KEY`) |
| `fec` | Corporate PAC flows | Yes | **Blocked on key** | Needs free `FEC_API_KEY` (`api.data.gov`) |
| `gleif` | Ownership (LEI L2) | No (cut in v1) | Disabled | Endpoint reachable (CC0); deferred per spec §8.4 |
| `cpsc` | Product recalls | No (cut in v1) | Disabled | Endpoint reachable; `openfda` covers product safety in v1 |
| `nhtsa` | Auto recalls | No (cut in v1) | Disabled | Bulk flat file retired (404); per-vehicle API works but needs make/model/year walk |
| `lda` | Senate lobbying | No (cut in v1) | Disabled | Endpoint returning `503` on probe; `politics.lobbying` has no working source |
| `bcorp` | Positive ratings | No (cut in v1) | Disabled | Requires `data.world` account |
| `nlrb`, `opensanctions`, `wikirate`, `wikipedia`, `agency_pr`, `violation_tracker` | Phase 2 | No | Phase 2 (`enabled: false`) | Pre-registered in `seed/sources.yaml`; Violation Tracker is licensed-only (do not scrape) |

### Issue Coverage Reality Check (21 Leaf Issues)

- **Covered right now (keyless v1 sources live):**
  - `env.pollution` (`echo`, `cpr`)
  - `consumer.product_safety` (`openfda`, plus `cpr` FDCA/Food criminal cases)
  - `consumer.fraud_deception` (`cpr` — criminal fraud only; civil FTC/CFPB waits for Phase 2)
  - `gov.bribery_corruption`, `gov.antitrust`, `gov.securities_fraud` (`cpr` — criminal cases only)
  - `hr.conflict_sanctions` (`cpr` — sanctions/export criminal cases)
- **Covered as soon as free keys are added (`DOL_API_KEY`, `FEC_API_KEY`):**
  - `labor.worker_safety` (`osha`)
  - `labor.wage_theft`, `labor.forced_child_labor` (`whd`)
  - `politics.party_contributions` (`fec`)
- **Zero structured v1 coverage (`coverage: "none"` until Phase 2 / LLM extraction or new adapters):**
  - `labor.discrimination`, `labor.union_busting` (Phase 2: NLRB, EEOC/DOJ press releases, Wikipedia)
  - `env.climate`, `env.deforestation_biodiversity` (Phase 2: Wikirate, Wikipedia; CPR has 128 wildlife criminal cases only)
  - `consumer.privacy_data`, `consumer.predatory_finance` (Phase 2: FTC, CFPB, Wikipedia)
  - `gov.tax_avoidance` (Phase 2: Wikipedia; CPR has 145 criminal tax-fraud cases only)
  - `hr.supply_chain_abuse` (Phase 2: Wikirate, OpenSanctions, Wikipedia)
  - `animals.welfare` (Phase 2: Wikipedia)
  - `politics.lobbying` (Senate LDA endpoint returning 503)

---

## 4. What Can Be Completed in v1 Without Waiting on Keys or Review

These items can be finished immediately and autonomously on `fedora`:

1. **Finish keyless data bootstrap:**
   - Run `off` (Open Food Facts) for grocery brands, categories, and GTIN barcodes (~10–20 min on `fedora`).
   - Re-ingest `wikidata` once after the `P1716` edge-direction fix (clearing old `P1716` edges) and rebuild `ce graph`.
   - Run full `ce resolve` (237k unmatched parties; ~11 ms/party single-threaded, or parallelize across workers), followed by `ce dedupe` → `ce rescore` → `ce coverage`.
2. **Containerized services on `fedora` (already running & healthy):**
   - `corpoethics-db-1`, `corpoethics-api-1` (`100.71.95.25:8088`), and `corpoethics-worker-1` (12 periodic River schedules) are up and verified (`/healthz`, `/readyz`, `/v1/meta/sources`, `/v1/search`, `/v1/entities/{id}/lineage`).
   - Reconcile raw-file volume sharing between host `ce` (`./data/raw`) and Docker `worker` (`rawdata:/data/raw`) if both will run ingests.
3. **Optional quick follow-ups in v1 (if desired before v2):**
   - Full `sec` walk (~12k registrants, ~1 hr) once a contact email is added to `SEC_USER_AGENT` in `fedora:~/corpoethics/.env`.
   - Resolve/triage initial `review_queue` items via `ce review`.
   - Check performance of `ce resolve` on 200k+ parties once the full Wikidata alias table is loaded (spec §5.3 mentions trigram pre-filtering for high-volume sources).

---

## 5. What Is Blocked / Deferred (Inputs Needed From Austin or v2)

1. **Golden-set verification (`docs/spec-v1.md` §8.1):**
   - `testdata/golden/ownership_chains.json` (61 labels, 16 recent ownership changes) and `testdata/golden/party_matches.json` (316 labels) are drafted with source links, all `"reviewed": false`.
   - `ce eval` enforces the deploy bars (≥95% exact chains, 100% conflicts flagged, ≥98% auto party-match precision) only over `"reviewed": true` entries.
2. **Gated credentials:**
   - `DOL_API_KEY` → unlocks `osha` and `whd` (also needs 1 live probe to confirm v4 dataset identifiers).
   - `FEC_API_KEY` → unlocks `fec`.
   - `SEC_USER_AGENT` → polite contact email for full SEC EDGAR runs.
   - Violation Tracker license (requested 2026-12-07; licensed-only).
3. **Production hosting wrap-up:**
   - Cloudflare Tunnel or Tailscale Funnel in front of `fedora:8088`.
   - Nightly off-machine backup cron for `pg_dump` and `data/raw`.

---

## 6. Hooks Already Built in v1 for v2

The v2 planning agent can build directly on these existing foundations without schema rewrites:

- **LLM extraction schema & cache:** `incidents.extraction` (`structured|llm`), `incidents.llm_call_id`, and `llm_calls(task, model, prompt_version, input_sha256, output, ok, tokens_in, tokens_out)` with a uniqueness cache constraint so identical inputs are never re-billed.
- **GPU sharing & batch controls:** `internal/config.LLMConfig` (`LLM_ENABLED`, `LLM_BASE_URL`, `LLM_MODEL`, `LLM_API_KEY`, `LLM_MAX_CONCURRENCY`, `LLM_WINDOW` default `01:00-07:00 America/Chicago`, `LLM_MAX_TOKENS_PER_DAY`), `jobs.QueueLLM` in `cmd/worker`, `ce llm pause|resume|status|estimate` wired to `settings.llm_paused`, and `cmd/api/no_llm_test.go` preventing the API from ever importing `internal/llm`.
- **Local LLM infra already on `fedora`:** `vllm-control` is already running on `fedora`, making local open-weight extraction in the overnight GPU window directly viable alongside hosted OpenAI-compatible endpoints.
- **Unparsed EX-21 fallback queue:** Exhibits the rule parser cannot read are already logged to `docs/ex21-unparsed.csv` for Phase 2 LLM parsing.
- **Unresolved user inputs:** `unresolved_inputs` table is already migrated for `ce review aliases` and Phase 2 nightly alias mapping.
- **Phase 2 sources pre-registered:** `nlrb`, `opensanctions`, `wikirate`, `wikipedia`, `agency_pr`, and `violation_tracker` already exist in `seed/sources.yaml` (`phase: 2`, `enabled: false`).
- **Frontend-ready API contract:** `api/openapi.yaml` (OpenAPI 3.1) is complete and verified against the live router, with single-call report assembly (`GET /v1/profiles/{id}/report`).

---

## 7. Real-World Quirks & Recommended Scope for v2 Planning

### Engineering Lessons Learned From Live v1 Runs
- **Wikidata / QLever:** QLever meters 30s query time / 60s per IP and rejects SPARQL `AS` aliases that shadow `WHERE` variables. Always aggregate multi-valued properties with `GROUP BY` + truthy `wdt:` predicates (avoiding Cartesian products) and use large pages (100k). Also discovered during live smoke testing:
  - Unfiltered `P127` / `P176` edge queries pull non-business items (post offices, weather stations, museum artifacts) as `kind = 'company'`, inflating `entities` to 1.30M and `ownership_closure` to 23.86M rows; v2 should restrict edge queries to business/brand/product items or disallow creating non-business entities from edges.
  - `P1716` ("brand") points from item → brand/owner (`Inverse: false`), not inverse (fixed in `wikidata.go`; existing `P1716` edges in the DB need a clean re-ingest).
  - Unpruned recursive `UNION ALL` closure blows up exponentially on Wikidata diamond DAGs; replaced with level-by-level BFS (`ON CONFLICT DO NOTHING`) in `ownership.sql` / `ownership.go`.
  - Large entity graphs (1.3M entities) make `AllScorableEntities` very large for `ce rescore` and single-threaded `ce resolve` (~11 ms/party × 237k parties ≈ 40 min); scoping Wikidata entities + parallelizing `ce resolve` will make full pipeline runs take minutes.
- **Agency export hygiene:** Bulk CSVs (EPA ECHO) contain embedded `\x00` NUL bytes and mojibake that Postgres UTF-8 rejects; `sources.CleanUTF8` now guards CSV reads and `Loader`.
- **EDGAR quirks:** Manual `Accept-Encoding: gzip` breaks Go's transparent decompression (fixed + regression tested); Workiva/Toppan EX-21 HTML uses spacer columns (`\u200b`) and multi-row headers; truly prose-based EX-21s still need the Phase 2 LLM fallback.
- **openFDA pagination:** `skip` caps at 25,000; cold backfills for endpoints >25k rows (e.g., `device` and `food`) need date-windowed chunking in v2 if full multi-decade history is desired (weekly incremental refreshes never hit the ceiling).
- **DOL & Senate LDA:** DOL retired open enforcement CSVs behind `apiprod.dol.gov/v4` (`X-API-KEY`), and `lda.senate.gov/api/v1/filings/` returned 503.

### Suggested v2 Workstreams to Spec Out
1. **Phase 2 LLM Extraction Pipeline (`internal/llm`, `internal/extract`):**
   - OpenAI-compatible client (supporting local vLLM on `fedora` or hosted frontier model), nightly window snooze, token budget enforcement, and `llm_calls` caching.
   - Wikipedia "Controversies"/"Criticism"/"Lawsuits" + DOJ/FTC/SEC/CFPB press release ingesters with verbatim `evidence_quote` verification, dual-pass extraction for `severity >= 4`, and the 50+30 extraction golden set (`spec §8.1`).
   - LLM fallbacks for `docs/ex21-unparsed.csv`, party resolution tie-breaks (between tiers 3 and 4), cross-source dedupe, and `unresolved_inputs` mapping.
2. **Additional Structured Sources:**
   - High-value Phase 2 sources: **NLRB** (fills `labor.union_busting`), **OpenSanctions** (fills `hr.conflict_sanctions`), **Wikirate** (fills supply-chain/climate ratings), and **Violation Tracker** if Good Jobs First grants the license.
   - Revisit cut v1 sources if coverage gaps matter: **GLEIF** (second-highest ownership authority for non-US/private companies), **CPSC**, **B Corp**, date-chunked **openFDA** backfill, **NHTSA** vehicle walk, and re-probing **Senate LDA**.
3. **Frontend (Quiz UI + Entity Explorer + Report UI):**
   - Stack & hosting choice (e.g., static/SSR web app behind the same tunnel calling `/v1/*`).
   - Quiz flow: issue weighting (`GET /v1/issues`), category picker (`GET /v1/categories`), confirmed product/brand typeahead (`GET /v1/search`), optional barcode lookup (`GET /v1/products/gtin/{gtin}`), and decision on **usage frequency vs. rough spend** weighting (`spec §8.5`).
   - Report view & optional narrative layer: displaying `"not enough data"` for `coverage: "none"`, ownership lineage visualization, dealbreaker callouts, cited evidence quotes, factual political charts, and top-3 alternatives.
   - Decide whether to keep anonymous capability-link UUID profiles or add user accounts/saved history in v2.
4. **Data Quality & Production Operations:**
   - Streamlined workflow (web UI or improved `ce review`) for reviewing golden sets, ambiguous party matches, and ownership conflicts.
   - Performance tuning for high-volume party resolution (`ce resolve`) once 200k+ incidents and 300k+ Wikidata entities are both in Postgres.
   - Automated tunnel, monitoring/alerting on `/v1/meta/sources` staleness, and off-machine backups.
