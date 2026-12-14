-- name: InsertProfile
INSERT INTO profiles (
  issue_weights, political_prefs,
  mode, length, values_answers, politics_answers, political_position,
  fit_politics_weight, edit_token_hash,
  quiz_version, values_top, values_cases, quiz_seed
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
RETURNING id, created_at, updated_at;

-- name: GetProfile
SELECT id, created_at, updated_at, issue_weights, political_prefs,
       mode, length, values_answers, politics_answers, political_position,
       fit_politics_weight, edit_token_hash,
       quiz_version, values_top, values_cases, quiz_seed
FROM profiles WHERE id = $1;

-- name: UpdateProfile
UPDATE profiles SET
  issue_weights       = coalesce($2, issue_weights),
  political_prefs     = coalesce($3, political_prefs),
  mode                = coalesce($4, mode),
  length              = coalesce($5, length),
  values_answers      = coalesce($6, values_answers),
  politics_answers    = coalesce($7, politics_answers),
  political_position  = coalesce($8, political_position),
  fit_politics_weight = coalesce($9, fit_politics_weight),
  quiz_version        = coalesce($10, quiz_version),
  values_top          = coalesce($11, values_top),
  values_cases        = coalesce($12, values_cases),
  quiz_seed           = coalesce($13, quiz_seed),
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
