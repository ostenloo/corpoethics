// Package fec ingests corporate PAC money: what each company's PAC gave, and to
// which party (spec v1 §3, §6.7).
//
// Political activity is shown factually. This adapter records amounts by recipient
// party and nothing else; it never decides that a direction is good or bad. The user
// states which direction, if any, they object to.
//
// It reads FEC's bulk downloads rather than the OpenFEC API. The API embeds the
// recipient's party on every disbursement, which is convenient, but an api.data.gov
// key is metered: the key issued for this project reports
// `x-ratelimit-limit: 60` per hour, and walking 5,663 corporate PACs needs about
// 11,000 requests — roughly 190 hours. The three bulk files below are 10 MB in
// total, keyless, unmetered, and cover every PAC and the whole cycle.
package fec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// bulkBase is FEC's bulk download root. Files are per two-year cycle, so the file
// year is the cycle. Confirmed 2026-12-08.
const bulkBase = "https://www.fec.gov/files/bulk-downloads"

// The three files this adapter joins. They carry no header row; the column order is
// published separately as `<name>_header_file.csv` and is pinned in the readers below.
const (
	tagCommittees    = "committees"    // cm<yy>.zip  -> cm.txt
	tagCandidates    = "candidates"    // cn<yy>.zip  -> cn.txt
	tagContributions = "contributions" // pas2<yy>.zip -> itpas2.txt
)

// Source is the FEC ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger

	// Cycles are the two-year transaction periods to pull.
	Cycles []int
}

// New builds the adapter. By default it pulls both the current and previous cycle
// so company political positions cover two cycles (spec v3).
func New(base *sources.Base, log *slog.Logger) *Source {
	cur := currentCycle(time.Now())
	s := &Source{Base: base, Log: log, Cycles: []int{cur, cur - 2}}
	if v := os.Getenv("FEC_CYCLES"); v != "" {
		s.Cycles = nil
		for _, part := range strings.Split(v, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
				s.Cycles = append(s.Cycles, n)
			}
		}
	}
	base.Store.Limit("www.fec.gov", 2, 2)
	return s
}

// Name implements sources.Source.
func (s *Source) Name() string { return "fec" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{SPDXID: "public-domain",
		Attribution: "U.S. Federal Election Commission, bulk data (public domain)",
		URL:         "https://www.fec.gov/data/browse-data/?tab=bulk-data"}
}

// Schedule implements sources.Source: monthly.
func (s *Source) Schedule() string { return "0 8 3 * *" }

// Fetch downloads the three bulk files for each configured cycle.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	for _, cycle := range s.Cycles {
		yy := fmt.Sprintf("%02d", cycle%100)
		for _, f := range []struct{ name, tag string }{
			{"cm" + yy, tagCommittees},
			{"cn" + yy, tagCandidates},
			{"pas2" + yy, tagContributions},
		} {
			url := fmt.Sprintf("%s/%d/%s.zip", bulkBase, cycle, f.name)
			raw, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url,
				sources.FetchOptions{Tag: fmt.Sprintf("%s|%d", f.tag, cycle), Ext: ".zip"})
			if err != nil {
				return batch, fmt.Errorf("%s: %w", f.name, err)
			}
			batch.Files = append(batch.Files, raw)
		}
	}
	return batch, nil
}

// committee is one row of the committee master.
type committee struct {
	ID           string
	Name         string
	ConnectedOrg string
	OrgType      string
	Party        string
}

// Company is the name this PAC's money should be attributed to. FEC's own
// CONNECTED_ORG_NM is used when present — it is the sponsoring organisation, stated
// by the filer — and the PAC name with its boilerplate stripped only as a fallback.
// Placeholder strings like "NONE" or "N/A" are treated as absent.
func (c committee) Company() string {
	n := strings.TrimSpace(c.ConnectedOrg)
	switch strings.ToUpper(n) {
	case "", "NONE", "N/A", "NA", "NOT APPLICABLE", "NONE/NA":
		return strippedPACName(c.Name)
	}
	return n
}

// supportTypes are the transaction types that put money behind a candidate.
//
// 24A (independent expenditure opposing) and 24N (communication cost against) are
// deliberately excluded: money spent attacking a party's candidate is not money given
// to that party, and counting it as such would invert the fact the report shows.
var supportTypes = map[string]bool{
	"24K": true, // contribution to a committee
	"24C": true, // coordinated party expenditure
	"24E": true, // independent expenditure advocating election
	"24F": true, // communication cost for a candidate
	"24Z": true, // in-kind contribution
}

// Parse joins the three files and emits one row per (company, cycle, party).
//
// One row per aggregate is what the API serves and what the report shows; storing
// millions of individual contributions would buy nothing.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		for _, cycle := range s.Cycles {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			committees, candidates, contributions, ok := s.filesFor(batch, cycle)
			if !ok {
				if !yield(nil, fmt.Errorf("cycle %d: a bulk file is missing from the batch", cycle)) {
					return
				}
				continue
			}

			corp, byID, err := s.readCommittees(committees.Path)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			parties, err := s.readCandidates(candidates.Path)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			s.Log.Info("bulk masters read", "source", s.Name(), "cycle", cycle,
				"corporate_pacs", len(corp), "candidates", len(parties))

			totals, candTotals, skipped, err := s.readContributions(ctx, contributions.Path, corp, byID, parties)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			s.Log.Info("contributions aggregated", "source", s.Name(), "cycle", cycle,
				"aggregates", len(totals), "candidate_pairs", len(candTotals),
				"non_corporate_or_opposition_rows", skipped)

			keys := make([]aggKey, 0, len(totals))
			for k := range totals {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool {
				if keys[i].committee != keys[j].committee {
					return keys[i].committee < keys[j].committee
				}
				return keys[i].party < keys[j].party
			})

			for _, k := range keys {
				party := k.party
				c := corp[k.committee]
				if !yield(sources.PoliticalRecord{
					ID:        fmt.Sprintf("pac|%s|%d|%s", k.committee, cycle, k.party),
					Cycle:     cycle,
					Channel:   db.ChannelPAC,
					Party:     &party,
					AmountUSD: totals[k],
					Entity: sources.EntityRef{
						Scheme: db.SchemeFECCommittee, Value: k.committee,
						Name: c.Company(), Kind: db.KindCompany, Country: "US", CreateIfMissing: false,
					},
				}, nil) {
					return
				}
			}

			candKeys := make([]candAggKey, 0, len(candTotals))
			for k := range candTotals {
				candKeys = append(candKeys, k)
			}
			sort.Slice(candKeys, func(i, j int) bool {
				if candKeys[i].committee != candKeys[j].committee {
					return candKeys[i].committee < candKeys[j].committee
				}
				return candKeys[i].candID < candKeys[j].candID
			})
			for _, k := range candKeys {
				c := corp[k.committee]
				if !yield(sources.PACCandidateFlowRecord{
					ID:             fmt.Sprintf("paccand|%s|%d|%s", k.committee, cycle, k.candID),
					Cycle:          cycle,
					FECCandidateID: k.candID,
					AmountUSD:      candTotals[k],
					Entity: sources.EntityRef{
						Scheme: db.SchemeFECCommittee, Value: k.committee,
						Name: c.Company(), Kind: db.KindCompany, Country: "US", CreateIfMissing: false,
					},
				}, nil) {
					return
				}
			}
		}
	}
}

func (s *Source) filesFor(batch sources.RawBatch, cycle int) (cm, cn, pas sources.RawFile, ok bool) {
	suffix := fmt.Sprintf("|%d", cycle)
	cm, okCM := batch.File(tagCommittees + suffix)
	cn, okCN := batch.File(tagCandidates + suffix)
	pas, okPAS := batch.File(tagContributions + suffix)
	return cm, cn, pas, okCM && okCN && okPAS
}

// readCommittees indexes the committee master, returning the corporate PACs and
// every committee (the latter supplies a party for money sent to another committee).
func (s *Source) readCommittees(path string) (corp map[string]committee, all map[string]committee, err error) {
	corp, all = map[string]committee{}, map[string]committee{}
	err = eachBulkRow(path, "cm.txt", func(f []string) {
		// CMTE_ID|CMTE_NM|TRES_NM|ST1|ST2|CITY|ST|ZIP|DSGN|TP|PTY_AFFILIATION|FILING_FREQ|ORG_TP|CONNECTED_ORG_NM|CAND_ID
		c := committee{
			ID: at(f, 0), Name: at(f, 1), Party: at(f, 10),
			OrgType: at(f, 12), ConnectedOrg: at(f, 13),
		}
		if c.ID == "" {
			return
		}
		all[c.ID] = c
		// ORG_TP "C" is a corporation. That is what makes this a corporate PAC
		// rather than a union, trade association or ideological committee.
		if strings.EqualFold(c.OrgType, "C") {
			corp[c.ID] = c
		}
	})
	return corp, all, err
}

// readCandidates maps each candidate to their party affiliation.
func (s *Source) readCandidates(path string) (map[string]string, error) {
	out := map[string]string{}
	err := eachBulkRow(path, "cn.txt", func(f []string) {
		// CAND_ID|CAND_NAME|CAND_PTY_AFFILIATION|...
		if id := at(f, 0); id != "" {
			out[id] = normalizeParty(at(f, 2))
		}
	})
	return out, err
}

// aggKey is one (committee, party) bucket.
type aggKey struct {
	committee string
	party     string
}

type candAggKey struct {
	committee string
	candID    string
}

// readContributions streams the contribution file and totals support money per
// (corporate PAC, recipient party) and per (corporate PAC, recipient candidate).
func (s *Source) readContributions(ctx context.Context, path string, corp, all map[string]committee, parties map[string]string) (map[aggKey]float64, map[candAggKey]float64, int, error) {
	totals := map[aggKey]float64{}
	candTotals := map[candAggKey]float64{}
	skipped := 0

	err := eachBulkRow(path, "itpas2.txt", func(f []string) {
		// CMTE_ID|AMNDT_IND|RPT_TP|TRANSACTION_PGI|IMAGE_NUM|TRANSACTION_TP|ENTITY_TP|
		// NAME|CITY|STATE|ZIP|EMPLOYER|OCCUPATION|TRANSACTION_DT|TRANSACTION_AMT|
		// OTHER_ID|CAND_ID|TRAN_ID|FILE_NUM|MEMO_CD|MEMO_TEXT|SUB_ID
		cmte := at(f, 0)
		if _, isCorp := corp[cmte]; !isCorp {
			skipped++
			return
		}
		if !supportTypes[strings.ToUpper(at(f, 5))] {
			skipped++
			return
		}
		amount := sources.USD(at(f, 14))
		if amount == nil || *amount <= 0 {
			// Refunds and corrections net out elsewhere.
			return
		}

		candID := strings.ToUpper(strings.TrimSpace(at(f, 16)))
		if candID != "" {
			candTotals[candAggKey{committee: cmte, candID: candID}] += *amount
		}

		party := parties[candID]
		if party == "" {
			// Money to another committee rather than a candidate: take that
			// committee's own party affiliation.
			if other, ok := all[at(f, 15)]; ok {
				party = normalizeParty(other.Party)
			}
		}
		if party == "" {
			party = "UNK"
		}
		totals[aggKey{committee: cmte, party: party}] += *amount
	})
	if err != nil {
		return nil, nil, skipped, err
	}
	return totals, candTotals, skipped, ctx.Err()
}

// eachBulkRow streams a pipe-delimited FEC bulk file out of its zip.
//
// The files carry no header row and a handful of rows have stray pipes inside a free
// text field, so rows are split rather than CSV-parsed and short rows are skipped by
// the callers' index checks.
func eachBulkRow(zipPath, entry string, fn func(fields []string)) error {
	r, closer, err := sources.OpenLinesInZip(zipPath, entry)
	if err != nil {
		return err
	}
	defer closer.Close()
	for {
		line, err := r.ReadString('\n')
		if line != "" {
			fn(strings.Split(strings.TrimRight(line, "\r\n"), "|"))
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read %s/%s: %w", zipPath, entry, err)
		}
	}
}

func at(fields []string, i int) string {
	if i >= len(fields) {
		return ""
	}
	return strings.TrimSpace(fields[i])
}

// normalizeParty folds FEC's party strings onto the codes the report uses. Anything
// that is not one of the two major parties keeps its own code rather than being
// lumped into "other", so the API can report it factually.
func normalizeParty(p string) string {
	p = strings.ToUpper(strings.TrimSpace(p))
	switch p {
	case "", "UNK", "NON", "NNE", "NPA":
		return ""
	case "DEM", "DFL", "DMD":
		return "DEM"
	case "REP", "RMD":
		return "REP"
	default:
		return p
	}
}

// pacSuffixes are the boilerplate that turns a company name into a PAC name.
var pacSuffixes = []string{
	"political action committee", "federal political action committee",
	"employees political action committee", "employee political action committee",
	"voluntary political action committee",
	"separate segregated fund", "employees separate segregated fund", "employee separate segregated fund",
	"nonpartisan committee for good government", "committee for good government",
	"committee for responsible government", "pac for responsible government",
	"stakeholders voluntary pac", "employees pac", "employee pac",
	"pac", "fed pac", "federal pac", "good government fund",
	"civic action program", "political fund", "employees fund",
	"political action", "ssf",
}

// strippedPACName recovers a company name from a PAC's registered name. It is only a
// fallback: FEC's CONNECTED_ORG_NM is used whenever the filer supplied it.
func strippedPACName(name string) string {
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
