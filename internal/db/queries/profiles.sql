-- name: InsertProfile
INSERT INTO profiles (
  issue_weights, political_prefs, dealbreakers,
  mode, length, values_answers, politics_answers, political_position,
  fit_politics_weight, edit_token_hash
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING id, created_at, updated_at;

-- name: GetProfile
SELECT id, created_at, updated_at, issue_weights, political_prefs, dealbreakers,
       mode, length, values_answers, politics_answers, political_position,
       fit_politics_weight, edit_token_hash
FROM profiles WHERE id = $1;

-- name: UpdateProfile
UPDATE profiles SET
  issue_weights       = coalesce($2, issue_weights),
  political_prefs     = coalesce($3, political_prefs),
  dealbreakers        = coalesce($4, dealbreakers),
  mode                = coalesce($5, mode),
  length              = coalesce($6, length),
  values_answers      = coalesce($7, values_answers),
  politics_answers    = coalesce($8, politics_answers),
  political_position  = coalesce($9, political_position),
  fit_politics_weight = coalesce($10, fit_politics_weight),
  updated_at          = now()
WHERE id = $1;

-- name: DeleteProfile
DELETE FROM profiles WHERE id = $1;

-- name: UpsertProfileItem
INSERT INTO profile_items (profile_id, raw_input, entity_id, resolve_confidence, usage)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (profile_id, raw_input) DO UPDATE SET
  entity_id = EXCLUDED.entity_id,
  resolve_confidence = EXCLUDED.resolve_confidence,
  usage = coalesce(EXCLUDED.usage, profile_items.usage);

-- name: DeleteAllProfileItems
DELETE FROM profile_items WHERE profile_id = $1;

-- name: ListProfileItems
SELECT raw_input, entity_id, resolve_confidence, usage
FROM profile_items WHERE profile_id = $1 ORDER BY raw_input;

-- name: DeleteProfileItem
DELETE FROM profile_items WHERE profile_id = $1 AND raw_input = $2;

-- name: RecordUnresolvedInput
INSERT INTO unresolved_inputs (norm, raw_example) VALUES ($1, $2)
ON CONFLICT (norm) DO UPDATE SET
  seen_count = unresolved_inputs.seen_count + 1, last_seen = now();

-- name: TopUnresolvedInputs
SELECT norm, raw_example, seen_count, first_seen, last_seen
FROM unresolved_inputs ORDER BY seen_count DESC, last_seen DESC LIMIT $1;

-- name: DeleteUnresolvedInput
DELETE FROM unresolved_inputs WHERE norm = $1;

-- name: TouchProfileLastViewed
UPDATE profiles SET last_viewed_at = now() WHERE id = $1;

-- name: DeleteStaleProfiles
DELETE FROM profiles WHERE last_viewed_at < $1;
