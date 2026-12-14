-- Company explorer (spec v3, "Company page"): group incidents with sort, window and
-- company filters, plus the counts the summary tiles, issue cards and company list
-- need. $1 is always the entity set (the page entity and its controlled descendants,
-- or one company when the reader filters to it).

-- name: GroupIncidents
-- One row per incident, with the group company it happened at (a respondent first).
-- $5 'penalty' sorts by penalty, anything else newest first. Offset paging keeps both
-- orders stable for infinite scroll. $8 and $9 optionally bound announced_on to one year.
WITH hits AS (
  SELECT DISTINCT ON (i.id) i.id, p.entity_id AS group_entity
  FROM incident_parties p
  JOIN incidents i ON i.id = p.incident_id
  WHERE p.entity_id = ANY($1::uuid[])
    AND p.match_status IN ('auto', 'confirmed')
    AND i.merged_into IS NULL
    AND ($2::text[] IS NULL OR EXISTS (
          SELECT 1 FROM incident_issues ii
          WHERE ii.incident_id = i.id AND ii.issue_code = ANY($2::text[])))
    AND ($3::text IS NULL OR i.status::text = $3)
    AND ($4::date IS NULL OR i.announced_on >= $4)
    AND ($8::date IS NULL OR i.announced_on >= $8)
    AND ($9::date IS NULL OR i.announced_on <= $9)
  ORDER BY i.id, (p.role = 'respondent') DESC, p.entity_id
)
SELECT i.id, i.title, i.summary, i.status::text, i.severity, i.severity_basis,
       i.occurred_from, i.occurred_to, i.announced_on, i.penalty_usd, i.affected_count,
       i.agency, i.jurisdiction, i.country, i.extraction, i.confidence,
       i.source_verified, i.via, s.name AS source_name, h.group_entity, e.slug, e.name
FROM hits h
JOIN incidents i ON i.id = h.id
JOIN sources s   ON s.id = i.source_id
JOIN entities e  ON e.id = h.group_entity
ORDER BY CASE WHEN $5::text = 'penalty' THEN coalesce(i.penalty_usd, 0) END DESC NULLS LAST,
         i.announced_on DESC, i.id
LIMIT $6 OFFSET $7;

-- name: GroupIncidentYearCounts
-- Incidents per year for the same filters, for the sticky year headers and totals.
SELECT extract(year FROM i.announced_on)::int, count(*)
FROM incidents i
WHERE i.merged_into IS NULL
  AND EXISTS (SELECT 1 FROM incident_parties p
              WHERE p.incident_id = i.id AND p.entity_id = ANY($1::uuid[])
                AND p.match_status IN ('auto', 'confirmed'))
  AND ($2::text[] IS NULL OR EXISTS (
        SELECT 1 FROM incident_issues ii
        WHERE ii.incident_id = i.id AND ii.issue_code = ANY($2::text[])))
  AND ($3::text IS NULL OR i.status::text = $3)
  AND ($4::date IS NULL OR i.announced_on >= $4)
GROUP BY 1 ORDER BY 1 DESC;

-- name: GroupIssueYearCounts
-- Incidents per (issue, year) across the whole group, all years.
SELECT ii.issue_code, extract(year FROM i.announced_on)::int, count(*)
FROM incidents i
JOIN incident_issues ii ON ii.incident_id = i.id
WHERE i.merged_into IS NULL
  AND EXISTS (SELECT 1 FROM incident_parties p
              WHERE p.incident_id = i.id AND p.entity_id = ANY($1::uuid[])
                AND p.match_status IN ('auto', 'confirmed'))
GROUP BY 1, 2;

-- name: GroupEntityIssueCounts
-- Incidents since $2 per (group company, issue). An incident naming two companies in
-- the group counts for each, which is what "where they come from" means.
SELECT p.entity_id, ii.issue_code, count(DISTINCT i.id)
FROM incident_parties p
JOIN incidents i        ON i.id = p.incident_id AND i.merged_into IS NULL
JOIN incident_issues ii ON ii.incident_id = i.id
WHERE p.entity_id = ANY($1::uuid[])
  AND p.match_status IN ('auto', 'confirmed')
  AND i.announced_on >= $2
GROUP BY 1, 2;

-- name: GroupEntityIncidentCounts
SELECT p.entity_id, count(DISTINCT i.id)
FROM incident_parties p
JOIN incidents i ON i.id = p.incident_id AND i.merged_into IS NULL
WHERE p.entity_id = ANY($1::uuid[])
  AND p.match_status IN ('auto', 'confirmed')
  AND i.announced_on >= $2
GROUP BY 1;

-- name: GroupPenaltyTotal
SELECT coalesce(sum(i.penalty_usd), 0), count(*) FILTER (WHERE i.penalty_usd > 0)
FROM incidents i
WHERE i.merged_into IS NULL
  AND EXISTS (SELECT 1 FROM incident_parties p
              WHERE p.incident_id = i.id AND p.entity_id = ANY($1::uuid[])
                AND p.match_status IN ('auto', 'confirmed'));

-- name: GroupMembers
-- The page entity's controlled descendants with their direct parent in the chain.
-- The acquisition date comes only from sources that state one (Wikidata start time,
-- GLEIF relationship start): an SEC EX-21 edge carries its filing date, which says
-- when the subsidiary was listed, not when it was bought.
SELECT c.descendant_id, e.slug, e.name, e.kind::text, e.description, e.industry_code,
       c.depth,
       (SELECT min(oe.valid_from) FROM ownership_edges oe
        JOIN sources s ON s.id = oe.source_id AND s.name IN ('wikidata', 'gleif')
        WHERE oe.child_id = c.descendant_id
          AND oe.parent_id = c.path[array_length(c.path, 1) - 1]) AS acquired_on,
       c.path[array_length(c.path, 1) - 1] AS parent_id
FROM ownership_closure c
JOIN entities e ON e.id = c.descendant_id
WHERE c.ancestor_id = $1;

-- name: BrandCounts
-- Brands under each of the given companies, at any depth.
SELECT c.ancestor_id, count(*)
FROM ownership_closure c
JOIN entities e ON e.id = c.descendant_id AND e.kind = 'brand'
WHERE c.ancestor_id = ANY($1::uuid[])
GROUP BY 1;

-- name: LatestSourceRun
SELECT max(finished_at) FROM source_runs WHERE status IN ('ok', 'partial');
