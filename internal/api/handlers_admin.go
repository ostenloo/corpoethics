package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
)

// handleListReview pages the open review queue (GET /v1/admin/review).
func (s *Server) handleListReview(w http.ResponseWriter, r *http.Request) {
	limit, err := readLimit(r)
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}
	var kind *string
	if k := r.URL.Query().Get("kind"); k != "" {
		kind = &k
	}
	var after *int64
	if cursor := r.URL.Query().Get("cursor"); cursor != "" {
		var c struct {
			After int64 `json:"a"`
		}
		if err := decodeCursor(cursor, &c); err != nil {
			badRequest(w, r, err.Error())
			return
		}
		after = &c.After
	}

	items, err := s.db.ListOpenReview(r.Context(), kind, after, limit+1)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	var next *string
	if len(items) > limit {
		items = items[:limit]
		cursor, err := encodeCursor(map[string]any{"a": items[len(items)-1].ID})
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		next = &cursor
	}
	counts, err := s.db.CountOpenReviewByKind(r.Context())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	decidedLastHour, err := s.db.CountDecidedReviewSince(r.Context(), time.Now().Add(-time.Hour))
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"items": items, "next_cursor": next, "open_by_kind": counts,
		"decided_last_hour": decidedLastHour,
	})
}

// handleGetReview returns one queue item (GET /v1/admin/review/{id}).
func (s *Server) handleGetReview(w http.ResponseWriter, r *http.Request) {
	id, ok := reviewID(w, r)
	if !ok {
		return
	}
	item, err := s.db.GetReviewItem(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{"item": item})
}

// decision is a human's answer to a queue item. It is the same vocabulary `ce review`
// uses, so the two interfaces stay interchangeable (spec 5.3, 7; spec v2 E.1, E.2).
type decision struct {
	Action     string             `json:"action"` // confirm | reject | skip
	EntityID   *uuid.UUID         `json:"entity_id,omitempty"`
	Role       string             `json:"role,omitempty"` // optional party role override (e.g. franchisee)
	Note       string             `json:"note,omitempty"`
	Correction *correctionRequest `json:"correction,omitempty"`
}

// handleDecideReview records a decision (POST /v1/admin/review/{id}).
func (s *Server) handleDecideReview(w http.ResponseWriter, r *http.Request) {
	id, ok := reviewID(w, r)
	if !ok {
		return
	}
	var dec decision
	if err := decodeJSON(w, r, &dec); err != nil {
		badRequest(w, r, err.Error())
		return
	}
	ctx := r.Context()

	item, err := s.db.GetReviewItem(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if item.Status != "open" {
		badRequest(w, r, "this item has already been decided")
		return
	}

	switch dec.Action {
	case "confirm":
		if item.Kind == db.ReviewPartyMatch {
			if dec.EntityID == nil {
				badRequest(w, r, "entity_id is required to confirm a match")
				return
			}
			if _, err := s.db.GetEntity(ctx, *dec.EntityID); err != nil {
				s.serverError(w, r, err)
				return
			}
		} else if dec.EntityID != nil {
			if _, err := s.db.GetEntity(ctx, *dec.EntityID); err != nil {
				s.serverError(w, r, err)
				return
			}
		}
	case "reject", "skip":
	default:
		badRequest(w, r, "action must be confirm, reject or skip")
		return
	}

	// A party-match decision is applied to the incident and remembered for every
	// future record naming the same raw name (5.3).
	if item.Kind == db.ReviewPartyMatch && dec.Action != "skip" {
		if err := s.applyPartyDecision(w, r, item, dec); err != nil {
			return // the helper already wrote the response
		}
	}

	// A feedback decision updates the public report and optionally applies a
	// correction layered on top of source data (spec v2 §E.2).
	if item.Kind == db.ReviewFeedback && dec.Action != "skip" {
		if err := s.applyFeedbackDecision(w, r, item, dec); err != nil {
			return
		}
	}

	status := "resolved"
	if dec.Action == "skip" {
		status = "skipped"
	}
	if err := s.db.DecideReview(ctx, id, status, dec); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"id": id, "status": status, "decision": dec,
	})
}

// applyPartyDecision writes the match onto the incident and stores the decision.
func (s *Server) applyPartyDecision(w http.ResponseWriter, r *http.Request, item db.ReviewItem, dec decision) error {
	ctx := r.Context()
	var subject struct {
		IncidentID uuid.UUID `json:"incident_id"`
		RawName    string    `json:"raw_name"`
		Norm       string    `json:"norm"`
	}
	if err := json.Unmarshal(item.Subject, &subject); err != nil {
		badRequest(w, r, "this review item does not carry a party subject")
		return fmt.Errorf("bad subject")
	}
	norm := subject.Norm
	if norm == "" {
		norm = resolve.Normalize(subject.RawName)
	}

	status := db.MatchConfirmed
	if dec.Action == "reject" {
		status = db.MatchRejected
	}
	one := 1.0
	if dec.Role != "" {
		if dec.Role != db.RoleFranchisee && dec.Role != db.RoleDefendant &&
			dec.Role != db.RoleRespondent && dec.Role != db.RoleFacility &&
			dec.Role != db.RoleCoDefendant && dec.Role != db.RoleSubsidiaryNamed {
			badRequest(w, r, "invalid party role")
			return fmt.Errorf("bad role")
		}
		if err := s.db.SetPartyMatchWithRole(ctx, subject.IncidentID, subject.RawName,
			dec.EntityID, db.MethodHuman, &one, status, dec.Role); err != nil {
			s.serverError(w, r, err)
			return err
		}
	} else {
		if err := s.db.SetPartyMatch(ctx, subject.IncidentID, subject.RawName,
			dec.EntityID, db.MethodHuman, &one, status); err != nil {
			s.serverError(w, r, err)
			return err
		}
	}
	if err := s.db.SavePartyDecision(ctx, norm, dec.EntityID, dec.Action == "reject"); err != nil {
		s.serverError(w, r, err)
		return err
	}
	return nil
}

// applyFeedbackDecision marks the underlying public error report accepted/rejected
// and records an accompanying correction when provided.
func (s *Server) applyFeedbackDecision(w http.ResponseWriter, r *http.Request, item db.ReviewItem, dec decision) error {
	ctx := r.Context()
	var subject struct {
		FeedbackID int64 `json:"feedback_id"`
	}
	if err := json.Unmarshal(item.Subject, &subject); err != nil {
		badRequest(w, r, "this review item does not carry a feedback subject")
		return fmt.Errorf("bad feedback subject")
	}
	fbStatus := "accepted"
	if dec.Action == "reject" {
		fbStatus = "rejected"
	}
	if dec.Action == "confirm" && dec.Correction != nil {
		if _, err := s.recordCorrection(ctx, *dec.Correction); err != nil {
			badRequest(w, r, err.Error())
			return err
		}
	}
	if subject.FeedbackID > 0 {
		if err := s.db.UpdateFeedbackStatus(ctx, subject.FeedbackID, fbStatus); err != nil {
			s.serverError(w, r, err)
			return err
		}
	}
	return nil
}

// handleRunSource triggers an ingest now (POST /v1/admin/sources/{name}/run).
func (s *Server) handleRunSource(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if _, err := s.db.SourceIDByName(r.Context(), name); err != nil {
		notFound(w, r, err.Error())
		return
	}
	if s.enqueue == nil {
		// The API never ingests in-process: a request handler must not start a
		// multi-gigabyte download. Without a queue to hand it to, say so.
		writeProblem(w, r, http.StatusServiceUnavailable, "no-queue",
			"No job queue", "this API is running without a worker queue; run `ce ingest "+name+"` instead")
		return
	}
	if err := s.enqueue(r.Context(), name); err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusAccepted, nil, nil, map[string]any{
		"source": name, "queued": true,
	})
}

func reviewID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		badRequest(w, r, "id must be a positive integer")
		return 0, false
	}
	return id, true
}
