package extract

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/llm"
)

// CandidateEntity is one candidate passed to local LLM tie-break / alias-map tasks.
type CandidateEntity struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Country string    `json:"country,omitempty"`
	Parent  string    `json:"parent,omitempty"`
	Score   float64   `json:"trigram_score,omitempty"`
}

// PartyTiebreak asks the local LLM (during 01:00–07:00 window) to pick among close
// entity candidates between resolve tiers 3 and 4 (spec v2 §A.1).
// Guarantees the returned UUID is either nil (no match) or one of the provided candidates.
func PartyTiebreak(ctx context.Context, router *llm.Router, rawName, agency, country string, candidates []CandidateEntity) (*uuid.UUID, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	allowed := map[uuid.UUID]bool{}
	for _, c := range candidates {
		allowed[c.ID] = true
	}
	candJSON, _ := json.Marshal(candidates)
	sys := `Pick the matching corporate entity ID from the candidates list, or null if none refer to the same company. Never invent an ID.`
	usr := fmt.Sprintf("Raw party name: %q\nAgency: %q\nCountry: %q\nCandidates: %s", rawName, agency, country, candJSON)
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"entity_id"},
		"properties": map[string]any{
			"entity_id": map[string]any{"type": []string{"string", "null"}},
		},
	}
	call, err := router.CallLocal(ctx, "party_tiebreak", sys, usr, schema)
	if err != nil {
		return nil, err
	}
	var out struct {
		EntityID *string `json:"entity_id"`
	}
	if err := json.Unmarshal(call.Output, &out); err != nil {
		return nil, fmt.Errorf("decode party_tiebreak output: %w", err)
	}
	if out.EntityID == nil || strings.TrimSpace(*out.EntityID) == "" {
		return nil, nil
	}
	id, err := uuid.Parse(strings.TrimSpace(*out.EntityID))
	if err != nil || !allowed[id] {
		return nil, nil // never accept a hallucinated ID
	}
	return &id, nil
}

// EX21Subsidiary is one subsidiary extracted from an unparsed SEC EX-21 exhibit.
type EX21Subsidiary struct {
	Name         string `json:"name"`
	Jurisdiction string `json:"jurisdiction,omitempty"`
}

// EX21Fallback extracts subsidiary names from exhibits that rule-based HTML parsing
// could not handle (docs/ex21-unparsed.csv, spec v2 §A.1).
// Every returned subsidiary name is verified to appear verbatim in exhibitText; any
// name not present in exhibitText is dropped.
func EX21Fallback(ctx context.Context, router *llm.Router, exhibitText string) ([]EX21Subsidiary, error) {
	sys := `Extract every subsidiary name and jurisdiction listed in this SEC Exhibit 21 text. Copy every subsidiary name verbatim from the text.`
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"subsidiaries"},
		"properties": map[string]any{
			"subsidiaries": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"name"},
					"properties": map[string]any{
						"name":         map[string]any{"type": "string"},
						"jurisdiction": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
	call, err := router.CallLocal(ctx, "ex21_fallback", sys, exhibitText, schema)
	if err != nil {
		return nil, err
	}
	var out struct {
		Subsidiaries []EX21Subsidiary `json:"subsidiaries"`
	}
	if err := json.Unmarshal(call.Output, &out); err != nil {
		return nil, fmt.Errorf("decode ex21_fallback output: %w", err)
	}
	normExhibit := NormalizeForMatch(exhibitText)
	var verified []EX21Subsidiary
	for _, s := range out.Subsidiaries {
		name := strings.TrimSpace(s.Name)
		if name == "" {
			continue
		}
		if strings.Contains(normExhibit, NormalizeForMatch(name)) {
			verified = append(verified, EX21Subsidiary{Name: name, Jurisdiction: strings.TrimSpace(s.Jurisdiction)})
		}
	}
	return verified, nil
}

// DedupeSameEvent asks the local LLM whether two short incident summaries describe
// the exact same underlying corporate enforcement event (spec v2 §A.1).
func DedupeSameEvent(ctx context.Context, router *llm.Router, summaryA, summaryB string) (bool, error) {
	sys := `Answer whether two corporate incident summaries describe the exact same underlying enforcement case or event. Return JSON {"same_event": true|false}.`
	usr := fmt.Sprintf("Incident A: %s\n\nIncident B: %s", summaryA, summaryB)
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"same_event"},
		"properties": map[string]any{
			"same_event": map[string]any{"type": "boolean"},
		},
	}
	call, err := router.CallLocal(ctx, "dedupe_same_event", sys, usr, schema)
	if err != nil {
		return false, err
	}
	var out struct {
		SameEvent bool `json:"same_event"`
	}
	if err := json.Unmarshal(call.Output, &out); err != nil {
		return false, fmt.Errorf("decode dedupe_same_event output: %w", err)
	}
	return out.SameEvent, nil
}

// AliasMap asks the local LLM to map an unresolved everyday brand string (from
// unresolved_inputs) to one of the existing candidate entity IDs (spec v2 §A.1).
// Guarantees the output is either nil or an ID present in candidates.
func AliasMap(ctx context.Context, router *llm.Router, rawBrand string, candidates []CandidateEntity) (*uuid.UUID, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	allowed := map[uuid.UUID]bool{}
	for _, c := range candidates {
		allowed[c.ID] = true
	}
	candJSON, _ := json.Marshal(candidates)
	sys := `Map the consumer brand or product string to the matching entity_id from the candidates list, or null if none match. Only return an ID from the provided list.`
	usr := fmt.Sprintf("User input: %q\nCandidates: %s", rawBrand, candJSON)
	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"entity_id"},
		"properties": map[string]any{
			"entity_id": map[string]any{"type": []string{"string", "null"}},
		},
	}
	call, err := router.CallLocal(ctx, "alias_map", sys, usr, schema)
	if err != nil {
		return nil, err
	}
	var out struct {
		EntityID *string `json:"entity_id"`
	}
	if err := json.Unmarshal(call.Output, &out); err != nil {
		return nil, fmt.Errorf("decode alias_map output: %w", err)
	}
	if out.EntityID == nil || strings.TrimSpace(*out.EntityID) == "" {
		return nil, nil
	}
	id, err := uuid.Parse(strings.TrimSpace(*out.EntityID))
	if err != nil || !allowed[id] {
		return nil, nil
	}
	return &id, nil
}
