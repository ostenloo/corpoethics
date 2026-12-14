-- +goose Up
-- Spec v6 §1.1: consumer-reachable ultimate parents.
-- Distinct ultimate parents (via ownership_closure) of:
--   1. every entity with at least one category tag in entity_categories,
--   2. every entity matched in any saved profile's profile_items,
--   3. every company on the public political map (both axes in company_political_positions).
CREATE MATERIALIZED VIEW consumer_parents AS
WITH consumer_entities AS (
  SELECT entity_id FROM entity_categories
  UNION
  SELECT entity_id FROM profile_items WHERE entity_id IS NOT NULL
  UNION
  SELECT entity_id FROM company_political_positions
  GROUP BY entity_id
  HAVING count(DISTINCT axis) = 2
),
ultimate AS (
  SELECT ce.entity_id AS member_id,
    coalesce(
      (SELECT c.ancestor_id
       FROM ownership_closure c
       WHERE c.descendant_id = ce.entity_id
         AND NOT EXISTS (
           SELECT 1 FROM ownership_closure up WHERE up.descendant_id = c.ancestor_id
         )
       ORDER BY c.depth DESC
       LIMIT 1),
      ce.entity_id
    ) AS parent_id
  FROM consumer_entities ce
)
SELECT parent_id AS entity_id,
       count(DISTINCT member_id)::int AS reach_count
FROM ultimate
GROUP BY parent_id;

CREATE UNIQUE INDEX consumer_parents_entity_idx ON consumer_parents (entity_id);

-- +goose Down
DROP MATERIALIZED VIEW IF EXISTS consumer_parents;
