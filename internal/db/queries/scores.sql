-- name: UpsertEntityIssueScore
INSERT INTO entity_issue_scores (entity_id, issue_code, own_score, rolled_score,
    normalized, display_score, incident_count, evidence_count, coverage,
    size_unknown, computed_at, scoring_version)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now(), $11)
ON CONFLICT (entity_id, issue_code) DO UPDATE SET
  own_score = EXCLUDED.own_score, rolled_score = EXCLUDED.rolled_score,
  normalized = EXCLUDED.normalized, display_score = EXCLUDED.display_score,
  incident_count = EXCLUDED.incident_count, evidence_count = EXCLUDED.evidence_count,
  coverage = EXCLUDED.coverage, size_unknown = EXCLUDED.size_unknown,
  computed_at = now(), scoring_version = EXCLUDED.scoring_version;

-- name: RecomputeDisplayScores
-- 100 minus the percentile of the normalized score among companies in the same
-- top-level industry with coverage for that issue (6.3). Higher is cleaner.
WITH pool AS (
  SELECT s.entity_id, s.issue_code,
         percent_rank() OVER (
           PARTITION BY s.issue_code, left(coalesce(e.industry_code, '00'), 2)
           ORDER BY s.normalized
         ) AS pr
  FROM entity_issue_scores s
  JOIN entities e ON e.id = s.entity_id
  WHERE s.coverage <> 'none' AND s.normalized IS NOT NULL
)
UPDATE entity_issue_scores t
SET display_score = round((100 - 100 * pool.pr)::numeric, 0)
FROM pool
WHERE t.entity_id = pool.entity_id AND t.issue_code = pool.issue_code;

-- name: ClearDisplayScoresWithoutCoverage
UPDATE entity_issue_scores SET display_score = NULL WHERE coverage = 'none';

-- name: ScoresForEntities
SELECT entity_id, issue_code, own_score, rolled_score, normalized, display_score,
       incident_count, evidence_count, coverage, size_unknown, computed_at, scoring_version
FROM entity_issue_scores
WHERE entity_id = ANY($1::uuid[])
ORDER BY entity_id, issue_code;

-- name: NewestComputedAt
SELECT max(computed_at) FROM entity_issue_scores WHERE entity_id = ANY($1::uuid[]);

-- name: ScoringVersionInUse
SELECT scoring_version, count(*) FROM entity_issue_scores
GROUP BY scoring_version ORDER BY count(*) DESC LIMIT 1;

-- name: CoverageByIssue
SELECT issue_code, coverage, count(*) FROM entity_issue_scores
GROUP BY issue_code, coverage ORDER BY issue_code, coverage;

-- name: UltimateParentsWithGoodCoverage
-- Acceptance criterion (8.3): ultimate parents with good coverage per issue.
SELECT s.issue_code, count(DISTINCT s.entity_id)
FROM entity_issue_scores s
WHERE s.coverage = 'good'
  AND NOT EXISTS (SELECT 1 FROM ownership_closure c WHERE c.descendant_id = s.entity_id)
GROUP BY s.issue_code ORDER BY s.issue_code;

-- name: UpsertPoliticalFlow
INSERT INTO political_flows (entity_id, cycle, channel, recipient_party, issue_code,
                             amount_usd, source_id, source_record_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (source_id, source_record_id) DO UPDATE SET
  entity_id = EXCLUDED.entity_id, cycle = EXCLUDED.cycle,
  recipient_party = EXCLUDED.recipient_party, issue_code = EXCLUDED.issue_code,
  amount_usd = EXCLUDED.amount_usd;

-- name: PoliticalForEntities
SELECT entity_id, cycle, channel, recipient_party, issue_code, sum(amount_usd)
FROM political_flows
WHERE entity_id = ANY($1::uuid[])
  AND ($2::int IS NULL OR cycle = $2)
GROUP BY entity_id, cycle, channel, recipient_party, issue_code
ORDER BY cycle DESC, channel, sum(amount_usd) DESC;

-- name: UpsertRating
INSERT INTO ratings (entity_id, source_id, metric, value, scale_min, scale_max,
                     higher_is_better, year, url, source_record_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (source_id, source_record_id, metric) DO UPDATE SET
  entity_id = EXCLUDED.entity_id, value = EXCLUDED.value, year = EXCLUDED.year,
  url = EXCLUDED.url;

-- name: RatingsForEntities
SELECT r.entity_id, s.name, r.metric, r.value, r.scale_min, r.scale_max,
       r.higher_is_better, r.year, r.url
FROM ratings r JOIN sources s ON s.id = r.source_id
WHERE r.entity_id = ANY($1::uuid[])
ORDER BY r.entity_id, s.name, r.metric;

-- name: EntitiesWithScores
SELECT DISTINCT entity_id FROM entity_issue_scores;
