-- +goose Up
-- Spec v3: redesigned quiz, edit keys, congressional roll-call votes,
-- FEC candidate-level PAC flows, and company political positions.

ALTER TABLE profiles
  ADD COLUMN IF NOT EXISTS mode                text CHECK (mode IN ('values','politics','both')),
  ADD COLUMN IF NOT EXISTS length              text CHECK (length IN ('short','medium','long')),
  ADD COLUMN IF NOT EXISTS values_answers      jsonb,
  ADD COLUMN IF NOT EXISTS politics_answers    jsonb,
  ADD COLUMN IF NOT EXISTS political_position  jsonb,
  ADD COLUMN IF NOT EXISTS fit_politics_weight real NOT NULL DEFAULT 0.5 CHECK (fit_politics_weight BETWEEN 0 AND 1),
  ADD COLUMN IF NOT EXISTS edit_token_hash     bytea,
  ADD COLUMN IF NOT EXISTS updated_at          timestamptz NOT NULL DEFAULT now();

CREATE TABLE roll_calls (
  congress  int  NOT NULL,
  chamber   text NOT NULL CHECK (chamber IN ('house','senate')),
  roll      int  NOT NULL,
  date      date,
  question  text NOT NULL,
  PRIMARY KEY (congress, chamber, roll)
);

CREATE TABLE member_votes (
  congress    int  NOT NULL,
  chamber     text NOT NULL CHECK (chamber IN ('house','senate')),
  roll        int  NOT NULL,
  bioguide_id text NOT NULL,
  vote        text NOT NULL CHECK (vote IN ('yea','nay','present','not_voting')),
  PRIMARY KEY (congress, chamber, roll, bioguide_id),
  FOREIGN KEY (congress, chamber, roll) REFERENCES roll_calls (congress, chamber, roll) ON DELETE CASCADE
);
CREATE INDEX member_votes_bioguide_idx ON member_votes (bioguide_id);

CREATE TABLE legislator_fec_ids (
  bioguide_id      text NOT NULL,
  fec_candidate_id text NOT NULL,
  PRIMARY KEY (bioguide_id, fec_candidate_id)
);
CREATE INDEX legislator_fec_ids_cand_idx ON legislator_fec_ids (fec_candidate_id);

CREATE TABLE pac_candidate_flows (
  entity_id        uuid     NOT NULL REFERENCES entities ON DELETE CASCADE,
  cycle            int      NOT NULL,
  fec_candidate_id text     NOT NULL,
  amount_usd       numeric  NOT NULL,
  source_id        smallint NOT NULL REFERENCES sources,
  PRIMARY KEY (entity_id, cycle, fec_candidate_id, source_id)
);
CREATE INDEX pac_candidate_flows_cand_idx ON pac_candidate_flows (fec_candidate_id, cycle);

CREATE TABLE company_political_positions (
  entity_id        uuid        NOT NULL REFERENCES entities ON DELETE CASCADE,
  axis             text        NOT NULL CHECK (axis IN ('economy','choices')),
  position         real        NOT NULL,
  position_sd      real        NOT NULL,
  recipients_count int         NOT NULL,
  dollars_mapped   numeric     NOT NULL,
  cycle_from       int         NOT NULL,
  cycle_to         int         NOT NULL,
  computed_at      timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (entity_id, axis)
);

-- +goose Down
DROP TABLE company_political_positions;
DROP TABLE pac_candidate_flows;
DROP TABLE legislator_fec_ids;
DROP TABLE member_votes;
DROP TABLE roll_calls;
ALTER TABLE profiles
  DROP COLUMN IF EXISTS edit_token_hash,
  DROP COLUMN IF EXISTS fit_politics_weight,
  DROP COLUMN IF EXISTS political_position,
  DROP COLUMN IF EXISTS politics_answers,
  DROP COLUMN IF EXISTS values_answers,
  DROP COLUMN IF EXISTS length,
  DROP COLUMN IF EXISTS mode;
