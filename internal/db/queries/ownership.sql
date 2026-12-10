-- name: UpsertOwnershipEdge
INSERT INTO ownership_edges (child_id, parent_id, relation, stake_pct, valid_from,
                             valid_to, source_id, source_record_id, raw_file_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (child_id, parent_id, relation, source_id, valid_from) DO UPDATE SET
  stake_pct   = EXCLUDED.stake_pct,
  valid_to    = EXCLUDED.valid_to,
  raw_file_id = coalesce(EXCLUDED.raw_file_id, ownership_edges.raw_file_id)
RETURNING id;

-- name: RefreshConsensus
REFRESH MATERIALIZED VIEW CONCURRENTLY ownership_consensus;

-- name: RefreshConsensusBlocking
REFRESH MATERIALIZED VIEW ownership_consensus;

-- name: DeleteClosure
DELETE FROM ownership_closure;

-- name: BuildClosureSeed
-- Depth-1 seed for level-by-level BFS closure. Expanding one depth at a time with
-- ON CONFLICT DO NOTHING avoids exponential path blowup on dense DAGs and cycles
-- while preserving shortest-path-first, highest-effective-stake semantics (5.2).
-- An explicit minority stake at the same or higher authority suppresses a stake-less
-- duplicate edge (e.g. Wikidata P127 16% stake paired with stake-less P1830).
INSERT INTO ownership_closure (ancestor_id, descendant_id, depth, path, effective_stake, acquired_on)
SELECT DISTINCT ON (c.parent_id, c.child_id)
       c.parent_id,
       c.child_id,
       1::smallint,
       ARRAY[c.parent_id, c.child_id]::uuid[],
       coalesce(c.stake_pct, 100) / 100.0,
       c.valid_from
FROM ownership_consensus c
WHERE c.chosen
  AND NOT EXISTS (
    SELECT 1 FROM ownership_consensus m
    WHERE m.child_id = c.child_id AND m.parent_id = c.parent_id
      AND NOT m.controlling AND m.authority >= c.authority
  )
ORDER BY c.parent_id, c.child_id, (coalesce(c.stake_pct, 100) / 100.0) DESC;

-- name: BuildClosureStep
INSERT INTO ownership_closure (ancestor_id, descendant_id, depth, path, effective_stake, acquired_on)
SELECT DISTINCT ON (w.ancestor_id, p.child_id)
       w.ancestor_id,
       p.child_id,
       $1::smallint,
       w.path || p.child_id,
       w.effective_stake * coalesce(p.stake_pct, 100) / 100.0,
       greatest(w.acquired_on, p.valid_from)
FROM ownership_closure w
JOIN ownership_consensus p ON p.parent_id = w.descendant_id AND p.chosen
WHERE w.depth = ($1::smallint - 1)
  AND NOT (p.child_id = ANY(w.path))
  AND NOT EXISTS (
    SELECT 1 FROM ownership_consensus m
    WHERE m.child_id = p.child_id AND m.parent_id = p.parent_id
      AND NOT m.controlling AND m.authority >= p.authority
  )
ORDER BY w.ancestor_id, p.child_id,
         (w.effective_stake * coalesce(p.stake_pct, 100) / 100.0) DESC
ON CONFLICT (ancestor_id, descendant_id) DO NOTHING;

-- name: CycleChildren
-- A node reachable from itself: the closure walk refused to revisit it, so the cycle
-- is reported here for review (5.2).
SELECT DISTINCT p.child_id
FROM ownership_consensus p
JOIN ownership_closure c
  ON c.ancestor_id = p.child_id AND c.descendant_id = p.parent_id
WHERE p.chosen;

-- name: ConflictChildren
-- Children where at least two distinct sources disagree on the current controlling
-- parent (5.2). Single-source multi-parent claims still carry conflict = true on the
-- consensus view without flooding review_queue.
SELECT c.child_id
FROM ownership_consensus c, LATERAL unnest(c.sources) AS src
WHERE c.conflict AND c.controlling
GROUP BY c.child_id
HAVING count(DISTINCT src) > 1;

-- name: ConsensusForChild
SELECT parent_id, relation, stake_pct, valid_from, controlling, authority, sources, chosen, conflict
FROM ownership_consensus WHERE child_id = $1
ORDER BY chosen DESC, authority DESC;

-- name: Lineage
-- Ordered chain from the entity up to its ultimate parent (GET /lineage).
-- Uses an index lookup on ownership_consensus_child_idx at each hop, collapses
-- multiple relations for the same (child, parent) pair (e.g. subsidiary +
-- product_of), and selects one primary controlling parent per rung while
-- preserving the conflict flag.
WITH RECURSIVE up AS (
  SELECT $1::uuid AS child_id, p.parent_id, p.relation, p.stake_pct, p.valid_from,
         p.sources, p.conflict, 1 AS depth, ARRAY[$1::uuid, p.parent_id]::uuid[] AS path
  FROM (
    SELECT c.parent_id,
           (array_agg(c.relation ORDER BY CASE c.relation
              WHEN 'subsidiary' THEN 1
              WHEN 'brand_of'   THEN 2
              WHEN 'product_of' THEN 3
              ELSE 4 END))[1] AS relation,
           max(c.stake_pct) AS stake_pct,
           max(c.valid_from) AS valid_from,
           max(c.authority) AS authority,
           count(DISTINCT c.relation) AS edge_count,
           bool_or(c.conflict) AS conflict,
           array_agg(DISTINCT src) AS sources,
           min(CASE c.relation
              WHEN 'subsidiary' THEN 1
              WHEN 'brand_of'   THEN 2
              WHEN 'product_of' THEN 3
              ELSE 4 END) AS rel_rank
    FROM ownership_consensus c, LATERAL unnest(c.sources) AS src
    WHERE c.child_id = $1 AND c.chosen
      AND NOT EXISTS (
        SELECT 1 FROM ownership_consensus m
        WHERE m.child_id = c.child_id AND m.parent_id = c.parent_id
          AND NOT m.controlling AND m.authority >= c.authority
      )
    GROUP BY c.parent_id
    ORDER BY authority DESC,
             coalesce(array_length(array_agg(DISTINCT src), 1), 0) DESC,
             edge_count DESC,
             valid_from DESC NULLS LAST,
             rel_rank ASC,
             stake_pct DESC NULLS LAST,
             c.parent_id
    LIMIT 1
  ) p
  UNION ALL
  SELECT up.parent_id, p.parent_id, p.relation, p.stake_pct, p.valid_from,
         p.sources, p.conflict, up.depth + 1, up.path || p.parent_id
  FROM up
  CROSS JOIN LATERAL (
    SELECT c.parent_id,
           (array_agg(c.relation ORDER BY CASE c.relation
              WHEN 'subsidiary' THEN 1
              WHEN 'brand_of'   THEN 2
              WHEN 'product_of' THEN 3
              ELSE 4 END))[1] AS relation,
           max(c.stake_pct) AS stake_pct,
           max(c.valid_from) AS valid_from,
           max(c.authority) AS authority,
           count(DISTINCT c.relation) AS edge_count,
           bool_or(c.conflict) AS conflict,
           array_agg(DISTINCT src) AS sources,
           min(CASE c.relation
              WHEN 'subsidiary' THEN 1
              WHEN 'brand_of'   THEN 2
              WHEN 'product_of' THEN 3
              ELSE 4 END) AS rel_rank
    FROM ownership_consensus c, LATERAL unnest(c.sources) AS src
    WHERE c.child_id = up.parent_id AND c.chosen
      AND NOT (c.parent_id = ANY(up.path))
      AND NOT EXISTS (
        SELECT 1 FROM ownership_consensus m
        WHERE m.child_id = c.child_id AND m.parent_id = c.parent_id
          AND NOT m.controlling AND m.authority >= c.authority
      )
    GROUP BY c.parent_id
    ORDER BY authority DESC,
             coalesce(array_length(array_agg(DISTINCT src), 1), 0) DESC,
             edge_count DESC,
             valid_from DESC NULLS LAST,
             rel_rank ASC,
             stake_pct DESC NULLS LAST,
             c.parent_id
    LIMIT 1
  ) p
  WHERE up.depth < $2
)
SELECT up.depth, up.parent_id, e.slug, e.name, e.kind::text, up.relation, up.stake_pct,
       up.valid_from, up.sources, up.conflict
FROM up JOIN entities e ON e.id = up.parent_id
ORDER BY up.depth;

-- name: MinorityOwners
-- Shown in the lineage as "partly owned by", never walked for roll-up (5.2).
SELECT c.parent_id, e.slug, e.name, e.kind::text, c.relation, c.stake_pct, c.valid_from, c.sources
FROM ownership_consensus c
JOIN entities e ON e.id = c.parent_id
WHERE c.child_id = $1 AND NOT c.controlling
ORDER BY c.stake_pct DESC NULLS LAST;

-- name: UltimateParent
SELECT coalesce(
  (SELECT c.ancestor_id FROM ownership_closure c
   WHERE c.descendant_id = $1
     AND NOT EXISTS (SELECT 1 FROM ownership_closure up WHERE up.descendant_id = c.ancestor_id)
   ORDER BY c.depth DESC LIMIT 1),
  $1);

-- name: Subsidiaries
SELECT c.descendant_id, e.slug, e.name, e.kind::text, c.depth, c.effective_stake, c.acquired_on
FROM ownership_closure c
JOIN entities e ON e.id = c.descendant_id
WHERE c.ancestor_id = $1 AND c.depth <= $2
  AND ($3::uuid IS NULL OR c.descendant_id > $3)
ORDER BY c.descendant_id
LIMIT $4;

-- name: DescendantsOf
SELECT descendant_id, depth, effective_stake, acquired_on
FROM ownership_closure WHERE ancestor_id = $1;

-- name: AncestorsOf
SELECT ancestor_id, depth FROM ownership_closure WHERE descendant_id = $1;

-- name: AncestorsOfMany
SELECT DISTINCT ancestor_id FROM ownership_closure WHERE descendant_id = ANY($1::uuid[]);

-- name: EdgeCountsBySource
SELECT s.name, count(*) FROM ownership_edges e JOIN sources s ON s.id = e.source_id
GROUP BY s.name ORDER BY s.name;

-- name: ClosureSize
SELECT count(*) FROM ownership_closure;

-- name: DescendantsOfMany
SELECT ancestor_id, descendant_id, depth, effective_stake, acquired_on
FROM ownership_closure WHERE ancestor_id = ANY($1::uuid[]);

-- name: USUniverseFlags
-- Whether each entity sits inside the universe of the v1 incident sources, which are
-- all US federal enforcement datasets (6.4). `direct` means we know the source would
-- have covered it; the inferred flags mean absence of incidents is weak evidence.
SELECT e.id,
       (e.country = 'US') AS direct_us,
       EXISTS (SELECT 1 FROM entity_identifiers i
               WHERE i.entity_id = e.id
                 AND i.scheme IN ('cik', 'fec_committee', 'lda_client')) AS us_registrant,
       EXISTS (SELECT 1 FROM ownership_closure c
               JOIN entities d ON d.id = c.descendant_id
               WHERE c.ancestor_id = e.id AND d.country = 'US') AS us_descendant
FROM entities e WHERE e.id = ANY($1::uuid[]);

-- name: UltimateParentsOfMany
-- The top of each entity's controlling chain, in one round trip. An entity with no
-- ancestors is its own ultimate parent.
SELECT e.id,
  coalesce(
    (SELECT c.ancestor_id FROM ownership_closure c
     WHERE c.descendant_id = e.id
       AND NOT EXISTS (SELECT 1 FROM ownership_closure up WHERE up.descendant_id = c.ancestor_id)
     ORDER BY c.depth DESC LIMIT 1),
    e.id)
FROM entities e WHERE e.id = ANY($1::uuid[]);
