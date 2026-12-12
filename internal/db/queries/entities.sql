-- name: UpsertEntityByQID
INSERT INTO entities (kind, name, wikidata_qid, country, website, description,
                      revenue_usd, revenue_year, employees, employees_year,
                      is_public, dissolved_on, industry_code, updated_at)
VALUES ($1::entity_kind, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, now())
ON CONFLICT (wikidata_qid) DO UPDATE SET
  kind          = EXCLUDED.kind,
  name          = EXCLUDED.name,
  country       = coalesce(EXCLUDED.country, entities.country),
  website       = coalesce(EXCLUDED.website, entities.website),
  description   = coalesce(EXCLUDED.description, entities.description),
  revenue_usd   = coalesce(EXCLUDED.revenue_usd, entities.revenue_usd),
  revenue_year  = coalesce(EXCLUDED.revenue_year, entities.revenue_year),
  employees     = coalesce(EXCLUDED.employees, entities.employees),
  employees_year= coalesce(EXCLUDED.employees_year, entities.employees_year),
  is_public     = coalesce(EXCLUDED.is_public, entities.is_public),
  dissolved_on  = coalesce(EXCLUDED.dissolved_on, entities.dissolved_on),
  industry_code = coalesce(EXCLUDED.industry_code, entities.industry_code),
  updated_at    = now()
RETURNING id;

-- name: InsertEntity
INSERT INTO entities (kind, name, country, website, description, revenue_usd,
                      revenue_year, employees, employees_year, is_public,
                      dissolved_on, industry_code)
VALUES ($1::entity_kind, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING id;

-- name: UpdateEntityFacts
UPDATE entities SET
  country        = coalesce($2, country),
  website        = coalesce($3, website),
  description    = coalesce($4, description),
  revenue_usd    = coalesce($5, revenue_usd),
  revenue_year   = coalesce($6, revenue_year),
  employees      = coalesce($7, employees),
  employees_year = coalesce($8, employees_year),
  is_public      = coalesce($9, is_public),
  industry_code  = coalesce($10, industry_code),
  updated_at     = now()
WHERE id = $1;

-- name: GetEntity
SELECT id, slug, kind::text, name, wikidata_qid, country, website, description,
       revenue_usd, revenue_year, employees, employees_year, is_public,
       dissolved_on, industry_code, updated_at
FROM entities WHERE id = $1;

-- name: GetEntityBySlug
SELECT id, slug, kind::text, name, wikidata_qid, country, website, description,
       revenue_usd, revenue_year, employees, employees_year, is_public,
       dissolved_on, industry_code, updated_at
FROM entities WHERE slug = $1;

-- name: EntityIDBySlug
SELECT id FROM entities WHERE slug = $1;

-- name: GetEntities
SELECT id, slug, kind::text, name, wikidata_qid, country, website, description,
       revenue_usd, revenue_year, employees, employees_year, is_public,
       dissolved_on, industry_code, updated_at
FROM entities WHERE id = ANY($1::uuid[]);

-- name: UpsertIdentifier
INSERT INTO entity_identifiers (entity_id, scheme, value, source_id)
VALUES ($1, $2, $3, $4)
ON CONFLICT (scheme, value) DO NOTHING
RETURNING entity_id;

-- name: EntityByIdentifier
SELECT entity_id FROM entity_identifiers WHERE scheme = $1 AND value = $2;

-- name: IdentifiersForEntity
SELECT scheme, value FROM entity_identifiers WHERE entity_id = $1 ORDER BY scheme, value;

-- name: UpsertAlias
INSERT INTO entity_aliases (entity_id, alias, norm, alias_type, source_id)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (entity_id, norm, alias_type) DO NOTHING;

-- name: AliasesForEntity
SELECT alias FROM entity_aliases WHERE entity_id = $1 ORDER BY alias;

-- name: ExactAliasCandidates
-- Only scorable corporate kinds (company, brand, product) are matched as incident
-- parties; funds, governments and people are identified in the graph but never scored.
-- Stock tickers (alias_type = 'ticker') stay searchable in SearchEntities but are
-- excluded from party resolution so short tickers like YCL never hijack legal names.
SELECT e.id, e.slug, e.kind::text, e.name, e.country, e.industry_code,
       max(a.alias_type) AS alias_type
FROM entity_aliases a
JOIN entities e ON e.id = a.entity_id
WHERE a.norm = $1
  AND a.alias_type <> 'ticker'
  AND e.kind IN ('company','brand','product')
GROUP BY e.id, e.slug, e.kind, e.name, e.country, e.industry_code;

-- name: FuzzyAliasCandidates
-- pg_trgm similarity on norm (5.3 tier 3). The % operator uses the GIN index;
-- similarity() then scores the survivors.
SELECT e.id, e.slug, e.kind::text, e.name, e.country, e.industry_code,
       max(similarity(a.norm, $1)) AS score
FROM entity_aliases a
JOIN entities e ON e.id = a.entity_id
WHERE a.norm % $1
  AND a.alias_type <> 'ticker'
  AND e.kind IN ('company','brand','product')
GROUP BY e.id, e.slug, e.kind, e.name, e.country, e.industry_code
HAVING max(similarity(a.norm, $1)) >= $2
ORDER BY score DESC, e.name
LIMIT $3;

-- name: SearchEntities
-- Typeahead and user product input (5.6): exact alias first, entities connected in
-- the ownership graph and backed by Wikidata before orphan stubs, then brands and
-- products before companies, then trigram.
SELECT e.id, e.slug, e.kind::text, e.name, e.country,
       max(CASE WHEN a.norm = $1 THEN 1.0 ELSE similarity(a.norm, $1) END)::real AS score
FROM entity_aliases a
JOIN entities e ON e.id = a.entity_id
WHERE (a.norm = $1 OR a.norm % $1)
  AND ($2::text IS NULL OR e.kind::text = $2)
GROUP BY e.id, e.slug, e.kind, e.name, e.country, e.wikidata_qid
ORDER BY score DESC,
         EXISTS (SELECT 1 FROM ownership_closure c WHERE c.descendant_id = e.id OR c.ancestor_id = e.id) DESC,
         (e.wikidata_qid IS NOT NULL) DESC,
         CASE e.kind WHEN 'product' THEN 0 WHEN 'brand' THEN 1 WHEN 'company' THEN 2 ELSE 3 END,
         e.name
LIMIT $3;

-- name: UpsertProductCode
INSERT INTO product_codes (gtin, entity_id, name, source_id)
VALUES ($1, $2, $3, $4)
ON CONFLICT (gtin) DO UPDATE SET
  entity_id = coalesce(EXCLUDED.entity_id, product_codes.entity_id),
  name      = coalesce(EXCLUDED.name, product_codes.name);

-- name: ProductByGTIN
SELECT p.gtin, p.name, p.entity_id, e.slug, e.kind::text, e.name
FROM product_codes p LEFT JOIN entities e ON e.id = p.entity_id
WHERE p.gtin = $1;

-- name: UpsertCategory
INSERT INTO categories (code, name, parent_code) VALUES ($1, $2, $3)
ON CONFLICT (code) DO UPDATE SET name = EXCLUDED.name, parent_code = EXCLUDED.parent_code;

-- name: ListCategories
-- entity_count is the number of scorable entities tagged with this category or any
-- of its children. The quiz browses by category, and a category with none behind it
-- is a dead end, so the client needs the count to avoid offering it.
SELECT c.code, c.name, c.parent_code,
       (SELECT count(DISTINCT ec.entity_id)
          FROM entity_categories ec
          JOIN entities e ON e.id = ec.entity_id
         WHERE (ec.category_code = c.code
                OR ec.category_code IN (SELECT k.code FROM categories k WHERE k.parent_code = c.code))
           AND e.kind IN ('company','brand','product'))::bigint AS entity_count
FROM categories c
ORDER BY coalesce(c.parent_code, c.code), c.code;

-- name: CategoryEntities
-- Browse the entities actually tagged with a category (and its children).
--
-- This replaces running a name search for the category's label, which matched any
-- company with that word in its name - browsing "Retail" returned `BT Retail` and
-- `GS Retail` (SEC Exhibit 21 subsidiaries) rather than retailers.
--
-- Ordering puts recognisable consumer entities first: Wikidata-backed, then entities
-- that own something in the graph, then brands and products ahead of holding
-- companies, then larger revenue.
SELECT e.id, e.slug, e.kind::text, e.name, e.country, 1.0::real AS score
FROM entities e
WHERE EXISTS (
        SELECT 1
          FROM entity_categories ec
         WHERE ec.entity_id = e.id
           AND (ec.category_code = $1
                OR ec.category_code IN (SELECT k.code FROM categories k WHERE k.parent_code = $1))
      )
  AND e.kind IN ('company','brand','product')
ORDER BY (e.wikidata_qid IS NOT NULL) DESC,
         EXISTS (SELECT 1 FROM ownership_closure c WHERE c.ancestor_id = e.id) DESC,
         CASE e.kind WHEN 'brand' THEN 0 WHEN 'product' THEN 1 WHEN 'company' THEN 2 ELSE 3 END,
         e.revenue_usd DESC NULLS LAST,
         e.name
LIMIT $2;

-- name: UpsertEntityCategory
INSERT INTO entity_categories (entity_id, category_code, source_id) VALUES ($1, $2, $3)
ON CONFLICT (entity_id, category_code) DO NOTHING;

-- name: CategoriesForEntity
-- The parent comes back too: a brand tagged with several sibling categories has no
-- one specific shelf, and the report labels it with the shelf they share rather than
-- picking whichever code sorts first (see categoryLabel in internal/api/report.go).
SELECT c.code, c.name, c.parent_code, p.name AS parent_name
FROM entity_categories ec
JOIN categories c ON c.code = ec.category_code
LEFT JOIN categories p ON p.code = c.parent_code
WHERE ec.entity_id = $1 ORDER BY c.code;

-- name: EntitiesInCategories
SELECT DISTINCT ec.entity_id FROM entity_categories ec
WHERE ec.category_code = ANY($1::text[]);

-- name: CountEntitiesByKind
SELECT kind::text, count(*) FROM entities GROUP BY kind ORDER BY kind;

-- name: AllScorableEntities
-- Entities that can carry a score: companies, brands and products. Funds, people and
-- governments are identified for the graph but never scored.
SELECT id FROM entities WHERE kind IN ('company', 'brand', 'product');

-- name: EntityByQID
SELECT id FROM entities WHERE wikidata_qid = $1;

-- name: CollapsedAliasCandidates
-- ExactAliasCandidates with spaces removed from both sides, so "exxon mobil" meets
-- "exxonmobil" and "lowe s companies" meets "lowes companies". Served by
-- entity_aliases_norm_nospace_idx.
SELECT e.id, e.slug, e.kind::text, e.name, e.country, e.industry_code,
       max(a.alias_type) AS alias_type
FROM entity_aliases a
JOIN entities e ON e.id = a.entity_id
WHERE replace(a.norm, ' ', '') = $1
  AND a.alias_type <> 'ticker'
  AND e.kind IN ('company','brand','product')
GROUP BY e.id, e.slug, e.kind, e.name, e.country, e.industry_code;

-- name: ExactAliasCandidatesAny
-- ExactAliasCandidates over several normalized forms at once (e.g. the SEC conformed
-- name variants "valero energy corp tx", "hormel foods corp de").
SELECT e.id, e.slug, e.kind::text, e.name, e.country, e.industry_code,
       max(a.alias_type) AS alias_type
FROM entity_aliases a
JOIN entities e ON e.id = a.entity_id
WHERE a.norm = ANY($1::text[])
  AND a.alias_type <> 'ticker'
  AND e.kind IN ('company','brand','product')
GROUP BY e.id, e.slug, e.kind, e.name, e.country, e.industry_code;

-- name: FuzzyAliasCandidatesByKind
-- FuzzyAliasCandidates restricted to one kind, with what the loader's fuzzy
-- acceptance rules need (country, is_public). The % operator uses the GIN index.
SELECT e.id, e.name, e.country, coalesce(e.is_public, false) AS is_public,
       max(similarity(a.norm, $1))::float8 AS score
FROM entity_aliases a
JOIN entities e ON e.id = a.entity_id
WHERE a.norm % $1
  AND a.alias_type <> 'ticker'
  AND e.kind = $3::entity_kind
GROUP BY e.id, e.name, e.country, e.is_public
HAVING max(similarity(a.norm, $1)) >= $2
ORDER BY score DESC, e.name
LIMIT $4;
