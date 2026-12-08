# Corpoethics

A Go + Postgres backend that maps any consumer product or brand to its full ownership
chain, attaches sourced ethics incidents to every company in that chain, and returns a
personalised score from a user's chosen issue weights.

Built to [the v1 backend spec](https://claude.ai/artifact/NCMBeJDkRXy3HPmJ7S9WJW).
This repo is backend and infra only; the quiz UI and the written report consume the
API.

## The three rules the code is built around

1. **Nothing is shown without provenance.** Every incident links to the agency record
   it came from; every ownership edge records which source asserted it and which raw
   file it was parsed out of. When a record cannot be placed honestly, it is dropped
   or sent to review, and the run reports it as a rejection.
2. **No data is not clean.** An `(entity, issue)` pair that no source looked at
   returns `score: null` with `coverage: "none"`, never 100. The report says so.
3. **No LLM in v1, and never in the API.** Every incident comes from a structured
   dataset. `cmd/api` does not link `internal/llm`, and a test walks its dependency
   graph to keep it that way.

## Quick start

```sh
# 1. A database. Either compose, or point at an existing Postgres 16+.
docker compose up -d db
export DATABASE_URL='postgres://corpoethics:corpoethics@localhost:5433/corpoethics?sslmode=disable'

# 2. Schema and seed data.
make migrate
make seed

# 3. A source or two. SEC needs a contact address; see the table below.
export SEC_USER_AGENT='corpoethics (you@example.com)'
go run ./cmd/ce ingest cpr          # 5,312 federal criminal cases, one CSV, no key
go run ./cmd/ce ingest wikidata     # the ownership graph (slow: see the rate note)

# 4. Reconcile, resolve, score.
go run ./cmd/ce graph
go run ./cmd/ce resolve
go run ./cmd/ce rescore

# 5. Look at what you have.
go run ./cmd/ce coverage

# 6. Serve it.
make api   # http://localhost:8080/v1/issues
```

`ce bootstrap` does steps 3 to 5 in the order spec 5.1 sets out and prints the
coverage report at the end. It takes hours on a cold database, mostly in Wikidata and
Open Food Facts.

## Layout

```
cmd/api/            HTTP server
cmd/worker/         River workers + periodic schedules
cmd/ce/             CLI: bootstrap, ingest, resolve, rescore, review, eval, export
internal/config/    env parsing
internal/db/        pgx pool + the named-query registry; SQL in db/queries/*.sql
internal/sources/   the Source contract, raw store, ingest runner
internal/sources/*/ one package per source (wikidata, sec, off, dol, echo, openfda, cpr, fec)
internal/resolve/   normalize(), the resolution tiers, the review queue
internal/graph/     ownership consensus + closure
internal/score/     the rubric, the formulas, personalisation, alternatives
internal/dedupe/    cross-source merge
internal/api/       handlers, DTOs, pagination, problem+json
internal/jobs/      River job types and workers
migrations/         goose migrations (also embedded in the binaries)
seed/               issues, categories, sources, the NAICS crosswalk
config/scoring.yaml every scoring constant, versioned with the scores
api/openapi.yaml    the API contract, kept in sync by a test
testdata/golden/    the hand-labelled evaluation sets
docs/source-notes.md each source's confirmed endpoint, terms, limits and quirks
```

## How a number gets to the API

```
fetch -> store raw -> parse -> upsert        (internal/sources, per source)
                                  |
            ownership ------------+------------ incidents
                 |                                  |
         consensus + closure                 party resolution
         (authority order,                   (identifier -> exact alias ->
          conflicts to review)                trigram -> review queue)
                 |                                  |
                 +------------ dedupe --------------+
                                  |
                              scoring
                 (rubric x status x recency, rolled up the
                  chain, size-normalised, percentile-ranked)
                                  |
                                API
```

Every stage is idempotent and re-runnable from the raw files. Re-running a source
over the same raw batch leaves the same database state; there is a test for it.

## Scoring, in one screen

An incident earns `points = rubric(severity) × status_multiplier × 2^(-age/5y)`.

Severity is the **highest** rubric rule that matches, computed from the record's own
fields, and `severity_basis` records which rule fired. Deaths, a criminal conviction,
a penalty at or above $100M, a forced-or-child-labor finding, or a million people
affected all make it a 5 (81 points). Status scales it: adjudicated and admitted 1.0,
settled 0.8, charged 0.6, allegation 0.3, dismissed and overturned 0 — still shown,
marked as such.

Points roll up the controlling chain. A franchisee's violation and an incident
predating the acquisition each count at 0.25. Asset managers are never ancestors, and
minority stakes are shown but not walked.

The total is divided by `max(1, sqrt(revenue in $B))` — a square root, so large
companies are not excused entirely — and the displayed 0-100 score is
`100 − percentile` within the same top-level industry. Higher is cleaner.

The user's weights apply last. Dealbreakers flag a company whatever its average.
Politics is reported factually and scored only against a stated `oppose_parties`.

Every constant is in `config/scoring.yaml` and stored with the scores it produced, so
any number can be reproduced from its `scoring_version`.

## Sources in this build

| Source | Covers | Credential |
| --- | --- | --- |
| wikidata | the ownership graph's breadth, identifiers | — |
| sec | CIK/ticker map, EX-21 subsidiaries (highest authority) | contact in `SEC_USER_AGENT` |
| off | grocery barcodes, brands, brand owners | — |
| cpr | federal corporate criminal cases since 1990 | — |
| echo | EPA pollution enforcement | — |
| openfda | food, drug and device recalls | — (a key raises limits) |
| osha | worker safety | **`DOL_API_KEY`** |
| whd | wage theft, child labor | **`DOL_API_KEY`** |
| fec | corporate PAC money by party | **`FEC_API_KEY`** |

`gleif`, `bcorp`, `cpsc`, `nhtsa` and `lda` are registered but have no adapter in this
build — they are the sources spec 8.4 says to cut first. **`docs/source-notes.md` is
the file to read before touching any adapter**: it records what each endpoint actually
is today, which ones moved, and which one is blocked on a credential.

## Configuration

| Variable | Default | Notes |
| --- | --- | --- |
| `DATABASE_URL` | — | required |
| `PORT` | `8080` | |
| `RAW_DIR` | `data/raw` | content-addressed raw files |
| `SEED_DIR` | `seed` | |
| `SCORING_CONFIG` | `config/scoring.yaml` | |
| `ADMIN_TOKEN` | — | admin routes fail closed without it |
| `MIGRATE_ON_START` | `false` | the API migrates at startup when true |
| `RATE_LIMIT_RPM` | `60` | per IP |
| `LOG_LEVEL` | `info` | |
| `SEC_USER_AGENT` | — | EDGAR rejects requests without a contact address |
| `DOL_API_KEY` | — | OSHA and WHD cannot run without it |
| `FEC_API_KEY` | — | |
| `SEC_MAX_REGISTRANTS` | all | bound a run |
| `DOL_MAX_ROWS` | `200000` | bound a run |
| `FEC_MAX_COMMITTEES` | `1500` | bound a run |
| `OFF_MIN_PRODUCTS` | `5` | brand threshold |
| `LLM_*` | disabled | phase 2 only; the API never calls an LLM |

## Testing

```sh
make test        # everything; integration tests skip with no database
make test-live   # probe the live source endpoints
make check       # fmt, vet, test
```

Integration tests create and drop a throwaway database per test. Point
`CE_TEST_DATABASE_URL` at a server they may do that on:

```sh
CE_TEST_DATABASE_URL="$DATABASE_URL" make test
```

With no URL set they start `postgres:16` through testcontainers, and with neither
available they skip rather than fail. Parser tests run off recorded fixtures in
`testdata/raw/` and never touch the network.

## The evaluation sets

`testdata/golden/` holds the two v1 sets from spec 8.1: 61 ownership chains (16 of
them with a recent ownership change) and 316 party matches drawn from real CPR and
ECHO rows.

**Every label is currently a draft.** They were assembled from primary sources with
links, which is as far as drafting goes; spec 8.1 says Austin reviews every label
before it counts. `ce eval` only counts labels marked `"reviewed": true`, and reports
the rest as drafts — so it fails today, by design, until the review happens. That is
the honest state: the accuracy backbone is in place and unverified.

```sh
go run ./cmd/ce eval              # both sets
go run ./cmd/ce eval --set party  # one
```

The bars are in `config/scoring.yaml`: 95% exact chains, 100% of conflicts flagged,
98% precision on automatic party matches.

## Deploying on the home server

```sh
# On the server, from ~/corpoethics:
cat > .env <<'EOF'
POSTGRES_PASSWORD=...
ADMIN_TOKEN=...
DB_BIND_ADDR=100.71.95.25     # the tailnet address, never a public one
API_BIND_ADDR=100.71.95.25
SEC_USER_AGENT=corpoethics (you@example.com)
FEC_API_KEY=...
DOL_API_KEY=...
EOF
chmod 600 .env
docker compose up -d --build
```

Postgres is published on the tailnet address only and is never exposed publicly. The
API listens on `8088` (8080 is taken on that host) and public traffic should reach it
only through a tunnel — Cloudflare Tunnel or Tailscale Funnel.

Back up `pg_dump` and `data/raw` off the machine nightly.

## Known gaps

- **OSHA and WHD cannot run yet.** DOL retired its open CSV catalog and moved the data
  behind an API key. The adapters are built and tested against the published schemas;
  they need `DOL_API_KEY` and a confirmation of the dataset names. Until then
  `labor.worker_safety` and `labor.wage_theft` have no data, and the API correctly
  reports `coverage: "none"` for them rather than a clean score.
- **Senate LDA answers 503**, so `politics.lobbying` has no working source even though
  `seed/issues.yaml` lists one. Re-probe before trusting lobbying numbers.
- **The evaluation-set labels are unreviewed**, so `ce eval` fails by design.
- **No adapter for gleif, bcorp, cpsc, nhtsa or lda.** All five are on the spec's cut
  list; the NHTSA bulk file is also gone (the API works but is per-vehicle).
- **The alternatives coverage gate measures the share of the user's weight that v1 can
  measure at all**, not of their total weight. Taken literally the spec's 70% rule
  would block every alternative for a user who weights any of the nine issues no v1
  source covers. The system-wide gap is still reported as
  `uncovered_weight_share`. See `coverableWeight` in `internal/api/report.go`.
- **SQL is hand-written against the files in `internal/db/queries/*.sql`** rather than
  generated. The files use sqlc's `-- name:` header convention and can be fed to
  `sqlc generate` unchanged, but the committed store is hand-written pgx, so the build
  needs no codegen step.
