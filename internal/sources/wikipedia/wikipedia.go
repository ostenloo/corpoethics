// Package wikipedia fetches Wikipedia controversy/legal/labor/environmental sections
// via the MediaWiki action=parse API, resolves exact English Wikipedia sitelinks from
// Wikidata in bulk, discovers standalone "Criticism of X" / "X controversies" articles,
// chunks long sections cleanly for LLM extraction, and stores changed sections into
// text_documents (spec v2 §A.3).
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

const (
	apiEndpoint      = "https://en.wikipedia.org/w/api.php"
	wikidataEndpoint = "https://www.wikidata.org/w/api.php"
	maxChunkChars    = 3500
)

// DefaultHeadingPattern matches sections that may hold corporate incidents (spec v2 §A.3).
const DefaultHeadingPattern = `(?i)controvers|criticism|lawsuit|litigation|legal|scandal|labor|labour|environmental|climate|emission|pollution|recall|privacy|data breach|safety|fine|tax|antitrust|monopol|human rights|child labor|forced labor|supply chain|animal|whistleblower|fraud|bribery|corruption|sanction|harassment|discrimination|union|strike|boycott|accident|crash|defect|settlement|regulator|investigat|allegation|ethic`

// boilerplateHeadingRe skips non-content reference sections when harvesting standalone
// "Criticism of X" or "X controversies" articles where every real section is relevant.
var boilerplateHeadingRe = regexp.MustCompile(`(?i)^(see also|references|external links|notes|further reading|bibliography|footnotes|sources|citations|gallery|navigation)$`)

// Section is one parsed Wikipedia section (or chunk of a long section) with its
// cleaned body text and numbered external citation URLs.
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

// NewFetcher builds a Wikipedia text fetcher with polite 2 req/s limits on Wikimedia hosts.
func NewFetcher(d *db.DB, store *sources.RawStore) *Fetcher {
	if store != nil {
		store.Limit("en.wikipedia.org", 2, 2)
		store.Limit("www.wikidata.org", 2, 2)
	}
	return &Fetcher{
		DB:         d,
		Store:      store,
		HeadingRe:  regexp.MustCompile(DefaultHeadingPattern),
		SourceName: "wikipedia",
	}
}

// ResolveEnwikiTitles resolves up to any number of Wikidata QIDs into exact English
// Wikipedia page titles using wbgetentities in batches of 50 (spec v2 §A.3).
// QIDs without an English Wikipedia sitelink are omitted from the returned map.
func (f *Fetcher) ResolveEnwikiTitles(ctx context.Context, qids []string) (map[string]string, error) {
	out := make(map[string]string, len(qids))
	for i := 0; i < len(qids); i += 50 {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		end := i + 50
		if end > len(qids) {
			end = len(qids)
		}
		batch := qids[i:end]
		u := fmt.Sprintf("%s?action=wbgetentities&ids=%s&props=sitelinks&sitefilter=enwiki&format=json",
			wikidataEndpoint, url.QueryEscape(strings.Join(batch, "|")))
		raw, err := f.Store.GetJSON(ctx, u)
		if err != nil {
			return out, fmt.Errorf("wbgetentities batch: %w", err)
		}
		var resp struct {
			Entities map[string]struct {
				Sitelinks struct {
					Enwiki struct {
						Title string `json:"title"`
					} `json:"enwiki"`
				} `json:"sitelinks"`
			} `json:"entities"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			return out, fmt.Errorf("decode wbgetentities: %w", err)
		}
		for qid, ent := range resp.Entities {
			if t := strings.TrimSpace(ent.Sitelinks.Enwiki.Title); t != "" {
				out[qid] = t
			}
		}
	}
	return out, nil
}

// CriticismCandidates builds plausible standalone controversy article titles for a
// company's main Wikipedia title (e.g. "Amazon (company)" -> "Criticism of Amazon",
// "Amazon controversies").
func CriticismCandidates(mainTitle string) []string {
	mainTitle = strings.TrimSpace(mainTitle)
	if mainTitle == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	base := stripTitleDisambig(mainTitle)
	add("Criticism of " + mainTitle)
	if base != mainTitle {
		add("Criticism of " + base)
	}
	add(base + " controversies")
	return out
}

func stripTitleDisambig(title string) string {
	if idx := strings.Index(title, " ("); idx > 0 {
		title = strings.TrimSpace(title[:idx])
	}
	for _, suf := range []string{", Inc.", " Inc.", ", LLC", " LLC", " Corporation", " Corp.", " Company", " Co.", " plc", " PLC", " Ltd.", " Limited", " S.A.", " AG", " SE", " N.V."} {
		if strings.HasSuffix(title, suf) && len(title) > len(suf)+2 {
			title = strings.TrimSpace(strings.TrimSuffix(title, suf))
		}
	}
	return title
}

// FindCriticismPages checks batches of 50 candidate "Criticism of X" / "X controversies"
// titles against en.wikipedia.org and returns a map of mainTitle -> []existingCriticismTitle.
func (f *Fetcher) FindCriticismPages(ctx context.Context, mainTitles []string) (map[string][]string, error) {
	candToOwner := map[string]string{}
	var allCands []string
	for _, mt := range mainTitles {
		for _, c := range CriticismCandidates(mt) {
			if _, exists := candToOwner[strings.ToLower(c)]; !exists {
				candToOwner[strings.ToLower(c)] = mt
				allCands = append(allCands, c)
			}
		}
	}
	found := map[string][]string{}
	seenFound := map[string]bool{}

	for i := 0; i < len(allCands); i += 50 {
		if err := ctx.Err(); err != nil {
			return found, err
		}
		end := i + 50
		if end > len(allCands) {
			end = len(allCands)
		}
		chunk := allCands[i:end]
		u := fmt.Sprintf("%s?action=query&titles=%s&redirects=1&format=json&formatversion=2",
			apiEndpoint, url.QueryEscape(strings.Join(chunk, "|")))
		raw, err := f.Store.GetJSON(ctx, u)
		if err != nil {
			continue
		}
		var resp struct {
			Query struct {
				Normalized []struct {
					From string `json:"from"`
					To   string `json:"to"`
				} `json:"normalized"`
				Redirects []struct {
					From string `json:"from"`
					To   string `json:"to"`
				} `json:"redirects"`
				Pages []struct {
					PageID  int64  `json:"pageid"`
					Title   string `json:"title"`
					Missing bool   `json:"missing"`
				} `json:"pages"`
			} `json:"query"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			continue
		}
		// Trace normalized/redirected titles back to the owning company's mainTitle.
		ownerByFinal := map[string]string{}
		for _, c := range chunk {
			ownerByFinal[strings.ToLower(c)] = candToOwner[strings.ToLower(c)]
		}
		for _, n := range resp.Query.Normalized {
			if ow := ownerByFinal[strings.ToLower(n.From)]; ow != "" {
				ownerByFinal[strings.ToLower(n.To)] = ow
			}
		}
		for _, r := range resp.Query.Redirects {
			if ow := ownerByFinal[strings.ToLower(r.From)]; ow != "" {
				ownerByFinal[strings.ToLower(r.To)] = ow
			}
		}
		for _, p := range resp.Query.Pages {
			if p.Missing || p.PageID == 0 || p.Title == "" {
				continue
			}
			ow := ownerByFinal[strings.ToLower(p.Title)]
			if ow == "" || strings.EqualFold(p.Title, ow) {
				continue // redirect bounced back to the main article itself
			}
			key := ow + "|" + p.Title
			if !seenFound[key] {
				seenFound[key] = true
				found[ow] = append(found[ow], p.Title)
			}
		}
	}
	return found, nil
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

// FetchPage downloads one standard company Wikipedia article via action=parse,
// extracts matching controversy sections, and upserts them into text_documents.
func (f *Fetcher) FetchPage(ctx context.Context, runID int64, pageTitle string, entityID *uuid.UUID) (queued int, err error) {
	return f.FetchPageMode(ctx, runID, pageTitle, entityID, false)
}

// FetchPageMode downloads a Wikipedia article. When allSections is true (used for
// standalone "Criticism of X" / "X controversies" articles), every non-boilerplate
// section is extracted and chunked into <= 3,500-char text_documents.
func (f *Fetcher) FetchPageMode(ctx context.Context, runID int64, pageTitle string, entityID *uuid.UUID, allSections bool) (queued int, err error) {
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

	var sections []Section
	if allSections {
		sections = ExtractAllContentSections(parsed.Parse.Text)
	} else {
		sections = ExtractSections(parsed.Parse.Text, f.HeadingRe)
	}
	pageURL := "https://en.wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(parsed.Parse.Title, " ", "_"))
	revID := strconv.FormatInt(parsed.Parse.RevID, 10)

	for _, sec := range sections {
		chunks := SplitSectionBody(sec.Body, maxChunkChars)
		for idx, chunk := range chunks {
			heading := sec.Heading
			if len(chunks) > 1 {
				heading = fmt.Sprintf("%s (part %d/%d)", sec.Heading, idx+1, len(chunks))
			}
			sum := sha256.Sum256([]byte(chunk))
			doc := db.TextDocument{
				Source:         f.SourceName,
				URL:            pageURL,
				Title:          parsed.Parse.Title,
				EntityID:       entityID,
				RevID:          &revID,
				SectionHeading: heading,
				RawFileID:      &rf.ID,
				Body:           chunk,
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
	}
	return queued, nil
}

var (
	headingTagRe = regexp.MustCompile(`(?is)<h([23])[^>]*>(.*?)</h[23]>`)
	refItemRe    = regexp.MustCompile(`(?is)<li[^>]*id="(cite_note[^"]*)"[^>]*>(.*?)</li>`)
	extHrefRe    = regexp.MustCompile(`(?i)href="(https?://[^"]+)"`)
	citeSupRe    = regexp.MustCompile(`(?is)<sup[^>]*class="[^"]*reference[^"]*"[^>]*>.*?href="#(cite_note[^"]*)".*?</sup>`)
	htmlTagsRe   = regexp.MustCompile(`(?s)<[^>]+>`)
	editSecRe    = regexp.MustCompile(`(?is)\[\s*edit(\s*\|\s*edit source)?\s*\]`)
	multiWSRe    = regexp.MustCompile(`[ \t\r\n]+`)
)

// ExtractSections splits Wikipedia parsed HTML by <h2>/<h3> headings, keeps sections
// matching headingRe, replaces citation superscripts with sequential [N] markers, and
// attaches the corresponding external citation URLs from the article's references list.
func ExtractSections(articleHTML string, headingRe *regexp.Regexp) []Section {
	if headingRe == nil {
		headingRe = regexp.MustCompile(DefaultHeadingPattern)
	}
	return extractSectionsWithFilter(articleHTML, func(heading string) bool {
		return headingRe.MatchString(heading)
	})
}

// ExtractAllContentSections keeps every non-boilerplate section of a standalone
// "Criticism of X" or "X controversies" article.
func ExtractAllContentSections(articleHTML string) []Section {
	return extractSectionsWithFilter(articleHTML, func(heading string) bool {
		return !boilerplateHeadingRe.MatchString(heading)
	})
}

func extractSectionsWithFilter(articleHTML string, keep func(heading string) bool) []Section {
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
		if heading == "" || !keep(heading) {
			continue
		}
		start := loc[1]
		end := len(articleHTML)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		chunk := articleHTML[start:end]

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

		body := cleanText(editSecRe.ReplaceAllString(bodyWithMarkers, ""))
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

// SplitSectionBody splits long section text at sentence boundaries into chunks of at
// most maxChars characters so local LLM JSON outputs never hit max_tokens truncation.
func SplitSectionBody(body string, maxChars int) []string {
	body = strings.TrimSpace(body)
	if maxChars <= 0 || len(body) <= maxChars {
		return []string{body}
	}
	var chunks []string
	rem := body
	for len(rem) > maxChars {
		cut := maxChars
		// Prefer splitting after a sentence terminator ". " in the second half of the window.
		if idx := strings.LastIndex(rem[:cut], ". "); idx >= maxChars/2 {
			cut = idx + 1
		} else if idx := strings.LastIndex(rem[:cut], " "); idx >= maxChars/2 {
			cut = idx
		}
		part := strings.TrimSpace(rem[:cut])
		if part != "" {
			chunks = append(chunks, part)
		}
		rem = strings.TrimSpace(rem[cut:])
	}
	if rem != "" {
		chunks = append(chunks, rem)
	}
	return chunks
}

func cleanText(s string) string {
	s = htmlTagsRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = multiWSRe.ReplaceAllString(strings.TrimSpace(s), " ")
	return s
}
