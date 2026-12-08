package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
)

// maxFeedbackPerIPPerDay enforces spec v2 §E.2 (5 public error reports per IP per day).
const maxFeedbackPerIPPerDay = 5

type feedbackRequest struct {
	TargetKind string    `json:"target_kind"` // entity | incident | report
	TargetID   uuid.UUID `json:"target_id"`
	Reason     string    `json:"reason"`
	Message    string    `json:"message"`
	Email      *string   `json:"email,omitempty"`
}

// handleSubmitFeedback records a public error report and queues it for human review
// (POST /v1/feedback, spec v2 §E.2).
func (s *Server) handleSubmitFeedback(w http.ResponseWriter, r *http.Request) {
	var req feedbackRequest
	if err := decodeJSON(w, r, &req); err != nil {
		badRequest(w, r, err.Error())
		return
	}
	req.TargetKind = strings.TrimSpace(req.TargetKind)
	req.Reason = strings.TrimSpace(req.Reason)
	req.Message = strings.TrimSpace(req.Message)

	switch req.TargetKind {
	case "entity", "incident", "report":
	default:
		badRequest(w, r, "target_kind must be one of entity, incident, report")
		return
	}
	if req.TargetID == uuid.Nil {
		badRequest(w, r, "target_id is required")
		return
	}
	if req.Reason == "" || len(req.Reason) > 120 {
		badRequest(w, r, "reason is required (at most 120 characters)")
		return
	}
	if req.Message == "" || len(req.Message) > 2000 {
		badRequest(w, r, "message is required (at most 2000 characters)")
		return
	}
	if req.Email != nil {
		trimmed := strings.TrimSpace(*req.Email)
		if trimmed == "" {
			req.Email = nil
		} else if len(trimmed) > 254 || !strings.Contains(trimmed, "@") {
			badRequest(w, r, "email must be a valid email address")
			return
		} else {
			req.Email = &trimmed
		}
	}

	ctx := r.Context()
	ipHash := hashIP(clientIP(r))
	since := time.Now().Add(-24 * time.Hour)
	count, err := s.db.CountFeedbackByIPSince(ctx, ipHash, since)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if count >= maxFeedbackPerIPPerDay {
		w.Header().Set("Retry-After", "86400")
		tooManyRequests(w, r, fmt.Sprintf("you can submit at most %d error reports per day", maxFeedbackPerIPPerDay))
		return
	}

	fb, err := s.db.InsertFeedback(ctx, db.Feedback{
		TargetKind: req.TargetKind,
		TargetID:   req.TargetID,
		Reason:     req.Reason,
		Message:    req.Message,
		Email:      req.Email,
		IPHash:     ipHash,
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	subject := map[string]any{
		"feedback_id": fb.ID,
		"target_kind": fb.TargetKind,
		"target_id":   fb.TargetID,
		"reason":      fb.Reason,
		"message":     fb.Message,
	}
	if fb.Email != nil {
		subject["email"] = *fb.Email
	}
	if _, _, err := s.db.EnqueueReview(ctx, db.ReviewFeedback, subject, nil); err != nil {
		s.serverError(w, r, err)
		return
	}

	s.respond(w, r, http.StatusCreated, nil, nil, map[string]any{
		"id":          fb.ID,
		"status":      fb.Status,
		"target_kind": fb.TargetKind,
		"target_id":   fb.TargetID,
		"created_at":  fb.CreatedAt,
	})
}

func hashIP(ip string) string {
	sum := sha256.Sum256([]byte("ce-feedback:" + ip))
	return hex.EncodeToString(sum[:])
}

// Allowed fields for human corrections layered on top of source data (spec v2 §E.2).
var allowedCorrectionFields = map[string]map[string]bool{
	"entity": {
		"name":          true,
		"description":   true,
		"website":       true,
		"country":       true,
		"industry_code": true,
	},
	"incident": {
		"title":       true,
		"summary":     true,
		"status":      true,
		"severity":    true,
		"penalty_usd": true,
		"agency":      true,
	},
}

type correctionRequest struct {
	TargetKind string          `json:"target_kind"` // entity | incident
	TargetID   uuid.UUID       `json:"target_id"`
	Field      string          `json:"field"`
	OldValue   json.RawMessage `json:"old_value,omitempty"`
	NewValue   json.RawMessage `json:"new_value"`
	Reason     string          `json:"reason"`
}

// handleListCorrections lists applied corrections (GET /v1/admin/corrections).
func (s *Server) handleListCorrections(w http.ResponseWriter, r *http.Request) {
	limit, err := readLimit(r)
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}
	var targetKind *string
	if tk := strings.TrimSpace(r.URL.Query().Get("target_kind")); tk != "" {
		if tk != "entity" && tk != "incident" {
			badRequest(w, r, "target_kind must be entity or incident")
			return
		}
		targetKind = &tk
	}
	var targetID *uuid.UUID
	if raw := strings.TrimSpace(r.URL.Query().Get("target_id")); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			badRequest(w, r, "target_id must be a UUID")
			return
		}
		targetID = &id
	}
	items, err := s.db.ListCorrections(r.Context(), targetKind, targetID, limit)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{"corrections": items})
}

// handleCreateCorrection stores an accepted correction layered on top of source data
// (POST /v1/admin/corrections, spec v2 §E.2).
func (s *Server) handleCreateCorrection(w http.ResponseWriter, r *http.Request) {
	var req correctionRequest
	if err := decodeJSON(w, r, &req); err != nil {
		badRequest(w, r, err.Error())
		return
	}
	c, err := s.recordCorrection(r.Context(), req)
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}
	s.respond(w, r, http.StatusCreated, nil, nil, map[string]any{"correction": c})
}

func (s *Server) recordCorrection(ctx context.Context, req correctionRequest) (db.Correction, error) {
	req.TargetKind = strings.TrimSpace(req.TargetKind)
	req.Field = strings.TrimSpace(req.Field)
	req.Reason = strings.TrimSpace(req.Reason)

	fields, ok := allowedCorrectionFields[req.TargetKind]
	if !ok {
		return db.Correction{}, fmt.Errorf("target_kind must be entity or incident")
	}
	if req.TargetID == uuid.Nil {
		return db.Correction{}, fmt.Errorf("target_id is required")
	}
	if !fields[req.Field] {
		return db.Correction{}, fmt.Errorf("field %q is not correctable on %s", req.Field, req.TargetKind)
	}
	if len(req.NewValue) == 0 {
		return db.Correction{}, fmt.Errorf("new_value is required")
	}
	if req.Reason == "" {
		return db.Correction{}, fmt.Errorf("reason is required")
	}
	if req.TargetKind == "incident" && req.Field == "status" {
		var st string
		if err := json.Unmarshal(req.NewValue, &st); err != nil || !validStatus(st) {
			return db.Correction{}, fmt.Errorf("new_value for status must be a valid incident status")
		}
	}
	if req.TargetKind == "incident" && req.Field == "severity" {
		var sev int
		if err := json.Unmarshal(req.NewValue, &sev); err != nil || sev < 1 || sev > 5 {
			return db.Correction{}, fmt.Errorf("new_value for severity must be an integer 1–5")
		}
	}
	return s.db.InsertCorrection(ctx, db.Correction{
		TargetKind: req.TargetKind,
		TargetID:   req.TargetID,
		Field:      req.Field,
		OldValue:   req.OldValue,
		NewValue:   req.NewValue,
		Reason:     req.Reason,
	})
}

// applyEntityCorrections layers accepted corrections onto an entity DTO and records
// the latest correction date as corrected_on (spec v2 §E.2).
func applyEntityCorrections(dto map[string]any, corrs []db.Correction) {
	if len(corrs) == 0 {
		return
	}
	var latest time.Time
	for _, c := range corrs {
		var val any
		if err := json.Unmarshal(c.NewValue, &val); err != nil {
			continue
		}
		if allowedCorrectionFields["entity"][c.Field] {
			dto[c.Field] = val
			if c.DecidedAt.After(latest) {
				latest = c.DecidedAt
			}
		}
	}
	if !latest.IsZero() {
		dto["corrected_on"] = latest.Format("2006-01-02")
	}
}

// applyIncidentCorrections layers accepted corrections onto an incident DTO so
// re-ingest never overwrites a reviewed fix, and records corrected_on (spec v2 §E.2).
func (s *Server) applyIncidentCorrections(dto map[string]any, in db.Incident, weights map[uuid.UUID]float64, asOf time.Time, corrs []db.Correction) {
	if len(corrs) == 0 {
		return
	}
	var latest time.Time
	recalcPoints := false
	for _, c := range corrs {
		var val any
		if err := json.Unmarshal(c.NewValue, &val); err != nil {
			continue
		}
		if !allowedCorrectionFields["incident"][c.Field] {
			continue
		}
		dto[c.Field] = val
		if c.DecidedAt.After(latest) {
			latest = c.DecidedAt
		}
		switch c.Field {
		case "status":
			if st, ok := val.(string); ok {
				in.Status = st
				recalcPoints = true
			}
		case "severity":
			if f, ok := val.(float64); ok {
				in.Severity = int(f)
				recalcPoints = true
			}
		}
	}
	if recalcPoints {
		rebuilt := s.incidentDTO(in, weights, asOf)
		dto["points"] = rebuilt["points"]
	}
	if !latest.IsZero() {
		dto["corrected_on"] = latest.Format("2006-01-02")
	}
}

// handleAdminLLM reports LLM budget, token usage, and pause state (GET /v1/admin/llm).
func (s *Server) handleAdminLLM(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tokensToday, err := s.db.LocalTokensToday(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	hostedSpend, err := s.db.HostedSpendMonth(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	queueDepth, err := s.db.PendingTextDocumentCount(ctx)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var paused bool
	_, _ = s.db.GetSetting(ctx, "llm_paused", &paused)

	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"enabled":                  s.cfg.LLM.Enabled,
		"paused":                   paused,
		"hosted_spend_usd_month":   hostedSpend,
		"hosted_max_usd_per_month": s.cfg.LLM.HostedMaxUSDPerMonth,
		"local_tokens_today":       tokensToday,
		"local_max_tokens_per_day": s.cfg.LLM.MaxTokensPerDay,
		"queue_depth":              queueDepth,
	})
}

// handleListUnresolved returns the top unmatched user inputs for the admin queue
// (GET /v1/admin/unresolved, spec v2 §E.1).
func (s *Server) handleListUnresolved(w http.ResponseWriter, r *http.Request) {
	limit, err := readLimit(r)
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}
	items, err := s.db.TopUnresolvedInputs(r.Context(), limit)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{"items": items})
}

type unresolvedDecision struct {
	Action     string     `json:"action"` // attach | drop
	EntityID   *uuid.UUID `json:"entity_id,omitempty"`
	RawExample string     `json:"raw_example,omitempty"`
}

// handleResolveUnresolved attaches an unmatched user input to an entity as a manual
// alias or drops it (POST /v1/admin/unresolved/{norm}, spec v2 §E.1).
func (s *Server) handleResolveUnresolved(w http.ResponseWriter, r *http.Request) {
	norm, err := url.PathUnescape(chi.URLParam(r, "norm"))
	if err != nil || strings.TrimSpace(norm) == "" {
		badRequest(w, r, "norm is required")
		return
	}
	var req unresolvedDecision
	if err := decodeJSON(w, r, &req); err != nil {
		badRequest(w, r, err.Error())
		return
	}
	ctx := r.Context()

	switch req.Action {
	case "attach":
		if req.EntityID == nil {
			badRequest(w, r, "entity_id is required to attach an alias")
			return
		}
		if _, err := s.db.GetEntity(ctx, *req.EntityID); err != nil {
			s.serverError(w, r, err)
			return
		}
		wikidataID, err := s.db.SourceIDByName(ctx, "wikidata")
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		alias := strings.TrimSpace(req.RawExample)
		if alias == "" {
			alias = norm
		}
		n := resolve.Normalize(norm)
		if n == "" {
			n = norm
		}
		if err := s.db.UpsertAlias(ctx, *req.EntityID, alias, n, db.AliasManual, wikidataID); err != nil {
			s.serverError(w, r, err)
			return
		}
		if err := s.db.ResolveUnresolvedInput(ctx, norm); err != nil {
			s.serverError(w, r, err)
			return
		}
		s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
			"norm": norm, "action": "attach", "entity_id": *req.EntityID,
		})
	case "drop":
		if err := s.db.ResolveUnresolvedInput(ctx, norm); err != nil {
			s.serverError(w, r, err)
			return
		}
		s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
			"norm": norm, "action": "drop",
		})
	default:
		badRequest(w, r, "action must be attach or drop")
	}
}
