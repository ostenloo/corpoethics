-- +goose Up
-- Spec v6 §3: employee giving (fec_indiv), corporate super PACs (fec_corp),
-- and lobbyist/registrant contributions (lda203).

-- 1. Extend political_flows channels and add nullable recipient_committee_id (metadata-only).
ALTER TABLE political_flows
  DROP CONSTRAINT IF EXISTS political_flows_channel_check;
ALTER TABLE political_flows
  ADD CONSTRAINT political_flows_channel_check
  CHECK (channel IN ('pac_contrib', 'lobbying', 'employee_contrib', 'corp_superpac', 'lobbyist_contrib'));

ALTER TABLE political_flows
  ADD COLUMN IF NOT EXISTS recipient_committee_id text;

-- 2. Employee candidate-level flows (spec v6 §3.1).
CREATE TABLE IF NOT EXISTS employee_candidate_flows (
  entity_id        uuid     NOT NULL REFERENCES entities ON DELETE CASCADE,
  cycle            int      NOT NULL,
  fec_candidate_id text     NOT NULL,
  amount_usd       numeric  NOT NULL,
  contributors     int      NOT NULL,
  source_id        smallint NOT NULL REFERENCES sources,
  PRIMARY KEY (entity_id, cycle, fec_candidate_id, source_id)
);
CREATE INDEX IF NOT EXISTS employee_candidate_flows_cand_idx
  ON employee_candidate_flows (fec_candidate_id, cycle);

-- 3. Add basis ('pac' | 'employee') to company_political_positions (small table).
ALTER TABLE company_political_positions
  ADD COLUMN IF NOT EXISTS basis text NOT NULL DEFAULT 'pac'
  CHECK (basis IN ('pac', 'employee'));

ALTER TABLE company_political_positions
  DROP CONSTRAINT IF EXISTS company_political_positions_pkey;
ALTER TABLE company_political_positions
  ADD PRIMARY KEY (entity_id, axis, basis);

-- +goose Down
ALTER TABLE company_political_positions
  DROP CONSTRAINT IF EXISTS company_political_positions_pkey;
DELETE FROM company_political_positions WHERE basis <> 'pac';
ALTER TABLE company_political_positions
  DROP COLUMN IF EXISTS basis;
ALTER TABLE company_political_positions
  ADD PRIMARY KEY (entity_id, axis);

DROP TABLE IF EXISTS employee_candidate_flows;

ALTER TABLE political_flows
  DROP COLUMN IF EXISTS recipient_committee_id;
ALTER TABLE political_flows
  DROP CONSTRAINT IF EXISTS political_flows_channel_check;
ALTER TABLE political_flows
  ADD CONSTRAINT political_flows_channel_check
  CHECK (channel IN ('pac_contrib', 'lobbying'));
