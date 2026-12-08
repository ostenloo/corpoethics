-- +goose Up
-- A record a source deliberately declined to load (an unmappable crime code, a row
-- with no finding to record) is not the same as one it failed to parse. Mixing them
-- made a healthy source with a known drop rate report itself as degraded.
ALTER TABLE source_runs ADD COLUMN skipped int NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE source_runs DROP COLUMN skipped;
