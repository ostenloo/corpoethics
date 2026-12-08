-- +goose Up
-- Public error reports (spec v2 E.2). Rate-limited to 5 per IP per day using ip_hash.
CREATE TABLE feedback (
  id          bigserial PRIMARY KEY,
  target_kind text NOT NULL CHECK (target_kind IN ('entity','incident','report')),
  target_id   uuid NOT NULL,
  reason      text NOT NULL,
  message     text NOT NULL,
  email       text,
  ip_hash     text NOT NULL,
  status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open','accepted','rejected')),
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX feedback_ip_created_idx ON feedback (ip_hash, created_at DESC);
CREATE INDEX feedback_target_idx ON feedback (target_kind, target_id);

-- Human-accepted corrections layered on top of source data so re-ingest never
-- overwrites a reviewed fix (spec v2 E.2).
CREATE TABLE corrections (
  id          bigserial PRIMARY KEY,
  target_kind text NOT NULL CHECK (target_kind IN ('entity','incident')),
  target_id   uuid NOT NULL,
  field       text NOT NULL,
  old_value   jsonb,
  new_value   jsonb NOT NULL,
  reason      text NOT NULL,
  decided_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX corrections_target_idx ON corrections (target_kind, target_id, decided_at DESC);

-- +goose Down
DROP TABLE corrections;
DROP TABLE feedback;
