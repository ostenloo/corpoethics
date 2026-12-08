-- +goose Up
CREATE TABLE issues (
  code        text PRIMARY KEY,
  name        text NOT NULL,
  parent_code text REFERENCES issues,
  description text NOT NULL,
  polarity    text NOT NULL CHECK (polarity IN ('harm','benefit','directional')),
  deprecated  bool NOT NULL DEFAULT false,
  sort_order  int  NOT NULL DEFAULT 0
);

CREATE TYPE incident_status AS ENUM
  ('allegation','charged','settled','adjudicated','admitted','dismissed','overturned');

CREATE TABLE incidents (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  title            text NOT NULL,
  summary          text NOT NULL,
  status           incident_status NOT NULL,
  severity         smallint NOT NULL CHECK (severity BETWEEN 1 AND 5),
  severity_basis   text NOT NULL,
  occurred_from    date,
  occurred_to      date,
  announced_on     date NOT NULL,
  penalty_usd      numeric,
  affected_count   int,
  agency           text,
  jurisdiction     text,
  country          char(2),
  extraction       text NOT NULL CHECK (extraction IN ('structured','llm')),
  llm_call_id      bigint,
  confidence       real NOT NULL,
  dedupe_key       text NOT NULL,
  merged_into      uuid REFERENCES incidents,
  source_id        smallint NOT NULL REFERENCES sources,
  source_record_id text NOT NULL,
  created_at       timestamptz NOT NULL DEFAULT now(),
  UNIQUE (source_id, source_record_id)
);
CREATE INDEX incidents_announced_idx  ON incidents (announced_on DESC);
CREATE INDEX incidents_dedupe_idx     ON incidents (dedupe_key);
CREATE INDEX incidents_live_idx       ON incidents (id) WHERE merged_into IS NULL;

CREATE TABLE incident_issues (
  incident_id uuid NOT NULL REFERENCES incidents ON DELETE CASCADE,
  issue_code  text NOT NULL REFERENCES issues,
  PRIMARY KEY (incident_id, issue_code)
);
CREATE INDEX incident_issues_code_idx ON incident_issues (issue_code);

CREATE TABLE incident_evidence (
  id             bigserial PRIMARY KEY,
  incident_id    uuid NOT NULL REFERENCES incidents ON DELETE CASCADE,
  url            text NOT NULL,
  publisher      text,
  published_on   date,
  archived_url   text,
  quote          text NOT NULL,
  quote_verified bool NOT NULL,
  raw_file_id    bigint REFERENCES raw_files
);
CREATE INDEX incident_evidence_incident_idx ON incident_evidence (incident_id);
-- Evidence is re-asserted on every re-run of a source, so it needs an idempotency key.
CREATE UNIQUE INDEX incident_evidence_uniq ON incident_evidence (incident_id, url, md5(quote));

CREATE TABLE incident_parties (
  incident_id  uuid NOT NULL REFERENCES incidents ON DELETE CASCADE,
  raw_name     text NOT NULL,
  role         text NOT NULL,
  entity_id    uuid REFERENCES entities ON DELETE SET NULL,
  match_method text,
  match_score  real,
  match_status text NOT NULL CHECK (match_status IN ('auto','needs_review','confirmed','rejected','unmatched')),
  PRIMARY KEY (incident_id, raw_name)
);
CREATE INDEX incident_parties_entity_idx ON incident_parties (entity_id)
  WHERE match_status IN ('auto','confirmed');
CREATE INDEX incident_parties_status_idx ON incident_parties (match_status);

-- resolution decisions are reused for the same raw name (5.3)
CREATE TABLE party_decisions (
  norm       text PRIMARY KEY,
  entity_id  uuid REFERENCES entities ON DELETE CASCADE,
  rejected   bool NOT NULL DEFAULT false,
  decided_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE party_decisions;
DROP TABLE incident_parties;
DROP TABLE incident_evidence;
DROP TABLE incident_issues;
DROP TABLE incidents;
DROP TYPE incident_status;
DROP TABLE issues;
