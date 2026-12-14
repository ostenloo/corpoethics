// Package ftc ingests FTC Legal Library "Cases and Proceedings" into
// consumer.privacy_data, gov.antitrust, and consumer.fraud_deception (spec v6 §4.7).
package ftc

import (
	"context"
	"fmt"
	"html"
	"iter"
	"log/slog"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const (
	defaultListingURL = "https://www.ftc.gov/legal-library/browse/cases-proceedings"
	defaultMaxPages   = 20
)

// Source is the FTC Cases and Proceedings adapter.
type Source struct {
	*sources.Base
	Log      *slog.Logger
	MaxPages int
}

// New builds the ftc adapter with polite crawling (1 req/sec).
func New(base *sources.Base, log *slog.Logger) *Source {
	maxPages := defaultMaxPages
	if raw := strings.TrimSpace(os.Getenv("FTC_MAX_PAGES")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			maxPages = n
		}
	}
	if base != nil && base.Store != nil {
		base.Store.Limit("www.ftc.gov", 1, 1) // polite 1 req/sec (spec v6 §4.7)
	}
	return &Source{Base: base, Log: log, MaxPages: maxPages}
}

func (s *Source) Name() string { return "ftc" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Federal Trade Commission, Legal Library Cases and Proceedings (public domain)",
		URL:         defaultListingURL,
	}
}

func (s *Source) Schedule() string { return "0 9 * * 4" }

// Fetch crawls the FTC Cases and Proceedings listing pages politely (or reads FTC_HTML_PATH).
func (s *Source) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if local := strings.TrimSpace(os.Getenv("FTC_HTML_PATH")); local != "" {
		if _, err := os.Stat(local); err != nil {
			return batch, fmt.Errorf("FTC_HTML_PATH %q: %w", local, err)
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: "ftc-listing", Path: local})
		return batch, nil
	}
	baseURL := strings.TrimSpace(os.Getenv("FTC_LISTING_URL"))
	if baseURL == "" {
		baseURL = defaultListingURL
	}
	maxPages := s.MaxPages
	if maxPages <= 0 {
		maxPages = defaultMaxPages
	}
	for page := 0; page < maxPages; page++ {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		url := fmt.Sprintf("%s?page=%d", baseURL, page)
		f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url, sources.FetchOptions{
			Tag: fmt.Sprintf("ftc-page-%d", page),
			Ext: ".html",
		})
		if err != nil {
			if len(batch.Files) > 0 {
				s.Log.Warn("ftc page fetch stopped early", "page", page, "err", err)
				break
			}
			return batch, err
		}
		batch.Files = append(batch.Files, f)
	}
	return batch, nil
}

var (
	reArticle   = regexp.MustCompile(`(?is)<article\b[^>]*>(.*?)</article>`)
	reTitleLink = regexp.MustCompile(`(?is)<h[23]\b[^>]*>.*?<a\b[^>]*href=["']([^"']+)["'][^>]*>(.*?)</a>.*?</h[23]>`)
	reDateTag   = regexp.MustCompile(`(?is)<time\b[^>]*datetime=["']([^"']+)["'][^>]*>`)
	reFieldDiv  = regexp.MustCompile(`(?is)class=["'][^"']*field--name-field-([^"'\s]+)[^"']*["'][^>]*>(.*?)</div>`)
	reTags      = regexp.MustCompile(`(?is)<[^>]+>`)
)

// Parse extracts structured case cards/pages from FTC HTML and maps tags to
// consumer.privacy_data, gov.antitrust, or consumer.fraud_deception.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		seen := map[string]bool{}
		for _, f := range batch.Files {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			raw, err := os.ReadFile(f.Path)
			if err != nil {
				yield(nil, err)
				return
			}
			for _, m := range reArticle.FindAllStringSubmatch(string(raw), -1) {
				rec, ok := parseCaseHTML(m[1], f.ID)
				if !ok || seen[rec.ID] {
					continue
				}
				seen[rec.ID] = true
				if !yield(rec, nil) {
					return
				}
			}
		}
	}
}

func parseCaseHTML(block string, rawFileID int64) (sources.IncidentRecord, bool) {
	tm := reTitleLink.FindStringSubmatch(block)
	if len(tm) < 3 {
		return sources.IncidentRecord{}, false
	}
	href := strings.TrimSpace(tm[1])
	if strings.HasPrefix(href, "/") {
		href = "https://www.ftc.gov" + href
	}
	title := cleanText(tm[2])
	if title == "" {
		return sources.IncidentRecord{}, false
	}

	fields := map[string]string{}
	for _, fm := range reFieldDiv.FindAllStringSubmatch(block, -1) {
		fields[strings.ToLower(fm[1])] = cleanText(fm[2])
	}

	caseNum := fields["matter-number"]
	if caseNum == "" {
		caseNum = fields["case-number"]
	}
	if caseNum == "" {
		caseNum = slugFromURL(href)
	}
	if caseNum == "" {
		return sources.IncidentRecord{}, false
	}

	var announced time.Time
	if dm := reDateTag.FindStringSubmatch(block); len(dm) >= 2 {
		if t, err := sources.ParseDate(dm[1]); err == nil {
			announced = t
		}
	}
	if announced.IsZero() && fields["date"] != "" {
		if t, err := sources.ParseDate(fields["date"]); err == nil {
			announced = t
		}
	}
	if announced.IsZero() {
		return sources.IncidentRecord{}, false
	}

	topics := strings.ToLower(fields["tags"] + " " + fields["topics"] + " " + fields["mission"])
	issue := issueFromTopics(topics)

	actionType := fields["type-of-action"]
	statusText := strings.ToLower(fields["case-status"] + " " + fields["enforcement-type"] + " " + block)
	status := db.StatusCharged
	if strings.Contains(statusText, "final order") ||
		strings.Contains(statusText, "consent order") ||
		strings.Contains(statusText, "stipulated order") ||
		strings.Contains(statusText, "stipulated judgment") ||
		strings.Contains(statusText, "decision and order") {
		status = db.StatusAdjudicated
	}

	// Penalty/redress ONLY from a structured field; never parsed from prose (spec v6 §4.7).
	var facts score.Facts
	if penStr := fields["penalty"]; penStr != "" {
		if usd := sources.USD(penStr); usd != nil && *usd > 0 {
			facts.PenaltyUSD = usd
		}
	}

	partyName := extractRespondent(title)
	if partyName == "" {
		return sources.IncidentRecord{}, false
	}

	summary := fmt.Sprintf("FTC %s proceeding (%s): %s.", nonEmpty(actionType, "enforcement"), caseNum, title)
	pub := "U.S. Federal Trade Commission"
	quote := fmt.Sprintf("case=%s; title=%s; topics=%s; status=%s; date=%s",
		caseNum, title, strings.TrimSpace(topics), status, announced.Format("2006-01-02"))
	var rfPtr *int64
	if rawFileID > 0 {
		rfPtr = &rawFileID
	}

	return sources.IncidentRecord{
		ID:          "ftc:" + caseNum,
		Title:       sources.Truncate("FTC: "+title, 200),
		Summary:     sources.Truncate(summary, 500),
		Status:      status,
		Facts:       facts,
		Issues:      []string{issue},
		AnnouncedOn: announced,
		Agency:      "U.S. Federal Trade Commission",
		Country:     "US",
		Confidence:  1.0,
		DedupeKey:   fmt.Sprintf("ftc|%s", caseNum),
		RawFileID:   rfPtr,
		Parties: []sources.PartyRecord{{
			RawName: partyName,
			Role:    db.RoleRespondent,
			Country: "US",
		}},
		Evidence: []db.Evidence{{
			URL:       href,
			Publisher: &pub,
			Quote:     sources.Truncate(quote, 1000),
			Verified:  true,
			RawFileID: rfPtr,
		}},
	}, true
}

func issueFromTopics(topics string) string {
	switch {
	case strings.Contains(topics, "privacy") || strings.Contains(topics, "data security") || strings.Contains(topics, "children's privacy"):
		return "consumer.privacy_data"
	case strings.Contains(topics, "competition") || strings.Contains(topics, "antitrust") || strings.Contains(topics, "merger"):
		return "gov.antitrust"
	default:
		return "consumer.fraud_deception"
	}
}

func extractRespondent(title string) string {
	s := strings.TrimSpace(title)
	for _, prefix := range []string{"FTC v. ", "In the Matter of ", "United States v. ", "U.S. v. "} {
		if strings.HasPrefix(strings.ToLower(s), strings.ToLower(prefix)) {
			s = strings.TrimSpace(s[len(prefix):])
			break
		}
	}
	if idx := strings.Index(s, ", et al"); idx > 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func slugFromURL(u string) string {
	u = strings.TrimRight(u, "/")
	if idx := strings.LastIndex(u, "/"); idx >= 0 && idx+1 < len(u) {
		return u[idx+1:]
	}
	return ""
}

func cleanText(s string) string {
	s = reTags.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

func nonEmpty(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
