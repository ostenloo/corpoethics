// Package agencypr fetches federal agency enforcement press releases (DOJ, FTC, SEC,
// CFPB, EEOC) obeying 1 req/s per host, skips releases already captured in CPR, and
// stores new releases into text_documents for batch LLM extraction (spec v2 §A.3).
package agencypr

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// Feed defines one federal agency press-release endpoint.
type Feed struct {
	Agency string // "DOJ", "FTC", "SEC", "CFPB", "EEOC"
	Format string // "doj_json" | "rss"
	URL    string
}

// DefaultFeeds lists the five federal agencies from spec v2 §A.3.
var DefaultFeeds = []Feed{
	{Agency: "DOJ", Format: "doj_json", URL: "https://www.justice.gov/api/v1/press_releases.json?pagesize=50&sort=date&direction=DESC"},
	{Agency: "FTC", Format: "rss", URL: "https://www.ftc.gov/feeds/press-release.xml"},
	{Agency: "SEC", Format: "rss", URL: "https://www.sec.gov/news/pressreleases.rss"},
	{Agency: "CFPB", Format: "rss", URL: "https://www.consumerfinance.gov/about-us/newsroom/feed/"},
	{Agency: "EEOC", Format: "rss", URL: "https://www.eeoc.gov/rss/newsroom"},
}

// Release is one parsed agency press release ready for CPR dedupe check and queueing.
type Release struct {
	Agency      string
	URL         string
	Title       string
	Body        string
	PublishedOn *time.Time
}

// Fetcher pulls agency press releases and stores non-duplicate items in text_documents.
type Fetcher struct {
	DB    *db.DB
	Store *sources.RawStore
	Feeds []Feed
}

// NewFetcher constructs a press-release fetcher with 1 req/s rate limit per agency host.
func NewFetcher(d *db.DB, store *sources.RawStore) *Fetcher {
	f := &Fetcher{DB: d, Store: store, Feeds: DefaultFeeds}
	if store != nil {
		for _, feed := range f.Feeds {
			if u, err := url.Parse(feed.URL); err == nil && u.Host != "" {
				store.Limit(u.Host, 1, 1)
			}
		}
	}
	return f
}

// FetchAll pulls every configured feed, skips items older than since (if non-zero) or
// already present in CPR, and upserts the rest into text_documents. One failing feed
// does not abort the others unless every feed fails.
func (f *Fetcher) FetchAll(ctx context.Context, runID int64, since time.Time) (queued, skippedCPR int, err error) {
	var succeeded int
	var lastErr error
	for _, feed := range f.Feeds {
		raw, ferr := f.Store.GetJSON(ctx, feed.URL)
		if ferr != nil {
			lastErr = fmt.Errorf("fetch %s feed: %w", feed.Agency, ferr)
			continue
		}
		ext := ".xml"
		if feed.Format == "doj_json" {
			ext = ".json"
		}
		rf, ferr := f.Store.Save(ctx, "agency_pr", runID, feed.URL, raw, sources.FetchOptions{
			Tag: "feed:" + strings.ToLower(feed.Agency),
			Ext: ext,
		})
		if ferr != nil {
			lastErr = ferr
			continue
		}

		var rels []Release
		switch feed.Format {
		case "doj_json":
			rels, ferr = ParseDOJJSON(raw)
		default:
			rels, ferr = ParseRSS(feed.Agency, raw)
		}
		if ferr != nil {
			lastErr = fmt.Errorf("parse %s feed: %w", feed.Agency, ferr)
			continue
		}
		succeeded++

		for _, rel := range rels {
			if !since.IsZero() && rel.PublishedOn != nil && rel.PublishedOn.Before(since) {
				continue
			}
			if len(rel.Body) < 40 {
				continue
			}
			// Pre-LLM CPR duplicate skip (spec v2 §A.3): skip DOJ releases already in CPR.
			if f.DB != nil && rel.Agency == "DOJ" && rel.PublishedOn != nil {
				if hint := guessCompanyHint(rel.Title); hint != "" {
					if dup, err := f.DB.HasCPRDuplicate(ctx, hint, *rel.PublishedOn, nil); err == nil && dup {
						skippedCPR++
						continue
					}
				}
			}
			sum := sha256.Sum256([]byte(rel.Body))
			doc := db.TextDocument{
				Source:         "agency_pr",
				URL:            rel.URL,
				Title:          rel.Title,
				SectionHeading: rel.Agency,
				RawFileID:      &rf.ID,
				Body:           rel.Body,
				SHA256:         sum[:],
				PublishedOn:    rel.PublishedOn,
			}
			_, needs, err := f.DB.UpsertTextDocument(ctx, doc)
			if err != nil {
				return queued, skippedCPR, err
			}
			if needs {
				queued++
			}
		}
	}
	if succeeded == 0 && lastErr != nil {
		return queued, skippedCPR, lastErr
	}
	return queued, skippedCPR, nil
}

// ParseDOJJSON decodes the DOJ press-releases API response.
func ParseDOJJSON(raw []byte) ([]Release, error) {
	var resp struct {
		Results []struct {
			Title string `json:"title"`
			Body  string `json:"body"`
			URL   string `json:"url"`
			Date  string `json:"date"` // unix timestamp string or ISO date
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	var out []Release
	for _, r := range resp.Results {
		body := cleanHTML(r.Body)
		title := cleanHTML(r.Title)
		if title == "" || r.URL == "" {
			continue
		}
		u := r.URL
		if strings.HasPrefix(u, "/") {
			u = "https://www.justice.gov" + u
		}
		out = append(out, Release{
			Agency:      "DOJ",
			URL:         u,
			Title:       title,
			Body:        title + "\n\n" + body,
			PublishedOn: parsePubDate(r.Date),
		})
	}
	return out, nil
}

// ParseRSS decodes standard RSS 2.0 or Atom press-release feeds.
func ParseRSS(agency string, raw []byte) ([]Release, error) {
	var rss struct {
		Channel struct {
			Items []struct {
				Title       string `xml:"title"`
				Link        string `xml:"link"`
				Description string `xml:"description"`
				PubDate     string `xml:"pubDate"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(raw, &rss); err != nil {
		return nil, err
	}
	var out []Release
	for _, it := range rss.Channel.Items {
		title := cleanHTML(it.Title)
		desc := cleanHTML(it.Description)
		link := strings.TrimSpace(it.Link)
		if title == "" || link == "" {
			continue
		}
		body := title
		if desc != "" {
			body = title + "\n\n" + desc
		}
		out = append(out, Release{
			Agency:      agency,
			URL:         link,
			Title:       title,
			Body:        body,
			PublishedOn: parsePubDate(it.PubDate),
		})
	}
	return out, nil
}

var (
	tagRe = regexp.MustCompile(`(?s)<[^>]+>`)
	wsRe  = regexp.MustCompile(`[ \t\r\n]+`)
)

func cleanHTML(s string) string {
	s = tagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.TrimSpace(wsRe.ReplaceAllString(s, " "))
}

func parsePubDate(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	for _, layout := range []string{
		time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822,
		time.RFC3339, "2006-01-02", "Mon, 2 Jan 2006 15:04:05 -0700",
		"Mon, 2 Jan 2006 15:04:05 MST",
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			u := t.UTC()
			return &u
		}
	}
	// DOJ API occasionally returns Unix epoch seconds as a decimal string.
	var sec int64
	if _, err := fmt.Sscanf(raw, "%d", &sec); err == nil && sec > 946684800 {
		t := time.Unix(sec, 0).UTC()
		return &t
	}
	return nil
}

// guessCompanyHint extracts a leading company phrase from a DOJ headline (e.g.
// "Acme Corp Agrees to Pay $50 Million..." -> "Acme Corp") for fast CPR pre-filtering.
func guessCompanyHint(title string) string {
	for _, verb := range []string{
		" Agrees ", " Pleads ", " Sentenced ", " Charged ", " Indicted ", " To Pay ", " Ordered ",
	} {
		if idx := strings.Index(title, verb); idx > 2 && idx < 80 {
			return strings.TrimSpace(title[:idx])
		}
	}
	return ""
}
