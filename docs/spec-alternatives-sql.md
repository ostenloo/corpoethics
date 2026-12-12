# Spec: choose alternatives in SQL, not in Go

**For:** a coding agent working in the corpoethics Go API (`internal/api/`, `internal/db/`, `internal/report/`).
**Replaces:** the candidate-pool half of `computeReport` in `internal/api/report.go`.
**Read first:** `internal/api/report.go` (`computeReport`, roughly lines 82–440), `internal/db/queries/entities.sql` (`EntitiesInCategories`), `internal/db/queries/ownership.sql` (`UltimateParentsOfMany`), `internal/db/queries/scores.sql` (`ScoresForEntities`), `internal/report/report.go` (`Compute`, `buildCompanyScore`, the swap ranking around line 550), `config/scoring.yaml` §`alternatives`.

---

## 0. Why

`GET /v1/profiles/{id}/report` takes **2.4–3.9 s** against ~6 ms for the whole 455-company public map. Measured on the live box, 12 Dec 2026, five consecutive calls:

```
/v1/profiles/{id}/report   3675 3693 3783 3797 3931 ms   →  43 KB
/v1/politics/map                                  6 ms   → 145 KB
```

The cost is the candidate pool. For each of the reader's products, `computeReport`:

1. calls `EntitiesInCategories(codes)` — **every** entity in **every** category the product belongs to;
2. unions all of those into `allIDSet`;
3. carries that set through four batched queries — `UltimateParentsOfMany`, `GetEntities`, `ScoresForEntities`, `CompanyPoliticalPositionsForEntities`;
4. maps each peer to its ultimate parent, dedupes, applies the coverage filter and computes a personal score **in Go**;
5. hands the survivors to `report.Compute`, which **sorts and keeps the top 5**.

Category sizes make step 1 brutal:

| Category | Entities |
|---|---:|
| `grocery` | 44,328 |
| `grocery.snacks` | 16,219 |
| `grocery.cereal` | 14,247 |
| `grocery.produce` | 12,305 |
| `grocery.dairy` | 11,000 |

A six-product report with one grocery item pulls tens of thousands of entities and roughly `44,328 × 13` score rows out of the 5.89M-row `entity_issue_scores`, to keep **five companies per product**.

**Already done (12 Dec 2026, commit `0020360`), do not redo:** `/v1/profiles/{id}/map` no longer resolves alternatives at all, via `reportOpts{withAlternatives: false}`. The map shows no swaps (spec-v4 D1), so it never needed them. That took the map endpoint from 2,416–3,799 ms to **8–10 ms**. This spec is about the path that genuinely needs candidates: `/report`, behind `/r/{id}`.

Also already done in the same commit: `/map?report=` is `private, max-age=300, stale-while-revalidate=3600` rather than `no-store` (supersedes spec-v4 D7), so a reload no longer recomputes. `/r/{id}` is **not** cached and is out of scope here — fix the computation first, then decide.

---

## 1. Decisions

| # | Decision |
|---|---|
| A1 | The candidate pool is selected and ranked **in one SQL query per product**, returning at most `limit` rows. Go stops seeing the pool at all. |
| A2 | Dedupe by **ultimate parent happens in SQL**, before any score is read. This is the single biggest cut: 44,328 category members collapse to the few thousand groups that actually control them. |
| A3 | The ranking key stays exactly what `report.Compute` uses today, so output must not move: **values mode** ranks by personal score descending, then name ascending; **politics mode** ranks by closeness to the reader's position descending. Both are computed in SQL. |
| A4 | The 70%-coverage rule (`alternatives.min_coverage_share`) is applied in SQL, in the same `HAVING`. |
| A5 | **The pool uses the most specific category the product belongs to, not every category.** Today `codes` is all of them, so a snack pulls all 44,328 of `grocery` as well as the 16,219 of `grocery.snacks`. See §5 — this is a behaviour change and needs Austin's sign-off. |
| A6 | `report.Compute` keeps its own `len(cands) > 5` truncation as a backstop. SQL returning fewer rows must not change the payload shape. |
| A7 | No new table and no materialized view. If SQL alone cannot hit the target, stop and report the measurements rather than adding a denormalized candidate table. |

---

## 2. Files

| File | Change |
|---|---|
| `internal/db/queries/scores.sql` | New `-- name: RankedAlternatives`. |
| `internal/db/store_*.go` (wherever `ScoresForEntities` lives) | New hand-written pgx method `RankedAlternatives`. |
| `internal/api/report.go` | Replace the `itemPools` peer loop and the `candInputs` loop with one call per product. |
| `migrations/00NN_alternatives_idx.sql` | New covering index, §4. |
| `config/scoring.yaml` | Nothing — `alternatives.limit` and `min_coverage_share` are already there. |
| `internal/api/report_test.go` | New tests, §6. |

---

## 3. The query

One row per candidate ultimate parent, already ranked and truncated.

**Inputs:** `$1` category code, `$2` the reader's issue codes with weight > 0, `$3` the matching weights, `$4` the product's own ultimate parent (excluded), `$5` `min_coverage_share`, `$6` `limit`, `$7`/`$8` the reader's `economy`/`choices` (NULL in values mode), `$9` the mode.

```sql
-- name: RankedAlternatives
WITH weights AS (
  SELECT unnest($2::text[]) AS issue_code, unnest($3::numeric[]) AS weight
),
pool AS (
  -- A2: collapse the category to controlling groups before touching any score.
  SELECT DISTINCT coalesce(
    (SELECT c.ancestor_id FROM ownership_closure c
      WHERE c.descendant_id = ec.entity_id
        AND NOT EXISTS (SELECT 1 FROM ownership_closure up
                         WHERE up.descendant_id = c.ancestor_id)
      ORDER BY c.depth DESC LIMIT 1),
    ec.entity_id) AS entity_id
  FROM entity_categories ec
  WHERE ec.category_code = $1
),
scored AS (
  SELECT p.entity_id,
         sum(s.display_score * w.weight) FILTER (
           WHERE s.coverage <> 'none' AND s.display_score IS NOT NULL)
           / nullif(sum(w.weight) FILTER (
           WHERE s.coverage <> 'none' AND s.display_score IS NOT NULL), 0) AS values_score,
         count(*) FILTER (
           WHERE s.coverage <> 'none' AND s.display_score IS NOT NULL)::numeric
           / nullif(count(*), 0) AS covered_share
  FROM pool p
  JOIN weights w ON true
  LEFT JOIN entity_issue_scores s
    ON s.entity_id = p.entity_id AND s.issue_code = w.issue_code
  WHERE p.entity_id <> $4
  GROUP BY p.entity_id
)
SELECT e.id, e.slug, e.name, sc.values_score,
       pe.position AS economy, pc.position AS choices
FROM scored sc
JOIN entities e ON e.id = sc.entity_id
LEFT JOIN company_political_positions pe
  ON pe.entity_id = sc.entity_id AND pe.axis = 'economy'
LEFT JOIN company_political_positions pc
  ON pc.entity_id = sc.entity_id AND pc.axis = 'choices'
WHERE sc.covered_share >= $5
  AND e.name <> ''
  AND ($9 <> 'politics' OR pe.position IS NOT NULL OR pc.position IS NOT NULL)
ORDER BY
  CASE WHEN $9 = 'politics'
       THEN -sqrt(power(coalesce(pe.position, 0) - $7, 2)
                + power(coalesce(pc.position, 0) - $8, 2))
       ELSE sc.values_score END DESC NULLS LAST,
  e.name ASC
LIMIT $6;
```

**Both halves of A3 were checked against the code before this spec was written, so build on them:**

- `company_political_positions (entity_id, axis, position, …)` is correct as written — see `CompanyPoliticalPositionsForEntities` in `internal/db/queries/politics.sql`.
- `Config.PersonalScore` (`internal/score/personal.go:29`) is exactly `weightedSum / coveredWeight` over issues with `weight > 0`, `coverage <> 'none'` and a non-NULL `display_score`, returning NULL when nothing is covered. The `scored` CTE above reproduces it term for term. Dealbreakers (`DealbreakerHits`) are a separate mechanism and play no part in candidate ranking.
- The coverage gate in `computeReport` counts **issues**, not weight: `covered / weightedIssues`. `covered_share` above is the same count ratio. Do not "fix" it to the weight-based `CoveredWeightShare` that `PersonalScore` also returns — that is a different number used elsewhere.

If any of these turns out not to hold on the branch you are working from, **stop and report it** rather than adjusting the ranking: silently changing which alternatives readers see is worse than a slow page.

---

## 4. Index

`entity_issue_scores` is `PRIMARY KEY (entity_id, issue_code)`, so the join above is an index lookup per `(entity, issue)` pair. The remaining scan is `entity_categories` by `category_code`, already covered by `entity_categories_code_idx`, and the `ownership_closure` correlated subquery, covered by `ownership_closure_desc_idx`.

Add only if `EXPLAIN (ANALYZE, BUFFERS)` shows it is needed:

```sql
CREATE INDEX entity_issue_scores_entity_covering_idx
  ON entity_issue_scores (entity_id, issue_code)
  INCLUDE (display_score, coverage);
```

**Run the migration against a scratch copy first.** `ALTER TABLE`/`CREATE INDEX` on this database took the site down for 19 minutes on 10 Dec (see `docs/status-2026-12-10.md` §6.1). Use `CREATE INDEX CONCURRENTLY`, outside a transaction, and note that goose needs `-- +goose NO TRANSACTION` for it.

---

## 5. The category question (A5)

`CategoriesForEntity` returns `ORDER BY c.code`, and `computeReport` uses `cats[0]` for the displayed label while passing **all** codes to `EntitiesInCategories`. Two consequences:

- `grocery` sorts before `grocery.snacks`, so a snack is labelled with the **broad** shelf, not the specific one. That looks like a bug independent of performance.
- The pool is the union, so the specific category never narrows anything.

Proposed: pick the **longest** code (most dots = most specific) for both the label and the pool. This changes which alternatives readers see — a bagged-salad brand would be compared against `grocery.produce` rather than all of `grocery`. Arguably more useful, definitely different. **Do not ship this without Austin's explicit yes**, and ship it as its own commit so it can be reverted alone.

---

## 6. Tests

Go, in `internal/api/report_test.go` against the test database (skips without `CE_TEST_DATABASE_URL`):

1. **Parity.** Seed a category with ~50 entities across several ultimate parents, with known scores. Assert the new query returns the same ordered entity ids as the current Go path for both `values` and `politics` mode. This is the test that matters; write it first, against the old code, and keep it green across the change.
2. **Dedupe.** Two brands under one parent yield **one** candidate.
3. **Self-exclusion.** The product's own ultimate parent never appears.
4. **Coverage gate.** An entity covered on 2 of 4 weighted issues is excluded at `min_coverage_share: 0.70`; one covered on 3 of 4 is kept.
5. **Empty weights.** A reader with no weighted issues gets candidates rather than a divide-by-zero.
6. **Politics mode.** An entity with no position is excluded; ordering is by distance from the reader.

Playwright: the existing `/r/{id}` assertions in `web/tests/e2e.spec.ts` must pass untouched. If one needs changing, the ranking moved — stop.

---

## 7. Done when

- `GET /v1/profiles/{id}/report` is **under 300 ms** for the six-product profile that takes 3.7 s today, measured the same way (five consecutive calls from inside `corpoethics-web-1`).
- The `slow request` WARN for `/v1/profiles/` stops appearing in `docker logs corpoethics-api-1`.
- Test 1 passes: the alternatives shown to a reader are **the same companies in the same order** as before.
- `go test ./...`, `make vet`, and the Playwright suite are green.
- `ce eval` is no worse than before the change (it fails by design today — compare the numbers, not the exit code).

---

## 8. Out of scope

- Caching `/r/{id}` responses. Fix the computation first.
- The `needs_review` queue, `osha`, and everything else in `docs/status-2026-12-10.md` §5.
- Any new table, materialized view, or precomputed candidate store (A7).
- Changing `min_score_gain`, `limit`, or how swaps are worded.
