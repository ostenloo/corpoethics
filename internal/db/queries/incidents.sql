-- name: UpsertIssue
INSERT INTO issues (code, name, parent_code, description, polarity, sort_order)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (code) DO UPDATE SET
  name = EXCLUDED.name, parent_code = EXCLUDED.parent_code,
  description = EXCLUDED.description, polarity = EXCLUDED.polarity,
  sort_order = EXCLUDED.sort_order;

-- name: ListIssues
SELECT code, name, parent_code, description, polarity, deprecated
FROM issues ORDER BY sort_order, code;

-- name: UpsertIncident
INSERT INTO incidents (title, summary, status, severity, severity_basis, occurred_from,
                       occurred_to, announced_on, penalty_usd, affected_count, agency,
                       jurisdiction, country, extraction, llm_call_id, confidence,
                       dedupe_key, source_id, source_record_id, source_verified, via)
VALUES ($1, $2, $3::incident_status, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14,
        $15, $16, $17, $18, $19, $20, $21)
ON CONFLICT (source_id, source_record_id) DO UPDATE SET
  title = EXCLUDED.title, summary = EXCLUDED.summary, status = EXCLUDED.status,
  severity = EXCLUDED.severity, severity_basis = EXCLUDED.severity_basis,
  occurred_from = EXCLUDED.occurred_from, occurred_to = EXCLUDED.occurred_to,
  announced_on = EXCLUDED.announced_on, penalty_usd = EXCLUDED.penalty_usd,
  affected_count = EXCLUDED.affected_count, agency = EXCLUDED.agency,
  jurisdiction = EXCLUDED.jurisdiction, country = EXCLUDED.country,
  extraction = EXCLUDED.extraction, llm_call_id = EXCLUDED.llm_call_id,
  confidence = EXCLUDED.confidence, dedupe_key = EXCLUDED.dedupe_key,
  source_verified = EXCLUDED.source_verified, via = EXCLUDED.via
RETURNING id;

-- name: UpsertIncidentIssue
INSERT INTO incident_issues (incident_id, issue_code) VALUES ($1, $2)
ON CONFLICT DO NOTHING;

-- name: DeleteIncidentIssuesNotIn
DELETE FROM incident_issues
WHERE incident_id = $1 AND NOT (issue_code = ANY($2::text[]));

-- name: UpsertEvidence
INSERT INTO incident_evidence (incident_id, url, publisher, published_on, archived_url,
                               quote, quote_verified, raw_file_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (incident_id, url, md5(quote)) DO UPDATE SET
  publisher = EXCLUDED.publisher, published_on = EXCLUDED.published_on,
  archived_url = coalesce(EXCLUDED.archived_url, incident_evidence.archived_url),
  quote_verified = EXCLUDED.quote_verified,
  raw_file_id = coalesce(EXCLUDED.raw_file_id, incident_evidence.raw_file_id)
RETURNING id;

-- name: EvidenceForIncidents
SELECT incident_id, url, publisher, published_on, archived_url, quote, quote_verified
FROM incident_evidence WHERE incident_id = ANY($1::uuid[]) ORDER BY incident_id, id;

-- name: IncidentsWithoutEvidence
SELECT count(*) FROM incidents i
WHERE i.merged_into IS NULL
  AND NOT EXISTS (SELECT 1 FROM incident_evidence e WHERE e.incident_id = i.id);

-- name: UpsertParty
INSERT INTO incident_parties (incident_id, raw_name, role, entity_id, match_method,
                              match_score, match_status)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (incident_id, raw_name) DO UPDATE SET
  role = EXCLUDED.role
WHERE incident_parties.match_status = 'unmatched';

-- name: SetPartyMatch
UPDATE incident_parties
SET entity_id = $3, match_method = $4, match_score = $5, match_status = $6
WHERE incident_id = $1 AND raw_name = $2;

-- name: SetPartyMatchWithRole
UPDATE incident_parties
SET entity_id = $3, match_method = $4, match_score = $5, match_status = $6, role = $7
WHERE incident_id = $1 AND raw_name = $2;

-- name: PartiesToResolve
SELECT incident_id, raw_name, role
FROM incident_parties
WHERE match_status = 'unmatched'
ORDER BY incident_id, raw_name
LIMIT $1;

-- name: PartiesToResolveAfter
SELECT incident_id, raw_name, role
FROM incident_parties
WHERE match_status = 'unmatched'
  AND (incident_id, raw_name) > ($1::uuid, $2::text)
ORDER BY incident_id, raw_name
LIMIT $3;

-- name: PartiesForIncidents
SELECT incident_id, raw_name, role, entity_id, match_method, match_score, match_status
FROM incident_parties WHERE incident_id = ANY($1::uuid[]) ORDER BY incident_id, raw_name;

-- name: PartyStatusCounts
SELECT match_status, count(*) FROM incident_parties GROUP BY match_status;

-- name: UpsertPartyDecision
INSERT INTO party_decisions (norm, entity_id, rejected) VALUES ($1, $2, $3)
ON CONFLICT (norm) DO UPDATE SET entity_id = EXCLUDED.entity_id,
  rejected = EXCLUDED.rejected, decided_at = now();

-- name: GetPartyDecision
SELECT entity_id, rejected FROM party_decisions WHERE norm = $1;

-- name: IncidentsForEntities
-- Incidents attached to any of the given entities (scope=own passes one entity,
-- scope=group passes the entity plus its closure). Keyset pagination on
-- (announced_on DESC, id) so pages are stable while new incidents arrive.
SELECT DISTINCT i.id, i.title, i.summary, i.status::text, i.severity, i.severity_basis,
       i.occurred_from, i.occurred_to, i.announced_on, i.penalty_usd, i.affected_count,
       i.agency, i.jurisdiction, i.country, i.extraction, i.confidence,
       i.source_verified, i.via, s.name AS source_name, p.entity_id, p.role
FROM incident_parties p
JOIN incidents i ON i.id = p.incident_id
JOIN sources s   ON s.id = i.source_id
WHERE p.entity_id = ANY($1::uuid[])
  AND p.match_status IN ('auto', 'confirmed')
  AND i.merged_into IS NULL
  AND ($2::text[] IS NULL OR EXISTS (
        SELECT 1 FROM incident_issues ii
        WHERE ii.incident_id = i.id AND ii.issue_code = ANY($2::text[])))
  AND ($3::text IS NULL OR i.status::text = $3)
  AND ($4::date IS NULL OR i.announced_on >= $4)
  AND ($5::date IS NULL OR i.announced_on < $5
       OR (i.announced_on = $5 AND i.id > $6::uuid))
ORDER BY i.announced_on DESC, i.id
LIMIT $7;

-- name: IssuesForIncidents
SELECT incident_id, issue_code FROM incident_issues
WHERE incident_id = ANY($1::uuid[]) ORDER BY incident_id, issue_code;

-- name: ScoringInputs
-- Everything the scoring engine needs for one entity and its descendants (6.3):
-- one row per (entity, incident, issue).
SELECT p.entity_id, i.id, ii.issue_code, i.severity, i.status::text, i.announced_on,
       p.role, i.penalty_usd, i.source_verified, i.via
FROM incident_parties p
JOIN incidents i       ON i.id = p.incident_id AND i.merged_into IS NULL
JOIN incident_issues ii ON ii.incident_id = i.id
WHERE p.entity_id = ANY($1::uuid[])
  AND p.match_status IN ('auto', 'confirmed');

-- name: EvidenceCountsByEntityIssue
SELECT p.entity_id, ii.issue_code, count(DISTINCT e.id)
FROM incident_parties p
JOIN incidents i        ON i.id = p.incident_id AND i.merged_into IS NULL
JOIN incident_issues ii ON ii.incident_id = i.id
JOIN incident_evidence e ON e.incident_id = i.id
WHERE p.entity_id = ANY($1::uuid[]) AND p.match_status IN ('auto', 'confirmed')
GROUP BY p.entity_id, ii.issue_code;

-- name: DedupeCandidates
-- Pairs that may be the same event: a shared resolved entity, a shared top-level
-- issue, and announced_on within the window (5.5).
SELECT a.id, b.id, a.penalty_usd, b.penalty_usd, a.source_id, b.source_id,
       a.announced_on, b.announced_on
FROM incidents a
JOIN incident_parties pa ON pa.incident_id = a.id AND pa.match_status IN ('auto','confirmed')
JOIN incident_parties pb ON pb.entity_id = pa.entity_id AND pb.match_status IN ('auto','confirmed')
JOIN incidents b ON b.id = pb.incident_id
WHERE a.id < b.id
  AND a.merged_into IS NULL AND b.merged_into IS NULL
  AND a.source_id <> b.source_id
  AND abs(a.announced_on - b.announced_on) <= $1
  AND EXISTS (
    SELECT 1 FROM incident_issues ia JOIN incident_issues ib ON true
    WHERE ia.incident_id = a.id AND ib.incident_id = b.id
      AND split_part(ia.issue_code, '.', 1) = split_part(ib.issue_code, '.', 1))
GROUP BY a.id, b.id, a.penalty_usd, b.penalty_usd, a.source_id, b.source_id,
         a.announced_on, b.announced_on;

-- name: MergeIncident
-- The surviving incident keeps every evidence row; the merged one points at it.
UPDATE incidents SET merged_into = $2 WHERE id = $1 AND merged_into IS NULL;

-- name: MoveEvidence
UPDATE incident_evidence SET incident_id = $2
WHERE incident_id = $1
  AND NOT EXISTS (
    SELECT 1 FROM incident_evidence k
    WHERE k.incident_id = $2 AND k.url = incident_evidence.url
      AND md5(k.quote) = md5(incident_evidence.quote));

-- name: AdoptNumericFields
-- Numeric fields come from the most specific source: the one that reported a value
-- where the survivor has none (5.5).
UPDATE incidents sv SET
  penalty_usd    = coalesce(sv.penalty_usd, mg.penalty_usd),
  affected_count = coalesce(sv.affected_count, mg.affected_count),
  occurred_from  = coalesce(sv.occurred_from, mg.occurred_from),
  occurred_to    = coalesce(sv.occurred_to, mg.occurred_to)
FROM incidents mg
WHERE sv.id = $1 AND mg.id = $2;

-- name: IncidentCountsByIssue
SELECT ii.issue_code, s.name, count(DISTINCT i.id)
FROM incidents i
JOIN incident_issues ii ON ii.incident_id = i.id
JOIN sources s ON s.id = i.source_id
WHERE i.merged_into IS NULL
GROUP BY ii.issue_code, s.name ORDER BY ii.issue_code, s.name;

-- name: TouchedEntities
-- Entities whose incidents changed in this run, so rescoring can be restricted (5.7).
SELECT DISTINCT p.entity_id FROM incident_parties p
JOIN incidents i ON i.id = p.incident_id
WHERE i.source_id = $1 AND p.entity_id IS NOT NULL
  AND p.match_status IN ('auto', 'confirmed');

-- name: LLMIncidentsWithIssues
-- Model-extracted incidents with their current issue codes, for `ce reclassify`.
SELECT i.id, i.title, i.summary,
       coalesce(array_agg(ii.issue_code ORDER BY ii.issue_code) FILTER (WHERE ii.issue_code IS NOT NULL), '{}')
FROM incidents i
LEFT JOIN incident_issues ii ON ii.incident_id = i.id
WHERE i.extraction = 'llm' AND i.merged_into IS NULL
GROUP BY i.id, i.title, i.summary
ORDER BY i.id;

-- name: EntitiesForIncidents
SELECT DISTINCT entity_id FROM incident_parties
WHERE incident_id = ANY($1::uuid[]) AND entity_id IS NOT NULL
  AND match_status IN ('auto', 'confirmed');
