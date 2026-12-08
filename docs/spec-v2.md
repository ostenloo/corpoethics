# Corpoethics — v2 Spec

Dec 7, 2026 · @Austin

## Overview

v2 turns the working v1 backend into something people can use. It fills the 10 issues that v1 has no source for, adds the quiz and report frontend, and closes the operational gaps. The v1 schema, API contract, and LLM hooks stay; v2 builds on them without rewrites.

**Where v1 stands (Dec 7, 2026, on `fedora`).** All packages pass their tests, and the 30-item report runs in 7.4 ms median. About 208k incidents are loaded from the Corporate Prosecution Registry (`cpr`), `openfda`, and EPA ECHO (`echo`). Wikidata is still ingesting. SEC has done a 60-registrant smoke run. OSHA, WHD, and FEC are built but wait on free API keys. The golden sets are drafted but not yet reviewed. Of 21 leaf issues, 7 are covered today, 4 more come with the keys, and 10 have no source.

**Priorities, unchanged from v1:** accuracy, then comprehensiveness, then freshness. In v2, comprehensiveness is the main gap to close, but never at the cost of accuracy. An LLM-extracted incident that fails a check is dropped, not shown.

**Decisions:**

- **Hybrid LLM, batch only.** A hosted frontier model does incident extraction (the accuracy-critical job), only through its provider's batch API: no synchronous hosted calls. Local vLLM on `fedora` does the cheap jobs (alias mapping, resolution tie-breaks, EX-21 fallback) in the 01:00–07:00 window. The API never calls an LLM.
- **Hosting:** `fedora` behind Cloudflare Tunnel at **corpoethics.com**.
- **Frontend:** SvelteKit, served behind the same tunnel as the API.
- **Report analysis:** deterministic template text built from the numbers, with the suggested profile type names (D.1). No LLM-written narrative in v2.
- **Product weighting:** usage frequency (daily, weekly, monthly, rarely), as v1 already stores.
- **Profiles** stay anonymous capability links (an unguessable UUID URL). No accounts in v2.

**Non-goals for v2:** user accounts, mobile apps, barcode scanning with the camera, non-US regulatory sources, real-time news monitoring, and any commercial use.

## Milestone 0: close out v1

v1 is code-complete; what's left is keys, review, and hosting. Finish these before any v2 work, because every v2 workstream depends on a full ownership graph and a resolved incident table. Items marked **Austin** need you; the rest the agent can do alone.

| # | Task | Who | Done when |
| --- | --- | --- | --- |
| 0.1 | Finish the Wikidata ingest, then run Open Food Facts | Agent | Both `source_runs` rows `ok`; entity and edge counts recorded in `docs/source-notes.md` |
| 0.2 | Get free keys: `DOL_API_KEY` (DOL Open Data Portal), `FEC_API_KEY` (api.data.gov); set `SEC_USER_AGENT` to a contact email | **Austin** | Keys in `fedora:~/corpoethics/.env` |
| 0.3 | Probe DOL v4 once to confirm the OSHA and WHD dataset IDs; run `osha`, `whd`, `fec`, and the full \~12k-registrant `sec` walk | Agent | Runs `ok`; the 4 key-gated issues report `coverage: good` for at least some parents |
| 0.4 | Run `ce graph → resolve → dedupe → rescore → coverage` on the full data | Agent | Coverage report saved to `docs/coverage-v1.md` |
| 0.5 | Make `ce resolve` fast at full scale: pre-filter with trigram ≥ 0.5 (spec v1 §5.3), batch candidate lookups, add a GIN index on raw party names | Agent | Full resolve of 200k+ parties against 300k+ entities finishes in < 30 min on `fedora` |
| 0.6 | Review the drafted golden sets (61 chains, 316 party matches) and flip `reviewed: true` | **Austin** (agent preps a fast review view, see E.1) | `ce eval` passes both v1 bars |
| 0.7 | Clear the initial `review_queue` (ownership conflicts first) | **Austin** | Open conflicts < 50 |
| 0.8 | Tunnel: Cloudflare Tunnel for corpoethics.com in front of `:8088` | **Austin** adds corpoethics.com to Cloudflare; agent configures the tunnel | API reachable over HTTPS from outside; Postgres and vLLM not reachable |
| 0.9 | Nightly off-machine backup: `pg_dump -Fc` + `rsync` of `data/raw` to a second machine or cloud bucket; weekly restore test | Agent | A restore of last night's dump into a scratch DB passes `ce eval` |
| 0.10 | Share one raw-file volume between host `ce` and the Docker `worker` | Agent | Both write to the same `data/raw` path |

## Workstream A: LLM extraction pipeline

Workstream A builds `internal/llm` and `internal/extract` on the v1 hooks (`llm_calls` cache, `LLMConfig`, the `llm` queue, `ce llm`). It turns Wikipedia sections and agency press releases into incidents. Every incident must pass the verbatim-quote check from spec v1 §5.4, which stays the contract and is not repeated here.

### A.1 Client and task routing

The client supports two OpenAI-compatible profiles, chosen per task: `hosted` (`LLM_HOSTED_BASE_URL`, `_MODEL`, `_API_KEY`) and `local` (`LLM_LOCAL_BASE_URL`, `_MODEL`, pointing at vLLM on `fedora`). Every call uses a JSON-schema response and temperature 0. Every call is cached in `llm_calls` with `model` and `prompt_version`.

| Task | Profile | When it runs | Why |
| --- | --- | --- | --- |
| `incident_extract` | hosted, batch API only | Any time; it doesn't touch the GPU | Accuracy-critical; legal status and parties must be exact |
| `incident_extract_check` (severity ≥ 4 second pass) | hosted batch API, a different model or provider | Any time | Agreement check on parties, issues, status |
| `party_tiebreak` (between resolve tiers 3 and 4) | local | 01:00–07:00 window | Short prompts, high volume, checked against trigram score |
| `ex21_fallback` for `docs/ex21-unparsed.csv` | local | Window | Every output name must appear in the exhibit text |
| `dedupe_same_event` | local | Window | Yes/no over two short summaries |
| `alias_map` (`unresolved_inputs`, everyday brand names) | local | Window | Output must be an existing entity ID |

A local task can be switched to hosted in `config/llm_tasks.yaml` without code changes.

### A.2 Budget and controls

- **Hosted: batch only.** The hosted client has no synchronous call path; it can only submit and poll provider batch jobs. A test fails if any code calls the hosted endpoint's synchronous completion route.
- **Hosted spend cap:** `LLM_HOSTED_MAX_USD_PER_MONTH`, default `0`, which blocks all hosted submissions. Austin raises it only for a planned run, after `ce llm estimate`. Spend is computed from `tokens_in`/`tokens_out` and the per-model batch prices in `config/llm_prices.yaml`, and is checked before each batch is submitted. At the cap, hosted tasks pause and `/v1/admin/llm` shows it.
- **Local:** unchanged from v1: window, `LLM_MAX_TOKENS_PER_DAY`, `ce llm pause|resume`.
- `ce llm estimate <task> [--limit N]` prints input tokens, expected output tokens, dollars (hosted, at batch prices), and hours at measured tokens/second (local). Any hosted run also requires `--yes`.

### A.3 Text sources

**Wikipedia (`wikipedia`).**

- Targets: every ultimate parent and brand with an English Wikipedia sitelink in Wikidata, plus “Criticism of X” / “X controversies” articles found through Wikidata (P921 main subject) and title search.
- Order: entities referenced by saved profiles first, then by revenue. The first run is capped at the top 3,000 parents (`--limit`); the rest follow over later windows.
- Fetch with MediaWiki `action=parse` (HTML + `revid`). Keep sections whose heading matches `controvers|criticism|lawsuit|litigation|legal|scandal|labor|labour|environmental record|recall|privacy|safety|fine` (case-insensitive, configurable).
- Split into paragraphs, keeping a map of each sentence to the reference URLs cited on it. The LLM sees paragraph text plus numbered references.
- Re-extract only when `revid` changes, checked weekly.

**Agency press releases (`agency_pr`).**

- DOJ (press-release API), FTC (press releases + cases), SEC (litigation releases + administrative proceedings), CFPB (enforcement actions), and EEOC (press releases), which is the main v2 source for `labor.discrimination`.
- Daily incremental; backfill 10 years.
- Skip releases that duplicate a structured record already in `cpr`, matched by defendant + date ± 7 days + penalty, before calling the LLM. This saves cost and avoids dedupe work.
- Robots.txt obeyed, 1 req/s per host, raw HTML stored.

### A.4 Accuracy rules added in v2

- **Cited source check (Wikipedia).** For each incident, fetch the `cited_url` once (if reachable) and store it as a raw file. The incident is marked `source_verified = true` only if the party name and at least one number or date from the incident appear in the cited page. Unverified Wikipedia incidents are kept but scored at 0.5× and labelled “via Wikipedia” in the API.
- **Dead links** get a Wayback Machine lookup; a found snapshot goes in `archived_url`.
- **Coverage meaning.** An extracted Wikipedia article with no incident for an issue gives that issue `coverage: "thin"`, not `"good"`. Wikipedia's silence is weak evidence.
- **Allegations** from text sources score at the v1 multiplier (0.3) and are never dealbreakers.

### A.5 Extraction eval set and model choice

- `testdata/golden/extraction.json`: 50 Wikipedia sections + 30 press releases + 20 texts with **no** incidents (to measure false positives). The agent drafts, Austin reviews.
- Bars: parties and status ≥ 90% precision; issues ≥ 85%; false-positive incidents on the negative set ≤ 5%; zero stored incidents with an unverified quote.
- Model choice: run 2–3 hosted tiers through `ce eval extraction --model X`; pick the cheapest that passes, and record the choice in `config/llm_tasks.yaml`. Pick the local model by running `party_tiebreak` against the reviewed party-match set: it must keep ≥ 98% precision.

## Workstream B: more structured sources

Structured sources stay the backbone because they need no LLM and are easiest to verify. Workstream B adds the ones that fill v1's empty issues first, then revisits the sources cut from v1. Each adapter follows the v1 `Source` interface and gets a `docs/source-notes.md` entry before it is enabled. Endpoints and terms marked “confirm” must be probed first.

### B.1 Sources by priority

| Priority | Source | Fills | Kind | Notes |
| --- | --- | --- | --- | --- |
| P1 | Violation Tracker (if licensed) | Many labor, consumer, environment, and finance agencies at once | Incidents | Import its parent matches as `identifier`-tier; dedupe against `cpr`, `echo`, `osha`, `whd` |
| P1 | NLRB case data | `labor.union_busting` | Incidents | Unfair-labor-practice charges against employers. Status: charge = `allegation`, settlement = `settled`, Board order = `adjudicated` |
| P1 | EPA Greenhouse Gas Reporting Program (GHGRP) | `env.climate` | Metric | Facility CO₂e emissions with reported parent companies. Confirm the current download and parent fields. Scored as emissions per $B revenue (B.2) |
| P1 | Wikirate, selected benchmarks (e.g. KnowTheChain, Fashion Transparency Index) | `hr.supply_chain_abuse`, partly `env.climate` | Rating | CC BY 4.0. Only benchmarks with a published method and ≥ 50 companies |
| P2 | HHS OCR breach portal | `consumer.privacy_data` (health data) | Incidents | Breaches affecting ≥ 500 people; `affected_count` from the portal. Confirm export format |
| P2 | OpenSanctions | `hr.conflict_sanctions` | Incidents (listings) | CC BY-NC. Match by LEI or registration number first, then name + country; listings carry their own status |
| P2 | Lobbying disclosures | `politics.lobbying` | Political flow | Re-probe Senate LDA; if still down, use the House Clerk's bulk lobbying downloads (confirm) |
| P2 | GLEIF Level 2 | Ownership for non-US and private companies | Ownership | Slots in as authority #2, as the v1 spec already defines |
| P2 | CPSC recalls | `consumer.product_safety` (toys, appliances, furniture) | Incidents | Fills what openFDA doesn't cover |
| P2 | openFDA date-windowed backfill | Full history for `device` and `food` | Incidents | Windows small enough to stay under the 25k `skip` cap |
| P2 | B Corp certification status (via Wikirate) | Positive signal for alternatives | Rating | Pull from Wikirate's B Lab certification-status metric (CC BY), not data.world, which ServiceNow acquired in 2025. Use certification status (yes/no plus date), not the B Impact score: B Lab's 2026 standards replaced the 80-point score with mandatory baselines |
| P3 | NHTSA recalls | Auto safety | Incidents | Walk make/model/year only for makes whose owner is in the graph |
| P3 | CFPB complaint database | `consumer.predatory_finance` | Metric | Complaints per million customers; shown as context, never scored as an incident |

`labor.discrimination` comes from EEOC releases (Workstream A). `gov.tax_avoidance`, `env.deforestation_biodiversity`, and `animals.welfare` rely on Wikipedia extraction in v2, so their coverage is at most `thin` unless a structured source turns up.

### B.2 Scoring metrics and ratings

v1 scores only incidents. v2 adds two non-incident inputs, each kept in the `ratings` table with its own `basis`.

- **Metrics** (GHGRP emissions, CFPB complaint rates). The value is normalized by size (per $B revenue), then turned into an industry percentile the same way v1 does incidents.
- **Ratings** (Wikirate benchmarks; B Corp counts as a yes/no certification, not a score). The source's own score maps linearly to 0–100 using its stated scale and direction.
- **Blend.** For an issue with incidents and a metric or rating, the score = 0.6 × incident score + 0.4 × metric/rating score. With only a metric or rating, the score uses it alone and coverage is `thin`. The weights live in `config/scoring.yaml`, and `scoring_version` bumps.
- B Corp and other positive ratings still never offset harms (v1 §6.6). They feed alternatives ranking only.

### B.3 Expected coverage after v2

| Issue | v1 | After v2 |
| --- | --- | --- |
| `labor.worker_safety`, `labor.wage_theft`, `labor.forced_child_labor` | Keys pending | good (OSHA, WHD) |
| `labor.union_busting` | none | good (NLRB) |
| `labor.discrimination` | none | good for large employers (EEOC releases) |
| `env.pollution` | good | good |
| `env.climate` | none | good for GHGRP reporters; thin otherwise |
| `env.deforestation_biodiversity` | none | thin (Wikipedia) |
| `consumer.product_safety` | good | good (+ CPSC) |
| `consumer.fraud_deception` | criminal only | good (+ FTC, CFPB) |
| `consumer.privacy_data` | none | good (FTC, HHS OCR, Wikipedia) |
| `consumer.predatory_finance` | none | good for banks and lenders (CFPB) |
| `gov.*` | criminal only | good (+ SEC, DOJ civil) |
| `gov.tax_avoidance` | none | thin (Wikipedia) |
| `hr.supply_chain_abuse` | none | thin to good (Wikirate, Wikipedia) |
| `hr.conflict_sanctions` | criminal only | good (+ OpenSanctions) |
| `animals.welfare` | none | thin (Wikipedia) |
| `politics.party_contributions` | key pending | good (FEC) |
| `politics.lobbying` | none | good if a lobbying source works |

## Workstream C: frontend

The frontend is a SvelteKit app in `web/`, server-rendered with `adapter-node`, running as a `web` container next to `api`. It has three parts: a personality-style quiz that builds a profile, a report page for that profile, and an entity explorer. It calls only the public `/v1` API and adds no data of its own.

### C.1 Stack and conventions

- SvelteKit + TypeScript. The API client is generated from `api/openapi.yaml` (`openapi-typescript` + `openapi-fetch`); CI fails if the generated types drift.
- **Same origin.** The tunnel routes `/v1/*` to `api:8088` and everything else to `web:3000`, so there is no CORS.
- **Styling:** plain CSS with design tokens (CSS variables), mobile-first, light and dark. Charts are hand-written SVG components; no chart library.
- **No third-party scripts, fonts, or analytics.** Server logs only. Product lists can say a lot about a person, so nothing about them leaves the server.
- Quiz progress is saved in `localStorage` (wrapped in try/catch) until submit, so a refresh doesn't lose answers.
- The report and explorer pages render fully on the server and work without JavaScript. The quiz needs JS.

### C.2 Quiz flow (`/quiz`)

The quiz is six short steps, one screen each, with a progress bar. Its tone is light and personal (“what matters to you?”), but every claim it shows comes from the API.

1. **Intro.** What Corpoethics does, what data it uses, that there's no account, and that some issues have limited data.
2. **Values.** One card per issue group (Labor, Environment, Consumers, Governance, Human rights, Animals). Each card has four choices: Not a priority / Somewhat / A lot / Dealbreaker, mapped to weights 0 / 0.33 / 1 / 1 + dealbreaker. “A lot” and “Dealbreaker” open the group's sub-issues for fine-tuning. Each card shows a coverage badge from `/v1/meta/coverage` (“strong data” / “limited data”), so people know up front.
3. **Politics (optional, skippable).** “Do you want to know when companies fund a party you oppose?” Options: no / Democratic / Republican / both. Neutral wording, no default. This sets `political_prefs.oppose_parties`.
4. **Your stuff.** A grid of about 40 everyday categories from `/v1/categories` (phone, bank, grocery store, streaming, coffee, ride-share, …). For each one picked, a typeahead (`/v1/search`, debounced 150 ms) to pick brands, plus a usage chip (daily / weekly / monthly / rarely). Free text that doesn't resolve is kept and marked “we couldn't find this yet”.
5. **Check.** A list of picks with their resolved chain in one line (“Kit Kat → Nestlé”) and a fix button for low-confidence matches.
6. **Submit.** `POST /v1/profiles`, then redirect to `/r/{id}`. The page says plainly that the link is the only way back to the report.

### C.3 Report page (`/r/{id}`)

The page reads top-down from one `GET /v1/profiles/{id}/report` call:

1. **Headline:** the overall alignment score (“how well your purchases match your values”, 0–100), the template summary from Workstream D, and a coverage meter showing what share of the user's weight has data.
2. **Dealbreakers,** if any, in a callout box: company, incident, status, link to the evidence.
3. **Your values vs. your stuff:** a bar per weighted issue showing the usage-weighted score of the user's companies. Issues with no data appear as an empty bar labelled “not enough data”, never as a score.
4. **Product cards,** sorted worst first. Each card has the ownership chain (small horizontal lineage), personal score, the top 3 incidents (title, status, date, source link and quote), the political facts if the user opted in, and up to 3 alternatives.
5. **Methods and sources:** how scores work, the scoring version, data as-of date, and attribution for every source used (from `attribution[]`).
6. **Actions:** edit answers (`PATCH`, back into the quiz), copy link, delete profile (`DELETE`).

### C.4 Explorer and other pages

- `/e/{id}`: entity page with full lineage (vertical tree), subsidiaries and brands (paged), incidents (filter by issue, status, years; own vs group), per-issue scores with coverage, political flows, and sources.
- `/search`: a search page that is also the site's home-page search box.
- `/about` (method, limits, the “no data is not clean” rule) and `/sources` (renders `/v1/meta/sources`: freshness and licenses).

### C.5 Frontend acceptance

- Lighthouse accessibility ≥ 95 and performance ≥ 90 (mobile) on `/quiz`, `/r/{id}`, `/e/{id}`.
- Report page server response < 300 ms on `fedora` for a 30-item profile.
- Full quiz completes with keyboard only; all charts have text equivalents.
- Playwright tests: full quiz → report, edit → report updates, delete → 404, and a profile containing a `coverage: "none"` issue shows “not enough data”.

## Workstream D: report analysis

The written analysis is generated in Go from the report numbers. It uses fixed sentence templates and is versioned and unit-tested, so it is instant and can't say anything the data doesn't. It lives in `internal/narrative` and is returned inside the report response as `summary`. The frontend only displays it.

### D.1 Profile type (the “personality” result)

Each report opens with a profile type: a value type plus an alignment band, such as **“Worker Advocate · Mixed alignment”**. It is computed, not written by an LLM.

- **Value type** comes from the user's highest-weighted issue group: Labor → Worker Advocate; Environment → Earth Keeper; Consumers → Consumer Watchdog; Governance → Fair Dealer; Human rights → Rights Defender; Animals → Animal Ally. If no group's weight is ≥ 1.5× the next one, the type is Balanced. The names live in `config/narrative.yaml`, so they can change without code.
- **Alignment band** comes from the overall personal score: ≥ 75 Aligned; 50–74 Mixed; < 50 Out of step. If under 50% of the user's weight has coverage, the band is “Not enough data yet” instead.

### D.2 Sentence templates

The summary uses up to six sentences, in this order, each included only when its condition holds. Every number is a field of the report payload, and every sentence carries a `refs` list pointing at those fields so the UI can link to the evidence.

| # | Condition | Template (example output) |
| --- | --- | --- |
| 1 | Always | “Your products line up with your values on {n\_ok} of the {n} issues you care about.” |
| 2 | Any weighted issue with score < 50 | “Your biggest gap is {issue}: {k} of your {m} products come from companies with {count} {issue} cases since {year}, led by {company} ({incident title}, {status phrase}).” |
| 3 | A dealbreaker hit | “{company} hits your {issue} dealbreaker: {incident title} ({status phrase}, {year}).” |
| 4 | ≥ 3 products | “{p}% of what you use most goes to {n} parent companies: {list}.” |
| 5 | An alternative raises the overall score by ≥ 5 | “Switching {product} to {alternative} would raise your score the most (+{delta}).” |
| 6 | Any weighted issue with `coverage: none` | “We don't have enough data on {issues} yet, so they aren't counted.” |
| 7 | Politics opted in, and data exists | “In {cycle}, {share}% of PAC money from your companies went to {party}.” (separate line, never merged into the score sentences) |

**Status phrases** are fixed: `settled` → “settled”; `admitted` → “pleaded guilty”; `adjudicated` → “found liable” or “convicted” by case type; `charged` → “charged, not yet resolved”; `allegation` → “alleged”.

### D.3 Rules

- No adjectives about the user and no moral verdicts (“you should”, “unethical”). The text states facts and leaves conclusions to the reader.
- At most 120 words, not counting the politics line.
- `narrative_version` is returned with the summary and bumped on any template change.
- Tests cover each template's condition and wording, plus golden snapshots of the full summary for 10 fixture profiles (including all-good, all-none, and dealbreaker cases).

### D.4 New computed fields the summary needs

The report endpoint adds three fields: `overall.parent_concentration` (usage-weighted share per ultimate parent), `best_swaps` (the top 3 alternatives by overall-score gain, from replacing one product and recomputing), and `overall.issues_ok` / `issues_total`. All are computed in Go at request time from precomputed scores. The < 500 ms budget still applies.

## Workstream E: data quality and operations

Human review is the bottleneck for accuracy: golden sets, party matches, ownership conflicts, and in v2 extracted incidents. Workstream E makes review fast, lets the public flag errors, and makes sure Austin hears about failures before users do.

### E.1 Review web UI (`/admin`)

- A SvelteKit section reachable only over Tailscale. The tunnel refuses `/admin` and `/v1/admin/*`. Sign-in is `ADMIN_TOKEN` stored as an HTTP-only cookie.
- One queue screen per kind, each with keyboard shortcuts (`j`/`k` move, `a` accept, `r` reject, `e` edit, `s` skip):
  - **Golden sets:** the label next to its source links; accept or fix.
  - **Party matches:** raw name, address, NAICS, and agency next to the top 5 candidates with their parent chains.
  - **Ownership conflicts:** each source's claimed parent with its date and link, side by side.
  - **Extracted incidents** (review-routed only): the source text with the quote highlighted, next to the extracted fields.
  - **Unresolved inputs:** search and attach to an entity, creating a `manual` alias.
- Decisions write to the same tables and audit fields as `ce review`, which keeps working.
- Target: a reviewer clears ≥ 300 party matches per hour.

### E.2 Public error reports and corrections

- Every incident and entity page has “Report an error”. It posts to `POST /v1/feedback` (target, reason, free text, optional email), is rate-limited to 5 per IP per day, and creates a `review_queue` item of kind `feedback`.
- Accepted corrections are written to a `corrections` table (target, field, old value, new value, reason, decided\_at) and applied on top of source data. Re-ingest never overwrites a correction. Entity and incident pages show “corrected on {date}”.

### E.3 Monitoring and alerts

- An hourly worker job checks for: stale sources (past `max_staleness`), failed `source_runs`, hosted LLM spend ≥ 80% of budget, review queue > 2,000 open items, disk > 85%, and `ce eval` failure after a rescore.
- Alerts go to `ALERT_WEBHOOK_URL` (ntfy, Discord, or Slack, plain JSON POST), at most one per condition per 6 hours.
- An external uptime check hits `/healthz` through the tunnel every 5 minutes, using any free pinger.

### E.4 Security and hygiene

- Secrets only in `.env` on `fedora`; `.env.example` lists every key; CI fails if a key-shaped string is committed.
- CI runs `govulncheck`, `npm audit --omit=dev`, and the full test suite on every push.
- Profiles hold no personal data beyond product choices. Unused profiles are deleted after 12 months (`last_viewed_at`); the report page says so.

## Schema and API changes

All v2 changes are additive: new migrations from `0009`, new optional response fields, and new endpoints. No v1 field is renamed or removed, so the v1 contract tests keep passing. `scoring_version` bumps when B.2 lands.

### Migrations

| Migration | Adds |
| --- | --- |
| `0009_llm_v2` | `llm_calls.profile` (`hosted` \| `local`), `cost_usd`, `batch_id`; `incidents.source_verified bool`, `incidents.via text` (e.g. `wikipedia`) |
| `0010_text_documents` | `text_documents` (source, url, title, `revid`, section heading, raw file, sha256, `extracted_at`, `prompt_version`, status) and `text_document_refs` (document, ref number, url) |
| `0011_ratings_basis` | `ratings.basis` (`metric` \| `rating`), `normalized_value`, `unit`; `entity_issue_scores.incident_component`, `rating_component` |
| `0012_feedback_corrections` | `feedback` (target kind/id, reason, message, optional email, `ip_hash`, status) and `corrections` (target, field, old/new value, reason, `decided_at`); new `review_queue` kinds `feedback`, `extraction` |
| `0013_profiles_retention` | `profiles.last_viewed_at`, with a nightly job deleting profiles unviewed for 12 months |

### API

| Change | Endpoint | Detail |
| --- | --- | --- |
| New | `POST /v1/feedback` | Public error reports (E.2); 5 per IP per day |
| New | `GET /v1/admin/llm` | Hosted spend this month, local tokens today, queue depth, paused flag |
| New | `GET/POST /v1/admin/corrections` | List and apply corrections |
| Changed | `GET /v1/profiles/{id}/report` | Adds `summary` (`profile_type`, `alignment_band`, `sentences[{text, refs}]`, `politics_line`, `narrative_version`), `overall.parent_concentration`, `overall.issues_ok`, `overall.issues_total`, `best_swaps` |
| Changed | `GET /v1/entities/{id}/incidents` | Each incident adds `extraction`, `source_verified`, `via`, and `corrected_on` |
| Changed | `GET /v1/entities/{id}/scores` | Each issue adds `basis` (`incidents`, `metric`, `rating`, or a blend) and its components |
| Changed | `GET /v1/admin/review` | `?kind=` filter including `feedback` and `extraction` |

`api/openapi.yaml` is updated in the same PR as each change. `TestOpenAPIMatchesTheRouter` and the generated frontend types keep the two in sync.

## Plan, acceptance and open questions

v2 ships in four milestones, each usable on its own. A usable site on v1 data comes before more data, so real profiles can guide which gaps matter most. Each milestone has a gate that must pass before the next one starts.

### Milestones

1. **M0 — Close out v1** (one weekend, mostly waiting on Austin's keys and reviews). *Gate:* `ce eval` passes both v1 sets; tunnel and backups live; coverage report saved.
2. **M1 — Usable product** (one to two weekends): SvelteKit quiz, report, and explorer (C); template analysis (D); feedback and corrections (E.2); admin review UI (E.1); alerts (E.3). *Gate:* C.5 acceptance passes; 5 friends complete the quiz without help; Austin decides whether to share it publicly.
3. **M2 — Fill gaps with structured data** (one weekend): P1 sources (Violation Tracker if licensed, NLRB, GHGRP, Wikirate), the B.2 scoring blend, then P2 sources. *Gate:* each new source has a `source-notes.md` entry, its party matches pass a 100-row spot check at ≥ 98% precision, and `scoring_version` is bumped.
4. **M3 — LLM extraction** (one to two weekends plus review time): extraction eval set reviewed → model picked → `agency_pr` → Wikipedia (top 3,000 parents) → local tasks (tie-breaks, EX-21 fallback, alias mapping). *Gate:* extraction eval passes A.5 bars; first hosted run within budget; zero unverified quotes stored.

P3 sources (NHTSA, CFPB complaints) and polish follow as time allows.

### Acceptance criteria for v2

- [ ] All v1 acceptance criteria still pass, and `ce eval` passes all three sets (chains, party matches, extraction)
- [ ] At least 16 of 21 leaf issues have `coverage: good` for at least 500 ultimate parents; the rest are at least `thin` for 200
- [ ] A full quiz → report flow works on a phone over the public tunnel
- [ ] Report summary sentences reference only payload fields, with snapshot tests for 10 fixture profiles
- [ ] Every LLM-extracted incident has a verified quote; Wikipedia incidents carry `source_verified`
- [ ] The API binary still has no LLM client (`no_llm_test.go`)
- [ ] Hosted LLM calls go only through batch APIs, and spend stays within `LLM_HOSTED_MAX_USD_PER_MONTH`; local jobs run only in the window
- [ ] Error reports from the public site reach the review queue, and accepted corrections survive re-ingest
- [ ] Alerts fire for a deliberately staled source and a failed run (tested once)
- [ ] A backup restore into a scratch DB passes `ce eval`

### Open questions

- **Violation Tracker:** still awaiting Good Jobs First's reply. M2 starts with it if licensed, without it otherwise.
- **First hosted extraction run:** the cap stays at $0 until `ce llm estimate` gives a number for the first Wikipedia + press-release backfill; Austin then sets the cap for that run.
