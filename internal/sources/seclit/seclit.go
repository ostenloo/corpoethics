// Package seclit ingests SEC Litigation Releases into `gov.securities_fraud`
// using structured RSS and paged HTML listing fields only (no free-text
// extraction, spec v6 §4.6).
package seclit

import (
	"context"
	"encoding/xml"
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
	defaultRSSURL     = "https://www.sec.gov/enforcement-litigation/litigation-releases/rss"
	defaultListingURL = "https://www.sec.gov/enforcement-litigation/litigation-releases"
	defaultBackfillPg = 25 // ~5 years of litigation releases
)

// Source is the SEC Litigation Releases adapter.
type Source struct {
	*sources.Base
	Log         *slog.Logger
	BackfillPgs int
}

// New builds the sec_lit adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	pgs := defaultBackfillPg
	if raw := strings.TrimSpace(os.Getenv("SEC_LIT_BACKFILL_PAGES")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			pgs = n
		}
	}
	if base != nil && base.Store != nil {
		base.Store.Limit("www.sec.gov", 5, 5)
	}
	return &Source{Base: base, Log: log, BackfillPgs: pgs}
}

func (s *Source) Name() string { return "sec_lit" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Securities and Exchange Commission, Litigation Releases (public domain)",
		URL:         defaultListingURL,
	}
}

func (s *Source) Schedule() string { return "0 8 * * 3" }

// Fetch pulls the RSS feed for incremental updates, or the paged HTML listing
// for backfill (when since.IsZero()). Local fixtures can be supplied via SEC_LIT_PATH.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if local := strings.TrimSpace(os.Getenv("SEC_LIT_PATH")); local != "" {
		if _, err := os.Stat(local); err != nil {
			return batch, fmt.Errorf("SEC_LIT_PATH %q: %w", local, err)
		}
		tag := "listing"
		if strings.HasSuffix(strings.ToLower(local), ".xml") || strings.HasSuffix(strings.ToLower(local), ".rss") {
			tag = "rss"
		}
		batch.Files = append(batch.Files, sources.RawFile{Tag: tag, Path: local})
		return batch, nil
	}

	rssURL := strings.TrimSpace(os.Getenv("SEC_LIT_RSS_URL"))
	if rssURL == "" {
		rssURL = defaultRSSURL
	}
	f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, rssURL, sources.FetchOptions{
		Tag: "rss",
		Ext: ".xml",
	})
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, f)

	// On backfill (since is zero), also crawl the paged structured listing.
	if since.IsZero() {
		pgs := s.BackfillPgs
		if pgs <= 0 {
			pgs = defaultBackfillPg
		}
		for page := 0; page < pgs; page++ {
			if err := ctx.Err(); err != nil {
				return batch, err
			}
			url := fmt.Sprintf("%s?page=%d", defaultListingURL, page)
			pf, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url, sources.FetchOptions{
				Tag: fmt.Sprintf("listing-%d", page),
				Ext: ".html",
			})
			if err != nil {
				s.Log.Warn("sec_lit backfill page failed; stopping backfill", "page", page, "err", err)
				break
			}
			batch.Files = append(batch.Files, pf)
		}
	}
	return batch, nil
}

type rssFeed struct {
	Items []rssItem `xml:"channel>item"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	Description string `xml:"description"`
	PubDate     string `xml:"pubDate"`
}

var (
	reRow        = regexp.MustCompile(`(?is)<tr\b[^>]*>(.*?)</tr>`)
	reCell       = regexp.MustCompile(`(?is)<td\b[^>]*>(.*?)</td>`)
	reRespDiv    = regexp.MustCompile(`(?is)<div[^>]*class=["'][^"']*release-view__respondents[^"']*["'][^>]*>(.*?)</div>`)
	reHref       = regexp.MustCompile(`(?is)<a\b[^>]*href=["']([^"']+)["'][^>]*>(.*?)</a>`)
	reTags       = regexp.MustCompile(`(?is)<[^>]+>`)
	reLRNum      = regexp.MustCompile(`(?i)\bLR[-\s]*(\d+)\b`)
	reAAER       = regexp.MustCompile(`(?i)\bAAER[-\s]*(\d+)\b`)
	reCorpSuffix = regexp.MustCompile(`(?i)\b(inc|corp|corporation|llc|llp|lp|ltd|limited|plc|co|company|group|holdings|partners|capital|bank|bancorp|financial|technologies|systems|pharma|therapeutics|energy|industries|solutions|international|ventures|management|advisors|securities|trust|fund|markets)\b`)
)

// Parse reads structured listing HTML tables and RSS feeds, emitting one
// IncidentRecord per release with structured respondents. Releases without
// structured respondents are skipped and counted via sources.Skip (spec v6 §4.6).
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
			if f.Tag == "rss" || strings.HasPrefix(strings.TrimSpace(string(raw)), "<?xml") || strings.Contains(string(raw), "<rss") {
				var feed rssFeed
				if err := xml.Unmarshal(raw, &feed); err != nil {
					yield(nil, fmt.Errorf("parse rss %s: %w", f.Path, err))
					return
				}
				for _, item := range feed.Items {
					rec, err := parseRSSItem(item, f.ID)
					if err != nil {
						if !yield(nil, err) {
							return
						}
						continue
					}
					if seen[rec.ID] {
						continue
					}
					seen[rec.ID] = true
					if !yield(rec, nil) {
						return
					}
				}
			} else {
				for _, rowMatch := range reRow.FindAllStringSubmatch(string(raw), -1) {
					cells := reCell.FindAllStringSubmatch(rowMatch[1], -1)
					if len(cells) < 2 {
						continue
					}
					rec, err := parseListingRow(cells, f.ID)
					if err != nil {
						if !yield(nil, err) {
							return
						}
						continue
					}
					if seen[rec.ID] {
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
}

func parseListingRow(cells [][]string, rawFileID int64) (sources.IncidentRecord, error) {
	// Support both the live SEC 2-column Drupal table (Date | Respondents+ReleaseNo+SeeAlso)
	// and the 3-column layout (ReleaseNo | Date | Respondents+SeeAlso).
	var dateStr, respRaw, linksHTML, lrSearchText string
	if len(cells) == 2 {
		dateStr = cleanHTML(cells[0][1])
		linksHTML = cells[1][1]
		lrSearchText = cleanHTML(cells[1][1])
		if m := reRespDiv.FindStringSubmatch(cells[1][1]); len(m) >= 2 {
			respRaw = cleanHTML(m[1])
		} else {
			respRaw = lrSearchText
			if idx := strings.Index(strings.ToLower(respRaw), "release no."); idx >= 0 {
				respRaw = strings.TrimSpace(respRaw[:idx])
			}
		}
	} else {
		col0 := cleanHTML(cells[0][1])
		dateStr = cleanHTML(cells[1][1])
		linksHTML = cells[2][1]
		col2Text := cleanHTML(cells[2][1])
		lrSearchText = col0 + " " + col2Text
		respRaw = col2Text
		if idx := strings.Index(strings.ToLower(respRaw), "see also:"); idx >= 0 {
			respRaw = strings.TrimSpace(respRaw[:idx])
		}
	}

	lrMatch := reLRNum.FindStringSubmatch(lrSearchText)
	if len(lrMatch) < 2 {
		return sources.IncidentRecord{}, sources.Skip("row without LR number")
	}
	lrNum := "LR-" + lrMatch[1]

	var aaer string
	if m := reAAER.FindStringSubmatch(lrSearchText); len(m) >= 2 {
		aaer = "AAER-" + m[1]
	}

	announced, err := parseSECDate(dateStr)
	if err != nil {
		return sources.IncidentRecord{}, sources.Skip("unparseable SEC date %q", dateStr)
	}

	// If the structured column has no respondents, skip and count in run log (spec v6 §4.6).
	if respRaw == "" || strings.EqualFold(respRaw, "none") || strings.EqualFold(respRaw, "n/a") {
		return sources.IncidentRecord{}, sources.Skip("release %s has no structured respondents", lrNum)
	}

	// Determine status and primary URL from linked documents.
	status := db.StatusCharged
	primaryURL := defaultListingURL
	links := reHref.FindAllStringSubmatch(linksHTML, -1)
	if len(links) == 0 && len(cells) >= 3 {
		links = reHref.FindAllStringSubmatch(cells[0][1], -1)
	}
	for _, lk := range links {
		href := strings.TrimSpace(lk[1])
		label := strings.ToLower(cleanHTML(lk[2]))
		if strings.HasPrefix(href, "/") {
			href = "https://www.sec.gov" + href
		}
		if primaryURL == defaultListingURL && href != "" {
			primaryURL = href
		}
		if strings.Contains(label, "final judgment") || strings.Contains(label, "consent judgment") ||
			strings.Contains(label, "judgment") {
			status = db.StatusAdjudicated
		}
	}

	parties := extractCorporateParties(respRaw)
	if len(parties) == 0 {
		return sources.IncidentRecord{}, sources.Skip("release %s has no corporate respondents", lrNum)
	}

	return buildIncident(lrNum, aaer, respRaw, status, announced, primaryURL, rawFileID, parties), nil
}

func parseRSSItem(item rssItem, rawFileID int64) (sources.IncidentRecord, error) {
	title := strings.TrimSpace(item.Title)
	lrMatch := reLRNum.FindStringSubmatch(title + " " + item.Link + " " + item.Description)
	if len(lrMatch) < 2 {
		return sources.IncidentRecord{}, sources.Skip("rss item without LR number")
	}
	lrNum := "LR-" + lrMatch[1]
	var aaer string
	if m := reAAER.FindStringSubmatch(title + " " + item.Description); len(m) >= 2 {
		aaer = "AAER-" + m[1]
	}
	announced, err := parseSECDate(item.PubDate)
	if err != nil {
		return sources.IncidentRecord{}, sources.Skip("unparseable rss date %q", item.PubDate)
	}

	// Only accept structured respondent titles (e.g. "Company Name, Inc., et al.").
	// Skip prose headlines without a corporate respondent.
	parties := extractCorporateParties(title)
	if len(parties) == 0 {
		return sources.IncidentRecord{}, sources.Skip("rss item %s has no structured corporate respondents", lrNum)
	}

	status := db.StatusCharged
	low := strings.ToLower(item.Description + " " + title)
	if strings.Contains(low, "final judgment") || strings.Contains(low, "consent judgment") {
		status = db.StatusAdjudicated
	}
	link := strings.TrimSpace(item.Link)
	if link == "" {
		link = defaultListingURL
	}
	return buildIncident(lrNum, aaer, title, status, announced, link, rawFileID, parties), nil
}

func buildIncident(lrNum, aaer, respondents, status string, announced time.Time, link string, rawFileID int64, parties []sources.PartyRecord) sources.IncidentRecord {
	summary := fmt.Sprintf("SEC Litigation Release %s (%s): %s.", lrNum, status, respondents)
	if aaer != "" {
		summary = fmt.Sprintf("[%s] %s", aaer, summary)
	}
	pub := "U.S. Securities and Exchange Commission"
	quote := fmt.Sprintf("release=%s; aaer=%s; status=%s; date=%s; respondents=%s",
		lrNum, aaer, status, announced.Format("2006-01-02"), respondents)
	var rfPtr *int64
	if rawFileID > 0 {
		rfPtr = &rawFileID
	}
	return sources.IncidentRecord{
		ID:          "sec_lit:" + lrNum,
		Title:       sources.Truncate(fmt.Sprintf("SEC Litigation Release %s: %s", lrNum, respondents), 200),
		Summary:     sources.Truncate(summary, 500),
		Status:      status,
		Facts:       score.Facts{},
		Issues:      []string{"gov.securities_fraud"},
		AnnouncedOn: announced,
		Agency:      "U.S. Securities and Exchange Commission",
		Country:     "US",
		Confidence:  1.0,
		DedupeKey:   fmt.Sprintf("sec_lit|%s", lrNum),
		RawFileID:   rfPtr,
		Parties:     parties,
		Evidence: []db.Evidence{{
			URL:       link,
			Publisher: &pub,
			Quote:     sources.Truncate(quote, 1000),
			Verified:  true,
			RawFileID: rfPtr,
		}},
	}
}

// extractCorporateParties splits a structured respondent list and keeps entries
// that look like organizations rather than individuals (spec v6 §4.6).
func extractCorporateParties(raw string) []sources.PartyRecord {
	cleaned := strings.ReplaceAll(raw, " et al.", "")
	cleaned = strings.ReplaceAll(cleaned, " et al", "")
	// Split on semicolons or " and " (keeping ", Inc." / ", LLC" intact).
	cleaned = strings.ReplaceAll(cleaned, " and ", ";")
	segments := strings.Split(cleaned, ";")

	var out []sources.PartyRecord
	seen := map[string]bool{}
	for _, seg := range segments {
		name := strings.TrimSpace(strings.Trim(seg, ",."))
		if name == "" {
			continue
		}
		if !reCorpSuffix.MatchString(name) {
			continue // skip individuals
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, sources.PartyRecord{
			RawName: name,
			Role:    db.RoleRespondent,
			Country: "US",
		})
	}
	return out
}

func cleanHTML(s string) string {
	s = reTags.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

func parseSECDate(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	// Handle SEC abbreviations like "Sept. 12, 2024".
	repl := strings.NewReplacer(
		"Jan.", "January", "Feb.", "February", "Mar.", "March", "Apr.", "April",
		"Aug.", "August", "Sept.", "September", "Oct.", "October", "Nov.", "November", "Dec.", "December",
	)
	s = repl.Replace(s)
	for _, layout := range []string{
		time.RFC1123Z, time.RFC1123, "2006-01-02", "January 2, 2006", "Jan 2, 2006", "01/02/2006",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	return sources.ParseDate(s)
}
