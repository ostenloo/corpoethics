-- +goose Up
-- Track last view so unused profiles can be deleted after 12 months (spec v2 E.4).
ALTER TABLE profiles ADD COLUMN last_viewed_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX profiles_last_viewed_idx ON profiles (last_viewed_at);

-- +goose Down
DROP INDEX profiles_last_viewed_idx;
ALTER TABLE profiles DROP COLUMN last_viewed_at;
