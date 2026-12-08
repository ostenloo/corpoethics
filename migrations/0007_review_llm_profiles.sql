-- +goose Up
CREATE TABLE review_queue (
  id         bigserial PRIMARY KEY,
  kind       text NOT NULL,
  subject    jsonb NOT NULL,
  candidates jsonb,
  status     text NOT NULL DEFAULT 'open' CHECK (status IN ('open','resolved','skipped')),
  decision   jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  decided_at timestamptz
);
CREATE INDEX review_queue_open_idx ON review_queue (kind, id) WHERE status = 'open';
CREATE UNIQUE INDEX review_queue_subject_idx ON review_queue (kind, md5(subject::text)) WHERE status = 'open';

-- cache: identical input is never re-billed (phase 2; column kept in v1)
CREATE TABLE llm_calls (
  id            bigserial PRIMARY KEY,
  task          text NOT NULL,
  model         text NOT NULL,
  prompt_version text NOT NULL,
  input_sha256  bytea NOT NULL,
  output        jsonb,
  ok            bool NOT NULL,
  tokens_in     int,
  tokens_out    int,
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (task, model, prompt_version, input_sha256)
);
ALTER TABLE incidents ADD CONSTRAINT incidents_llm_call_fk
  FOREIGN KEY (llm_call_id) REFERENCES llm_calls;

CREATE TABLE profiles (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  issue_weights   jsonb NOT NULL,
  political_prefs jsonb,
  dealbreakers    text[] NOT NULL DEFAULT '{}'
);

CREATE TABLE profile_items (
  profile_id        uuid NOT NULL REFERENCES profiles ON DELETE CASCADE,
  raw_input         text NOT NULL,
  entity_id         uuid REFERENCES entities ON DELETE SET NULL,
  resolve_confidence real,
  usage             text CHECK (usage IN ('daily','weekly','monthly','rarely')),
  PRIMARY KEY (profile_id, raw_input)
);

-- inputs with no candidate above 0.5 (5.6)
CREATE TABLE unresolved_inputs (
  norm        text PRIMARY KEY,
  raw_example text NOT NULL,
  seen_count  int NOT NULL DEFAULT 1,
  first_seen  timestamptz NOT NULL DEFAULT now(),
  last_seen   timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE unresolved_inputs;
DROP TABLE profile_items;
DROP TABLE profiles;
ALTER TABLE incidents DROP CONSTRAINT incidents_llm_call_fk;
DROP TABLE llm_calls;
DROP TABLE review_queue;
