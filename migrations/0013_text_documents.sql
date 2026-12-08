-- +goose Up
-- Workstream A (spec v2 §A.3): text documents fetched from Wikipedia sections and
-- agency press releases, plus their numbered reference URLs. Re-extraction only runs
-- when revid or content sha256 changes.

CREATE TABLE text_documents (
  id              bigserial PRIMARY KEY,
  source          text NOT NULL,
  url             text NOT NULL,
  title           text NOT NULL,
  entity_id       uuid REFERENCES entities ON DELETE SET NULL,
  revid           text,
  section_heading text NOT NULL DEFAULT '',
  raw_file_id     bigint REFERENCES raw_files,
  body            text NOT NULL,
  sha256          bytea NOT NULL,
  published_on    date,
  extracted_at    timestamptz,
  prompt_version  text,
  status          text NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending', 'extracted', 'skipped', 'failed')),
  created_at      timestamptz NOT NULL DEFAULT now(),
  updated_at      timestamptz NOT NULL DEFAULT now(),
  UNIQUE (source, url, section_heading)
);

CREATE INDEX text_documents_pending_idx
  ON text_documents (source, status, id)
  WHERE status = 'pending';

CREATE TABLE text_document_refs (
  id          bigserial PRIMARY KEY,
  document_id bigint NOT NULL REFERENCES text_documents ON DELETE CASCADE,
  ref_num     int NOT NULL,
  url         text NOT NULL,
  title       text,
  UNIQUE (document_id, ref_num)
);

-- +goose Down
DROP TABLE text_document_refs;
DROP TABLE text_documents;
