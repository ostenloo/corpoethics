-- name: RefreshConsumerParents
REFRESH MATERIALIZED VIEW CONCURRENTLY consumer_parents;

-- name: RefreshConsumerParentsBlocking
REFRESH MATERIALIZED VIEW consumer_parents;

-- name: ConsumerParentsSummary
SELECT count(*)::bigint AS parents,
       coalesce(sum(reach_count), 0)::bigint AS total_reach
FROM consumer_parents;

-- name: ConsumerCoverageByIssue
-- Per leaf issue, evidence density over consumer_parents (spec v6 §1.2 & §6).
WITH conflict_children AS (
  SELECT DISTINCT child_id FROM ownership_consensus WHERE conflict
),
cp_members AS (
  SELECT cp.entity_id AS parent_id,
         cp.entity_id AS member_id,
         cp.reach_count,
         false AS chain_conflict
  FROM consumer_parents cp
  UNION ALL
  SELECT cp.entity_id AS parent_id,
         oc.descendant_id AS member_id,
         cp.reach_count,
         EXISTS (
           SELECT 1 FROM conflict_children cc
           WHERE cc.child_id = ANY(oc.path[2:])
         ) AS chain_conflict
  FROM consumer_parents cp
  JOIN ownership_closure oc ON oc.ancestor_id = cp.entity_id
),
inc_matches AS (
  SELECT ii.issue_code,
         m.parent_id,
         i.id AS incident_id,
         bool_or(m.chain_conflict) AS chain_conflict
  FROM incidents i
  JOIN incident_issues ii ON ii.incident_id = i.id
  JOIN incident_parties ip ON ip.incident_id = i.id
  JOIN cp_members m ON m.member_id = ip.entity_id
  WHERE i.merged_into IS NULL
    AND i.status NOT IN ('dismissed', 'overturned')
    AND i.announced_on >= (current_date - interval '10 years')
    AND ip.match_status IN ('auto', 'confirmed')
  GROUP BY ii.issue_code, m.parent_id, i.id
),
inc_by_parent AS (
  SELECT issue_code, parent_id,
         count(*) FILTER (WHERE chain_conflict)::bigint AS conflict_records
  FROM inc_matches
  GROUP BY issue_code, parent_id
),
met_matches AS (
  SELECT r.issue_code,
         m.parent_id,
         r.id AS rating_id,
         bool_or(m.chain_conflict) AS chain_conflict
  FROM ratings r
  JOIN cp_members m ON m.member_id = r.entity_id
  WHERE r.issue_code IS NOT NULL
    AND r.basis IN ('metric', 'rating')
  GROUP BY r.issue_code, m.parent_id, r.id
),
met_by_parent AS (
  SELECT issue_code, parent_id,
         count(*) FILTER (WHERE chain_conflict)::bigint AS conflict_records
  FROM met_matches
  GROUP BY issue_code, parent_id
),
parent_union AS (
  SELECT coalesce(i.issue_code, m.issue_code) AS issue_code,
         coalesce(i.parent_id, m.parent_id) AS parent_id,
         (i.parent_id IS NOT NULL) AS has_inc,
         (m.parent_id IS NOT NULL) AS has_met,
         coalesce(i.conflict_records, 0) + coalesce(m.conflict_records, 0) AS conflict_records
  FROM inc_by_parent i
  FULL OUTER JOIN met_by_parent m
    ON m.issue_code = i.issue_code AND m.parent_id = i.parent_id
),
agg_evidence AS (
  SELECT pu.issue_code,
         count(*) FILTER (WHERE pu.has_inc)::bigint AS with_incident_10y,
         count(*) FILTER (WHERE pu.has_met)::bigint AS with_metric,
         count(*)::bigint AS with_any,
         coalesce(sum(cp.reach_count), 0)::bigint AS covered_reach,
         coalesce(sum(pu.conflict_records), 0)::bigint AS conflicting_chain_records
  FROM parent_union pu
  JOIN consumer_parents cp ON cp.entity_id = pu.parent_id
  GROUP BY pu.issue_code
),
agg_scores AS (
  SELECT s.issue_code,
         count(DISTINCT round(s.display_score))::bigint AS distinct_scores,
         (percentile_cont(0.75) WITHIN GROUP (ORDER BY s.display_score)
          - percentile_cont(0.25) WITHIN GROUP (ORDER BY s.display_score))::float8 AS score_iqr
  FROM entity_issue_scores s
  JOIN consumer_parents cp ON cp.entity_id = s.entity_id
  WHERE s.display_score IS NOT NULL
  GROUP BY s.issue_code
)
SELECT iss.code AS issue_code,
       coalesce(ev.with_incident_10y, 0)::bigint AS with_incident_10y,
       coalesce(ev.with_metric, 0)::bigint AS with_metric,
       coalesce(ev.with_any, 0)::bigint AS with_any,
       coalesce(sc.distinct_scores, 0)::bigint AS distinct_scores,
       sc.score_iqr,
       coalesce(ev.covered_reach, 0)::bigint AS covered_reach,
       coalesce(ev.conflicting_chain_records, 0)::bigint AS conflicting_chain_records
FROM issues iss
LEFT JOIN agg_evidence ev ON ev.issue_code = iss.code
LEFT JOIN agg_scores sc ON sc.issue_code = iss.code
WHERE iss.parent_code IS NOT NULL
  AND NOT iss.deprecated
ORDER BY iss.code;

-- name: ConsumerCoverageSourcesByIssue
-- Incident and metric counts per source for consumer_parents, by leaf issue.
WITH cp_members AS (
  SELECT cp.entity_id AS parent_id, cp.entity_id AS member_id
  FROM consumer_parents cp
  UNION ALL
  SELECT cp.entity_id AS parent_id, oc.descendant_id AS member_id
  FROM consumer_parents cp
  JOIN ownership_closure oc ON oc.ancestor_id = cp.entity_id
),
inc_src AS (
  SELECT ii.issue_code, s.name AS source_name,
         count(DISTINCT i.id)::bigint AS incidents
  FROM incidents i
  JOIN sources s ON s.id = i.source_id
  JOIN incident_issues ii ON ii.incident_id = i.id
  JOIN incident_parties ip ON ip.incident_id = i.id
  JOIN cp_members m ON m.member_id = ip.entity_id
  WHERE i.merged_into IS NULL
    AND i.status NOT IN ('dismissed', 'overturned')
    AND i.announced_on >= (current_date - interval '10 years')
    AND ip.match_status IN ('auto', 'confirmed')
  GROUP BY ii.issue_code, s.name
),
met_src AS (
  SELECT r.issue_code, s.name AS source_name,
         count(DISTINCT r.id)::bigint AS metrics
  FROM ratings r
  JOIN sources s ON s.id = r.source_id
  JOIN cp_members m ON m.member_id = r.entity_id
  WHERE r.issue_code IS NOT NULL
    AND r.basis IN ('metric', 'rating')
  GROUP BY r.issue_code, s.name
)
SELECT coalesce(i.issue_code, m.issue_code) AS issue_code,
       coalesce(i.source_name, m.source_name) AS source_name,
       coalesce(i.incidents, 0)::bigint AS incidents,
       coalesce(m.metrics, 0)::bigint AS metrics
FROM inc_src i
FULL OUTER JOIN met_src m
  ON m.issue_code = i.issue_code AND m.source_name = i.source_name
ORDER BY 1, 2;

-- name: ConsumerPoliticsCoverage
-- Consumer parents with a political position on 0, 1, and 2 axes, split by basis (pac vs employee).
WITH axes_per_parent AS (
  SELECT cp.entity_id,
         count(DISTINCT p.axis) FILTER (WHERE p.basis = 'pac') AS pac_axes,
         count(DISTINCT p.axis) FILTER (WHERE p.basis = 'employee') AS emp_axes
  FROM consumer_parents cp
  LEFT JOIN company_political_positions p ON p.entity_id = cp.entity_id
  GROUP BY cp.entity_id
)
SELECT count(*) FILTER (WHERE pac_axes = 0)::bigint AS pac_axes_0,
       count(*) FILTER (WHERE pac_axes = 1)::bigint AS pac_axes_1,
       count(*) FILTER (WHERE pac_axes >= 2)::bigint AS pac_axes_2,
       count(*) FILTER (WHERE emp_axes = 0)::bigint AS emp_axes_0,
       count(*) FILTER (WHERE emp_axes = 1)::bigint AS emp_axes_1,
       count(*) FILTER (WHERE emp_axes >= 2)::bigint AS emp_axes_2
FROM axes_per_parent;
