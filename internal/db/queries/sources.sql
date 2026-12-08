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
SELECT id, name, license_id, attribution, homepage_url, schedule_cron,
       max_staleness, ownership_authority, phase, enabled, last_success_at,
       (last_success_at IS NULL OR now() - last_success_at > max_staleness) AS stale
FROM sources
ORDER BY phase, name;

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
