-- name: InsertFeedback
INSERT INTO feedback (target_kind, target_id, reason, message, email, ip_hash)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, created_at;

-- name: CountFeedbackByIPSince
SELECT count(*) FROM feedback
WHERE ip_hash = $1 AND created_at >= $2;

-- name: UpdateFeedbackStatus
UPDATE feedback SET status = $2 WHERE id = $1;

-- name: InsertCorrection
INSERT INTO corrections (target_kind, target_id, field, old_value, new_value, reason)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, decided_at;

-- name: ListCorrections
SELECT id, target_kind, target_id, field, old_value, new_value, reason, decided_at
FROM corrections
WHERE ($1::text IS NULL OR target_kind = $1)
  AND ($2::uuid IS NULL OR target_id = $2)
ORDER BY decided_at DESC, id DESC
LIMIT $3;

-- name: CorrectionsForTargets
SELECT id, target_kind, target_id, field, old_value, new_value, reason, decided_at
FROM corrections
WHERE target_kind = $1 AND target_id = ANY($2::uuid[])
ORDER BY decided_at ASC, id ASC;
