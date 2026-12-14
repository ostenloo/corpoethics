package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/quiz"
	"github.com/ostenloo/corpoethics/internal/sources/rollcall"
)

// maxProfileItems bounds a quiz submission. The report has a latency budget for 30
// items (spec 7), so a profile is allowed a comfortable multiple of that and no more.
const maxProfileItems = 100

// profileRequest is the quiz submission (supports v4 quiz, legacy v3 quiz, and v1/v2 weights).
type profileRequest struct {
	QuizVersion       *int16             `json:"quiz_version"`
	Mode              *string            `json:"mode"`
	Length            *string            `json:"length"`
	ValuesAnswers     map[string]int     `json:"values_answers"`
	ValuesTop         []string           `json:"values_top"`
	ValuesCases       map[string]string  `json:"values_cases"`
	PoliticsAnswers   map[string]any     `json:"politics_answers"`
	QuizSeed          *int               `json:"quiz_seed"`
	FitPoliticsWeight *float64           `json:"fit_politics_weight"`
	IssueWeights      map[string]float64 `json:"issue_weights"`
	PoliticalPrefs    *db.PoliticalPrefs `json:"political_prefs"`
	Items             []itemRequest      `json:"items"`
	ReplaceItems      bool               `json:"replace_items"`
}

type itemRequest struct {
	RawInput string     `json:"raw_input"`
	EntityID *uuid.UUID `json:"entity_id"`
	Usage    *string    `json:"usage"`
}

// generateEditToken returns a 32-byte random secret encoded as URL-safe base64
// along with its SHA-256 digest (spec v3 Saving and editing reports).
func generateEditToken() (token string, hash []byte, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, err
	}
	token = base64.RawURLEncoding.EncodeToString(buf)
	sum := sha256.Sum256([]byte(token))
	return token, sum[:], nil
}

// requireEditToken verifies the X-Edit-Token header against the profile's stored
// SHA-256 hash in constant time, rate-limiting failed attempts to 10/min per IP.
func (s *Server) requireEditToken(w http.ResponseWriter, r *http.Request, profile db.Profile) bool {
	tok := r.Header.Get("X-Edit-Token")
	if len(profile.EditTokenHash) == 0 || tok == "" {
		if !s.editTokenLimiters.allow(clientIP(r)) {
			w.Header().Set("Retry-After", "60")
			writeProblem(w, r, http.StatusTooManyRequests, "rate-limited",
				"Too many requests", "too many failed edit-token attempts; try again in a minute")
			return false
		}
		writeProblem(w, r, http.StatusForbidden, "forbidden",
			"Forbidden", "a valid edit token is required to view answers, edit or delete this profile")
		return false
	}
	sum := sha256.Sum256([]byte(tok))
	if subtle.ConstantTimeCompare(sum[:], profile.EditTokenHash) != 1 {
		if !s.editTokenLimiters.allow(clientIP(r)) {
			w.Header().Set("Retry-After", "60")
			writeProblem(w, r, http.StatusTooManyRequests, "rate-limited",
				"Too many requests", "too many failed edit-token attempts; try again in a minute")
			return false
		}
		writeProblem(w, r, http.StatusForbidden, "forbidden",
			"Forbidden", "invalid edit token")
		return false
	}
	return true
}

// deriveIssueWeights maps v3 values_answers ({question_id: 0..4}) to issue_weights
// (0, 0.25, 0.5, 0.75, 1.0). Unasked issues get 0 (spec v3).
func (s *Server) deriveIssueWeights(valuesAnswers map[string]int) (map[string]float64, error) {
	byID := make(map[string]string, len(s.seeds.QuizValues))
	for _, q := range s.seeds.QuizValues {
		byID[q.ID] = q.IssueCode
	}
	out := map[string]float64{}
	for qid, ans := range valuesAnswers {
		issueCode, ok := byID[qid]
		if !ok {
			return nil, fmt.Errorf("unknown values question id %q", qid)
		}
		if ans < 0 || ans > 4 {
			return nil, fmt.Errorf("values answer for %q must be between 0 and 4", qid)
		}
		out[issueCode] = float64(ans) * 0.25
	}
	return out, nil
}

// deriveV4IssueWeights validates v4 values_answers ({issue_code: 0|1|2}) against
// known & available issues and computes weights using quiz.DeriveV4Weights (spec v7 §3.5, §5.3).
func (s *Server) deriveV4IssueWeights(ctx context.Context, valuesAnswers map[string]int, top []string) (map[string]float64, error) {
	known := map[string]bool{}
	for _, code := range s.seeds.IssueCodes() {
		known[code] = true
	}
	availRows, err := s.availableQuizIssues(ctx)
	if err != nil {
		return nil, err
	}
	availSet := map[string]bool{}
	for _, r := range availRows {
		if r.Available {
			availSet[r.IssueCode] = true
		}
	}
	for code := range valuesAnswers {
		if !known[code] {
			return nil, fmt.Errorf("unknown issue code %q", code)
		}
		if len(availRows) > 0 && !availSet[code] {
			return nil, fmt.Errorf("issue %q is not currently available", code)
		}
	}
	return quiz.DeriveV4Weights(valuesAnswers, top)
}

// validateV4PoliticsAnswers validates {bill_id: "yea"|"nay"|"unsure"} and returns a string map.
func (s *Server) validateV4PoliticsAnswers(ans map[string]any) (map[string]string, error) {
	bills := s.seeds.QuizBillByID()
	out := make(map[string]string, len(ans))
	for id, raw := range ans {
		if _, ok := bills[id]; !ok {
			return nil, fmt.Errorf("unknown bill id %q", id)
		}
		str, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("bill answer for %q must be a string (yea|nay|unsure)", id)
		}
		switch str {
		case "yea", "nay", "unsure":
			out[id] = str
		default:
			return nil, fmt.Errorf("invalid bill answer %q for %q (want yea|nay|unsure)", str, id)
		}
	}
	return out, nil
}

// handleCreateProfile creates a profile, returns a one-time edit_token, and resolves
// its items (POST /v1/profiles).
func (s *Server) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	var req profileRequest
	if err := decodeJSON(w, r, &req); err != nil {
		badRequest(w, r, err.Error())
		return
	}
	ctx := r.Context()
	quizVer := int16(3)
	if req.QuizVersion != nil {
		quizVer = *req.QuizVersion
	}
	weights, polPos, mode, length, fitWeight, err := s.prepareNewProfile(ctx, req, quizVer)
	if err != nil {
		badRequest(w, r, err.Error())
		return
	}
	editToken, tokenHash, err := generateEditToken()
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	profile, err := s.db.InsertProfile(ctx, db.Profile{
		QuizVersion:       quizVer,
		IssueWeights:      weights,
		PoliticalPrefs:    req.PoliticalPrefs,
		Mode:              mode,
		Length:            length,
		ValuesAnswers:     req.ValuesAnswers,
		ValuesTop:         req.ValuesTop,
		ValuesCases:       req.ValuesCases,
		PoliticsAnswers:   req.PoliticsAnswers,
		PoliticalPosition: polPos,
		FitPoliticsWeight: fitWeight,
		QuizSeed:          req.QuizSeed,
		EditTokenHash:     tokenHash,
	})
	if err != nil {
		s.serverError(w, r, err)
		return
	}

	unresolved, err := s.applyItems(ctx, profile.ID, req.Items, false)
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
		"profile":          stored,
		"edit_token":       editToken,
		"unresolved_items": unresolved,
	})
}

// handlePatchProfile updates any subset of profile fields (PATCH /v1/profiles/{id}).
// Requires X-Edit-Token (spec v3).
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

	existing, err := s.db.GetProfile(ctx, id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !s.requireEditToken(w, r, existing) {
		return
	}

	targetVer := existing.QuizVersion
	if req.QuizVersion != nil {
		targetVer = *req.QuizVersion
	}
	patch := db.ProfilePatch{
		QuizVersion:       req.QuizVersion,
		Mode:              req.Mode,
		Length:            req.Length,
		ValuesTop:         req.ValuesTop,
		ValuesCases:       req.ValuesCases,
		QuizSeed:          req.QuizSeed,
		PoliticalPrefs:    req.PoliticalPrefs,
		FitPoliticsWeight: req.FitPoliticsWeight,
	}
	if req.Mode != nil {
		if err := validateMode(*req.Mode); err != nil {
			badRequest(w, r, err.Error())
			return
		}
	}
	if req.Length != nil {
		if err := validateLength(*req.Length); err != nil {
			badRequest(w, r, err.Error())
			return
		}
	}
	if req.FitPoliticsWeight != nil && (*req.FitPoliticsWeight < 0 || *req.FitPoliticsWeight > 1) {
		badRequest(w, r, "fit_politics_weight must be between 0 and 1")
		return
	}
	if req.ValuesAnswers != nil {
		var derived map[string]float64
		if targetVer >= 4 {
			top := req.ValuesTop
			if top == nil {
				top = existing.ValuesTop
			}
			derived, err = s.deriveV4IssueWeights(ctx, req.ValuesAnswers, top)
		} else {
			derived, err = s.deriveIssueWeights(req.ValuesAnswers)
		}
		if err != nil {
			badRequest(w, r, err.Error())
			return
		}
		patch.ValuesAnswers = req.ValuesAnswers
		patch.IssueWeights = derived
	} else if req.IssueWeights != nil {
		if err := s.validateWeights(req.IssueWeights); err != nil {
			badRequest(w, r, err.Error())
			return
		}
		patch.IssueWeights = req.IssueWeights
	}
	if req.PoliticsAnswers != nil {
		if targetVer >= 4 {
			billVotes, err := s.validateV4PoliticsAnswers(req.PoliticsAnswers)
			if err != nil {
				badRequest(w, r, err.Error())
				return
			}
			pos := rollcall.AxisScores(billVotes, s.seeds.QuizBills)
			patch.PoliticsAnswers = req.PoliticsAnswers
			patch.PoliticalPosition = &pos
		} else {
			if err := s.validatePoliticsAnswers(req.PoliticsAnswers); err != nil {
				badRequest(w, r, err.Error())
				return
			}
			pos := rollcall.UserPosition(s.seeds.QuizPoliticsV3.Statements, req.PoliticsAnswers)
			patch.PoliticsAnswers = req.PoliticsAnswers
			patch.PoliticalPosition = &pos
		}
	}
	if len(req.Items) > maxProfileItems {
		badRequest(w, r, fmt.Sprintf("a profile holds at most %d items", maxProfileItems))
		return
	}
	if err := validateItems(req.Items); err != nil {
		badRequest(w, r, err.Error())
		return
	}

	if err := s.db.PatchProfile(ctx, id, patch); err != nil {
		s.serverError(w, r, err)
		return
	}
	unresolved, err := s.applyItems(ctx, id, req.Items, req.ReplaceItems)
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

// handleGetProfile returns a profile's stored answers, items, mode, and length
// (GET /v1/profiles/{id}). Requires X-Edit-Token (spec v3).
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
	if !s.requireEditToken(w, r, profile) {
		return
	}
	_ = s.db.TouchProfileLastViewed(r.Context(), id)
	s.respond(w, r, http.StatusOK, nil, nil, map[string]any{"profile": profile})
}

// handleDeleteProfile is a hard delete (DELETE /v1/profiles/{id}). Requires X-Edit-Token.
func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := profileID(w, r)
	if !ok {
		return
	}
	profile, err := s.db.GetProfile(r.Context(), id)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !s.requireEditToken(w, r, profile) {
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
func (s *Server) applyItems(ctx context.Context, profileID uuid.UUID, items []itemRequest, replace bool) ([]unresolvedItem, error) {
	if replace {
		if err := s.db.DeleteAllProfileItems(ctx, profileID); err != nil {
			return nil, err
		}
	}
	out := []unresolvedItem{}
	for _, it := range items {
		if it.RawInput == "" {
			continue
		}
		item := db.ProfileItem{RawInput: it.RawInput, Usage: it.Usage}

		if it.EntityID != nil {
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

func (s *Server) prepareNewProfile(ctx context.Context, req profileRequest, quizVer int16) (
	weights map[string]float64,
	polPos *db.PoliticalPosition,
	mode *string,
	length *string,
	fitWeight float64,
	err error,
) {
	if req.Mode != nil {
		if err = validateMode(*req.Mode); err != nil {
			return nil, nil, nil, nil, 0, err
		}
		mode = req.Mode
	}
	if req.Length != nil {
		if err = validateLength(*req.Length); err != nil {
			return nil, nil, nil, nil, 0, err
		}
		length = req.Length
	}
	if len(req.Items) > maxProfileItems {
		return nil, nil, nil, nil, 0, fmt.Errorf("a profile holds at most %d items", maxProfileItems)
	}
	if err = validateItems(req.Items); err != nil {
		return nil, nil, nil, nil, 0, err
	}
	if req.PoliticalPrefs != nil {
		for _, p := range req.PoliticalPrefs.OpposeParties {
			if p == "" {
				return nil, nil, nil, nil, 0, fmt.Errorf("political_prefs.oppose_parties must not contain empty values")
			}
		}
	}

	if req.ValuesAnswers != nil {
		if quizVer >= 4 {
			weights, err = s.deriveV4IssueWeights(ctx, req.ValuesAnswers, req.ValuesTop)
		} else {
			weights, err = s.deriveIssueWeights(req.ValuesAnswers)
		}
		if err != nil {
			return nil, nil, nil, nil, 0, err
		}
	} else if len(req.IssueWeights) > 0 {
		if err = s.validateWeights(req.IssueWeights); err != nil {
			return nil, nil, nil, nil, 0, err
		}
		weights = req.IssueWeights
	} else if mode != nil && *mode == "politics" {
		weights = map[string]float64{}
	} else {
		return nil, nil, nil, nil, 0, fmt.Errorf("values_answers or issue_weights is required")
	}

	if req.PoliticsAnswers != nil {
		if quizVer >= 4 {
			billVotes, err := s.validateV4PoliticsAnswers(req.PoliticsAnswers)
			if err != nil {
				return nil, nil, nil, nil, 0, err
			}
			pos := rollcall.AxisScores(billVotes, s.seeds.QuizBills)
			polPos = &pos
		} else {
			if err = s.validatePoliticsAnswers(req.PoliticsAnswers); err != nil {
				return nil, nil, nil, nil, 0, err
			}
			pos := rollcall.UserPosition(s.seeds.QuizPoliticsV3.Statements, req.PoliticsAnswers)
			polPos = &pos
		}
	}

	// Default fit_politics_weight by mode.
	if req.FitPoliticsWeight != nil {
		if *req.FitPoliticsWeight < 0 || *req.FitPoliticsWeight > 1 {
			return nil, nil, nil, nil, 0, fmt.Errorf("fit_politics_weight must be between 0 and 1")
		}
		fitWeight = *req.FitPoliticsWeight
	} else if mode != nil {
		switch *mode {
		case "values":
			fitWeight = 0
		case "politics":
			fitWeight = 1
		default:
			fitWeight = 0.5
		}
	} else {
		fitWeight = 0
	}

	return weights, polPos, mode, length, fitWeight, nil
}

func validateMode(m string) error {
	switch m {
	case "values", "politics", "both":
		return nil
	default:
		return fmt.Errorf("mode must be one of values, politics, both")
	}
}

func validateLength(l string) error {
	switch l {
	case "short", "medium", "long":
		return nil
	default:
		return fmt.Errorf("length must be one of short, medium, long")
	}
}

func validateItems(items []itemRequest) error {
	for _, it := range items {
		if it.Usage == nil {
			continue
		}
		switch *it.Usage {
		case "daily", "weekly", "monthly", "rarely":
		default:
			return fmt.Errorf("usage must be one of daily, weekly, monthly, rarely")
		}
	}
	return nil
}

func (s *Server) validatePoliticsAnswers(ans map[string]any) error {
	known := map[string]bool{}
	for _, st := range s.seeds.QuizPolitics.Statements {
		known[st.ID] = true
	}
	for id, raw := range ans {
		if !known[id] {
			return fmt.Errorf("unknown politics statement id %q", id)
		}
		switch v := raw.(type) {
		case string:
			if v != "skip" && v != "-2" && v != "-1" && v != "0" && v != "1" && v != "2" {
				return fmt.Errorf("invalid politics answer %q for %q", v, id)
			}
		case float64:
			if v < -2 || v > 2 {
				return fmt.Errorf("politics answer for %q must be between -2 and 2", id)
			}
		case int:
			if v < -2 || v > 2 {
				return fmt.Errorf("politics answer for %q must be between -2 and 2", id)
			}
		default:
			return fmt.Errorf("invalid politics answer type for %q", id)
		}
	}
	return nil
}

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
		!strings.HasPrefix(strings.ToLower(ct), "application/json") {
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
