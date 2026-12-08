-- +goose Up
CREATE TABLE political_flows (
  id               bigserial PRIMARY KEY,
  entity_id        uuid NOT NULL REFERENCES entities ON DELETE CASCADE,
  cycle            int NOT NULL,
  channel          text NOT NULL CHECK (channel IN ('pac_contrib','lobbying')),
  recipient_party  text,
  issue_code       text,
  amount_usd       numeric NOT NULL,
  source_id        smallint NOT NULL REFERENCES sources,
  source_record_id text NOT NULL,
  UNIQUE (source_id, source_record_id)
);
CREATE INDEX political_flows_entity_idx ON political_flows (entity_id, cycle);

CREATE TABLE ratings (
  id               bigserial PRIMARY KEY,
  entity_id        uuid NOT NULL REFERENCES entities ON DELETE CASCADE,
  source_id        smallint NOT NULL REFERENCES sources,
  metric           text NOT NULL,
  value            numeric,
  scale_min        numeric,
  scale_max        numeric,
  higher_is_better bool NOT NULL DEFAULT true,
  year             int,
  url              text,
  source_record_id text NOT NULL,
  UNIQUE (source_id, source_record_id, metric)
);
CREATE INDEX ratings_entity_idx ON ratings (entity_id);

CREATE TABLE entity_issue_scores (
  entity_id      uuid NOT NULL REFERENCES entities ON DELETE CASCADE,
  issue_code     text NOT NULL REFERENCES issues,
  own_score      numeric,
  rolled_score   numeric,
  normalized     numeric,
  display_score  numeric,
  incident_count int NOT NULL DEFAULT 0,
  evidence_count int NOT NULL DEFAULT 0,
  coverage       text NOT NULL CHECK (coverage IN ('good','thin','none')),
  size_unknown   bool NOT NULL DEFAULT false,
  computed_at    timestamptz NOT NULL DEFAULT now(),
  scoring_version text NOT NULL,
  PRIMARY KEY (entity_id, issue_code)
);
CREATE INDEX entity_issue_scores_issue_idx ON entity_issue_scores (issue_code);

-- +goose Down
DROP TABLE entity_issue_scores;
DROP TABLE ratings;
DROP TABLE political_flows;
