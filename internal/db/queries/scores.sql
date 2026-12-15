-- name: UpsertEntityIssueScore
INSERT INTO entity_issue_scores (entity_id, issue_code, own_score, rolled_score,
    normalized, display_score, incident_count, evidence_count, coverage,
    size_unknown, basis, incident_component, rating_component,
    computed_at, scoring_version)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, now(), $14)
ON CONFLICT (entity_id, issue_code) DO UPDATE SET
  own_score = EXCLUDED.own_score, rolled_score = EXCLUDED.rolled_score,
  normalized = EXCLUDED.normalized, display_score = EXCLUDED.display_score,
  incident_count = EXCLUDED.incident_count, evidence_count = EXCLUDED.evidence_count,
  coverage = EXCLUDED.coverage, size_unknown = EXCLUDED.size_unknown,
  basis = EXCLUDED.basis, incident_component = EXCLUDED.incident_component,
  rating_component = EXCLUDED.rating_component,
  computed_at = now(), scoring_version = EXCLUDED.scoring_version;

-- name: RecomputeDisplayScores
-- Step 1: map normalized incident scores to 0-100 (higher is cleaner).
-- Zero-incident rows stay at 100. Companies with normalized > 0 are ranked only
-- among companies with normalized > 0 (mapped onto 5..85) so the ~98% zero-incident
-- tail doesn't crush every company with >= 1 incident down to 0-2. Uses industry
-- peer ranking when the industry bucket has >= 5 companies with incidents, otherwise
-- falls back to issue-wide ranking.
WITH nonzero AS (
  SELECT s.entity_id, s.issue_code,
         count(*) OVER (
           PARTITION BY s.issue_code, left(coalesce(e.industry_code, '00'), 2)
         ) AS ind_n,
         percent_rank() OVER (
           PARTITION BY s.issue_code, left(coalesce(e.industry_code, '00'), 2)
           ORDER BY s.normalized
         ) AS pr_ind,
         percent_rank() OVER (
           PARTITION BY s.issue_code
           ORDER BY s.normalized
         ) AS pr_issue
  FROM entity_issue_scores s
  JOIN entities e ON e.id = s.entity_id
  WHERE s.coverage <> 'none' AND s.normalized IS NOT NULL AND s.normalized > 0
),
pool AS (
  SELECT s.entity_id, s.issue_code,
         CASE
           WHEN s.normalized = 0 THEN 100::numeric
           ELSE round((85 - 80 * (CASE WHEN nz.ind_n >= 5 THEN nz.pr_ind ELSE nz.pr_issue END))::numeric, 0)
         END AS comp
  FROM entity_issue_scores s
  LEFT JOIN nonzero nz
    ON nz.entity_id = s.entity_id AND nz.issue_code = s.issue_code
  WHERE s.coverage <> 'none' AND s.normalized IS NOT NULL
)
UPDATE entity_issue_scores t
SET incident_component = pool.comp
FROM pool
WHERE t.entity_id = pool.entity_id AND t.issue_code = pool.issue_code;

-- name: RecomputeMetricComponents
-- Step 2 (v2 §B.2): turn size-normalized metrics (e.g. GHGRP emissions per $B revenue)
-- into 0-100 industry percentiles and store them in rating_component.
WITH latest_metric AS (
  SELECT DISTINCT ON (r.entity_id, r.issue_code, r.metric)
         r.entity_id, r.issue_code, r.metric, r.normalized_value, r.higher_is_better
  FROM ratings r
  WHERE r.basis = 'metric'
    AND r.issue_code IS NOT NULL
    AND r.normalized_value IS NOT NULL
  ORDER BY r.entity_id, r.issue_code, r.metric, coalesce(r.year, 0) DESC, r.id DESC
),
ranked AS (
  SELECT m.entity_id, m.issue_code,
         CASE WHEN m.higher_is_better THEN
           100 * percent_rank() OVER (
             PARTITION BY m.issue_code, m.metric, left(coalesce(e.industry_code, '00'), 2)
             ORDER BY m.normalized_value ASC
           )
         ELSE
           100 - 100 * percent_rank() OVER (
             PARTITION BY m.issue_code, m.metric, left(coalesce(e.industry_code, '00'), 2)
             ORDER BY m.normalized_value ASC
           )
         END AS metric_score
  FROM latest_metric m
  JOIN entities e ON e.id = m.entity_id
),
agg AS (
  SELECT entity_id, issue_code, round(avg(metric_score)::numeric, 0) AS comp
  FROM ranked
  GROUP BY entity_id, issue_code
)
UPDATE entity_issue_scores t
SET rating_component = agg.comp
FROM agg
WHERE t.entity_id = agg.entity_id AND t.issue_code = agg.issue_code;

-- name: BlendDisplayScores
-- Step 3 (v2 §B.2): blend incident_component and rating_component using the configured
-- weights when both exist, or use whichever single component exists.
UPDATE entity_issue_scores
SET
  display_score = CASE
    WHEN incident_component IS NOT NULL AND rating_component IS NOT NULL
      THEN round((incident_component * $1 + rating_component * $2)::numeric, 0)
    WHEN incident_component IS NOT NULL
      THEN incident_component
    WHEN rating_component IS NOT NULL
      THEN round(rating_component::numeric, 0)
    ELSE NULL
  END,
  basis = CASE
    WHEN incident_component IS NOT NULL AND rating_component IS NOT NULL THEN 'blend'
    WHEN incident_component IS NOT NULL THEN 'incidents'
    WHEN rating_component IS NOT NULL AND basis = 'incidents' THEN 'rating'
    ELSE basis
  END
WHERE coverage <> 'none';

-- name: ClearDisplayScoresWithoutCoverage
UPDATE entity_issue_scores
SET display_score = NULL, incident_component = NULL, rating_component = NULL
WHERE coverage = 'none';

-- name: ScoresForEntities
SELECT entity_id, issue_code, own_score, rolled_score, normalized, display_score,
       incident_count, evidence_count, coverage, size_unknown,
       basis, incident_component, rating_component,
       computed_at, scoring_version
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
                             amount_usd, source_id, source_record_id, recipient_committee_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (source_id, source_record_id) DO UPDATE SET
  entity_id = EXCLUDED.entity_id, cycle = EXCLUDED.cycle,
  recipient_party = EXCLUDED.recipient_party, issue_code = EXCLUDED.issue_code,
  amount_usd = EXCLUDED.amount_usd,
  recipient_committee_id = EXCLUDED.recipient_committee_id;

-- name: PoliticalForEntities
SELECT entity_id, cycle, channel, recipient_party, issue_code, sum(amount_usd)
FROM political_flows
WHERE entity_id = ANY($1::uuid[])
  AND ($2::int IS NULL OR cycle = $2)
GROUP BY entity_id, cycle, channel, recipient_party, issue_code
ORDER BY cycle DESC, channel, sum(amount_usd) DESC;

-- name: UpsertRating
INSERT INTO ratings (entity_id, source_id, metric, value, scale_min, scale_max,
                     higher_is_better, year, url, source_record_id,
                     basis, issue_code, normalized_value, unit)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (source_id, source_record_id, metric) DO UPDATE SET
  entity_id = EXCLUDED.entity_id, value = EXCLUDED.value,
  scale_min = EXCLUDED.scale_min, scale_max = EXCLUDED.scale_max,
  higher_is_better = EXCLUDED.higher_is_better, year = EXCLUDED.year,
  url = EXCLUDED.url, basis = EXCLUDED.basis, issue_code = EXCLUDED.issue_code,
  normalized_value = coalesce(EXCLUDED.normalized_value, ratings.normalized_value),
  unit = EXCLUDED.unit;

-- name: UpdateRatingNormalizedValue
UPDATE ratings SET normalized_value = $2 WHERE id = $1;

-- name: RatingsForEntities
SELECT r.id, r.entity_id, s.name, r.metric, r.value, r.scale_min, r.scale_max,
       r.higher_is_better, r.year, r.url,
       r.basis, r.issue_code, r.normalized_value, r.unit
FROM ratings r JOIN sources s ON s.id = r.source_id
WHERE r.entity_id = ANY($1::uuid[])
ORDER BY r.entity_id, s.name, r.metric;

-- name: EntitiesWithScores
SELECT DISTINCT entity_id FROM entity_issue_scores;
