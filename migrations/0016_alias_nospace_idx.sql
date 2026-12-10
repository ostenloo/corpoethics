-- +goose Up
-- Space-insensitive exact alias lookup for lookup-only entity references
-- (CollapsedAliasCandidates): "exxon mobil" = "exxonmobil".
CREATE INDEX IF NOT EXISTS entity_aliases_norm_nospace_idx
  ON entity_aliases (replace(norm, ' ', ''));

-- +goose Down
DROP INDEX IF EXISTS entity_aliases_norm_nospace_idx;
