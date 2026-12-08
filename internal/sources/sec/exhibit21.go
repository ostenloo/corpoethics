package sec

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// Subsidiary is one row of an Exhibit 21 list.
type Subsidiary struct {
	Name         string
	Jurisdiction string
	// StakePct is the percent of equity owned, when the exhibit states it. Most
	// exhibits say 100%; some list genuine partial holdings.
	StakePct *float64
	// DBA is the name the subsidiary trades under, which exhibits often give in a
	// "Name Under Which Doing Business" column. These are brand aliases.
	DBA []string
}

// records turns one exhibit row into the edge and the aliases it implies.
func (s Subsidiary) records(parent sources.EntityRef, cik int, accession, filedOn string, rawFileID int64) []sources.Record {
	child := sources.EntityRef{
		Name: s.Name, Kind: db.KindCompany, CreateIfMissing: true,
	}
	edge := sources.EdgeRecord{
		ID:        fmt.Sprintf("ex21|%010d|%s|%s", cik, accession, s.Name),
		Child:     child,
		Parent:    parent,
		Relation:  db.RelSubsidiary,
		StakePct:  s.StakePct,
		RawFileID: &rawFileID,
	}
	// valid_from is the filing date: that is the date on which this ownership was
	// asserted, which is what the consensus pass and the pre-acquisition discount
	// both read (5.1, 6.3).
	if t, err := sources.ParseDate(filedOn); err == nil {
		edge.ValidFrom = &t
	}
	// A minority holding in an exhibit is a stake, not control (5.2).
	if s.StakePct != nil && *s.StakePct <= 50 {
		edge.Relation = db.RelStake
	}

	out := []sources.Record{edge}

	entity := sources.EntityRecord{
		ID:      fmt.Sprintf("ex21-entity|%010d|%s", cik, s.Name),
		Ref:     child,
		Kind:    db.KindCompany,
		Name:    s.Name,
		Aliases: []sources.Alias{{Name: s.Name, Type: db.AliasEX21}},
	}
	if c := countryFromJurisdiction(s.Jurisdiction); c != "" {
		entity.Facts.Country = &c
	}
	for _, dba := range s.DBA {
		entity.Aliases = append(entity.Aliases, sources.Alias{Name: dba, Type: db.AliasDBA})
	}
	out = append(out, entity)
	return out
}

// ParseExhibit21 reads an EX-21 document. Tables are tried first, because most
// exhibits are tables with a header naming the columns; the line rules handle the
// plain-text exhibits that just list "Name — Jurisdiction".
func ParseExhibit21(raw []byte) ([]Subsidiary, error) {
	doc, err := html.Parse(bytes.NewReader(raw))
	if err != nil {
		// Not HTML at all: fall back to the line rules over the raw bytes.
		return parseLines(string(raw))
	}
	if subs := parseTables(doc); len(subs) > 0 {
		return subs, nil
	}
	return parseLines(textOf(doc))
}

// headerAliases map the column names exhibits actually use onto our fields.
var (
	nameHeaders = []string{"subsidiary", "name of subsidiary", "name", "entity",
		"subsidiaries", "company", "legal name", "subsidiary name"}
	jurisdictionHeaders = []string{"jurisdiction", "organized", "organization", "incorporated",
		"incorporation", "formation", "state or other jurisdiction", "state of incorporation",
		"domicile", "country"}
	percentHeaders = []string{"percent", "percentage", "ownership", "% owned", "equity"}
	dbaHeaders     = []string{"doing business", "trade name", "dba", "name under which"}
)

func parseTables(doc *html.Node) []Subsidiary {
	var out []Subsidiary
	for _, table := range findAll(doc, "table") {
		rows := findAll(table, "tr")
		if len(rows) < 2 {
			continue
		}

		nameCol, jurCol, pctCol, dbaCol, headerRow := -1, -1, -1, -1, -1
		for i, row := range rows {
			cells := cellTexts(row)
			if len(cells) < 2 {
				continue
			}
			n, j, p, d := matchHeaders(cells)
			if n >= 0 && (j >= 0 || p >= 0 || d >= 0) {
				nameCol, jurCol, pctCol, dbaCol, headerRow = n, j, p, d, i
				break
			}
		}
		// Without a header, a two-column table of name and jurisdiction (possibly
		// separated by EDGAR spacer or indent columns) is still the overwhelmingly
		// common shape, so read each row's populated cells positionally.
		nonEmptyMode := false
		if headerRow < 0 {
			if looksLikeNameJurisdiction(rows) {
				nonEmptyMode = true
			} else {
				continue
			}
		}

		for i, row := range rows {
			if !nonEmptyMode && i <= headerRow {
				continue
			}
			if nonEmptyMode {
				cells := nonEmptyCells(row)
				if len(cells) < 2 {
					continue
				}
				name := cleanName(cells[0])
				jur := strings.TrimSpace(cells[1])
				if !plausibleCompanyName(name) || countryFromJurisdiction(jur) == "" {
					continue
				}
				sub := Subsidiary{Name: name, Jurisdiction: jur}
				if len(cells) >= 3 {
					sub.StakePct = parsePercent(cells[2])
				}
				out = append(out, sub)
				continue
			}
			cells := cellTexts(row)
			if nameCol >= len(cells) {
				continue
			}
			name := cleanName(cells[nameCol])
			if !plausibleCompanyName(name) {
				continue
			}
			sub := Subsidiary{Name: name}
			if jurCol >= 0 && jurCol < len(cells) {
				sub.Jurisdiction = strings.TrimSpace(cells[jurCol])
			}
			if pctCol >= 0 && pctCol < len(cells) {
				sub.StakePct = parsePercent(cells[pctCol])
			}
			if dbaCol >= 0 && dbaCol < len(cells) {
				for _, d := range splitDBA(cells[dbaCol]) {
					sub.DBA = append(sub.DBA, d)
				}
			}
			out = append(out, sub)
		}
		if len(out) > 0 {
			return out
		}
	}
	return out
}

func matchHeaders(cells []string) (name, jurisdiction, percent, dba int) {
	name, jurisdiction, percent, dba = -1, -1, -1, -1
	for i, c := range cells {
		lc := strings.ToLower(strings.Join(strings.Fields(c), " "))
		if lc == "" {
			continue
		}
		switch {
		case dba < 0 && containsAny(lc, dbaHeaders):
			dba = i
		case percent < 0 && containsAny(lc, percentHeaders):
			percent = i
		case jurisdiction < 0 && containsAny(lc, jurisdictionHeaders):
			jurisdiction = i
		case name < 0 && containsAny(lc, nameHeaders):
			name = i
		}
	}
	return name, jurisdiction, percent, dba
}

// looksLikeNameJurisdiction checks a headerless table for the common two-column
// shape: a company-looking name beside a short place name, ignoring empty spacer
// or indentation cells common in Workiva and Toppan Merrill HTML.
func looksLikeNameJurisdiction(rows []*html.Node) bool {
	good, total := 0, 0
	for _, row := range rows {
		cells := nonEmptyCells(row)
		if len(cells) < 2 {
			continue
		}
		total++
		if plausibleCompanyName(cleanName(cells[0])) && countryFromJurisdiction(cells[1]) != "" {
			good++
		}
	}
	return total >= 3 && good*2 >= total
}

// legalFormHint are the tokens that make a string read as a company name rather than
// a heading or a footnote.
var legalFormHint = regexp.MustCompile(`(?i)\b(inc|incorporated|llc|l\.l\.c|ltd|limited|corp|corporation|co|company|lp|l\.p|llp|plc|gmbh|ag|sa|s\.a|nv|n\.v|bv|b\.v|srl|spa|pty|holdings?|group|trust|partnership|kk|k\.k|oy|ab|as|aps|sas|sarl)\b\.?`)

func plausibleCompanyName(s string) bool {
	if len(s) < 3 || len(s) > 200 {
		return false
	}
	lower := strings.ToLower(s)
	// Headings, footnotes and prose that tables carry alongside the real rows.
	for _, skip := range []string{"subsidiar", "exhibit", "the following", "percent",
		"jurisdiction", "state of", "name under which", "doing business",
		"organized or incorporated", "not significant", "registrant"} {
		if strings.HasPrefix(lower, skip) {
			return false
		}
	}
	if strings.HasPrefix(s, "(") || strings.HasSuffix(s, ":") {
		return false
	}
	// A name with no letters, or that is only a number or a place, is not a company.
	if !regexp.MustCompile(`\p{L}`).MatchString(s) {
		return false
	}
	words := strings.Fields(s)
	if len(words) == 1 && !legalFormHint.MatchString(s) {
		return false
	}
	return true
}

var footnoteMarker = regexp.MustCompile(`\s*\((\d+|[a-z])\)\s*$`)

func cleanName(s string) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	s = footnoteMarker.ReplaceAllString(s, "")
	// Trailing periods are part of the name ("Inc.", "S.A.B. de C.V."), so only
	// separators and footnote symbols come off.
	s = strings.Trim(s, " ,;*†‡\u00a0")
	return s
}

var percentPattern = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*%?`)

func parsePercent(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "na") || strings.EqualFold(s, "n/a") {
		return nil
	}
	m := percentPattern.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil || v < 0 || v > 100 {
		return nil
	}
	return &v
}

func splitDBA(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "na") || strings.EqualFold(s, "n/a") ||
		strings.EqualFold(s, "none") {
		return nil
	}
	var out []string
	for _, part := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n'
	}) {
		if v := cleanName(part); plausibleBrand(v) {
			out = append(out, v)
		}
	}
	return out
}

func plausibleBrand(s string) bool {
	return len(s) >= 2 && len(s) <= 120 && regexp.MustCompile(`\p{L}`).MatchString(s)
}

// lineRule matches the plain-text exhibit shape: a name, a separator, a place.
var lineRule = regexp.MustCompile(`^(.{3,160}?)\s*(?:—|–|-{1,2}|\.{2,}|\t|\s{2,})\s*([A-Za-z][A-Za-z .,'()-]{1,60})$`)

func parseLines(text string) ([]Subsidiary, error) {
	var out []Subsidiary
	for _, line := range strings.Split(text, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}
		m := lineRule.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := cleanName(m[1])
		jur := strings.TrimSpace(m[2])
		if !plausibleCompanyName(name) || countryFromJurisdiction(jur) == "" {
			continue
		}
		out = append(out, Subsidiary{Name: name, Jurisdiction: jur})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no subsidiary rows recognised")
	}
	return out, nil
}

func findAll(n *html.Node, tag string) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == tag {
			out = append(out, node)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return out
}

func cellTexts(row *html.Node) []string {
	var out []string
	for c := row.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
			out = append(out, cleanCellText(textOf(c)))
		}
	}
	// Spacer cells are everywhere in EDGAR HTML; drop the empty tail.
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func nonEmptyCells(row *html.Node) []string {
	var out []string
	for _, c := range cellTexts(row) {
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

func cleanCellText(s string) string {
	s = strings.ReplaceAll(s, "\u200b", "")
	s = strings.ReplaceAll(s, "\ufeff", "")
	return strings.Join(strings.Fields(s), " ")
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
			return
		}
		if node.Type == html.ElementNode {
			switch node.Data {
			case "br", "p", "tr", "div", "table":
				b.WriteString("\n")
			case "td", "th":
				b.WriteString(" ")
			case "script", "style":
				return
			}
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return html.UnescapeString(b.String())
}

func containsAny(s string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}
