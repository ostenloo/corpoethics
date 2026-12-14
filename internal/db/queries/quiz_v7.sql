-- name: UpsertQuizIssueAvailability
INSERT INTO quiz_issue_availability (
  issue_code, available, rank, with_any, distinct_scores,
  conflicting_share, weighted_with_any, computed_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, now())
ON CONFLICT (issue_code) DO UPDATE SET
  available         = EXCLUDED.available,
  rank              = EXCLUDED.rank,
  with_any          = EXCLUDED.with_any,
  distinct_scores   = EXCLUDED.distinct_scores,
  conflicting_share = EXCLUDED.conflicting_share,
  weighted_with_any = EXCLUDED.weighted_with_any,
  computed_at       = now();

-- name: ListQuizIssueAvailability
SELECT issue_code, available, rank, with_any, distinct_scores,
       conflicting_share, weighted_with_any, computed_at
FROM quiz_issue_availability
ORDER BY CASE WHEN available THEN 0 ELSE 1 END, rank ASC, issue_code ASC;

-- name: ClearCompanyBillVotes
DELETE FROM company_bill_votes;

-- name: UpsertCompanyBillVote
INSERT INTO company_bill_votes (entity_id, bill_id, yea_usd, nay_usd, cycle_from, cycle_to)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (entity_id, bill_id) DO UPDATE SET
  yea_usd    = EXCLUDED.yea_usd,
  nay_usd    = EXCLUDED.nay_usd,
  cycle_from = EXCLUDED.cycle_from,
  cycle_to   = EXCLUDED.cycle_to;

-- name: CompanyBillVotesForEntities
SELECT entity_id, bill_id, yea_usd::float8, nay_usd::float8, cycle_from, cycle_to
FROM company_bill_votes
WHERE entity_id = ANY($1::uuid[])
ORDER BY entity_id, bill_id;

-- name: CheckIncidentCase
-- Verifies a curated incident case against the database (spec v7 §3.2):
-- exists, carries the issue, status in (adjudicated, admitted, settled),
-- not dismissed/overturned/merged, announced within 10 years, resolves to the named company slug.
SELECT i.id, i.status::text, i.announced_on,
       EXISTS (SELECT 1 FROM incident_issues ii WHERE ii.incident_id = i.id AND ii.issue_code = $3) AS has_issue,
       EXISTS (
         SELECT 1
         FROM incident_parties ip
         JOIN entities e ON e.id = ip.entity_id
         LEFT JOIN ownership_closure oc ON oc.descendant_id = e.id
         LEFT JOIN entities anc ON anc.id = oc.ancestor_id
         WHERE ip.incident_id = i.id
           AND ip.match_status IN ('auto', 'confirmed')
           AND (e.slug = $4 OR anc.slug = $4)
       ) AS resolves_to_company
FROM incidents i
JOIN sources s ON s.id = i.source_id
WHERE s.name = $1
  AND i.source_record_id = $2
  AND i.merged_into IS NULL
LIMIT 1;

-- name: CheckMetricCase
-- Verifies a curated metric case against the database (spec v7 §3.2):
-- rating row exists for source, source_record_id, issue_code, and resolves to company slug.
SELECT r.id, r.year, r.value::float8,
       (e.slug = $4 OR EXISTS (
         SELECT 1 FROM ownership_closure oc
         JOIN entities anc ON anc.id = oc.ancestor_id
         WHERE oc.descendant_id = e.id AND anc.slug = $4
       )) AS resolves_to_company
FROM ratings r
JOIN sources s ON s.id = r.source_id
JOIN entities e ON e.id = r.entity_id
WHERE s.name = $1
  AND r.source_record_id = $2
  AND r.issue_code = $3
LIMIT 1;

-- name: SuggestIncidentCases
-- Candidate incidents for `ce quiz cases suggest` (spec v7 §3.3):
-- ranked by consumer parent reach_count, severity, recency, status (adjudicated first),
-- excluding any incident whose ownership chain to the parent is flagged as conflicting.
WITH conflict_children AS (
  SELECT DISTINCT child_id FROM ownership_consensus WHERE conflict
),
cp_members AS (
  SELECT cp.entity_id AS parent_id, cp.entity_id AS member_id, cp.reach_count, ARRAY[cp.entity_id] AS path
  FROM consumer_parents cp
  UNION ALL
  SELECT cp.entity_id AS parent_id, oc.descendant_id AS member_id, cp.reach_count, oc.path
  FROM consumer_parents cp
  JOIN ownership_closure oc ON oc.ancestor_id = cp.entity_id
  WHERE NOT EXISTS (
    SELECT 1 FROM conflict_children cc WHERE cc.child_id = ANY(oc.path[2:])
  )
)
SELECT DISTINCT ON (i.id)
       s.name AS source_name,
       i.source_record_id,
       p.slug AS parent_slug,
       p.name AS parent_name,
       m.reach_count,
       i.title,
       i.summary,
       i.status::text,
       i.severity,
       i.announced_on,
       i.penalty_usd::float8,
       coalesce(ev.url, '') AS source_url,
       (SELECT array_agg(e2.name ORDER BY ord)
        FROM unnest(m.path) WITH ORDINALITY AS u(eid, ord)
        JOIN entities e2 ON e2.id = u.eid) AS chain_names
FROM incidents i
JOIN sources s ON s.id = i.source_id
JOIN incident_issues ii ON ii.incident_id = i.id AND ii.issue_code = $1
JOIN incident_parties ip ON ip.incident_id = i.id AND ip.match_status IN ('auto', 'confirmed')
JOIN cp_members m ON m.member_id = ip.entity_id
JOIN entities p ON p.id = m.parent_id
LEFT JOIN LATERAL (
  SELECT url FROM incident_evidence WHERE incident_id = i.id ORDER BY id LIMIT 1
) ev ON true
WHERE i.merged_into IS NULL
  AND i.status IN ('adjudicated', 'admitted', 'settled')
  AND i.announced_on >= (current_date - interval '10 years')
ORDER BY i.id, m.reach_count DESC;

-- name: SuggestMetricCases
-- Candidate metric rows for `ce quiz cases suggest` (spec v7 §3.3).
WITH conflict_children AS (
  SELECT DISTINCT child_id FROM ownership_consensus WHERE conflict
),
cp_members AS (
  SELECT cp.entity_id AS parent_id, cp.entity_id AS member_id, cp.reach_count, ARRAY[cp.entity_id] AS path
  FROM consumer_parents cp
  UNION ALL
  SELECT cp.entity_id AS parent_id, oc.descendant_id AS member_id, cp.reach_count, oc.path
  FROM consumer_parents cp
  JOIN ownership_closure oc ON oc.ancestor_id = cp.entity_id
  WHERE NOT EXISTS (
    SELECT 1 FROM conflict_children cc WHERE cc.child_id = ANY(oc.path[2:])
  )
)
SELECT DISTINCT ON (r.id)
       s.name AS source_name,
       r.source_record_id,
       p.slug AS parent_slug,
       p.name AS parent_name,
       m.reach_count,
       r.metric,
       r.value::float8,
       coalesce(r.year, 0) AS year,
       coalesce(r.unit, '') AS unit,
       coalesce(r.url, '') AS source_url,
       (SELECT array_agg(e2.name ORDER BY ord)
        FROM unnest(m.path) WITH ORDINALITY AS u(eid, ord)
        JOIN entities e2 ON e2.id = u.eid) AS chain_names
FROM ratings r
JOIN sources s ON s.id = r.source_id
JOIN cp_members m ON m.member_id = r.entity_id
JOIN entities p ON p.id = m.parent_id
WHERE r.issue_code = $1
  AND r.basis IN ('metric', 'rating')
  AND r.value IS NOT NULL
ORDER BY r.id, m.reach_count DESC;
