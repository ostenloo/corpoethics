// Package extract turns text documents (Wikipedia controversy sections and agency
// press releases) into verified, rubric-scored IncidentRecords, and implements the
// local LLM helper tasks and extraction evaluation harness (spec v2 §A).
//
// cmd/api MUST NEVER import this package (enforced by cmd/api/no_llm_test.go).
package extract

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	wsRe     = regexp.MustCompile(`\s+`)
	htmlTag  = regexp.MustCompile(`<[^>]+>`)
	minQuote = 20
)

// NormalizeForMatch standardizes whitespace, smart punctuation, and case so a
// verbatim quote from a source document matches reliably despite typography differences.
func NormalizeForMatch(s string) string {
	r := strings.NewReplacer(
		"\u2018", "'", "\u2019", "'", "\u201c", `"`, "\u201d", `"`,
		"\u2013", "-", "\u2014", "-", "\u00a0", " ",
	)
	s = r.Replace(s)
	s = wsRe.ReplaceAllString(strings.TrimSpace(s), " ")
	return strings.ToLower(s)
}

// VerifyQuote enforces spec v1 §5.4 / v2 §A.5: an extracted incident MUST carry a
// verbatim quote that actually appears inside the source text. Zero unverified quotes
// are ever stored.
func VerifyQuote(sourceText, quote string) bool {
	q := NormalizeForMatch(quote)
	if len(q) < minQuote {
		return false
	}
	src := NormalizeForMatch(sourceText)
	if src == "" {
		return false
	}
	return strings.Contains(src, q)
}

// StripHTML removes HTML tags and collapses whitespace for plain-text verification.
func StripHTML(raw string) string {
	noTags := htmlTag.ReplaceAllString(raw, " ")
	return strings.TrimSpace(wsRe.ReplaceAllString(noTags, " "))
}

// VerifyCitedPage implements spec v2 §A.4 for Wikipedia citations: returns true ONLY
// if at least one party name AND at least one number or date from the incident appear
// in the fetched primary source text.
func VerifyCitedPage(pageText string, partyNames []string, announcedOn time.Time, penaltyUSD *float64, affectedCount *int) bool {
	norm := NormalizeForMatch(pageText)
	if norm == "" {
		return false
	}

	// 1. At least one party name (or its primary non-suffix token if multi-word) must appear.
	partyFound := false
	for _, p := range partyNames {
		np := NormalizeForMatch(p)
		if len(np) >= 3 && strings.Contains(norm, np) {
			partyFound = true
			break
		}
	}
	if !partyFound {
		return false
	}

	// 2. At least one date (year) or quantitative fact (penalty / affected count) must appear.
	var tokens []string
	if !announcedOn.IsZero() {
		tokens = append(tokens, strconv.Itoa(announcedOn.Year()))
	}
	if penaltyUSD != nil && *penaltyUSD > 0 {
		v := *penaltyUSD
		tokens = append(tokens, formatNumericHints(v)...)
	}
	if affectedCount != nil && *affectedCount > 0 {
		tokens = append(tokens, strconv.Itoa(*affectedCount))
	}
	for _, tok := range tokens {
		if tok != "" && strings.Contains(norm, strings.ToLower(tok)) {
			return true
		}
	}
	return false
}

func formatNumericHints(usd float64) []string {
	var out []string
	switch {
	case usd >= 1e9:
		b := usd / 1e9
		out = append(out, fmt.Sprintf("%.1f billion", b), fmt.Sprintf("%.0f billion", b), fmt.Sprintf("$%.1fb", b))
	case usd >= 1e6:
		m := usd / 1e6
		out = append(out, fmt.Sprintf("%.1f million", m), fmt.Sprintf("%.0f million", m), fmt.Sprintf("$%.1fm", m))
	case usd >= 1e3:
		out = append(out, fmt.Sprintf("%.0f,000", usd/1e3))
	default:
		out = append(out, strconv.Itoa(int(usd)))
	}
	return out
}

// WaybackLookup queries the Internet Archive Wayback Machine availability API for a
// dead citation URL (spec v2 §A.4). Returns the archived snapshot URL or "" if none.
func WaybackLookup(ctx context.Context, client *http.Client, targetURL string) (string, error) {
	if strings.TrimSpace(targetURL) == "" {
		return "", nil
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	endpoint := "https://archive.org/wayback/available?url=" + url.QueryEscape(targetURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return "", err
	}
	var parsed struct {
		ArchivedSnapshots struct {
			Closest struct {
				Available bool   `json:"available"`
				URL       string `json:"url"`
			} `json:"closest"`
		} `json:"archived_snapshots"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if parsed.ArchivedSnapshots.Closest.Available {
		return parsed.ArchivedSnapshots.Closest.URL, nil
	}
	return "", nil
}
