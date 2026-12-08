// Package fec ingests corporate PAC money from OpenFEC: what each company's PAC gave,
// and to which party (spec 3, 6.7).
//
// Political activity is shown factually. This adapter records amounts by recipient
// party and nothing else; it never decides that a direction is good or bad. The user
// states which direction, if any, they object to.
package fec

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"log/slog"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// Endpoints confirmed 2026-12-07. A free api.data.gov key is required; DEMO_KEY works
// but is rate-limited to a handful of requests an hour.
const (
	committeesURL = "https://api.open.fec.gov/v1/committees/"
	scheduleBURL  = "https://api.open.fec.gov/v1/schedules/schedule_b/"
	perPage       = 100
)

// Source is the OpenFEC ingester.
type Source struct {
	*sources.Base
	Log    *slog.Logger
	APIKey string

	// Cycles are the two-year transaction periods to pull.
	Cycles []int

	// MaxCommittees bounds one run. There are about 5,700 corporate PACs and the
	// API allows roughly 1,000 requests an hour, so a monthly run is bounded and
	// resumes in committee-id order.
	MaxCommittees int
}

// New builds the adapter.
func New(base *sources.Base, log *slog.Logger) *Source {
	cycle := currentCycle(time.Now())
	s := &Source{
		Base: base, Log: log,
		APIKey:        os.Getenv("FEC_API_KEY"),
		Cycles:        []int{cycle},
		MaxCommittees: envInt("FEC_MAX_COMMITTEES", 1500),
	}
	if v := os.Getenv("FEC_CYCLES"); v != "" {
		s.Cycles = nil
		for _, part := range strings.Split(v, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
				s.Cycles = append(s.Cycles, n)
			}
		}
	}
	base.Store.Limit("api.open.fec.gov", 4, 4)
	return s
}

// Name implements sources.Source.
func (s *Source) Name() string { return "fec" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{SPDXID: "public-domain",
		Attribution: "U.S. Federal Election Commission, OpenFEC (public domain)",
		URL:         "https://api.open.fec.gov"}
}

// Schedule implements sources.Source: monthly.
func (s *Source) Schedule() string { return "0 8 3 * *" }

// Fetch lists corporate PACs, then pages each one's contribution disbursements for
// every configured cycle.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	if s.APIKey == "" {
		return batch, fmt.Errorf("FEC_API_KEY is required (free key from https://api.data.gov/signup/)")
	}

	committees, files, err := s.fetchCommittees(ctx)
	if err != nil {
		return batch, err
	}
	batch.Files = append(batch.Files, files...)
	s.Log.Info("corporate PACs listed", "source", s.Name(), "committees", len(committees))

	for _, c := range committees {
		for _, cycle := range s.Cycles {
			fs, err := s.fetchDisbursements(ctx, c, cycle)
			if err != nil {
				s.Log.Warn("disbursements skipped", "source", s.Name(),
					"committee", c.ID, "cycle", cycle, "err", err)
				continue
			}
			batch.Files = append(batch.Files, fs...)
		}
		if err := ctx.Err(); err != nil {
			return batch, err
		}
	}
	return batch, nil
}

// committee is a corporate PAC and the organization behind it.
type committee struct {
	ID               string `json:"committee_id"`
	Name             string `json:"name"`
	ConnectedOrgName string `json:"connected_organization_name"`
	OrganizationType string `json:"organization_type"`
}

func (s *Source) fetchCommittees(ctx context.Context) ([]committee, []sources.RawFile, error) {
	var out []committee
	var files []sources.RawFile

	for page := 1; ; page++ {
		q := url.Values{}
		q.Set("api_key", s.APIKey)
		q.Set("organization_type", "C") // corporation
		q.Set("per_page", strconv.Itoa(perPage))
		q.Set("page", strconv.Itoa(page))
		q.Set("sort", "committee_id")
		full := committeesURL + "?" + q.Encode()

		body, err := s.Store.GetJSON(ctx, full)
		if err != nil {
			return out, files, fmt.Errorf("list committees page %d: %w", page, err)
		}
		var resp struct {
			Results    []committee `json:"results"`
			Pagination struct {
				Pages int `json:"pages"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return out, files, fmt.Errorf("decode committees: %w", err)
		}
		f, err := s.Store.Save(ctx, s.Name(), s.RunID,
			fmt.Sprintf("committees?page=%d", page), body,
			sources.FetchOptions{Tag: "committees", Ext: ".json"})
		if err != nil {
			return out, files, err
		}
		files = append(files, f)
		out = append(out, resp.Results...)

		if len(resp.Results) < perPage || page >= resp.Pagination.Pages {
			break
		}
		if s.MaxCommittees > 0 && len(out) >= s.MaxCommittees {
			s.Log.Info("bounding this run", "source", s.Name(),
				"committees", len(out), "env", "FEC_MAX_COMMITTEES")
			break
		}
	}
	if s.MaxCommittees > 0 && len(out) > s.MaxCommittees {
		out = out[:s.MaxCommittees]
	}
	return out, files, nil
}

func (s *Source) fetchDisbursements(ctx context.Context, c committee, cycle int) ([]sources.RawFile, error) {
	var files []sources.RawFile
	lastIndex, lastDate := "", ""

	for page := 0; page < 50; page++ {
		q := url.Values{}
		q.Set("api_key", s.APIKey)
		q.Set("committee_id", c.ID)
		q.Set("two_year_transaction_period", strconv.Itoa(cycle))
		q.Set("disbursement_purpose_category", "contributions")
		q.Set("per_page", strconv.Itoa(perPage))
		q.Set("sort", "disbursement_date")
		// OpenFEC pages deeply with keyset indexes rather than page numbers.
		if lastIndex != "" {
			q.Set("last_index", lastIndex)
			q.Set("last_disbursement_date", lastDate)
		}
		body, err := s.Store.GetJSON(ctx, scheduleBURL+"?"+q.Encode())
		if err != nil {
			return files, err
		}
		var resp struct {
			Results    []disbursement `json:"results"`
			Pagination struct {
				LastIndexes map[string]any `json:"last_indexes"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(body, &resp); err != nil {
			return files, fmt.Errorf("decode schedule_b: %w", err)
		}
		if len(resp.Results) == 0 {
			return files, nil
		}
		f, err := s.Store.Save(ctx, s.Name(), s.RunID,
			fmt.Sprintf("schedule_b?committee=%s&cycle=%d&page=%d", c.ID, cycle, page), body,
			sources.FetchOptions{Tag: fmt.Sprintf("disbursements|%s|%s|%d", c.ID, pacName(c), cycle), Ext: ".json"})
		if err != nil {
			return files, err
		}
		files = append(files, f)

		if len(resp.Results) < perPage {
			return files, nil
		}
		lastIndex = asString(resp.Pagination.LastIndexes["last_index"])
		lastDate = asString(resp.Pagination.LastIndexes["last_disbursement_date"])
		if lastIndex == "" {
			return files, nil
		}
	}
	return files, nil
}

// disbursement is one contribution out of a PAC, with the recipient's party.
type disbursement struct {
	Amount             float64 `json:"disbursement_amount"`
	Date               string  `json:"disbursement_date"`
	RecipientName      string  `json:"recipient_name"`
	RecipientCommittee *struct {
		Party string `json:"party"`
	} `json:"recipient_committee"`
}

// Parse aggregates each PAC's contributions by recipient party and cycle. One row per
// (company, cycle, party) is what the API serves and what the report shows, so the
// aggregation happens here rather than storing millions of individual contributions.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		type key struct {
			committee, pacName string
			cycle              int
			party              string
		}
		totals := map[key]float64{}

		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, "disbursements|") {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			parts := strings.SplitN(f.Tag, "|", 4)
			if len(parts) != 4 {
				if !yield(nil, fmt.Errorf("malformed tag %q", f.Tag)) {
					return
				}
				continue
			}
			committeeID, name := parts[1], parts[2]
			cycle, err := strconv.Atoi(parts[3])
			if err != nil {
				if !yield(nil, fmt.Errorf("malformed cycle in tag %q", f.Tag)) {
					return
				}
				continue
			}

			raw, err := os.ReadFile(f.Path)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			var resp struct {
				Results []disbursement `json:"results"`
			}
			if err := json.Unmarshal(raw, &resp); err != nil {
				if !yield(nil, fmt.Errorf("decode %s: %w", f.Path, err)) {
					return
				}
				continue
			}
			for _, d := range resp.Results {
				if d.Amount <= 0 {
					continue // refunds and corrections net out elsewhere
				}
				party := "UNK"
				if d.RecipientCommittee != nil && d.RecipientCommittee.Party != "" {
					party = strings.ToUpper(d.RecipientCommittee.Party)
				}
				totals[key{committeeID, name, cycle, party}] += d.Amount
			}
		}

		// Deterministic order, so a re-run writes the same rows in the same sequence.
		keys := make([]key, 0, len(totals))
		for k := range totals {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].committee != keys[j].committee {
				return keys[i].committee < keys[j].committee
			}
			if keys[i].cycle != keys[j].cycle {
				return keys[i].cycle < keys[j].cycle
			}
			return keys[i].party < keys[j].party
		})

		for _, k := range keys {
			party := k.party
			rec := sources.PoliticalRecord{
				ID:        fmt.Sprintf("pac|%s|%d|%s", k.committee, k.cycle, k.party),
				Cycle:     k.cycle,
				Channel:   db.ChannelPAC,
				Party:     &party,
				AmountUSD: totals[k],
				// The PAC is resolved to the company behind it. The FEC committee id
				// is the deterministic key once it has been attached once; before
				// that the PAC's own name is matched, with the committee suffix
				// stripped. The company is never created from a PAC name: a PAC that
				// matches nothing in the graph is rejected rather than inventing a
				// company (spec priority 1).
				Entity: sources.EntityRef{
					Scheme: db.SchemeFECCommittee, Value: k.committee,
					Name: k.pacName, Kind: db.KindCompany, CreateIfMissing: false,
				},
			}
			if !yield(rec, nil) {
				return
			}
		}
	}
}

// pacSuffixes are the boilerplate that turns a company name into a PAC name.
var pacSuffixes = []string{
	"political action committee", "federal political action committee",
	"employees political action committee", "employee political action committee",
	"pac", "fed pac", "federal pac", "good government fund",
	"civic action program", "political fund", "employees fund",
}

// pacName recovers the company name from a PAC's registered name, which is how a PAC
// is first attached to a company. "OSCAR HEALTH, INC. POLITICAL ACTION COMMITTEE"
// becomes "OSCAR HEALTH, INC.".
func pacName(c committee) string {
	if n := strings.TrimSpace(c.ConnectedOrgName); n != "" {
		return n
	}
	name := c.Name
	// Drop a trailing parenthetical, which FEC uses for the short name.
	if i := strings.LastIndexByte(name, '('); i > 0 {
		name = name[:i]
	}
	lower := strings.ToLower(name)
	// Take the earliest suffix match, so the longest piece of boilerplate comes off:
	// "... EMPLOYEES POLITICAL ACTION COMMITTEE" must lose the "EMPLOYEES" too.
	cut := -1
	for _, suffix := range pacSuffixes {
		if idx := strings.LastIndex(lower, suffix); idx > 0 && (cut < 0 || idx < cut) {
			cut = idx
		}
	}
	if cut > 0 {
		name = name[:cut]
	}
	return strings.Trim(strings.Join(strings.Fields(name), " "), " -,")
}

// currentCycle is the even year of the two-year transaction period containing t.
func currentCycle(t time.Time) int {
	y := t.Year()
	if y%2 != 0 {
		y++
	}
	return y
}

func asString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatInt(int64(x), 10)
	case nil:
		return ""
	default:
		return fmt.Sprint(x)
	}
}

func envInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
