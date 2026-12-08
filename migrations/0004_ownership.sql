-- +goose Up
-- authority order for a current parent (5.2): SEC EX-21 > GLEIF L2 > Wikidata > Open Food Facts
ALTER TABLE sources ADD COLUMN ownership_authority smallint NOT NULL DEFAULT 0;

CREATE TABLE ownership_edges (
  id               bigserial PRIMARY KEY,
  child_id         uuid NOT NULL REFERENCES entities ON DELETE CASCADE,
  parent_id        uuid NOT NULL REFERENCES entities ON DELETE CASCADE,
  relation         text NOT NULL CHECK (relation IN ('subsidiary','brand_of','product_of','stake')),
  stake_pct        numeric CHECK (stake_pct BETWEEN 0 AND 100),
  valid_from       date,
  valid_to         date,
  source_id        smallint NOT NULL REFERENCES sources,
  source_record_id text NOT NULL,
  raw_file_id      bigint REFERENCES raw_files,
  CHECK (child_id <> parent_id),
  UNIQUE (child_id, parent_id, relation, source_id, valid_from)
);
CREATE INDEX ownership_edges_child_idx  ON ownership_edges (child_id);
CREATE INDEX ownership_edges_parent_idx ON ownership_edges (parent_id);

-- an edge controls when relation is subsidiary/brand_of/product_of with no stake, or stake > 50 (5.2)
CREATE FUNCTION edge_controls(relation text, stake_pct numeric) RETURNS bool
  LANGUAGE sql IMMUTABLE AS $$
    SELECT (relation IN ('subsidiary','brand_of','product_of') AND stake_pct IS NULL)
        OR (stake_pct IS NOT NULL AND stake_pct > 50)
  $$;

-- one row per (child,parent,relation): which sources agree, chosen dates, conflict flag (5.2).
-- Asset managers (kind = 'fund') are never ancestors, so they never reach consensus.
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
         -- chosen date comes from the highest-authority source that supplied one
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

-- current controlling chain only; rebuilt and swapped in atomically after every ownership ingest (5.2)
CREATE TABLE ownership_closure (
  ancestor_id      uuid NOT NULL REFERENCES entities ON DELETE CASCADE,
  descendant_id    uuid NOT NULL REFERENCES entities ON DELETE CASCADE,
  depth            smallint NOT NULL,
  path             uuid[] NOT NULL,
  effective_stake  numeric,
  acquired_on      date,
  PRIMARY KEY (ancestor_id, descendant_id)
);
CREATE INDEX ownership_closure_desc_idx ON ownership_closure (descendant_id);

-- +goose Down
DROP TABLE ownership_closure;
DROP MATERIALIZED VIEW ownership_consensus;
DROP FUNCTION edge_controls(text, numeric);
DROP TABLE ownership_edges;
ALTER TABLE sources DROP COLUMN ownership_authority;
