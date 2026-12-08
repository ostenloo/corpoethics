-- +goose Up
CREATE TYPE entity_kind AS ENUM ('company','brand','product','fund','government','person');

CREATE TABLE entities (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  kind           entity_kind NOT NULL,
  name           text NOT NULL,
  wikidata_qid   text UNIQUE,
  country        char(2),
  website        text,
  description    text,
  revenue_usd    numeric,
  revenue_year   int,
  employees      int,
  employees_year int,
  is_public      bool,
  dissolved_on   date,
  industry_code  text,
  updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX entities_kind_idx ON entities (kind);
CREATE INDEX entities_name_idx ON entities USING gin (name gin_trgm_ops);

CREATE TABLE entity_identifiers (
  entity_id uuid NOT NULL REFERENCES entities ON DELETE CASCADE,
  scheme    text NOT NULL,
  value     text NOT NULL,
  source_id smallint REFERENCES sources,
  PRIMARY KEY (scheme, value)
);
CREATE INDEX entity_identifiers_entity_idx ON entity_identifiers (entity_id);

CREATE TABLE entity_aliases (
  id         bigserial PRIMARY KEY,
  entity_id  uuid NOT NULL REFERENCES entities ON DELETE CASCADE,
  alias      text NOT NULL,
  norm       text NOT NULL,
  alias_type text NOT NULL,
  source_id  smallint REFERENCES sources
);
CREATE UNIQUE INDEX entity_aliases_uniq ON entity_aliases (entity_id, norm, alias_type);
CREATE INDEX entity_aliases_norm_trgm_idx ON entity_aliases USING gin (norm gin_trgm_ops);
CREATE INDEX entity_aliases_norm_idx ON entity_aliases (norm);

CREATE TABLE product_codes (
  gtin      text PRIMARY KEY,
  entity_id uuid REFERENCES entities ON DELETE SET NULL,
  name      text,
  source_id smallint REFERENCES sources
);

CREATE TABLE categories (
  code        text PRIMARY KEY,
  name        text NOT NULL,
  parent_code text REFERENCES categories
);

CREATE TABLE entity_categories (
  entity_id     uuid NOT NULL REFERENCES entities ON DELETE CASCADE,
  category_code text NOT NULL REFERENCES categories,
  source_id     smallint REFERENCES sources,
  PRIMARY KEY (entity_id, category_code)
);
CREATE INDEX entity_categories_code_idx ON entity_categories (category_code);

-- +goose Down
DROP TABLE entity_categories;
DROP TABLE categories;
DROP TABLE product_codes;
DROP TABLE entity_aliases;
DROP TABLE entity_identifiers;
DROP TABLE entities;
DROP TYPE entity_kind;
