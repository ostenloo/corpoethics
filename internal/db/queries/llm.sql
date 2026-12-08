-- name: GetLLMCall
SELECT id, task, model, prompt_version, input_sha256, output, ok,
       tokens_in, tokens_out, profile, cost_usd, batch_id, created_at
FROM llm_calls
WHERE task = $1 AND model = $2 AND prompt_version = $3 AND input_sha256 = $4;

-- name: UpsertLLMCall
INSERT INTO llm_calls (task, model, prompt_version, input_sha256, output, ok,
                       tokens_in, tokens_out, profile, cost_usd, batch_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (task, model, prompt_version, input_sha256) DO UPDATE SET
  output = EXCLUDED.output, ok = EXCLUDED.ok,
  tokens_in = EXCLUDED.tokens_in, tokens_out = EXCLUDED.tokens_out,
  profile = EXCLUDED.profile, cost_usd = EXCLUDED.cost_usd,
  batch_id = EXCLUDED.batch_id
RETURNING id;

-- name: HostedSpendMonth
SELECT coalesce(sum(cost_usd), 0)::double precision
FROM llm_calls
WHERE profile = 'hosted'
  AND created_at >= date_trunc('month', now());

-- name: LocalTokensToday
SELECT coalesce(sum(coalesce(tokens_in, 0) + coalesce(tokens_out, 0)), 0)::bigint
FROM llm_calls
WHERE profile = 'local'
  AND created_at >= date_trunc('day', now());

-- name: UpsertTextDocument
-- Only resets status back to 'pending' when the document content (sha256) or Wikipedia
-- revid has actually changed, so unchanged pages are never re-extracted (spec v2 §A.3).
INSERT INTO text_documents (source, url, title, entity_id, revid, section_heading,
                            raw_file_id, body, sha256, published_on, status)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 'pending')
ON CONFLICT (source, url, section_heading) DO UPDATE SET
  title = EXCLUDED.title,
  entity_id = coalesce(EXCLUDED.entity_id, text_documents.entity_id),
  raw_file_id = coalesce(EXCLUDED.raw_file_id, text_documents.raw_file_id),
  published_on = coalesce(EXCLUDED.published_on, text_documents.published_on),
  body = CASE
    WHEN text_documents.sha256 <> EXCLUDED.sha256
      OR coalesce(text_documents.revid, '') <> coalesce(EXCLUDED.revid, '')
    THEN EXCLUDED.body ELSE text_documents.body END,
  sha256 = EXCLUDED.sha256,
  revid = EXCLUDED.revid,
  status = CASE
    WHEN text_documents.sha256 <> EXCLUDED.sha256
      OR coalesce(text_documents.revid, '') <> coalesce(EXCLUDED.revid, '')
    THEN 'pending' ELSE text_documents.status END,
  extracted_at = CASE
    WHEN text_documents.sha256 <> EXCLUDED.sha256
      OR coalesce(text_documents.revid, '') <> coalesce(EXCLUDED.revid, '')
    THEN NULL ELSE text_documents.extracted_at END,
  updated_at = now()
RETURNING id, (status = 'pending') AS needs_extract;

-- name: DeleteTextDocumentRefs
DELETE FROM text_document_refs WHERE document_id = $1;

-- name: InsertTextDocumentRef
INSERT INTO text_document_refs (document_id, ref_num, url, title)
VALUES ($1, $2, $3, $4)
ON CONFLICT (document_id, ref_num) DO UPDATE SET
  url = EXCLUDED.url, title = EXCLUDED.title;

-- name: ListPendingTextDocuments
SELECT id, source, url, title, entity_id, revid, section_heading,
       raw_file_id, body, sha256, published_on, status
FROM text_documents
WHERE status = 'pending'
  AND ($1::text IS NULL OR source = $1)
ORDER BY id
LIMIT $2;

-- name: TextDocumentRefs
SELECT id, document_id, ref_num, url, title
FROM text_document_refs
WHERE document_id = ANY($1::bigint[])
ORDER BY document_id, ref_num;

-- name: MarkTextDocumentStatus
UPDATE text_documents
SET status = $2,
    prompt_version = coalesce($3, prompt_version),
    extracted_at = CASE WHEN $2 = 'extracted' THEN now() ELSE extracted_at END,
    updated_at = now()
WHERE id = $1;

-- name: PendingTextDocumentCount
SELECT count(*) FROM text_documents WHERE status = 'pending';

-- name: HasCPRDuplicate
-- Pre-LLM skip check (spec v2 §A.3): returns true if a CPR incident already exists for
-- a matching defendant name within ±7 days and (when both carry penalties) within 10%.
SELECT EXISTS (
  SELECT 1
  FROM incidents i
  JOIN sources s ON s.id = i.source_id AND s.name = 'cpr'
  JOIN incident_parties p ON p.incident_id = i.id
  WHERE i.merged_into IS NULL
    AND lower(p.raw_name) LIKE '%' || lower($1) || '%'
    AND abs(i.announced_on - $2::date) <= 7
    AND ($3::numeric IS NULL OR i.penalty_usd IS NULL
         OR abs(i.penalty_usd - $3::numeric) <= greatest(i.penalty_usd, $3::numeric) * 0.10)
);
