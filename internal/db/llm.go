package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// LLM profile constants (spec v2 §A.1).
const (
	LLMProfileHosted = "hosted"
	LLMProfileLocal  = "local"
)

// TextDocument statuses.
const (
	DocPending   = "pending"
	DocExtracted = "extracted"
	DocSkipped   = "skipped"
	DocFailed    = "failed"
)

// LLMCall is one cached LLM invocation in llm_calls.
type LLMCall struct {
	ID            int64
	Task          string
	Model         string
	PromptVersion string
	InputSHA256   []byte
	Output        json.RawMessage
	OK            bool
	TokensIn      int
	TokensOut     int
	Profile       string
	CostUSD       float64
	BatchID       *string
	CreatedAt     time.Time
}

// GetLLMCall checks the llm_calls cache for an identical (task, model, prompt_version, input).
func (d *DB) GetLLMCall(ctx context.Context, task, model, promptVersion string, sha []byte) (*LLMCall, bool, error) {
	var c LLMCall
	var tokIn, tokOut *int
	err := d.Pool.QueryRow(ctx, d.q.get("GetLLMCall"), task, model, promptVersion, sha).Scan(
		&c.ID, &c.Task, &c.Model, &c.PromptVersion, &c.InputSHA256, &c.Output, &c.OK,
		&tokIn, &tokOut, &c.Profile, &c.CostUSD, &c.BatchID, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if tokIn != nil {
		c.TokensIn = *tokIn
	}
	if tokOut != nil {
		c.TokensOut = *tokOut
	}
	return &c, true, nil
}

// UpsertLLMCall records an LLM call result, tokens, and cost in the cache table.
func (d *DB) UpsertLLMCall(ctx context.Context, c LLMCall) (int64, error) {
	if c.Profile == "" {
		c.Profile = LLMProfileLocal
	}
	var id int64
	err := d.Pool.QueryRow(ctx, d.q.get("UpsertLLMCall"),
		c.Task, c.Model, c.PromptVersion, c.InputSHA256, c.Output, c.OK,
		c.TokensIn, c.TokensOut, c.Profile, c.CostUSD, c.BatchID).Scan(&id)
	return id, err
}

// HostedSpendMonth returns total USD spent on hosted LLM calls this calendar month.
func (d *DB) HostedSpendMonth(ctx context.Context) (float64, error) {
	var usd float64
	err := d.Pool.QueryRow(ctx, d.q.get("HostedSpendMonth")).Scan(&usd)
	return usd, err
}

// LocalTokensToday returns total local input+output tokens used since midnight UTC.
func (d *DB) LocalTokensToday(ctx context.Context) (int64, error) {
	var n int64
	err := d.Pool.QueryRow(ctx, d.q.get("LocalTokensToday")).Scan(&n)
	return n, err
}

// TextDocument is a fetched Wikipedia section or agency press release awaiting extraction.
type TextDocument struct {
	ID             int64
	Source         string
	URL            string
	Title          string
	EntityID       *uuid.UUID
	RevID          *string
	SectionHeading string
	RawFileID      *int64
	Body           string
	SHA256         []byte
	PublishedOn    *time.Time
	Status         string
	Refs           []TextDocumentRef
}

// TextDocumentRef is one numbered citation URL attached to a TextDocument.
type TextDocumentRef struct {
	ID         int64
	DocumentID int64
	RefNum     int
	URL        string
	Title      *string
}

// UpsertTextDocument stores a document and returns its ID plus whether it is pending extraction.
func (d *DB) UpsertTextDocument(ctx context.Context, doc TextDocument) (int64, bool, error) {
	var id int64
	var needsExtract bool
	err := d.Pool.QueryRow(ctx, d.q.get("UpsertTextDocument"),
		doc.Source, doc.URL, doc.Title, doc.EntityID, doc.RevID, doc.SectionHeading,
		doc.RawFileID, doc.Body, doc.SHA256, doc.PublishedOn).Scan(&id, &needsExtract)
	if err != nil {
		return 0, false, err
	}
	if len(doc.Refs) > 0 {
		if _, err := d.Pool.Exec(ctx, d.q.get("DeleteTextDocumentRefs"), id); err != nil {
			return id, needsExtract, err
		}
		for _, r := range doc.Refs {
			if _, err := d.Pool.Exec(ctx, d.q.get("InsertTextDocumentRef"), id, r.RefNum, r.URL, r.Title); err != nil {
				return id, needsExtract, err
			}
		}
	}
	return id, needsExtract, nil
}

// ListPendingTextDocuments returns pending documents (optionally filtered by source) with their refs.
func (d *DB) ListPendingTextDocuments(ctx context.Context, source string, limit int) ([]TextDocument, error) {
	var src *string
	if source != "" {
		src = &source
	}
	if limit <= 0 {
		limit = 100
	}
	rows, err := d.Pool.Query(ctx, d.q.get("ListPendingTextDocuments"), src, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var docs []TextDocument
	var ids []int64
	byID := map[int64]*TextDocument{}
	for rows.Next() {
		var doc TextDocument
		if err := rows.Scan(&doc.ID, &doc.Source, &doc.URL, &doc.Title, &doc.EntityID,
			&doc.RevID, &doc.SectionHeading, &doc.RawFileID, &doc.Body, &doc.SHA256,
			&doc.PublishedOn, &doc.Status); err != nil {
			return nil, err
		}
		docs = append(docs, doc)
		ids = append(ids, doc.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return docs, nil
	}
	for i := range docs {
		byID[docs[i].ID] = &docs[i]
	}

	refRows, err := d.Pool.Query(ctx, d.q.get("TextDocumentRefs"), ids)
	if err != nil {
		return nil, err
	}
	defer refRows.Close()
	for refRows.Next() {
		var r TextDocumentRef
		if err := refRows.Scan(&r.ID, &r.DocumentID, &r.RefNum, &r.URL, &r.Title); err != nil {
			return nil, err
		}
		if doc := byID[r.DocumentID]; doc != nil {
			doc.Refs = append(doc.Refs, r)
		}
	}
	return docs, refRows.Err()
}

// MarkTextDocumentStatus updates a document's extraction status and prompt version.
func (d *DB) MarkTextDocumentStatus(ctx context.Context, id int64, status string, promptVersion *string) error {
	_, err := d.Pool.Exec(ctx, d.q.get("MarkTextDocumentStatus"), id, status, promptVersion)
	return err
}

// PendingTextDocumentCount reports how many text documents are queued for extraction.
func (d *DB) PendingTextDocumentCount(ctx context.Context) (int64, error) {
	var n int64
	err := d.Pool.QueryRow(ctx, d.q.get("PendingTextDocumentCount")).Scan(&n)
	return n, err
}

// HasCPRDuplicate checks whether CPR already holds an incident matching defendant,
// date ±7 days, and optional penalty within 10% (spec v2 §A.3).
func (d *DB) HasCPRDuplicate(ctx context.Context, defendant string, announcedOn time.Time, penaltyUSD *float64) (bool, error) {
	var exists bool
	err := d.Pool.QueryRow(ctx, d.q.get("HasCPRDuplicate"), defendant, announcedOn, penaltyUSD).Scan(&exists)
	return exists, err
}
