-- +goose Up
-- Workstream A (spec v2 §A.1, §A.2, §A.4): track hosted vs local LLM profiles,
-- batch IDs, and spend on llm_calls; track cited-source verification and provenance
-- label ("via wikipedia") on extracted incidents.

ALTER TABLE llm_calls
  ADD COLUMN profile  text NOT NULL DEFAULT 'local' CHECK (profile IN ('hosted', 'local')),
  ADD COLUMN cost_usd numeric NOT NULL DEFAULT 0,
  ADD COLUMN batch_id text;

CREATE INDEX llm_calls_profile_created_idx ON llm_calls (profile, created_at);

ALTER TABLE incidents
  ADD COLUMN source_verified bool NOT NULL DEFAULT true,
  ADD COLUMN via             text;

-- +goose Down
ALTER TABLE incidents
  DROP COLUMN via,
  DROP COLUMN source_verified;

DROP INDEX IF EXISTS llm_calls_profile_created_idx;

ALTER TABLE llm_calls
  DROP COLUMN batch_id,
  DROP COLUMN cost_usd,
  DROP COLUMN profile;
