-- +goose Up
-- Drop the dealbreakers column from profiles. Spec v3 removed dealbreakers
-- everywhere (no quiz toggle, no report callout), and every new profile since
-- v3 stores an empty array. Two pre-v3 profiles carried values; they are
-- discarded.

ALTER TABLE profiles DROP COLUMN IF EXISTS dealbreakers;

-- +goose Down
ALTER TABLE profiles
  ADD COLUMN IF NOT EXISTS dealbreakers text[] NOT NULL DEFAULT '{}';
