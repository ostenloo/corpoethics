# Corpoethics — Backend Spec (v1)

Dec 7, 2026 · @Austin

## Overview

Corpoethics v1 is a Go + Postgres backend. It maps any consumer product or brand to its full ownership chain, attaches sourced ethics incidents to every company in that chain, and returns a personalized score from a user's chosen issue weights. This spec covers backend and infra only. The quiz UI and the written report come later and consume the API in section 7.

**Priorities, in order (they break ties):**

1. **Accuracy.** Every incident links to the agency record it came from. Every ownership edge records where it came from. Nothing is shown without provenance. When in doubt, drop it or send it to review.
2. **Comprehensiveness.** The goal is coverage of the consumer-facing companies a US shopper actually touches (groceries, retail, tech, telecom, banking, apparel, autos, media), across many issue categories, not just environment and labor.
3. **Freshness.** Every source has a scheduled refresh, and staleness is measured and exposed through the API.

**Decisions already made:**

- Geography is US-first. The ownership graph is global; incident data in v1 is US federal enforcement only.
- Non-commercial and free. Sources with share-alike terms (ODbL, CC BY-SA) are acceptable, but each source's license is stored and attribution is exposed.
- Political activity is shown factually: amounts by recipient party or cause. The user decides which direction, if any, they object to. The system never scores politics as good or bad on its own.
- **No LLM in v1.** Every incident comes from a structured dataset. Issues that no structured source covers (privacy, antitrust, supply-chain labor, animal welfare, tax, non-US) return `coverage: "none"` in v1. Phase 2 adds batch-only LLM extraction from Wikipedia and agency press releases (sections 5.4 and 5.8); the API never calls an LLM, in any phase.
- **Hosting:** a home server. Public traffic reaches the API only through a tunnel (Cloudflare Tunnel or Tailscale Funnel); Postgres is never exposed. Nightly `pg_dump` plus `data/raw` are backed up off the machine.

**Weekend scope (v1):** ownership graph (Wikidata, SEC, GLEIF, Open Food Facts), structured incident sources (OSHA, WHD, EPA, recalls, Corporate Prosecution Registry, FEC, LDA, B Corp), rule-based entity resolution with a human review queue, scoring, profile/report data API, and alternatives. **Phase 2:** LLM extraction, NLRB, OpenSanctions, Wikirate, licensed Violation Tracker data, user accounts, the report narrative, and the frontend.

**Non-goals for v1:** auth, payments, a mobile app, barcode scanning UI, global regulatory sources, and real-time news.

## Architecture and stack

The system is one Go module with two long-running binaries (API and worker) and one CLI, all sharing a self-hosted Postgres that also serves as the job queue. There is no Redis, no separate search engine, and no message broker.

| Concern | Choice | Notes |
| --- | --- | --- |
| Language | Go 1.23+ | One module, `github.com/ostenloo/corpoethics` (rename as needed) |
| HTTP | `chi` router, `net/http` | JSON only; OpenAPI 3.1 spec in `api/openapi.yaml`, generated from handlers or written by hand and kept in sync |
| DB access | `pgx/v5` + `sqlc` | SQL lives in `internal/db/queries/*.sql`; no ORM |
| Migrations | `goose` | `migrations/NNNN_name.sql`, run on API startup behind a flag |
| Jobs | `riverqueue/river` | Postgres-backed queue; periodic jobs for each source's refresh |
| Database | Postgres 16 | Extensions: `pg_trgm`, `unaccent`, `citext`; `pgvector` optional (later) |
| LLM | None in v1. Phase 2: OpenAI-compatible HTTP client | `LLM_BASE_URL`, `LLM_MODEL`, `LLM_API_KEY`; JSON-schema output required; called only by worker batch jobs (5.8) |
| Raw storage | Local disk, content-addressed | `data/raw/<source>/<run_id>/<sha256>.<ext>`; every parsed row links back to its raw file |
| Logging and metrics | `log/slog` JSON, Prometheus `/metrics` | `/healthz`, `/readyz` |
| Deploy | `docker compose` | services: `db`, `api`, `worker`; volumes for `pgdata` and `data/raw` |

**Repo layout:**

```
cmd/api/            HTTP server
cmd/worker/         River workers + periodic schedules
cmd/ce/             CLI: backfill, resolve, rescore, review, export
internal/config/    env parsing
internal/db/        sqlc output + queries/
internal/sources/   one package per source (wikidata, off, osha, whd, echo, doj, ...), each implementing Source
internal/resolve/   entity resolution (deterministic IDs, exact alias, fuzzy, review queue)
internal/extract/   (phase 2) LLM incident extraction + quote verification
internal/graph/     ownership closure + lineage queries
internal/score/     scoring engine
internal/llm/       (phase 2) client, prompt templates, response schemas, cache
internal/api/       handlers, DTOs, pagination, errors
migrations/
api/openapi.yaml
testdata/golden/    hand-verified fixtures (section 8)
```

**Source interface** (every ingester implements it):

```go
type Source interface {
    Name() string                  // "osha", "wikidata", ...
    License() License              // SPDX-ish id, attribution text, URL
    Fetch(ctx, since time.Time) (RawBatch, error)   // downloads, writes raw files
    Parse(ctx, RawBatch) iter.Seq2[Record, error]   // streams typed records
    Load(ctx, tx pgx.Tx, Record) error              // idempotent upsert keyed on (source, source_record_id)
    Schedule() string              // cron expr for refresh
}
```

Ingest is always fetch → store raw → parse → upsert → enqueue resolution. Re-running a source over the same raw batch must give the same database state (idempotent).

## Data sources

Ownership comes from four free sources that check each other: Wikidata for breadth, SEC Exhibit 21 and GLEIF for authority, and Open Food Facts for grocery brands. In v1, incidents come only from structured US enforcement datasets. Text sources (Wikipedia, agency press releases) need LLM extraction and wait for phase 2. The agent must confirm each endpoint and its terms before building its adapter. Endpoints change, and anything unconfirmed goes in `docs/source-notes.md`.

### Ownership and identity

| Source | What it gives | Access | License | Refresh | Phase |
| --- | --- | --- | --- | --- | --- |
| Wikidata | Companies, brands, products; parent/owner edges with start/end dates and stake; identifiers (CIK, LEI, ticker, OpenCorporates); industry, revenue, employees, HQ country, website | SPARQL via QLever (no 60 s timeout), WDQS as fallback; chunk queries by class and QID range | CC0 | Weekly | v1 |
| SEC EDGAR | CIK ↔ ticker ↔ name map; **Exhibit 21 subsidiary lists** from each public parent's latest 10-K | `company_tickers.json`, submissions API, full-text filing fetch; a `User-Agent` header with contact email is required; ≤ 10 req/s | Public domain | Quarterly (after 10-K season) + on new 10-K | v1 |
| GLEIF | LEI records; Level 2 “direct parent” and “ultimate parent” relationships | Golden-copy bulk files (daily) | CC0 | Weekly | v1 |
| Open Food Facts | Product barcode → brand → brand owner for groceries and household goods | Parquet/CSV dump (Hugging Face mirror or static export) | ODbL (share-alike on the derived DB) | Monthly | v1 |

### Incidents (what companies did)

| Source | Issues covered | Access | License | Refresh | Phase |
| --- | --- | --- | --- | --- | --- |
| OSHA inspections + violations (DOL) | Worker safety | DOL enforcement data API / bulk CSV | Public domain | Weekly | v1 |
| Wage and Hour Division compliance actions (DOL) | Wage theft, child labor | Same DOL catalog | Public domain | Weekly | v1 |
| EPA ECHO / ICIS federal enforcement cases | Pollution, environmental violations | ECHO case downloads + REST services | Public domain | Weekly | v1 |
| openFDA enforcement, CPSC recalls, NHTSA recalls | Product safety | Public JSON APIs | Public domain | Weekly | v1 |
| [Corporate Prosecution Registry](https://ai-analytics.org/writing/corporate-prosecution-registry/) (Duke Law / UVA, Brandon Garrett) | Federal corporate criminal resolutions since 1990: guilty pleas, deferred and non-prosecution agreements; fraud, bribery (FCPA), environmental crime, antitrust, sanctions | Free bulk download (spreadsheet); confirm the current URL and terms | Public records; credit the Registry | Monthly check | v1 |
| FEC (corporate PAC receipts and disbursements) | Political spending, by party | api.open.fec.gov (free key) | Public domain | Monthly | v1 |
| Senate LDA lobbying disclosures | Lobbying spend, by issue code | lda.senate.gov API | Public domain | Quarterly | v1 |
| B Lab B Corp impact data | Positive signal; B Impact score | data.world export | B Lab terms (attribution) | Monthly | v1 |
| NLRB cases | Union busting / unfair labor practices (marked as allegations until resolved) | NLRB case search export | Public domain | Weekly | Phase 2 |
| OpenSanctions | Sanctions, debarment | Bulk data | CC BY-NC 4.0 (fine while non-commercial) | Weekly | Phase 2 |
| Wikirate (selected metrics) | Supply-chain and human-rights benchmark scores as **ratings**, not incidents | REST API / CSV | CC BY 4.0 | Monthly | Phase 2 |
| Violation Tracker (Good Jobs First) | 400+ agencies, already matched to parents | **Licensed only. Do not scrape.** License request sent Dec 7, 2026 | Licensed | — | When licensed |
| DOJ, FTC, SEC, CFPB press releases | Privacy, deceptive practices, consumer finance, securities fraud, civil settlements | Press-release API / listing pages → LLM extraction | Public domain | Daily | Phase 2 (LLM) |
| Wikipedia company articles | Every issue, including non-US: “Controversies”, “Criticism”, “Lawsuits” sections | MediaWiki API → LLM extraction | CC BY-SA 4.0 | Weekly revision check | Phase 2 (LLM) |

Each source registers its license, attribution string, and source URL in the `sources` table. The API returns attribution for every record it serves.

## Data model

Everything is an **entity** (company, brand, or product) connected by time-bounded, sourced **ownership edges**. **Incidents** attach to entities through **parties**, and each party match records how it was matched. Scores are derived and can be rebuilt at any time. The tables below are the minimum; the agent may add columns but must not drop provenance fields.

```sql
-- provenance ---------------------------------------------------------
CREATE TABLE sources (
  id            smallserial PRIMARY KEY,
  name          text UNIQUE NOT NULL,          -- 'wikidata', 'osha', ...
  license_id    text NOT NULL,                 -- 'CC0-1.0', 'ODbL-1.0', 'CC-BY-SA-4.0', 'public-domain'
  attribution   text NOT NULL,
  homepage_url  text NOT NULL,
  schedule_cron text NOT NULL,
  max_staleness interval NOT NULL,             -- alert if last_success older than this
  last_success_at timestamptz
);
CREATE TABLE source_runs (
  id bigserial PRIMARY KEY, source_id smallint REFERENCES sources,
  started_at timestamptz NOT NULL, finished_at timestamptz,
  status text NOT NULL CHECK (status IN ('running','ok','partial','failed')),
  fetched int, loaded int, rejected int, error text
);
CREATE TABLE raw_files (
  id bigserial PRIMARY KEY, run_id bigint REFERENCES source_runs,
  url text, sha256 bytea NOT NULL, path text NOT NULL, fetched_at timestamptz NOT NULL
);

-- entities -----------------------------------------------------------
CREATE TYPE entity_kind AS ENUM ('company','brand','product','fund','government','person');
CREATE TABLE entities (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  kind entity_kind NOT NULL,
  name text NOT NULL,
  wikidata_qid text UNIQUE,
  country char(2), website text, description text,
  revenue_usd numeric, revenue_year int, employees int, employees_year int,
  is_public bool, dissolved_on date,
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE entity_identifiers (           -- deterministic join keys
  entity_id uuid REFERENCES entities ON DELETE CASCADE,
  scheme text NOT NULL,                      -- wikidata|cik|lei|ticker|opencorporates|fec_committee|lda_client|off_owner|gs1_prefix
  value  text NOT NULL,
  source_id smallint REFERENCES sources,
  PRIMARY KEY (scheme, value)
);
CREATE TABLE entity_aliases (
  entity_id uuid REFERENCES entities ON DELETE CASCADE,
  alias text NOT NULL,
  norm  text NOT NULL,                       -- normalize(): lower, unaccent, strip punctuation + legal suffixes (inc, llc, corp, co, ltd, plc, sa, ag, gmbh, lp)
  alias_type text NOT NULL,                  -- label|alias|official|former|dba|ex21|gleif_legal
  source_id smallint REFERENCES sources
);
CREATE INDEX ON entity_aliases USING gin (norm gin_trgm_ops);

-- ownership ----------------------------------------------------------
CREATE TABLE ownership_edges (
  id bigserial PRIMARY KEY,
  child_id  uuid NOT NULL REFERENCES entities,
  parent_id uuid NOT NULL REFERENCES entities,
  relation  text NOT NULL CHECK (relation IN ('subsidiary','brand_of','product_of','stake')),
  stake_pct numeric CHECK (stake_pct BETWEEN 0 AND 100),
  valid_from date, valid_to date,            -- NULL valid_to = current
  source_id smallint NOT NULL REFERENCES sources,
  source_record_id text NOT NULL,
  raw_file_id bigint REFERENCES raw_files,
  UNIQUE (child_id, parent_id, relation, source_id, valid_from)
);
-- one row per (child,parent): which sources agree, chosen dates, conflict flag
CREATE MATERIALIZED VIEW ownership_consensus AS ...;   -- rules in section 5
CREATE TABLE ownership_closure (            -- current controlling chain only
  ancestor_id uuid, descendant_id uuid, depth smallint,
  path uuid[] NOT NULL, effective_stake numeric,
  PRIMARY KEY (ancestor_id, descendant_id)
);
CREATE TABLE product_codes (gtin text PRIMARY KEY, entity_id uuid REFERENCES entities, name text, source_id smallint);
CREATE TABLE categories (code text PRIMARY KEY, name text, parent_code text);   -- e.g. 'grocery.chocolate', 'tech.smartphones', 'finance.checking'
CREATE TABLE entity_categories (entity_id uuid, category_code text, source_id smallint, PRIMARY KEY (entity_id, category_code));

-- issues + incidents -------------------------------------------------
CREATE TABLE issues (
  code text PRIMARY KEY, name text NOT NULL, parent_code text REFERENCES issues,
  description text NOT NULL,
  polarity text NOT NULL CHECK (polarity IN ('harm','benefit','directional'))   -- politics = directional
);
CREATE TYPE incident_status AS ENUM ('allegation','charged','settled','adjudicated','admitted','dismissed','overturned');
CREATE TABLE incidents (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  title text NOT NULL, summary text NOT NULL,           -- summary in our own words, <= 60 words
  status incident_status NOT NULL,
  severity smallint NOT NULL CHECK (severity BETWEEN 1 AND 5),
  severity_basis text NOT NULL,                          -- which rubric rule set it (section 6)
  occurred_from date, occurred_to date, announced_on date NOT NULL,
  penalty_usd numeric, affected_count int,
  agency text, jurisdiction text, country char(2),
  extraction text NOT NULL CHECK (extraction IN ('structured','llm')),
  llm_call_id bigint, confidence real NOT NULL,
  dedupe_key text NOT NULL,                              -- see section 5
  merged_into uuid REFERENCES incidents,
  source_id smallint NOT NULL REFERENCES sources, source_record_id text NOT NULL,
  UNIQUE (source_id, source_record_id)
);
CREATE TABLE incident_issues (incident_id uuid REFERENCES incidents, issue_code text REFERENCES issues, PRIMARY KEY (incident_id, issue_code));
CREATE TABLE incident_evidence (               -- >= 1 row required; quote must be verified
  id bigserial PRIMARY KEY, incident_id uuid REFERENCES incidents,
  url text NOT NULL, publisher text, published_on date, archived_url text,
  quote text NOT NULL, quote_verified bool NOT NULL, raw_file_id bigint REFERENCES raw_files
);
CREATE TABLE incident_parties (
  incident_id uuid REFERENCES incidents, raw_name text NOT NULL,
  role text NOT NULL,                        -- respondent|defendant|facility|co_defendant|subsidiary_named
  entity_id uuid REFERENCES entities,
  match_method text,                         -- identifier|exact_alias|fuzzy|llm|human
  match_score real,
  match_status text NOT NULL CHECK (match_status IN ('auto','needs_review','confirmed','rejected','unmatched')),
  PRIMARY KEY (incident_id, raw_name)
);

-- non-incident signals -----------------------------------------------
CREATE TABLE political_flows (entity_id uuid, cycle int, channel text,   -- pac_contrib|lobbying
  recipient_party text, issue_code text, amount_usd numeric NOT NULL, source_id smallint, source_record_id text);
CREATE TABLE ratings (entity_id uuid, source_id smallint, metric text, value numeric,
  scale_min numeric, scale_max numeric, higher_is_better bool, year int, url text);   -- Wikirate, B Corp

-- derived ------------------------------------------------------------
CREATE TABLE entity_issue_scores (
  entity_id uuid, issue_code text,
  own_score numeric, rolled_score numeric,   -- own = incidents on this entity; rolled = + descendants (section 6)
  incident_count int, evidence_count int, coverage text,   -- 'good'|'thin'|'none'
  computed_at timestamptz, PRIMARY KEY (entity_id, issue_code)
);

-- review, LLM cache, users -------------------------------------------
CREATE TABLE review_queue (id bigserial PRIMARY KEY, kind text, subject jsonb, candidates jsonb,
  status text DEFAULT 'open', decision jsonb, decided_at timestamptz);
CREATE TABLE llm_calls (id bigserial PRIMARY KEY, task text, model text, prompt_version text,
  input_sha256 bytea, output jsonb, ok bool, tokens_in int, tokens_out int, created_at timestamptz,
  UNIQUE (task, model, prompt_version, input_sha256));   -- cache: identical input never re-billed
CREATE TABLE profiles (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), created_at timestamptz DEFAULT now(),
  issue_weights jsonb NOT NULL,              -- {"labor.wage_theft": 1.0, ...} weights 0..1
  political_prefs jsonb,                     -- {"oppose_parties": ["REP"]} or {"oppose_parties": ["DEM"]} or null
  dealbreakers text[]);                      -- issue codes that flag any company with a severity>=4 incident
CREATE TABLE profile_items (profile_id uuid REFERENCES profiles ON DELETE CASCADE,
  raw_input text NOT NULL, entity_id uuid REFERENCES entities, resolve_confidence real,
  usage text CHECK (usage IN ('daily','weekly','monthly','rarely')), PRIMARY KEY (profile_id, raw_input));
```

## Pipelines

Data moves through five stages in v1. Ingest builds the entity universe and ownership graph. Ownership consensus reconciles the sources. Party resolution ties incident records to entities. Dedup merges the same event across sources. Scoring runs last. Phase 2 adds LLM extraction of text sources ahead of party resolution. Every stage is idempotent and re-runnable from raw files.

&#91;embedded content: data pipeline · 3 source groups, 6 stages\]

Ownership and incidents are built separately and meet only at scoring. The bottom-left path (text sources through LLM extraction) is phase 2; in v1 every incident enters through the structured row.

### 5.1 Entity universe and bootstrap order

1. Seed `sources`, `issues`, and `categories` from YAML files in `seed/`.
2. Wikidata: pull every item that is an instance or subclass of business (Q4830453), enterprise (Q6881511), brand (Q431289), or retail chain (Q507619) and has at least one ownership property (P749 parent organization, P127 owned by, P355 subsidiary, P1830 owner of, P1716 brand, P176 manufacturer). Then pull their ancestors and descendants to closure. Keep statement qualifiers P580/P582 (start/end time) and P1107 (proportion); skip deprecated-rank statements. Also pull labels, aliases, P1448 (official name), P452 (industry), P2139 (revenue), P1128 (employees), P17/P159 (country/HQ), P856 (website), CIK (P5531), LEI (P1278), ticker (P249 qualifier on P414), OpenCorporates (P1320), and the enwiki sitelink.
3. SEC: load the ticker map; for each registrant, fetch the latest 10-K and parse its EX-21 into `subsidiary` edges with `valid_from` = filing date. Parse with rules first (table rows or lines of "Name — Jurisdiction"); in v1, exhibits the rules can't parse are logged to \`docs/ex21-unparsed.csv\` and skipped (phase 2 adds an LLM fallback).
4. GLEIF: LEI records and Level 2 parent relationships. Link to Wikidata entities by LEI.
5. Open Food Facts: brand → brand owner for brands with ≥ 5 products. Link owners to entities by alias resolution (5.3). Load GTINs into `product_codes`.
6. Build consensus, then closure (5.2).
7. Ingest incident sources, resolve parties, dedupe, score.

At the end of bootstrap the CLI prints coverage: entity counts by kind, edges by source, and the share of the golden set (section 8) whose full chain resolves.

### 5.2 Ownership consensus and closure

- **Authority order** for a current parent: SEC EX-21 (most recent filing) > GLEIF Level 2 > Wikidata > Open Food Facts. A lower source's edge is still stored. It is used when no higher source covers that child.
- **Conflict:** two sources name different current controlling parents for the same child → use the higher-authority one, set `conflict = true`, and add a `review_queue` item. Typical causes are stale Wikidata after an acquisition or spin-off.
- **Controlling vs minority:** an edge controls when relation is `subsidiary`/`brand_of`/`product_of` with no stake, or when stake > 50%. Minority stakes are shown in the lineage as “partly owned by” but are not walked for score roll-up.
- **Asset managers are never ancestors.** Entities of kind `fund` (index funds and asset managers holding public shares) are excluded from closure.
- **History is kept.** Ended edges (with `valid_to`) stay in the table. Lineage endpoints can show the acquisition date, and scoring uses it (section 6).
- **Cycles** are detected during the closure build, broken at the lowest-authority edge, and sent to review.
- **Closure** is rebuilt with a recursive CTE (max depth 12) into a new table that is swapped in atomically after every ownership ingest.

### 5.3 Party resolution (raw name → entity)

Incident records name the party as free text (“WAL-MART ASSOCIATES INC”, “Tyson Fresh Meats Inc. dba …”). Resolution runs in tiers, stops at the first confident hit, and records `match_method` and `match_score`.

1. **Identifier.** CIK, LEI, FEC committee → connected organization, LDA client ID already mapped. Status: `auto`.
2. **Exact normalized alias.** If exactly one entity has the alias, `auto`. If several do, disambiguate by country/state and industry (NAICS → Wikidata industry crosswalk in `seed/naics_map.yaml`). Still tied → `needs_review`.
3. **Fuzzy.** `pg_trgm` similarity on `norm`. Score ≥ 0.85 with compatible country and industry → `auto`. Score 0.60–0.85 → `needs_review`, with the top 5 candidates stored for `ce review`.
4. Anything else stays `unmatched`: stored but not scored.

Only `auto` and `confirmed` matches count toward scores. Phase 2 adds an LLM tie-break between tiers 3 and 4 that runs in the batch window.

Rules that protect accuracy:

- **Franchisees are not the brand.** A raw name with “dba \<Brand>” or a franchise indicator, whose legal name doesn't resolve to the brand owner, gets role `franchisee`. It is linked to the brand with that role and weighted at `FRANCHISE_WEIGHT` (default 0.25) in roll-ups.
- **Pre-filter high-volume sources.** OSHA and WHD have millions of rows. Only resolve rows whose normalized name trigram-matches some alias at ≥ 0.5. Load the rest raw for later.
- **Precision target:** ≥ 98% precision for `auto` matches on the hand-labelled sample (section 8). Thresholds live in config and get tuned against that sample.
- `ce review` is a terminal UI that walks `review_queue`: it shows candidates and takes a keypress to confirm, reject, or skip. Every decision is stored and reused for the same raw name.

### 5.4 LLM incident extraction (phase 2, not built in v1)

This subsection is the design for phase 2 and stays here so it isn't lost. The v1 agent should skip it, apart from keeping the `incidents.extraction` and `llm_calls` columns in the schema.

Inputs are Wikipedia sections (with each sentence's reference URLs attached), DOJ/FTC/SEC/CFPB releases, and EX-21 fallbacks. Each call uses a pinned `prompt_version` and a JSON-schema response at temperature 0.

Output schema per incident: `title`, `summary` (own words, ≤ 60 words), `parties[{name, role}]`, `issue_codes[]` (enum from `issues`), `status` (enum), `occurred_from/to`, `announced_on`, `penalty_usd`, `affected_count`, `agency`, `jurisdiction`, `country`, `evidence_quote` (verbatim, ≤ 300 chars), `cited_url`, `confidence`.

An incident is rejected if any check fails:

- `evidence_quote` must appear verbatim in the source text (after normalizing whitespace, quotes, and dashes). This is the main guard against hallucination.
- Every party name and every number (penalty, count) must appear in the source text.
- Dates must parse and be ≤ today. Issue codes and status must be valid enum values.
- Wikipedia incidents need a `cited_url` taken from the reference attached to the quoted sentence. Unreferenced Wikipedia claims are dropped.

Also:

- **Status must be exact.** The prompt includes examples: “agreed to pay … without admitting wrongdoing” = `settled`; “was charged” = `charged`; “was accused by” = `allegation`; “pleaded guilty” = `admitted`; “a jury found” = `adjudicated`.
- **Severity ≥ 4 is extracted twice** (second pass with a different model or with shuffled section order). Parties, issues, and status must agree; otherwise the incident goes to review.
- All calls are cached in `llm_calls` by input hash, so re-runs cost nothing unless the prompt version or source text changes.

### 5.5 Deduplication

The same event can appear in more than one source, for example an EPA case and a Corporate Prosecution Registry entry for the same criminal pollution plea. Candidates are incidents that share a resolved entity (or its closure parent), share a top-level issue, and have `announced_on` within 60 days. In v1 they merge only when the penalty matches within 5%; other candidate pairs go to `review_queue`. The merged incident keeps every evidence row, and numeric fields come from the most specific source.

### 5.6 User product input → entity

The order is GTIN exact → exact alias (brands and products first, then companies) → trigram. The API always returns ranked candidates with confidence, and the client confirms; the system never guesses silently. An input with no candidate above 0.5 is logged to `unresolved_inputs (norm text PRIMARY KEY, raw_example text, seen_count int, first_seen, last_seen)`. In v1, `ce review aliases` lists the most-seen unresolved inputs so Austin can attach them to an entity by hand, which adds an alias with `alias_type = 'manual'`. Phase 2 adds a nightly LLM job for the same list.

### 5.7 Scheduling and freshness

- Each source has a River periodic job on its cron. A finished ingest enqueues resolve → dedupe → rescore, restricted to touched entities and their ancestors.
- Consensus and closure rebuild nightly and after any ownership ingest. A full rescore runs nightly.
- A source whose `last_success_at` is older than `max_staleness` is marked stale on `/v1/meta/sources` and logged at error level.

### 5.8 LLM usage and GPU sharing (phase 2)

The LLM is a batch resource that yields to Austin's own experiments. Nothing a user does can start an LLM call.

- **Callers.** Only `cmd/worker` and `cmd/ce` import `internal/llm`. A test checks `go list -deps ./cmd/api` and fails if `internal/llm` appears.
- **Jobs that use it:** incident extraction (5.4), EX-21 parse fallback (5.1), party tie-breaks (5.3), dedupe checks (5.5), unresolved-input mapping and alias generation (5.6).
- **Own queue.** All LLM jobs go on the River queue `llm`, with `LLM_MAX_CONCURRENCY` (default 1).
- **Time window.** `LLM_WINDOW` (default `01:00-07:00` America/Chicago). Jobs that come due outside the window snooze until it opens.
- **Manual switch.** `ce llm pause` and `ce llm resume` set a flag in a `settings` table. Running jobs finish their current call, then stop.
- **Budget.** `LLM_MAX_TOKENS_PER_DAY` caps usage; when reached, the queue pauses until the next window. `ce llm estimate <job>` prints expected tokens and hours at the measured tokens/second before a large run.
- **Graceful without it.** With the LLM paused, structured sources still ingest, resolve (tiers 1–3), and score on schedule. Items waiting on a tie-break stay `needs_review`, and text sources wait in a backlog.
- **Model-agnostic.** Any OpenAI-compatible endpoint works. `model` and `prompt_version` are stored on every call. Changing the model never re-runs past extractions automatically; `ce extract --reprocess` does it on request.

## Scoring

Scores are deterministic and explainable. Each incident earns points from a severity rubric, discounted by legal status and age. Points roll up the controlling ownership chain and are normalized for company size within the industry. The user's issue weights are applied last. Every number the API returns can be traced back to its incidents and evidence. All constants live in `config/scoring.yaml` and are versioned with the scores.

### 6.1 Issue taxonomy (seed)

| Group | Issue codes | v1 sources | Added in phase 2 |
| --- | --- | --- | --- |
| Labor | `labor.wage_theft`, `labor.worker_safety`, `labor.forced_child_labor`, `labor.discrimination`, `labor.union_busting` | WHD (wage theft, child labor), OSHA (safety) | NLRB, DOJ/EEOC releases, Wikipedia |
| Environment | `env.pollution`, `env.climate`, `env.deforestation_biodiversity` | EPA ECHO, Corporate Prosecution Registry (pollution only) | Wikipedia, Wikirate |
| Consumers | `consumer.product_safety`, `consumer.fraud_deception`, `consumer.privacy_data`, `consumer.predatory_finance` | openFDA, CPSC, NHTSA (product safety); Registry (criminal fraud) | FTC, CFPB, Wikipedia |
| Governance | `gov.bribery_corruption`, `gov.antitrust`, `gov.securities_fraud`, `gov.tax_avoidance` | Corporate Prosecution Registry (criminal cases) | SEC, DOJ civil, Wikipedia |
| Human rights | `hr.supply_chain_abuse`, `hr.conflict_sanctions` | Registry (sanctions violations) | OpenSanctions, Wikirate, Wikipedia |
| Animals | `animals.welfare` | none | Wikipedia |
| Politics (directional) | `politics.party_contributions`, `politics.lobbying` | FEC, Senate LDA | — |

Issues with no v1 source still appear in the quiz. Their scores return `coverage: "none"`, so the report can say plainly that v1 has no data for them.

The agent may add sub-issues, but issue codes are a stable API contract. A code is never renamed; a superseded code is deprecated and kept.

### 6.2 Severity rubric (1–5)

Severity is the **highest** rule that matches. Structured sources compute it from fields. For LLM-extracted incidents (phase 2), the model proposes a severity, but the rubric is recomputed from the extracted fields where they exist, and `severity_basis` records which rule fired.

| Severity | Points | Any of |
| --- | --- | --- |
| 5 | 81 | Deaths; criminal conviction or guilty plea; penalty ≥ $100M; forced or child labor finding; ≥ 1M people affected |
| 4 | 27 | Penalty $10M–$100M; willful or repeat OSHA violation; serious injuries; 100k–1M affected |
| 3 | 9 | Penalty $1M–$10M; OSHA “serious” with penalty ≥ $50k; 10k–100k affected |
| 2 | 3 | Penalty $100k–$1M |
| 1 | 1 | Anything smaller, or no measurable penalty |

**Status multiplier:** adjudicated / admitted 1.0; settled 0.8; charged 0.6; allegation 0.3; dismissed / overturned 0. Dismissed and overturned incidents are still shown, marked as such.

**Recency:** half-life `H` = 5 years, measured from `announced_on`.

### 6.3 Formulas

Points for incident k (severity s, status multiplier m, age a in years):

```latex
p_k = \mathrm{pts}(s_k)\, m_k\, 2^{-a_k / H}
```

Own raw score of entity e on issue i, then the roll-up over controlled descendants d. Here w\_{ed} = 1 for a controlled subsidiary or brand, 0.25 for a franchisee, and 0.25 for incidents that happened before e acquired d (from the edge's `valid_from`):

```latex
R(e,i) = \sum_{k \in K(e,i)} p_k \qquad R^{\uparrow}(e,i) = R(e,i) + \sum_{d \in \mathrm{desc}(e)} \sum_{k \in K(d,i)} w_{ed}(k)\, p_k
```

Size normalization, with a square root so large companies aren't excused entirely. Revenue is in billions of US dollars; if revenue is missing, employees / 10,000 is used; if both are missing, the factor is 1 and the score gets the flag `size_unknown`:

```latex
N(e,i) = \frac{R^{\uparrow}(e,i)}{\max\left(1, \sqrt{\mathrm{rev}_{\$B}(e)}\right)}
```

Displayed issue score (0–100, higher is cleaner) = 100 − the percentile of N(e,i) among companies in the same top-level industry that have coverage for issue i.

### 6.4 Coverage: no data is not clean

Each (entity, issue) pair gets `coverage`:

- `good`: a structured source covers this issue for this kind of entity (for example, a US employer for OSHA), or (phase 2) the entity's Wikipedia article was extracted.
- `thin`: only one weak signal exists.
- `none`: nothing looked. The API returns `score: null` with `coverage: "none"`, never 100.

The report layer must show “not enough data” instead of a clean score.

### 6.5 What a brand or product scores

A product or brand shows two things: its **own** incidents, and the **group** score of its ultimate controlling parent (R↑ at the top of the chain), because that is where the money goes. Intermediate parents are shown in the lineage, each with its own score.

### 6.6 Positive signals and ratings

B Corp status and score, and Wikirate benchmark ratings, are returned as a separate `positive_signals` / `ratings` block. They are **not netted** against harms. A good certification doesn't erase a wage-theft settlement. They are used to rank alternatives.

### 6.7 Personalization

- Profile weights w\_i in \[0, 1\] per issue. The personal score is the weighted mean of issue scores, over issues with coverage ≠ `none`. The response also reports what share of the user's weight had no coverage.
- **Dealbreakers:** any incident with severity ≥ 4 and status ∈ {adjudicated, admitted, settled} on a dealbreaker issue flags the company, whatever its average.
- **Politics:** the system stores dollar flows by party and lobbying spend by issue. It scores only against the user's stated `oppose_parties`: the share of the company's PAC contributions going to opposed parties, with the total in dollars. With no preference set, politics is shown as facts only and given no score.

### 6.8 Alternatives

Candidates share at least one category code with the user's product, sit under a **different ultimate parent**, have coverage ≠ `none` on ≥ 70% of the user's weighted issues, and beat the current personal score by ≥ 10 points. They are ranked by personal score, with positive signals as the tie-break. The top 3 are returned, each with a one-line machine-generated reason built from the issue deltas (“fewer labor incidents; B Corp certified”), never free LLM prose. Category tags come from Open Food Facts categories, Wikidata P452/P31, and a hand-mapped `seed/categories.yaml` for about 40 common consumer categories (phones, banks, groceries, streaming, ride-share, airlines, apparel, …).

## API

The API is a read-mostly JSON REST API under `/v1`. Its one write flow is the profile: the quiz posts issue weights and products, and gets back report data. That report data is everything the future report UI or report-writing LLM needs, with no extra calls.

**Conventions:** cursor pagination (`?cursor=&limit=`, max 100); errors as RFC 7807 `application/problem+json`. Every response carries `as_of` (the newest `computed_at` among the data used), `scoring_version`, and an `attribution[]` list of the licenses for the sources behind it. Responses send an ETag. A per-IP token-bucket rate limit applies (60 req/min, configurable). There is no auth in v1. The profile UUID works as an unguessable capability link. Admin routes require `ADMIN_TOKEN`.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/v1/issues` | Issue taxonomy with descriptions and polarity (feeds the quiz) |
| GET | `/v1/categories` | Consumer category tree (feeds the quiz's “what do you use” step) |
| GET | `/v1/search?q=&kind=` | Typeahead over brands, products, and companies: ranked candidates with `match_confidence` |
| GET | `/v1/products/gtin/{gtin}` | Barcode → product/brand entity |
| GET | `/v1/entities/{id}` | Entity card: identifiers, size, country, categories, positive signals |
| GET | `/v1/entities/{id}/lineage` | Ordered chain up to the ultimate parent, with relation, stake, since-date, sources and a conflict flag per edge; minority owners listed separately |
| GET | `/v1/entities/{id}/subsidiaries?depth=` | Descendants (brands and subsidiaries), paged |
| GET | `/v1/entities/{id}/incidents?issue=&status=&since=&scope=own\|group` | Incidents with evidence, parties, and points breakdown |
| GET | `/v1/entities/{id}/scores?profile=` | Per-issue scores (own and group), coverage, and the personal score if a profile is given |
| GET | `/v1/entities/{id}/political` | PAC flows by party and cycle, lobbying spend by issue |
| GET | `/v1/entities/{id}/alternatives?profile=&category=` | Up to 3 alternatives with reasons |
| POST | `/v1/profiles` | Create a profile from `issue_weights`, `political_prefs`, `dealbreakers`, `items[{raw_input, entity_id?, usage}]`; returns the profile plus unresolved items with candidates |
| PATCH | `/v1/profiles/{id}` | Update weights or items (confirm candidates) |
| GET | `/v1/profiles/{id}/report` | Full report data (shape below) |
| DELETE | `/v1/profiles/{id}` | Hard delete |
| GET | `/v1/meta/sources` | Every source: license, last success, staleness, row counts |
| GET | `/v1/meta/coverage` | Entity and incident counts by issue and source; golden-set pass rate |
| GET/POST | `/v1/admin/review`, `/v1/admin/review/{id}` | Review queue (same actions as `ce review`) |
| POST | `/v1/admin/sources/{name}/run` | Trigger an ingest now |

**Report response (abridged):**

```json
{
  "profile_id": "…", "as_of": "2026-12-07T06:00:00Z", "scoring_version": "2026.12.1",
  "overall": { "personal_score": 58, "usage_weighted": true, "uncovered_weight_share": 0.12,
               "dealbreaker_hits": 1, "by_issue": [{ "issue": "labor.wage_theft", "score": 41, "weight": 1.0 }] },
  "items": [{
    "raw_input": "KitKat", "entity": { "id": "…", "name": "Kit Kat", "kind": "brand" },
    "lineage": [{ "id": "…", "name": "…", "relation": "brand_of", "since": null, "sources": ["wikidata", "off"] }],
    "group_scores": [{ "issue": "labor.forced_child_labor", "score": 12, "coverage": "good", "incident_count": 7 }],
    "personal_score": 34, "dealbreaker": true,
    "top_incidents": [{ "id": "…", "title": "…", "status": "settled", "severity": 4, "announced_on": "…",
                        "points": 19.2, "entity_in_chain": "…", "evidence": [{ "url": "…", "quote": "…" }] }],
    "political": { "to_opposed_parties_share": 0.64, "total_usd": 1250000, "cycle": 2026 },
    "alternatives": [{ "entity": { "…": "…" }, "personal_score": 77, "reason": "fewer labor incidents; B Corp certified" }]
  }],
  "attribution": [{ "source": "wikidata", "license": "CC0-1.0" }, { "source": "off", "license": "ODbL-1.0", "text": "…" }]
}
```

The report endpoint must answer in < 500 ms p95 for a profile with 30 items on a warm cache. Scores are precomputed, so it only joins and assembles.

## Quality, testing and build plan

Accuracy is enforced by hand-labelled evaluation sets that run in CI and on every rescore: two in v1, a third in phase 2. A drop below threshold blocks the deploy.

### 8.1 Evaluation sets (in `testdata/golden/`)

| Set | Size | What is checked | Pass bar | Phase |
| --- | --- | --- | --- | --- |
| Ownership chains | 60 brands/products across the seed categories; at least 10 with an ownership change in the last 3 years (acquisitions, spin-offs, divestitures) | Full current chain to ultimate parent matches the label | ≥ 95% exact; 100% of conflicts flagged | v1 |
| Party matches | 300 random resolved rows from OSHA, WHD, ECHO, and the Corporate Prosecution Registry | `auto` matches point to the right entity | ≥ 98% precision; recall reported | v1 |
| Incident extraction | 50 Wikipedia sections + 30 press releases, labelled with incidents, parties, issues, status | Field-level precision and recall | Parties and status ≥ 90% precision; issues ≥ 85% | Phase 2 |

The agent drafts the labels from primary sources (10-K, company press releases, agency pages) with links. Austin reviews every label before it counts. `ce eval` prints a per-set report and exits non-zero below the bar.

### 8.2 Tests

- Unit: `normalize()`, legal-suffix stripping, severity rubric, status multipliers, recency, roll-up weights, size normalization, percentile mapping; quote verification in phase 2.
- Parsers: one recorded raw file per source in `testdata/raw/`, checked against expected records. Tests never hit the network.
- Integration: Postgres via `testcontainers-go`. Ingest a fixture twice and assert identical row counts and hashes (idempotency). Rebuild closure from fixtures that include a cycle and a conflict.
- API: contract tests against `api/openapi.yaml`; a report request for a 30-item profile runs under 500 ms in a seeded DB.

### 8.3 Acceptance criteria for v1

- [ ] `docker compose up` on a clean machine brings up db, api, worker; `ce bootstrap` completes end to end
- [ ] Every incident has ≥ 1 `incident_evidence` row linking to the agency record (URL or record ID). For structured records, `quote` holds the record's key fields and `quote_verified` is true
- [ ] Every ownership edge and incident has a `source_id` and a raw file or record ID
- [ ] Both v1 golden sets pass their bars
- [ ] `/v1/meta/sources` shows every v1 source fresh within its `max_staleness`
- [ ] Coverage report printed: ultimate parents with `good` coverage per issue (no hard-coded target)
- [ ] `score: null` with `coverage: "none"` is returned where no source looked, and never 100
- [ ] No LLM client anywhere in the v1 build
- [ ] Report, lineage, incidents, alternatives, and search endpoints work against the seeded DB
- [ ] `docs/source-notes.md` records each source's confirmed endpoint, terms, rate limits, and quirks

### 8.4 Weekend build plan

1. **Saturday morning:** repo skeleton, compose, migrations, seed YAML (issues, categories, sources, NAICS map), Source interface, raw storage, River setup.
2. **Saturday afternoon:** Wikidata, SEC (ticker map + EX-21), GLEIF, Open Food Facts ingesters; consensus + closure; `/search`, `/entities`, `/lineage`; ownership golden set.
3. **Saturday evening:** party resolution tiers + `ce review`; OSHA and WHD ingesters.
4. **Sunday morning:** EPA ECHO, recalls, Corporate Prosecution Registry, FEC, LDA, B Corp ingesters; dedupe.
5. **Sunday afternoon:** scoring engine; profiles, report, alternatives endpoints.
6. **Sunday evening:** party-match golden set, coverage report, freshness schedules switched on, `source-notes.md`.

If time runs short, cut in this order: Senate LDA, NHTSA and CPSC recalls (keep openFDA), GLEIF, B Corp, the alternatives endpoint. Never cut the golden sets, the review queue, or coverage flags.

### 8.5 Open questions

- **Violation Tracker:** a license request went to Good Jobs First (Philip Mattera) on Dec 7, 2026. If approved, it becomes a source whose parent matches are imported as `identifier`-tier matches, and it would add many agencies v1 lacks.
- **Phase 2 LLM:** hosted frontier model or local GPU, decided when phase 2 starts. Either way, model choice runs through the extraction eval set (8.1).
- Is usage frequency (daily, weekly, …) the right weight for the overall score, or should the quiz ask for rough spend?
- Report narrative (the analysis): to be specified separately once the data API exists.
