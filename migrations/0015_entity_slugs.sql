-- +goose Up
-- Stable URL slugs for entities (/e/{slug}), with deterministic backfill that
-- gives the bare slug to Wikidata-backed parent companies before subsidiaries,
-- brands, or duplicate names, and a trigger so every new insert gets a unique slug.

ALTER TABLE entities ADD COLUMN slug text;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION entity_slugify(raw text) RETURNS text
LANGUAGE sql STABLE STRICT AS $$
  SELECT trim(both '-' FROM left(
    regexp_replace(
      regexp_replace(
        regexp_replace(
          lower(unaccent(raw)),
          '[''’`]', '', 'g'
        ),
        '\s+&\s+', ' and ', 'g'
      ),
      '[^a-z0-9]+', '-', 'g'
    ),
    80
  ));
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION entity_base_slug(raw text, entity_id uuid) RETURNS text
LANGUAGE plpgsql STABLE AS $$
DECLARE
  base text;
BEGIN
  base := entity_slugify(coalesce(raw, ''));
  IF base = '' THEN
    base := 'entity-' || substr(entity_id::text, 1, 8);
  ELSIF base ~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN
    base := 'e-' || base;
  END IF;
  RETURN base;
END;
$$;
-- +goose StatementEnd

-- Backfill pass 1: award the bare slug to the highest-priority entity for each base slug.
WITH ranked AS (
  SELECT e.id,
         entity_base_slug(e.name, e.id) AS base,
         row_number() OVER (
           PARTITION BY entity_base_slug(e.name, e.id)
           ORDER BY
             (e.wikidata_qid IS NOT NULL) DESC,
             CASE e.kind WHEN 'company' THEN 0 WHEN 'brand' THEN 1 WHEN 'product' THEN 2 ELSE 3 END ASC,
             EXISTS (SELECT 1 FROM ownership_closure c WHERE c.ancestor_id = e.id) DESC,
             NOT EXISTS (SELECT 1 FROM ownership_closure c WHERE c.descendant_id = e.id) DESC,
             (e.is_public IS TRUE) DESC,
             e.revenue_usd DESC NULLS LAST,
             e.updated_at ASC,
             e.id ASC
         ) AS rn
  FROM entities e
  WHERE e.slug IS NULL
)
UPDATE entities e
SET slug = r.base
FROM ranked r
WHERE e.id = r.id AND r.rn = 1;

CREATE UNIQUE INDEX entities_slug_idx ON entities (slug);

-- slug and its index are both brand new in this transaction, so the planner has no
-- statistics for the column. Pass 2 probes it once per colliding row; without stats
-- that lookup can be planned as a sequential scan over the whole table, which turns
-- a sub-second loop into a table-locking stall. Costs milliseconds, prevents that.
ANALYZE entities;

-- Backfill pass 2: give every remaining entity a "-N" suffix.
--
-- This is deliberately set-based. The original did it with a per-row cursor that
-- probed `WHERE slug = cand` one candidate at a time; that is ~11k individually
-- planned lookups, and if the planner picks a seq scan for them it degrades by
-- more than 100x and holds ACCESS EXCLUSIVE on entities while it does. Two set
-- operations per round let the planner hash-join instead, which it costs reliably.
--
-- Priority ordering is intentionally omitted here: pass 1 already decided who wins
-- the bare slug, so the order suffixes are handed out in is cosmetic.
-- +goose StatementBegin
DO $$
DECLARE
  bumped bigint;
  guard  int := 0;
BEGIN
  CREATE TEMP TABLE _slug_pending ON COMMIT DROP AS
  SELECT e.id,
         entity_base_slug(e.name, e.id) AS base,
         row_number() OVER (
           PARTITION BY entity_base_slug(e.name, e.id)
           ORDER BY e.id
         ) + 1 AS n
  FROM entities e
  WHERE e.slug IS NULL;

  ALTER TABLE _slug_pending ADD COLUMN cand text;
  UPDATE _slug_pending SET cand = base || '-' || n::text;
  CREATE INDEX ON _slug_pending (cand);
  ANALYZE _slug_pending;

  -- Bump any candidate that collides with a slug pass 1 already handed out (an
  -- entity whose own name ended in that number) or with another pending candidate.
  -- Each round strictly reduces collisions, so this converges in a few passes.
  LOOP
    guard := guard + 1;
    IF guard > 100 THEN
      RAISE EXCEPTION 'slug disambiguation did not converge after % rounds', guard - 1;
    END IF;

    WITH dup AS (
      SELECT f.id
        FROM _slug_pending f
        JOIN entities e ON e.slug = f.cand
      UNION
      SELECT f.id
        FROM (SELECT id, row_number() OVER (PARTITION BY cand ORDER BY id) AS rk
                FROM _slug_pending) f
       WHERE f.rk > 1
    )
    UPDATE _slug_pending f
       SET n = f.n + 1,
           cand = f.base || '-' || (f.n + 1)::text
      FROM dup
     WHERE dup.id = f.id;

    GET DIAGNOSTICS bumped = ROW_COUNT;
    EXIT WHEN bumped = 0;
  END LOOP;

  UPDATE entities e SET slug = f.cand FROM _slug_pending f WHERE f.id = e.id;
END $$;
-- +goose StatementEnd

ALTER TABLE entities
  ALTER COLUMN slug SET NOT NULL,
  ADD CONSTRAINT entities_slug_nonempty CHECK (slug <> '');

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION entities_assign_slug() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
  base text;
  cand text;
  n    int := 2;
BEGIN
  IF NEW.id IS NULL THEN
    NEW.id := gen_random_uuid();
  END IF;
  IF NEW.slug IS NULL OR NEW.slug = '' THEN
    base := entity_base_slug(NEW.name, NEW.id);
    PERFORM pg_advisory_xact_lock(hashtext('entity_slug:' || base));
    cand := base;
    WHILE EXISTS (SELECT 1 FROM entities WHERE slug = cand) LOOP
      cand := base || '-' || n::text;
      n := n + 1;
    END LOOP;
    NEW.slug := cand;
  END IF;
  RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER entities_assign_slug_trg
  BEFORE INSERT ON entities
  FOR EACH ROW
  EXECUTE FUNCTION entities_assign_slug();

-- +goose Down
DROP TRIGGER IF EXISTS entities_assign_slug_trg ON entities;
DROP FUNCTION IF EXISTS entities_assign_slug();
ALTER TABLE entities DROP CONSTRAINT IF EXISTS entities_slug_nonempty;
DROP INDEX IF EXISTS entities_slug_idx;
DROP FUNCTION IF EXISTS entity_base_slug(text, uuid);
DROP FUNCTION IF EXISTS entity_slugify(text);
ALTER TABLE entities DROP COLUMN IF EXISTS slug;
