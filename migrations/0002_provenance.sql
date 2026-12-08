-- +goose Up
CREATE TABLE sources (
  id              smallserial PRIMARY KEY,
  name            text UNIQUE NOT NULL,
  license_id      text NOT NULL,
  attribution     text NOT NULL,
  homepage_url    text NOT NULL,
  schedule_cron   text NOT NULL,
  max_staleness   interval NOT NULL,
  phase           smallint NOT NULL DEFAULT 1,
  enabled         bool NOT NULL DEFAULT true,
  last_success_at timestamptz
);

CREATE TABLE source_runs (
  id         bigserial PRIMARY KEY,
  source_id  smallint NOT NULL REFERENCES sources,
  started_at timestamptz NOT NULL DEFAULT now(),
  finished_at timestamptz,
  status     text NOT NULL CHECK (status IN ('running','ok','partial','failed')),
  fetched    int NOT NULL DEFAULT 0,
  loaded     int NOT NULL DEFAULT 0,
  rejected   int NOT NULL DEFAULT 0,
  error      text
);
CREATE INDEX source_runs_source_started_idx ON source_runs (source_id, started_at DESC);

CREATE TABLE raw_files (
  id         bigserial PRIMARY KEY,
  run_id     bigint NOT NULL REFERENCES source_runs,
  url        text,
  sha256     bytea NOT NULL,
  path       text NOT NULL,
  bytes      bigint NOT NULL DEFAULT 0,
  fetched_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX raw_files_run_idx ON raw_files (run_id);
CREATE UNIQUE INDEX raw_files_run_sha_idx ON raw_files (run_id, sha256);

-- operational flags: ce llm pause / resume, bootstrap bookkeeping
CREATE TABLE settings (
  key        text PRIMARY KEY,
  value      jsonb NOT NULL,
  updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE settings;
DROP TABLE raw_files;
DROP TABLE source_runs;
DROP TABLE sources;
