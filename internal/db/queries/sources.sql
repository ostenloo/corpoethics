-- name: UpsertSource
INSERT INTO sources (name, license_id, attribution, homepage_url, schedule_cron,
                     max_staleness, ownership_authority, phase, enabled)
VALUES ($1, $2, $3, $4, $5, $6::interval, $7, $8, $9)
ON CONFLICT (name) DO UPDATE SET
  license_id = EXCLUDED.license_id,
  attribution = EXCLUDED.attribution,
  homepage_url = EXCLUDED.homepage_url,
  schedule_cron = EXCLUDED.schedule_cron,
  max_staleness = EXCLUDED.max_staleness,
  ownership_authority = EXCLUDED.ownership_authority,
  phase = EXCLUDED.phase,
  enabled = EXCLUDED.enabled
RETURNING id;

-- name: ListSources
SELECT s.id, s.name, s.license_id, s.attribution, s.homepage_url, s.schedule_cron,
       s.max_staleness, s.ownership_authority, s.phase, s.enabled, s.last_success_at,
       rf_latest.newest_raw_at,
       CASE WHEN s.schedule_cron = 'manual' THEN
         (rf_latest.newest_raw_at IS NULL OR now() - rf_latest.newest_raw_at > s.max_staleness)
       ELSE
         (s.last_success_at IS NULL OR now() - s.last_success_at > s.max_staleness)
       END AS stale
FROM sources s
LEFT JOIN LATERAL (
  SELECT max(rf.fetched_at) AS newest_raw_at
  FROM raw_files rf
  JOIN source_runs sr ON sr.id = rf.run_id
  WHERE sr.source_id = s.id
) rf_latest ON true
ORDER BY s.phase, s.name;

-- name: SourceIDByName
SELECT id FROM sources WHERE name = $1;

-- name: SourceAttribution
SELECT DISTINCT s.name, s.license_id, s.attribution
FROM sources s
WHERE s.name = ANY($1::text[])
ORDER BY s.name;

-- name: StartRun
INSERT INTO source_runs (source_id, status) VALUES ($1, 'running') RETURNING id;

-- name: FinishRun
UPDATE source_runs
SET finished_at = now(), status = $2, fetched = $3, loaded = $4, rejected = $5,
    skipped = $6, error = $7
WHERE id = $1;

-- name: MarkSourceSuccess
UPDATE sources SET last_success_at = now() WHERE id = $1;

-- name: LastRunStartedAt
-- NULL when the source has never finished a run, which the caller turns into the
-- zero time so a first run fetches everything.
SELECT max(started_at)
FROM source_runs WHERE source_id = $1 AND status IN ('ok', 'partial');

-- name: InsertRawFile
INSERT INTO raw_files (run_id, url, sha256, path, bytes)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (run_id, sha256) DO UPDATE SET path = EXCLUDED.path
RETURNING id;

-- name: SourceRowCounts
SELECT s.name,
       (SELECT count(*) FROM incidents i WHERE i.source_id = s.id)        AS incidents,
       (SELECT count(*) FROM ownership_edges e WHERE e.source_id = s.id)  AS edges,
       (SELECT count(*) FROM political_flows p WHERE p.source_id = s.id)  AS political_flows,
       (SELECT count(*) FROM ratings r WHERE r.source_id = s.id)          AS ratings
FROM sources s ORDER BY s.name;

-- name: GetSetting
SELECT value FROM settings WHERE key = $1;

-- name: SetSetting
INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, now())
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now();

-- name: LatestSourceRuns
-- Most recent run per enabled source, used by the hourly alert check (spec v2 E.3).
SELECT DISTINCT ON (s.id) s.name, r.status, r.started_at, r.finished_at, r.error
FROM sources s
JOIN source_runs r ON r.source_id = s.id
WHERE s.enabled = true
ORDER BY s.id, r.started_at DESC;

-- name: LLMTokensToday
SELECT coalesce(sum(coalesce(tokens_in, 0) + coalesce(tokens_out, 0)), 0)
FROM llm_calls
WHERE created_at >= date_trunc('day', now());

-- name: ListSettingsByPrefix
SELECT key, value, updated_at
FROM settings
WHERE key LIKE $1
ORDER BY key;

-- name: RawFilesForSource
SELECT rf.id, coalesce(rf.url, ''), rf.path
FROM raw_files rf
JOIN source_runs sr ON sr.id = rf.run_id
JOIN sources s ON s.id = sr.source_id
WHERE s.name = $1
ORDER BY rf.id;

-- name: ConflictingChainMatchesForSource
-- Counts matched incidents and ratings from this source whose resolved entity
-- rolls up through an ownership chain flagged as conflicting (spec v6 §6).
WITH conflict_children AS (
  SELECT DISTINCT child_id FROM ownership_consensus WHERE conflict
),
conflicted_entities AS (
  SELECT DISTINCT oc.descendant_id AS entity_id
  FROM ownership_closure oc
  WHERE EXISTS (
    SELECT 1 FROM conflict_children cc WHERE cc.child_id = ANY(oc.path[2:])
  )
  UNION
  SELECT child_id FROM conflict_children
),
inc_cnt AS (
  SELECT count(DISTINCT i.id)::bigint AS n
  FROM incidents i
  JOIN incident_parties ip ON ip.incident_id = i.id
  JOIN conflicted_entities ce ON ce.entity_id = ip.entity_id
  WHERE i.source_id = $1
    AND i.merged_into IS NULL
    AND ip.match_status IN ('auto', 'confirmed')
),
rat_cnt AS (
  SELECT count(DISTINCT r.id)::bigint AS n
  FROM ratings r
  JOIN conflicted_entities ce ON ce.entity_id = r.entity_id
  WHERE r.source_id = $1
),
pol_cnt AS (
  SELECT count(DISTINCT p.id)::bigint AS n
  FROM political_flows p
  JOIN conflicted_entities ce ON ce.entity_id = p.entity_id
  WHERE p.source_id = $1
)
SELECT (SELECT n FROM inc_cnt) + (SELECT n FROM rat_cnt) + (SELECT n FROM pol_cnt);
