-- +goose Up
-- Pick exactly one controlling parent per child.
--
-- The previous definition marked an edge `chosen` when it was controlling and its
-- authority equalled the child's best authority. Wikidata supplies the overwhelming
-- majority of edges (118,780 of 177,605) and they all carry the same authority, so
-- every tied claim won at once: 4,675 children (4.0%) ended up with more than one
-- chosen parent, one with fifteen. The closure then held several ancestor paths and
-- the "ultimate parent" shown to a reader was whichever path happened to sort first.
--
-- That is how Pepsi and Gatorade came to be owned by Szentkirályi Hungary, a bottler
-- that licenses them, which rolls up to Mattoni 1873 - while the correct parent,
-- PepsiCo, sat in the same table marked equally chosen.
--
-- Ties are now broken deterministically:
--   1. authority          - SEC EX-21 > GLEIF > Wikidata > Open Food Facts, unchanged
--   2. corroboration      - more sources naming the same parent wins
--   3. relation strength  - subsidiary > brand_of > stake > product_of
--   4. larger stake
--   5. parent_id          - arbitrary but stable, so refreshes do not flip
--
-- Step 3 is what demotes the bottlers: Wikidata's product_of conflates "manufactured
-- by" with "owned by". product_of is kept controlling rather than excluded, because
-- 1,080 children reach their only parent through it and would otherwise be orphaned;
-- it simply loses to any stronger claim.
--
-- `conflict` is unchanged and still flags every child with more than one controlling
-- parent, so disagreement stays visible instead of being hidden by the tie-break.

DROP MATERIALIZED VIEW ownership_consensus;

CREATE MATERIALIZED VIEW ownership_consensus AS
WITH current_edges AS (
  SELECT e.child_id, e.parent_id, e.relation, e.stake_pct, e.valid_from,
         s.name AS source_name, s.ownership_authority AS authority,
         edge_controls(e.relation, e.stake_pct) AS controls
  FROM ownership_edges e
  JOIN sources  s ON s.id = e.source_id
  JOIN entities p ON p.id = e.parent_id
  WHERE e.valid_to IS NULL AND p.kind <> 'fund'
),
agreed AS (
  SELECT child_id, parent_id, relation,
         max(authority)                                    AS authority,
         array_agg(DISTINCT source_name)                   AS sources,
         max(stake_pct)                                    AS stake_pct,
         (array_agg(valid_from ORDER BY authority DESC, valid_from DESC NULLS LAST))[1] AS valid_from,
         bool_or(controls)                                 AS controlling
  FROM current_edges
  GROUP BY child_id, parent_id, relation
),
ranked AS (
  SELECT a.child_id, a.parent_id, a.relation,
         row_number() OVER (
           PARTITION BY a.child_id
           ORDER BY a.authority DESC,
                    coalesce(array_length(a.sources, 1), 0) DESC,
                    CASE a.relation
                      WHEN 'subsidiary' THEN 0
                      WHEN 'brand_of'   THEN 1
                      WHEN 'stake'      THEN 2
                      ELSE 3
                    END,
                    a.stake_pct DESC NULLS LAST,
                    a.parent_id
         ) AS rn
  FROM agreed a
  WHERE a.controlling
),
disputed AS (
  SELECT child_id FROM agreed WHERE controlling
  GROUP BY child_id HAVING count(DISTINCT parent_id) > 1
)
SELECT a.child_id, a.parent_id, a.relation, a.stake_pct, a.valid_from,
       a.controlling, a.authority, a.sources,
       coalesce(r.rn = 1, false) AS chosen,
       (d.child_id IS NOT NULL)  AS conflict
FROM agreed a
LEFT JOIN ranked   r ON r.child_id = a.child_id
                    AND r.parent_id = a.parent_id
                    AND r.relation  = a.relation
LEFT JOIN disputed d ON d.child_id = a.child_id;

CREATE UNIQUE INDEX ownership_consensus_uniq  ON ownership_consensus (child_id, parent_id, relation);
CREATE INDEX ownership_consensus_child_idx    ON ownership_consensus (child_id) WHERE chosen;
CREATE INDEX ownership_consensus_parent_idx   ON ownership_consensus (parent_id) WHERE chosen;

-- +goose Down
DROP MATERIALIZED VIEW ownership_consensus;

CREATE MATERIALIZED VIEW ownership_consensus AS
WITH current_edges AS (
  SELECT e.child_id, e.parent_id, e.relation, e.stake_pct, e.valid_from,
         s.name AS source_name, s.ownership_authority AS authority,
         edge_controls(e.relation, e.stake_pct) AS controls
  FROM ownership_edges e
  JOIN sources  s ON s.id = e.source_id
  JOIN entities p ON p.id = e.parent_id
  WHERE e.valid_to IS NULL AND p.kind <> 'fund'
),
agreed AS (
  SELECT child_id, parent_id, relation,
         max(authority)                                   AS authority,
         array_agg(DISTINCT source_name)                   AS sources,
         max(stake_pct)                                    AS stake_pct,
         (array_agg(valid_from ORDER BY authority DESC, valid_from DESC NULLS LAST))[1] AS valid_from,
         bool_or(controls)                                 AS controlling
  FROM current_edges
  GROUP BY child_id, parent_id, relation
),
best AS (
  SELECT child_id, max(authority) AS top_authority
  FROM agreed WHERE controlling GROUP BY child_id
),
disputed AS (
  SELECT child_id FROM agreed WHERE controlling
  GROUP BY child_id HAVING count(DISTINCT parent_id) > 1
)
SELECT a.child_id, a.parent_id, a.relation, a.stake_pct, a.valid_from,
       a.controlling, a.authority, a.sources,
       (a.controlling AND a.authority = b.top_authority) AS chosen,
       (d.child_id IS NOT NULL)                          AS conflict
FROM agreed a
LEFT JOIN best     b ON b.child_id = a.child_id
LEFT JOIN disputed d ON d.child_id = a.child_id;

CREATE UNIQUE INDEX ownership_consensus_uniq  ON ownership_consensus (child_id, parent_id, relation);
CREATE INDEX ownership_consensus_child_idx    ON ownership_consensus (child_id) WHERE chosen;
CREATE INDEX ownership_consensus_parent_idx   ON ownership_consensus (parent_id) WHERE chosen;
