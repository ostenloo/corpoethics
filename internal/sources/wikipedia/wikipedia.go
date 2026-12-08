// Package wikipedia fetches Wikipedia controversy/legal/labor/environmental sections
// via the MediaWiki action=parse API, extracts inline citation URLs, and stores
// changed sections into text_documents for batch LLM extraction (spec v2 §A.3).
package wikipedia

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const apiEndpoint = "https://en.wikipedia.org/w/api.php"

// DefaultHeadingPattern matches sections that may hold corporate incidents (spec v2 §A.3).
const DefaultHeadingPattern = `(?i)controvers|criticism|lawsuit|litigation|legal|scandal|labor|labour|environmental record|recall|privacy|safety|fine`

// Section is one parsed Wikipedia section with its cleaned body text and numbered external refs.
type Section struct {
	Heading string
	Body    string
	Refs    []db.TextDocumentRef
}

// Fetcher pulls Wikipedia pages via MediaWiki action=parse and stores matching sections.
type Fetcher struct {
	DB         *db.DB
	Store      *sources.RawStore
	HeadingRe  *regexp.Regexp
	SourceName string
}

// NewFetcher builds a Wikipedia text fetcher with a 1 req/s rate limit.
func NewFetcher(d *db.DB, store *sources.RawStore) *Fetcher {
	if store != nil {
		store.Limit("en.wikipedia.org", 1, 1)
	}
	return &Fetcher{
		DB:         d,
		Store:      store,
		HeadingRe:  regexp.MustCompile(DefaultHeadingPattern),
		SourceName: "wikipedia",
	}
}

type parseAPIResponse struct {
	Parse struct {
		Title  string `json:"title"`
		PageID int64  `json:"pageid"`
		RevID  int64  `json:"revid"`
		Text   string `json:"text"`
	} `json:"parse"`
	Error *struct {
		Code string `json:"code"`
		Info string `json:"info"`
	} `json:"error"`
}

// FetchPage downloads one Wikipedia article via action=parse, extracts controversy sections,
// and upserts them into text_documents (only marking pending if revid or sha256 changed).
func (f *Fetcher) FetchPage(ctx context.Context, runID int64, pageTitle string, entityID *uuid.UUID) (queued int, err error) {
	u := fmt.Sprintf("%s?action=parse&format=json&formatversion=2&prop=text|revid&redirects=1&page=%s",
		apiEndpoint, url.QueryEscape(pageTitle))
	raw, err := f.Store.GetJSON(ctx, u)
	if err != nil {
		return 0, fmt.Errorf("fetch wikipedia %q: %w", pageTitle, err)
	}
	rf, err := f.Store.Save(ctx, f.SourceName, runID, u, raw, sources.FetchOptions{
		Tag: "wiki:" + pageTitle,
		Ext: ".json",
	})
	if err != nil {
		return 0, err
	}

	var parsed parseAPIResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return 0, fmt.Errorf("decode wikipedia %q: %w", pageTitle, err)
	}
	if parsed.Error != nil {
		return 0, fmt.Errorf("wikipedia %q: %s (%s)", pageTitle, parsed.Error.Info, parsed.Error.Code)
	}

	sections := ExtractSections(parsed.Parse.Text, f.HeadingRe)
	pageURL := "https://en.wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(parsed.Parse.Title, " ", "_"))
	revID := strconv.FormatInt(parsed.Parse.RevID, 10)

	for _, sec := range sections {
		sum := sha256.Sum256([]byte(sec.Body))
		doc := db.TextDocument{
			Source:         f.SourceName,
			URL:            pageURL,
			Title:          parsed.Parse.Title,
			EntityID:       entityID,
			RevID:          &revID,
			SectionHeading: sec.Heading,
			RawFileID:      &rf.ID,
			Body:           sec.Body,
			SHA256:         sum[:],
			Refs:           sec.Refs,
		}
		_, needs, err := f.DB.UpsertTextDocument(ctx, doc)
		if err != nil {
			return queued, err
		}
		if needs {
			queued++
		}
	}
	return queued, nil
}

var (
	headingTagRe = regexp.MustCompile(`(?is)<h([23])[^>]*>(.*?)</h[23]>`)
	refItemRe    = regexp.MustCompile(`(?is)<li[^>]*id="(cite_note[^"]*)"[^>]*>(.*?)</li>`)
	extHrefRe    = regexp.MustCompile(`(?i)href="(https?://[^"]+)"`)
	citeSupRe    = regexp.MustCompile(`(?is)<sup[^>]*class="[^"]*reference[^"]*"[^>]*>.*?href="#(cite_note[^"]*)".*?</sup>`)
	htmlTagsRe   = regexp.MustCompile(`(?s)<[^>]+>`)
	editSecRe    = regexp.MustCompile(`(?is)\[edit\]`)
	multiWSRe    = regexp.MustCompile(`[ \t\r\n]+`)
)

// ExtractSections splits Wikipedia parsed HTML by <h2>/<h3> headings, keeps sections
// matching headingRe, replaces citation superscripts with sequential [N] markers, and
// attaches the corresponding external citation URLs from the article's references list.
func ExtractSections(articleHTML string, headingRe *regexp.Regexp) []Section {
	if headingRe == nil {
		headingRe = regexp.MustCompile(DefaultHeadingPattern)
	}
	// Map cite_note anchor ID -> first external HTTP URL in that reference item.
	refURLByID := map[string]string{}
	for _, m := range refItemRe.FindAllStringSubmatch(articleHTML, -1) {
		id, inner := m[1], m[2]
		if lm := extHrefRe.FindStringSubmatch(inner); len(lm) == 2 {
			u := html.UnescapeString(lm[1])
			if !strings.Contains(u, "wikipedia.org") {
				refURLByID[id] = u
			}
		}
	}

	locs := headingTagRe.FindAllStringSubmatchIndex(articleHTML, -1)
	var out []Section
	for i, loc := range locs {
		headingRaw := articleHTML[loc[4]:loc[5]]
		heading := cleanText(editSecRe.ReplaceAllString(headingRaw, ""))
		if heading == "" || !headingRe.MatchString(heading) {
			continue
		}
		start := loc[1]
		end := len(articleHTML)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		chunk := articleHTML[start:end]

		// Replace <sup class="reference"><a href="#cite_note-...">...</a></sup> with [N]
		// and collect unique external reference URLs in citation order.
		refNumByURL := map[string]int{}
		var refs []db.TextDocumentRef
		bodyWithMarkers := citeSupRe.ReplaceAllStringFunc(chunk, func(match string) string {
			sub := citeSupRe.FindStringSubmatch(match)
			if len(sub) < 2 {
				return ""
			}
			u := refURLByID[sub[1]]
			if u == "" {
				return ""
			}
			n, exists := refNumByURL[u]
			if !exists {
				n = len(refs) + 1
				refNumByURL[u] = n
				refs = append(refs, db.TextDocumentRef{RefNum: n, URL: u})
			}
			return fmt.Sprintf(" [%d] ", n)
		})

		body := cleanText(bodyWithMarkers)
		if len(body) < 40 {
			continue
		}
		out = append(out, Section{
			Heading: heading,
			Body:    body,
			Refs:    refs,
		})
	}
	return out
}

func cleanText(s string) string {
	s = htmlTagsRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = multiWSRe.ReplaceAllString(strings.TrimSpace(s), " ")
	return s
}
