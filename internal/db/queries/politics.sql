-- name: UpsertRollCall
INSERT INTO roll_calls (congress, chamber, roll, date, question)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (congress, chamber, roll) DO UPDATE SET
  date     = coalesce(EXCLUDED.date, roll_calls.date),
  question = EXCLUDED.question;

-- name: UpsertMemberVote
INSERT INTO member_votes (congress, chamber, roll, bioguide_id, vote)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (congress, chamber, roll, bioguide_id) DO UPDATE SET
  vote = EXCLUDED.vote;

-- name: UpsertLegislatorFEC
INSERT INTO legislator_fec_ids (bioguide_id, fec_candidate_id)
VALUES ($1, $2)
ON CONFLICT (bioguide_id, fec_candidate_id) DO NOTHING;

-- name: UpsertPACCandidateFlow
INSERT INTO pac_candidate_flows (entity_id, cycle, fec_candidate_id, amount_usd, source_id)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (entity_id, cycle, fec_candidate_id, source_id) DO UPDATE SET
  amount_usd = EXCLUDED.amount_usd;

-- name: UpsertEmployeeCandidateFlow
INSERT INTO employee_candidate_flows (entity_id, cycle, fec_candidate_id, amount_usd, contributors, source_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (entity_id, cycle, fec_candidate_id, source_id) DO UPDATE SET
  amount_usd   = EXCLUDED.amount_usd,
  contributors = EXCLUDED.contributors;

-- name: UpsertCompanyPoliticalPosition
INSERT INTO company_political_positions (
  entity_id, axis, basis, position, position_sd, recipients_count,
  dollars_mapped, cycle_from, cycle_to, computed_at
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
ON CONFLICT (entity_id, axis, basis) DO UPDATE SET
  position         = EXCLUDED.position,
  position_sd      = EXCLUDED.position_sd,
  recipients_count = EXCLUDED.recipients_count,
  dollars_mapped   = EXCLUDED.dollars_mapped,
  cycle_from       = EXCLUDED.cycle_from,
  cycle_to         = EXCLUDED.cycle_to,
  computed_at      = now();

-- name: ClearCompanyPoliticalPositions
DELETE FROM company_political_positions;

-- name: CompanyPoliticalPositionsForEntities
SELECT entity_id, axis, basis, position, position_sd, recipients_count,
       dollars_mapped, cycle_from, cycle_to, computed_at
FROM company_political_positions
WHERE entity_id = ANY($1::uuid[])
  AND basis = 'pac';

-- name: PACCandidateFlowsByParent
-- Rolls PAC candidate flows from any entity up to its ultimate controlling parent
-- and joins onto legislator bioguide IDs across [cycle_from, cycle_to].
WITH ult AS (
  SELECT e.id AS entity_id,
    coalesce(
      (SELECT c.ancestor_id FROM ownership_closure c
       WHERE c.descendant_id = e.id
         AND NOT EXISTS (SELECT 1 FROM ownership_closure up WHERE up.descendant_id = c.ancestor_id)
       ORDER BY c.depth DESC LIMIT 1),
      e.id
    ) AS parent_id
  FROM (SELECT DISTINCT entity_id AS id FROM pac_candidate_flows WHERE cycle BETWEEN $1 AND $2) e
)
SELECT u.parent_id, l.bioguide_id, sum(f.amount_usd)::float8 AS total_usd
FROM pac_candidate_flows f
JOIN ult u ON u.entity_id = f.entity_id
JOIN legislator_fec_ids l ON l.fec_candidate_id = f.fec_candidate_id
WHERE f.cycle BETWEEN $1 AND $2
  AND f.amount_usd > 0
GROUP BY u.parent_id, l.bioguide_id;

-- name: EmployeeCandidateFlowsByParent
-- Rolls employee candidate flows from any entity up to its ultimate controlling parent
-- and joins onto legislator bioguide IDs across [cycle_from, cycle_to] (spec v6 §3.1).
WITH ult AS (
  SELECT e.id AS entity_id,
    coalesce(
      (SELECT c.ancestor_id FROM ownership_closure c
       WHERE c.descendant_id = e.id
         AND NOT EXISTS (SELECT 1 FROM ownership_closure up WHERE up.descendant_id = c.ancestor_id)
       ORDER BY c.depth DESC LIMIT 1),
      e.id
    ) AS parent_id
  FROM (SELECT DISTINCT entity_id AS id FROM employee_candidate_flows WHERE cycle BETWEEN $1 AND $2) e
)
SELECT u.parent_id, l.bioguide_id, sum(f.amount_usd)::float8 AS total_usd
FROM employee_candidate_flows f
JOIN ult u ON u.entity_id = f.entity_id
JOIN legislator_fec_ids l ON l.fec_candidate_id = f.fec_candidate_id
WHERE f.cycle BETWEEN $1 AND $2
  AND f.amount_usd > 0
GROUP BY u.parent_id, l.bioguide_id;

-- name: MemberVotesForRollCall
SELECT bioguide_id, vote
FROM member_votes
WHERE congress = $1 AND chamber = $2 AND roll = $3;

-- name: ListRollCalls
SELECT congress, chamber, roll, date, question
FROM roll_calls
ORDER BY congress DESC, chamber, roll;

-- name: RollCallVoteCounts
SELECT vote, count(*)
FROM member_votes
WHERE congress = $1 AND chamber = $2 AND roll = $3
GROUP BY vote;

-- name: GoodCoverageIssueCodes
-- Issues that currently have coverage = 'good' on at least one entity.
SELECT DISTINCT issue_code
FROM entity_issue_scores
WHERE coverage = 'good'
ORDER BY issue_code;

-- name: CandidateFeaturedBrands
-- Brands whose controlling chain to ultimate parent has depth >= 2, no conflicts
-- anywhere on the chain, parent has a different name and at least 1 incident,
-- ranked by parent brand count then parent incident count (spec v3 Home).
WITH parent_stats AS (
  SELECT oc.ancestor_id AS parent_id,
         count(DISTINCT CASE WHEN d.kind = 'brand' THEN d.id END) AS brand_count
  FROM ownership_closure oc
  JOIN entities d ON d.id = oc.descendant_id
  GROUP BY oc.ancestor_id
),
parent_incidents AS (
  SELECT entity_id AS parent_id, sum(incident_count)::int AS inc_count
  FROM entity_issue_scores
  WHERE coverage <> 'none'
  GROUP BY entity_id
  HAVING sum(incident_count) > 0
),
ult AS (
  SELECT c.descendant_id AS brand_id, c.ancestor_id AS parent_id, c.depth
  FROM ownership_closure c
  WHERE NOT EXISTS (SELECT 1 FROM ownership_closure up WHERE up.descendant_id = c.ancestor_id)
    AND c.depth >= 2
)
SELECT b.id AS brand_id, b.slug AS brand_slug, b.name AS brand_name,
       p.id AS parent_id, p.slug AS parent_slug, p.name AS parent_name,
       u.depth,
       coalesce(ps.brand_count, 0)::int AS parent_brands,
       pi.inc_count
FROM ult u
JOIN entities b ON b.id = u.brand_id AND b.kind = 'brand'
JOIN entities p ON p.id = u.parent_id AND p.kind = 'company'
JOIN parent_incidents pi ON pi.parent_id = p.id
LEFT JOIN parent_stats ps ON ps.parent_id = p.id
WHERE lower(b.name) <> lower(p.name)
  AND length(b.name) BETWEEN 3 AND 40
  AND b.wikidata_qid IS NOT NULL
ORDER BY coalesce(ps.brand_count, 0) DESC, pi.inc_count DESC, b.name
LIMIT $1;

-- name: AllCompanyPoliticalPositions
-- Every company placed on both axes, for the public alignment map. Companies with
-- only one axis are left out: a dot needs both coordinates. Ordered by mapped
-- dollars so the most heavily-giving companies are drawn first and the client can
-- cap the list without losing the ones a reader is most likely to recognise.
SELECT e.id, e.slug, e.name, e.kind::text AS kind,
       max(p.position)    FILTER (WHERE p.axis = 'economy') AS economy,
       max(p.position)    FILTER (WHERE p.axis = 'choices') AS choices,
       max(p.position_sd) FILTER (WHERE p.axis = 'economy') AS economy_sd,
       max(p.position_sd) FILTER (WHERE p.axis = 'choices') AS choices_sd,
       min(p.recipients_count)                              AS recipients,
       max(p.dollars_mapped)::float8                        AS dollars_mapped,
       max(p.cycle_from)                                    AS cycle_from,
       max(p.cycle_to)                                      AS cycle_to
FROM company_political_positions p
JOIN entities e ON e.id = p.entity_id
WHERE p.basis = 'pac'
GROUP BY e.id, e.slug, e.name, e.kind
HAVING count(DISTINCT p.axis) = 2
ORDER BY max(p.dollars_mapped) DESC, e.name;
