package extract

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// SystemPromptExtract instructs the extraction model to extract factual,
// verbatim-quoted corporate incidents or return an empty list when none exist.
const SystemPromptExtract = `You are a strict legal and regulatory fact extractor for a corporate accountability database.
Given a source text (either an agency press release or a Wikipedia section with numbered references), extract ONLY concrete corporate enforcement actions, lawsuits, recalls, sanctions, or documented controversies involving a named company.

Rules:
1. quote: Copy an exact verbatim substring character-for-character from the input text (at least 25 characters). Never paraphrase.
2. parties: List ONLY the respondent/defendant company name(s). NEVER include individual people/executives or government regulators, courts, or plaintiffs (never list DOJ, FTC, SEC, CFPB, EEOC, EPA, OSHA, or state authorities as parties).
3. Never invent dates, dollar penalties, deaths, injuries, or legal outcomes not explicitly stated in the text.
4. status: Choose strictly one of:
   - allegation (unproved report, investigative allegation, or civil complaint not yet decided)
   - charged (formal regulator or prosecutor charges/lawsuit filed, not yet resolved)
   - settled (settlement, consent order/decree, non-prosecution or deferred-prosecution agreement)
   - adjudicated (court judgment, liability finding, agency enforcement order, or tax/state-aid ruling)
   - admitted (guilty plea or formal admission of wrongdoing)
   - dismissed | overturned
5. issues: Pick 1-2 exact codes ONLY from this list (do not repeat codes):
   - labor.wage_theft: unpaid wages, overtime violations, illegal deductions (direct employees)
   - labor.worker_safety: unsafe workplaces, injuries/deaths on the job (direct employees)
   - labor.forced_child_labor: child labor or forced labor in direct operations
   - labor.discrimination: workplace discrimination or harassment (pregnancy, race, sex, age, disability)
   - labor.union_busting: retaliation against organizing, unfair labor practices
   - env.pollution: air, water, or hazardous-waste violations
   - env.climate: greenhouse-gas enforcement or climate disclosure failures
   - env.deforestation_biodiversity: habitat destruction, land clearing, peatland/rainforest clearing, wildlife harm
   - consumer.product_safety: recalls or unsafe food, drugs, vehicles, consumer goods
   - consumer.fraud_deception: deceptive marketing, billing fraud, consumer fraud
   - consumer.privacy_data: misuse/sale of personal or geolocation data, negligent data breaches
   - consumer.predatory_finance: predatory lending, junk/overdraft fees, unfair consumer finance
   - gov.bribery_corruption: FCPA, bribery, kickbacks, money laundering
   - gov.antitrust: price-fixing, bid-rigging, monopolization
   - gov.securities_fraud: accounting/revenue-recognition fraud, disclosure fraud, insider trading
   - gov.tax_avoidance: tax evasion, unlawful state-aid tax structures, abusive tax avoidance
   - hr.supply_chain_abuse: forced labor, unpaid overtime, or unsafe conditions at contract/supplier factories
   - hr.conflict_sanctions: sanctions violations, trade with sanctioned regimes, conflict minerals
   - animals.welfare: animal cruelty, farm confinement violations, testing abuse
6. If the text describes NO concrete corporate incident (routine history, store openings, earnings, consumer advice guides, general encyclopedia facts), return {"incidents": []}.`

// SystemPromptCheck instructs a second hosted model to independently verify parties,
// issues, and legal status for severity >= 4 incidents (spec v2 §A.1).
const SystemPromptCheck = `You are an independent legal-fact auditor verifying a high-severity corporate incident extracted from a source text.
Given the original text and a candidate incident, return the exact parties, issue codes, and legal status supported by the text, plus whether you agree with the extraction.`

// ExtractedIncident is one JSON item emitted by the hosted extraction model.
type ExtractedIncident struct {
	Title              string   `json:"title"`
	Summary            string   `json:"summary"`
	Parties            []string `json:"parties"`
	Issues             []string `json:"issues"`
	Status             string   `json:"status"`
	AnnouncedOn        string   `json:"announced_on"` // YYYY-MM-DD or YYYY
	Agency             string   `json:"agency,omitempty"`
	PenaltyUSD         *float64 `json:"penalty_usd,omitempty"`
	AffectedCount      *int     `json:"affected_count,omitempty"`
	Deaths             int      `json:"deaths,omitempty"`
	SeriousInjuries    int      `json:"serious_injuries,omitempty"`
	Willful            bool     `json:"willful,omitempty"`
	CriminalConviction bool     `json:"criminal_conviction,omitempty"`
	ForcedOrChildLabor bool     `json:"forced_or_child_labor,omitempty"`
	Quote              string   `json:"quote"`
	RefNums            []int    `json:"ref_nums,omitempty"`
	Confidence         float64  `json:"confidence"`
}

// ExtractionOutput is the top-level JSON response for `incident_extract`.
type ExtractionOutput struct {
	Incidents []ExtractedIncident `json:"incidents"`
}

// SecondPassCheck is the JSON response for `incident_extract_check`.
type SecondPassCheck struct {
	Agree   bool     `json:"agree"`
	Parties []string `json:"parties"`
	Issues  []string `json:"issues"`
	Status  string   `json:"status"`
	Reason  string   `json:"reason,omitempty"`
}

// ExtractJSONSchema returns the strict JSON Schema for `incident_extract`.
func ExtractJSONSchema(validIssues []string) map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"incidents"},
		"properties": map[string]any{
			"incidents": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required": []string{
						"title", "summary", "parties", "issues", "status",
						"announced_on", "quote", "confidence",
					},
					"properties": map[string]any{
						"title":                 map[string]any{"type": "string"},
						"summary":               map[string]any{"type": "string"},
						"parties":               map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"issues":                map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": validIssues}},
						"status":                map[string]any{"type": "string", "enum": validStatuses},
						"announced_on":          map[string]any{"type": "string"},
						"agency":                map[string]any{"type": "string"},
						"penalty_usd":           map[string]any{"type": []string{"number", "null"}},
						"affected_count":        map[string]any{"type": []string{"integer", "null"}},
						"deaths":                map[string]any{"type": "integer"},
						"serious_injuries":      map[string]any{"type": "integer"},
						"willful":               map[string]any{"type": "boolean"},
						"criminal_conviction":   map[string]any{"type": "boolean"},
						"forced_or_child_labor": map[string]any{"type": "boolean"},
						"quote":                 map[string]any{"type": "string"},
						"ref_nums":              map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
						"confidence":            map[string]any{"type": "number"},
					},
				},
			},
		},
	}
}

var validStatuses = []string{
	db.StatusAllegation, db.StatusCharged, db.StatusSettled,
	db.StatusAdjudicated, db.StatusAdmitted, db.StatusDismissed, db.StatusOverturned,
}

func isValidStatus(s string) bool {
	for _, v := range validStatuses {
		if s == v {
			return true
		}
	}
	return false
}

// ValidatedResult is one incident that survived quote verification and schema checks.
type ValidatedResult struct {
	Record          sources.IncidentRecord
	Severity        int
	NeedsSecondPass bool // true when severity >= 4 (spec v2 §A.1)
	CitedURLs       []string
}

// Rejection records why an extracted candidate was dropped (never stored).
type Rejection struct {
	Index  int
	Title  string
	Reason string
}

// ValidateAndConvert checks every extracted incident against the source text,
// taxonomy, status enum, date format, and severity rubric. Any incident that fails
// verbatim quote verification is rejected and NEVER returned in valid.
func ValidateAndConvert(
	doc db.TextDocument,
	rawJSON json.RawMessage,
	cfg *score.Config,
	validIssues map[string]bool,
	llmCallID *int64,
) (valid []ValidatedResult, rejected []Rejection, err error) {
	var out ExtractionOutput
	if err := json.Unmarshal(rawJSON, &out); err != nil {
		return nil, nil, fmt.Errorf("decode extraction output: %w", err)
	}
	refByNum := map[int]string{}
	for _, r := range doc.Refs {
		refByNum[r.RefNum] = r.URL
	}

	for i, ex := range out.Incidents {
		if !VerifyQuote(doc.Body, ex.Quote) {
			rejected = append(rejected, Rejection{Index: i, Title: ex.Title, Reason: "unverified_quote"})
			continue
		}
		if !isValidStatus(ex.Status) {
			rejected = append(rejected, Rejection{Index: i, Title: ex.Title, Reason: "invalid_status:" + ex.Status})
			continue
		}
		var issues []string
		seenIssue := map[string]bool{}
		for _, code := range ex.Issues {
			if validIssues[code] && !seenIssue[code] {
				seenIssue[code] = true
				issues = append(issues, code)
			}
		}
		issues = ReconcileIssues(ex.Title, ex.Summary, issues)
		if len(issues) == 0 {
			rejected = append(rejected, Rejection{Index: i, Title: ex.Title, Reason: "no_valid_issues"})
			continue
		}
		var parties []sources.PartyRecord
		for _, p := range ex.Parties {
			p = strings.TrimSpace(p)
			if p != "" {
				parties = append(parties, sources.PartyRecord{
					RawName: p,
					Role:    db.RoleRespondent,
				})
			}
		}
		if len(parties) == 0 {
			rejected = append(rejected, Rejection{Index: i, Title: ex.Title, Reason: "no_parties"})
			continue
		}
		announced, err := parseFlexibleDate(ex.AnnouncedOn, doc.PublishedOn)
		if err != nil {
			rejected = append(rejected, Rejection{Index: i, Title: ex.Title, Reason: "invalid_date:" + ex.AnnouncedOn})
			continue
		}

		facts := score.Facts{
			PenaltyUSD:          ex.PenaltyUSD,
			AffectedCount:       ex.AffectedCount,
			Deaths:              ex.Deaths,
			SeriousInjuries:     ex.SeriousInjuries,
			OSHAWillfulOrRepeat: ex.Willful,
			CriminalConviction:  ex.CriminalConviction,
			ForcedOrChildLabor:  ex.ForcedOrChildLabor,
		}
		sev, _ := cfg.Severity(facts)

		var citedURLs []string
		for _, n := range ex.RefNums {
			if u, ok := refByNum[n]; ok && u != "" {
				citedURLs = append(citedURLs, u)
			}
		}

		evURL := doc.URL
		if len(citedURLs) > 0 {
			evURL = citedURLs[0]
		}
		sourceVerified := true
		via := ""
		if doc.Source == "wikipedia" {
			via = "wikipedia"
			// Wikipedia incidents start unverified until VerifyCitedPage confirms a cited URL.
			sourceVerified = false
		}

		recID := stableIncidentID(doc.Source, doc.URL, ex.Title, announced)
		conf := ex.Confidence
		if conf <= 0 || conf > 1 {
			conf = 0.8
		}
		sv := sourceVerified
		rec := sources.IncidentRecord{
			ID:             recID,
			Title:          sources.Truncate(strings.TrimSpace(ex.Title), 200),
			Summary:        sources.Truncate(strings.TrimSpace(ex.Summary), 600),
			Status:         ex.Status,
			Facts:          facts,
			Issues:         issues,
			AnnouncedOn:    announced,
			Agency:         strings.TrimSpace(ex.Agency),
			Confidence:     conf,
			Extraction:     "llm",
			LLMCallID:      llmCallID,
			SourceVerified: &sv,
			Via:            via,
			DedupeKey:      recID,
			RawFileID:      doc.RawFileID,
			Parties:        parties,
			Evidence: []db.Evidence{{
				URL:       evURL,
				Quote:     sources.Truncate(strings.TrimSpace(ex.Quote), 1000),
				Verified:  true, // passed VerifyQuote above
				RawFileID: doc.RawFileID,
			}},
		}
		valid = append(valid, ValidatedResult{
			Record:          rec,
			Severity:        sev,
			NeedsSecondPass: sev >= 4,
			CitedURLs:       citedURLs,
		})
	}
	return valid, rejected, nil
}

// CheckAgreement compares a primary extraction against a second-pass audit for
// severity >= 4 incidents (spec v2 §A.1): requires explicit agreement plus matching
// legal status and overlapping issues and parties.
func CheckAgreement(primary ExtractedIncident, check SecondPassCheck) bool {
	if !check.Agree || primary.Status != check.Status {
		return false
	}
	issueSet := map[string]bool{}
	for _, c := range check.Issues {
		issueSet[c] = true
	}
	issueOverlap := false
	for _, c := range primary.Issues {
		if issueSet[c] {
			issueOverlap = true
			break
		}
	}
	if !issueOverlap {
		return false
	}
	partyOverlap := false
	for _, p1 := range primary.Parties {
		n1 := NormalizeForMatch(p1)
		for _, p2 := range check.Parties {
			n2 := NormalizeForMatch(p2)
			if n1 != "" && n2 != "" && (strings.Contains(n1, n2) || strings.Contains(n2, n1)) {
				partyOverlap = true
				break
			}
		}
	}
	return partyOverlap
}

func parseFlexibleDate(raw string, fallback *time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{"2006-01-02", "2006-01", "2006"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	if fallback != nil && !fallback.IsZero() {
		return fallback.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("unparseable date %q", raw)
}

func stableIncidentID(source, docURL, title string, announced time.Time) string {
	h := sha256.Sum256([]byte(source + "|" + docURL + "|" + NormalizeForMatch(title) + "|" + announced.Format("2006-01-02")))
	return source + ":" + hex.EncodeToString(h[:10])
}
