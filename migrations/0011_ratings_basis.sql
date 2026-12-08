-- +goose Up
-- Non-incident scoring inputs (metrics like GHGRP emissions and ratings like
-- Wikirate benchmarks) plus per-component breakdowns (spec v2 §B.2).
ALTER TABLE ratings
  ADD COLUMN basis            text NOT NULL DEFAULT 'rating' CHECK (basis IN ('metric','rating','certification')),
  ADD COLUMN issue_code       text REFERENCES issues,
  ADD COLUMN normalized_value numeric,
  ADD COLUMN unit             text;
CREATE INDEX ratings_issue_basis_idx ON ratings (issue_code, basis) WHERE issue_code IS NOT NULL;

ALTER TABLE entity_issue_scores
  ADD COLUMN basis              text NOT NULL DEFAULT 'incidents' CHECK (basis IN ('incidents','metric','rating','blend')),
  ADD COLUMN incident_component numeric,
  ADD COLUMN rating_component   numeric;

-- +goose Down
ALTER TABLE entity_issue_scores
  DROP COLUMN rating_component,
  DROP COLUMN incident_component,
  DROP COLUMN basis;
DROP INDEX ratings_issue_basis_idx;
ALTER TABLE ratings
  DROP COLUMN unit,
  DROP COLUMN normalized_value,
  DROP COLUMN issue_code,
  DROP COLUMN basis;
