-- +goose Up
-- Spec v7: quiz issue availability gate, company bill votes, and v4 profile fields.

CREATE TABLE IF NOT EXISTS quiz_issue_availability (
  issue_code        text        PRIMARY KEY REFERENCES issues,
  available         bool        NOT NULL,
  rank              int         NOT NULL,
  with_any          int         NOT NULL,
  distinct_scores   int         NOT NULL,
  conflicting_share real        NOT NULL,
  weighted_with_any real        NOT NULL DEFAULT 0,
  computed_at       timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS company_bill_votes (
  entity_id  uuid    NOT NULL REFERENCES entities ON DELETE CASCADE,
  bill_id    text    NOT NULL,
  yea_usd    numeric NOT NULL DEFAULT 0,
  nay_usd    numeric NOT NULL DEFAULT 0,
  cycle_from int     NOT NULL,
  cycle_to   int     NOT NULL,
  PRIMARY KEY (entity_id, bill_id)
);
CREATE INDEX IF NOT EXISTS company_bill_votes_entity_idx ON company_bill_votes (entity_id);

ALTER TABLE profiles
  ADD COLUMN IF NOT EXISTS quiz_version smallint NOT NULL DEFAULT 3,
  ADD COLUMN IF NOT EXISTS values_top   jsonb,
  ADD COLUMN IF NOT EXISTS values_cases jsonb,
  ADD COLUMN IF NOT EXISTS quiz_seed    integer;

-- +goose Down
ALTER TABLE profiles
  DROP COLUMN IF EXISTS quiz_seed,
  DROP COLUMN IF EXISTS values_cases,
  DROP COLUMN IF EXISTS values_top,
  DROP COLUMN IF EXISTS quiz_version;

DROP TABLE IF EXISTS company_bill_votes;
DROP TABLE IF EXISTS quiz_issue_availability;
