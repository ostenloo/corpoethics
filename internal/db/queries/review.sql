-- name: EnqueueReview
INSERT INTO review_queue (kind, subject, candidates)
VALUES ($1, $2, $3)
ON CONFLICT (kind, md5(subject::text)) WHERE status = 'open' DO NOTHING
RETURNING id;

-- name: ListOpenReview
SELECT id, kind, subject, candidates, created_at
FROM review_queue
WHERE status = 'open' AND ($1::text IS NULL OR kind = $1) AND ($2::bigint IS NULL OR id > $2)
ORDER BY id LIMIT $3;

-- name: GetReviewItem
SELECT id, kind, subject, candidates, status, decision, created_at, decided_at
FROM review_queue WHERE id = $1;

-- name: DecideReview
UPDATE review_queue SET status = $2, decision = $3, decided_at = now() WHERE id = $1;

-- name: CountOpenReviewByKind
SELECT kind, count(*) FROM review_queue WHERE status = 'open' GROUP BY kind ORDER BY kind;

-- name: CountDecidedReviewSince
SELECT count(*) FROM review_queue WHERE decided_at IS NOT NULL AND decided_at >= $1;
