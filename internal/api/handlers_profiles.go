package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
)

// maxProfileItems bounds a quiz submission. The report has a latency budget for 30
// items (spec 7), so a profile is allowed a comfortable multiple of that and no more.
const maxProfileItems = 100

// profileRequest is the quiz submission.
type profileRequest struct {
	IssueWeights   map[string]float64 `json:"issue_weights"`
	PoliticalPrefs *db.PoliticalPrefs `json:"political_prefs"`
	Dealbreakers   []string           `json:"dealbreakers"`
	Items          []itemRequest      `json:"items"`
}

type itemRequest struct {
	RawInput string     `json:"raw_input"`
	EntityID *uuid.UUID `json:"entity_id"`
	Usage    *string    `json:"usage"`
}

// handleCreateProfile creates a profile and resolves its items, returning the
// unresolved ones with ranked candidates so the client can confirm. The system never
// guesses silently (5.6, 7).
func (s *Server) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	var req profileRequest
	if err := decodeJSON(w, r, &req); err != nil {
		badRequest(w, r, err.Error())
		return
	}
	if err := s.validateProfile(req); err != nil {
		badRequest(w, r, err.Error())
		return
	}
	ctx := r.Context()

	profile, err := s.db.InsertProfile(ctx, db.Profile{
		IssueWeights: req.IssueWeights, PoliticalPrefs: req.PoliticalPrefs,
		Dealbreakers: req.Dealbreakers,
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	unresolved, err := s.applyItems(ctx, profile.ID, req.Items)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	stored, err := s.db.GetProfile(ctx, profile.ID)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusCreated, nil, nil, map[string]any{
		"profile": stored, "unresolved_items": unresolved,
	})
}

// handlePatchProfile updates weights or confirms item candidates
// (PATCH /v1/profiles/{id}).
func (s *Server) handlePatchProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := profileID(w, r)
	if !ok {
		return
	}
	var req profileRequest
	if err := decodeJSON(w, r, &req); err != nil {
		badRequest(w, r, err.Error())
		return
	}
	ctx := r.Context()

	if _, err := s.db.GetProfile(ctx, id); err != nil {
		s.serverError(w, r, err)
		return
	}
	if req.IssueWeights != nil {
		if err := s.validateWeights(req.IssueWeights); err != nil {
			badRequest(w, r, err.Error())
			return
		}
	}
	if err := s.validateDealbreakers(req.Dealbreakers); err != nil {
		badRequest(w, r, err.Error())
		return
	}
	if len(req.Items) > maxProfileItems {
		badRequest(w, r, fmt.Sprintf("a profile holds at most %d items", maxProfileItems))
		return
	}

	if err := s.db.UpdateProfile(ctx, id, req.IssueWeights, req.PoliticalPrefs, req.Dealbreakers); err != nil {
		s.serverError(w, r, err)
		return
	}
	unresolved, err := s.applyItems(ctx, id, req.Items)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	stored, err := s.db.GetProfile(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{
		"profile": stored, "unresolved_items": unresolved,
	})
}

// handleGetProfile returns a profile and its items.
func (s *Server) handleGetProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := profileID(w, r)
	if !ok {
		return
	}
	profile, err := s.db.GetProfile(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	_ = s.db.TouchProfileLastViewed(r.Context(), id)
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{"profile": profile})
}

// handleDeleteProfile is a hard delete (DELETE /v1/profiles/{id}).
func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := profileID(w, r)
	if !ok {
		return
	}
	deleted, err := s.db.DeleteProfile(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !deleted {
		notFound(w, r, "no such profile")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// unresolvedItem is an input the system could not confidently resolve, with the
// candidates the client should choose from.
type unresolvedItem struct {
	RawInput   string         `json:"raw_input"`
	Candidates []db.Candidate `json:"candidates"`
}

// applyItems resolves and stores each item, returning the ones that need confirming.
func (s *Server) applyItems(ctx context.Context, profileID uuid.UUID, items []itemRequest) ([]unresolvedItem, error) {
	out := []unresolvedItem{}
	for _, it := range items {
		if it.RawInput == "" {
			continue
		}
		item := db.ProfileItem{RawInput: it.RawInput, Usage: it.Usage}

		if it.EntityID != nil {
			// The client confirmed a candidate, so it is taken as given.
			if _, err := s.db.GetEntity(ctx, *it.EntityID); err != nil {
				if err == db.ErrNotFound {
					out = append(out, unresolvedItem{RawInput: it.RawInput, Candidates: []db.Candidate{}})
					continue
				}
				return nil, err
			}
			one := 1.0
			item.EntityID, item.Confidence = it.EntityID, &one
			if err := s.db.UpsertProfileItem(ctx, profileID, item); err != nil {
				return nil, err
			}
			continue
		}

		candidates, err := s.resolver.ResolveUserInput(ctx, it.RawInput, s.scoring.Resolution.ReviewCandidates)
		if err != nil {
			return nil, err
		}
		// A single unambiguous hit is attached; anything else goes back for the
		// client to confirm.
		if len(candidates) == 1 && candidates[0].Score >= s.scoring.Resolution.FuzzyAutoMin {
			item.EntityID = &candidates[0].ID
			item.Confidence = &candidates[0].Score
		} else if len(candidates) > 1 && candidates[0].Score >= 1 &&
			candidates[1].Score < s.scoring.Resolution.FuzzyAutoMin {
			item.EntityID = &candidates[0].ID
			item.Confidence = &candidates[0].Score
		}
		if err := s.db.UpsertProfileItem(ctx, profileID, item); err != nil {
			return nil, err
		}
		if item.EntityID == nil {
			out = append(out, unresolvedItem{RawInput: it.RawInput, Candidates: candidates})
		}
	}
	return out, nil
}

func (s *Server) validateProfile(req profileRequest) error {
	if len(req.IssueWeights) == 0 {
		return fmt.Errorf("issue_weights is required")
	}
	if err := s.validateWeights(req.IssueWeights); err != nil {
		return err
	}
	if err := s.validateDealbreakers(req.Dealbreakers); err != nil {
		return err
	}
	if len(req.Items) > maxProfileItems {
		return fmt.Errorf("a profile holds at most %d items", maxProfileItems)
	}
	for _, it := range req.Items {
		if it.Usage == nil {
			continue
		}
		switch *it.Usage {
		case "daily", "weekly", "monthly", "rarely":
		default:
			return fmt.Errorf("usage must be one of daily, weekly, monthly, rarely")
		}
	}
	if req.PoliticalPrefs != nil {
		for _, p := range req.PoliticalPrefs.OpposeParties {
			if p == "" {
				return fmt.Errorf("political_prefs.oppose_parties must not contain empty values")
			}
		}
	}
	return nil
}

// validateWeights rejects unknown issue codes. Issue codes are a stable API contract,
// so a typo is a client error rather than a silently ignored weight.
func (s *Server) validateWeights(weights map[string]float64) error {
	known := map[string]bool{}
	for _, code := range s.seeds.IssueCodes() {
		known[code] = true
	}
	for code, w := range weights {
		if !known[code] {
			return fmt.Errorf("unknown issue code %q", code)
		}
		if w < 0 || w > 1 {
			return fmt.Errorf("weight for %s must be between 0 and 1", code)
		}
	}
	return nil
}

func (s *Server) validateDealbreakers(codes []string) error {
	known := map[string]bool{}
	for _, code := range s.seeds.IssueCodes() {
		known[code] = true
	}
	for _, code := range codes {
		if !known[code] {
			return fmt.Errorf("unknown dealbreaker issue code %q", code)
		}
	}
	return nil
}

func profileID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		badRequest(w, r, "id must be a UUID")
		return uuid.Nil, false
	}
	return id, true
}

// decodeJSON reads a request body, rejecting unknown fields so a client typo in a
// field name is reported rather than ignored.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" &&
		!hasPrefixFold(ct, "application/json") {
		return fmt.Errorf("Content-Type must be application/json")
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("request body is not valid JSON: %v", err)
	}
	return nil
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && equalFold(s[:len(prefix)], prefix)
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if 'A' <= ca && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if 'A' <= cb && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}
