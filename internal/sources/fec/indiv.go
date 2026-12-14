package fec

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const (
	tagCCL   = "ccl"   // ccl<yy>.zip -> ccl.txt
	tagIndiv = "indiv" // indiv<yy>.zip -> itcont.txt

	// DefaultMinContributors is the minimum number of distinct contributors in a
	// cycle required before an employer is resolved (spec v6 §3.1).
	DefaultMinContributors = 25

	// MaxUnmatchedReview is the top N unmatched employers by dollars queued per run.
	MaxUnmatchedReview = 500
)

// employerStoplist holds non-employer values loaded from seed/fec_employer_stoplist.yaml.
type employerStoplist struct {
	Exact    []string `yaml:"exact"`
	Contains []string `yaml:"contains"`
}

func loadEmployerStoplist() (map[string]bool, []string) {
	defaultExact := []string{
		"SELF-EMPLOYED", "SELF EMPLOYED", "SELF", "RETIRED", "NOT EMPLOYED",
		"NOT-EMPLOYED", "UNEMPLOYED", "NONE", "N/A", "NA", "HOMEMAKER", "STUDENT",
		"DISABLED", "INFORMATION REQUESTED", "INFO REQUESTED", "REQUESTED",
		"REFUSED", "UNKNOWN", "NOT APPLICABLE", "NO EMPLOYER",
	}
	defaultContains := []string{
		"PER BEST EFFORTS", "INFORMATION REQUESTED", "INFO REQUESTED",
	}

	var cfg employerStoplist
	candidates := []string{
		"seed/fec_employer_stoplist.yaml",
		filepath.Join("..", "..", "..", "seed", "fec_employer_stoplist.yaml"),
	}
	loaded := false
	for _, p := range candidates {
		if raw, err := os.ReadFile(p); err == nil {
			if err := yaml.Unmarshal(raw, &cfg); err == nil && (len(cfg.Exact) > 0 || len(cfg.Contains) > 0) {
				loaded = true
				break
			}
		}
	}
	if !loaded {
		cfg.Exact = defaultExact
		cfg.Contains = defaultContains
	}
	exact := make(map[string]bool, len(cfg.Exact))
	for _, s := range cfg.Exact {
		exact[strings.ToUpper(strings.Join(strings.Fields(s), " "))] = true
	}
	contains := make([]string, 0, len(cfg.Contains))
	for _, s := range cfg.Contains {
		contains = append(contains, strings.ToUpper(strings.TrimSpace(s)))
	}
	return exact, contains
}

func isStoppedEmployer(raw string, exact map[string]bool, contains []string) bool {
	s := strings.ToUpper(strings.Join(strings.Fields(raw), " "))
	if s == "" {
		return true
	}
	if exact[s] {
		return true
	}
	for _, sub := range contains {
		if sub != "" && strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

// IndivSource ingests FEC bulk individual contributions aggregated by employer
// (spec v6 §3.1). No individual's name or name hash is ever stored in the DB.
type IndivSource struct {
	*sources.Base
	Log             *slog.Logger
	Cycles          []int
	MinContributors int

	mu        sync.Mutex
	unmatched map[string]unmatchedEmployer
}

type unmatchedEmployer struct {
	Norm         string
	SampleRaw    string
	Cycle        int
	TotalUSD     float64
	Contributors int
}

// NewIndiv builds the fec_indiv adapter.
func NewIndiv(base *sources.Base, log *slog.Logger) *IndivSource {
	cur := currentCycle(time.Now())
	s := &IndivSource{
		Base:            base,
		Log:             log,
		Cycles:          []int{cur, cur - 2},
		MinContributors: DefaultMinContributors,
		unmatched:       map[string]unmatchedEmployer{},
	}
	if v := os.Getenv("FEC_CYCLES"); v != "" {
		s.Cycles = nil
		for _, part := range strings.Split(v, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil {
				s.Cycles = append(s.Cycles, n)
			}
		}
	}
	if base != nil && base.Store != nil {
		base.Store.Limit("www.fec.gov", 2, 2)
	}
	return s
}

func (s *IndivSource) Name() string { return "fec_indiv" }

func (s *IndivSource) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Federal Election Commission, bulk individual contributions (public domain)",
		URL:         "https://www.fec.gov/data/browse-data/?tab=bulk-data",
	}
}

func (s *IndivSource) Schedule() string { return "0 9 3 * *" }

// Fetch downloads cm, cn, ccl, and indiv bulk zip files for each configured cycle.
func (s *IndivSource) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	for _, cycle := range s.Cycles {
		yy := fmt.Sprintf("%02d", cycle%100)
		for _, f := range []struct{ name, tag string }{
			{"cm" + yy, tagCommittees},
			{"cn" + yy, tagCandidates},
			{"ccl" + yy, tagCCL},
			{"indiv" + yy, tagIndiv},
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

type empPartyKey struct {
	norm  string
	party string
}

type empCandKey struct {
	norm   string
	candID string
}

type empCandAgg struct {
	amount       float64
	contributors map[uint64]struct{}
}

// Parse streams indiv<yy>.zip row by row, aggregating in memory by employer and
// discarding all contributor name hashes before emitting aggregate records.
func (s *IndivSource) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		exactStop, containsStop := loadEmployerStoplist()
		minContrib := s.MinContributors
		if minContrib <= 0 {
			minContrib = DefaultMinContributors
		}

		byCycle := map[int]map[string]sources.RawFile{}
		for _, f := range batch.Files {
			tag, cycle, ok := splitCycleTag(f.Tag)
			if !ok {
				continue
			}
			if byCycle[cycle] == nil {
				byCycle[cycle] = map[string]sources.RawFile{}
			}
			byCycle[cycle][tag] = f
		}

		cycles := make([]int, 0, len(byCycle))
		for c := range byCycle {
			cycles = append(cycles, c)
		}
		sort.Ints(cycles)

		for _, cycle := range cycles {
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			files := byCycle[cycle]
			indivFile, ok := files[tagIndiv]
			if !ok {
				continue
			}

			// 1. Committee party map from cm<yy>.zip.
			cmteParty := map[string]string{}
			if cmFile, ok := files[tagCommittees]; ok {
				if err := eachBulkRow(cmFile.Path, "cm.txt", func(f []string) {
					id := at(f, 0)
					if id != "" {
						cmteParty[id] = normalizeParty(at(f, 10))
					}
				}); err != nil {
					yield(nil, err)
					return
				}
			}

			// 2. Candidate party map from cn<yy>.zip.
			candParty := map[string]string{}
			if cnFile, ok := files[tagCandidates]; ok {
				if err := eachBulkRow(cnFile.Path, "cn.txt", func(f []string) {
					id := strings.ToUpper(at(f, 0))
					if id != "" {
						candParty[id] = normalizeParty(at(f, 2))
					}
				}); err != nil {
					yield(nil, err)
					return
				}
			}

			// 3. Principal campaign committee -> candidate linkage from ccl<yy>.zip.
			pccToCand := map[string]string{}
			if cclFile, ok := files[tagCCL]; ok {
				if err := eachBulkRow(cclFile.Path, "ccl.txt", func(f []string) {
					candID := strings.ToUpper(at(f, 0))
					cmteID := at(f, 3)
					dsgn := strings.ToUpper(at(f, 5))
					if candID == "" || cmteID == "" {
						return
					}
					// Prefer principal campaign committee ('P'); fall back to authorized ('A').
					if dsgn == "P" {
						pccToCand[cmteID] = candID
					} else if dsgn == "A" && pccToCand[cmteID] == "" {
						pccToCand[cmteID] = candID
					}
				}); err != nil {
					yield(nil, err)
					return
				}
			}

			// 4. Stream indiv<yy>.zip.
			empContrib := map[string]map[uint64]struct{}{}
			empSampleRaw := map[string]string{}
			partyTotals := map[empPartyKey]float64{}
			candTotals := map[empCandKey]*empCandAgg{}

			err := eachBulkRow(indivFile.Path, "itcont.txt", func(f []string) {
				if !strings.EqualFold(at(f, 6), "IND") {
					return
				}
				if strings.EqualFold(at(f, 18), "X") {
					return // memo item duplicate
				}
				rawEmp := at(f, 11)
				if isStoppedEmployer(rawEmp, exactStop, containsStop) {
					return
				}
				amt := sources.USD(at(f, 14))
				if amt == nil || *amt <= 0 {
					return
				}
				normEmp := resolve.Normalize(rawEmp)
				if normEmp == "" {
					return
				}

				// Hash NAME + ZIP_CODE in memory only; never persisted anywhere.
				personHash := hashPerson(at(f, 7), at(f, 10))

				if empContrib[normEmp] == nil {
					empContrib[normEmp] = map[uint64]struct{}{}
					empSampleRaw[normEmp] = strings.Join(strings.Fields(rawEmp), " ")
				}
				empContrib[normEmp][personHash] = struct{}{}

				cmteID := at(f, 0)
				candID := pccToCand[cmteID]
				if candID != "" {
					ck := empCandKey{norm: normEmp, candID: candID}
					agg := candTotals[ck]
					if agg == nil {
						agg = &empCandAgg{contributors: map[uint64]struct{}{}}
						candTotals[ck] = agg
					}
					agg.amount += *amt
					agg.contributors[personHash] = struct{}{}
				}

				party := ""
				if candID != "" {
					party = candParty[candID]
				}
				if party == "" {
					party = cmteParty[cmteID]
				}
				if party == "" {
					party = "UNK"
				}
				partyTotals[empPartyKey{norm: normEmp, party: party}] += *amt
			})
			if err != nil {
				yield(nil, err)
				return
			}

			// 5. Filter to employers meeting the distinct-contributor threshold and emit
			// deterministically ordered aggregates. All contributor hashes are discarded
			// when this loop finishes.
			qualifying := make([]string, 0, len(empContrib))
			for normEmp, hashes := range empContrib {
				if len(hashes) >= minContrib {
					qualifying = append(qualifying, normEmp)
				}
			}
			sort.Strings(qualifying)
			qualSet := make(map[string]bool, len(qualifying))
			for _, q := range qualifying {
				qualSet[q] = true
			}

			// Emit party totals (PoliticalRecord with channel employee_contrib).
			partyKeys := make([]empPartyKey, 0, len(partyTotals))
			for k := range partyTotals {
				if qualSet[k.norm] {
					partyKeys = append(partyKeys, k)
				}
			}
			sort.Slice(partyKeys, func(i, j int) bool {
				if partyKeys[i].norm != partyKeys[j].norm {
					return partyKeys[i].norm < partyKeys[j].norm
				}
				return partyKeys[i].party < partyKeys[j].party
			})
			for _, k := range partyKeys {
				p := k.party
				rec := sources.PoliticalRecord{
					ID: fmt.Sprintf("fec_indiv:%d:%s:%s", cycle, k.norm, k.party),
					Entity: sources.EntityRef{
						Name:            empSampleRaw[k.norm],
						Kind:            db.KindCompany,
						Country:         "US",
						AllowFuzzy:      false,
						CreateIfMissing: false,
					},
					Cycle:     cycle,
					Channel:   db.ChannelEmployee,
					Party:     &p,
					AmountUSD: partyTotals[k],
				}
				if !yield(rec, nil) {
					return
				}
			}

			// Emit candidate-level flows (EmployeeCandidateFlowRecord).
			candKeys := make([]empCandKey, 0, len(candTotals))
			for k := range candTotals {
				if qualSet[k.norm] {
					candKeys = append(candKeys, k)
				}
			}
			sort.Slice(candKeys, func(i, j int) bool {
				if candKeys[i].norm != candKeys[j].norm {
					return candKeys[i].norm < candKeys[j].norm
				}
				return candKeys[i].candID < candKeys[j].candID
			})
			for _, k := range candKeys {
				agg := candTotals[k]
				rec := sources.EmployeeCandidateFlowRecord{
					ID: fmt.Sprintf("fec_indiv_cand:%d:%s:%s", cycle, k.norm, k.candID),
					Entity: sources.EntityRef{
						Name:            empSampleRaw[k.norm],
						Kind:            db.KindCompany,
						Country:         "US",
						AllowFuzzy:      false,
						CreateIfMissing: false,
					},
					Cycle:          cycle,
					FECCandidateID: k.candID,
					AmountUSD:      agg.amount,
					Contributors:   len(agg.contributors),
				}
				if !yield(rec, nil) {
					return
				}
			}
		}
	}
}

// Load delegates to Base.Load and tracks unmatched employers by dollars so
// PostRun can enqueue the top 500 to ReviewRecord once per run (spec v6 §3.1).
func (s *IndivSource) Load(ctx context.Context, tx pgx.Tx, rec sources.Record) error {
	err := s.Base.Load(ctx, tx, rec)
	if err != nil && errors.Is(err, sources.ErrUnknownEntity) {
		if pr, ok := rec.(sources.PoliticalRecord); ok {
			norm := resolve.Normalize(pr.Entity.Name)
			s.mu.Lock()
			u := s.unmatched[norm]
			u.Norm = norm
			u.SampleRaw = pr.Entity.Name
			u.Cycle = pr.Cycle
			u.TotalUSD += pr.AmountUSD
			s.unmatched[norm] = u
			s.mu.Unlock()
		}
	}
	return err
}

// PostRun writes the top 500 unmatched employers by dollars to review_queue once per run.
func (s *IndivSource) PostRun(ctx context.Context) error {
	if s.Loader == nil || s.Loader.DB == nil {
		return nil
	}
	s.mu.Lock()
	list := make([]unmatchedEmployer, 0, len(s.unmatched))
	for _, u := range s.unmatched {
		list = append(list, u)
	}
	s.unmatched = map[string]unmatchedEmployer{}
	s.mu.Unlock()

	if len(list) == 0 {
		return nil
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].TotalUSD != list[j].TotalUSD {
			return list[i].TotalUSD > list[j].TotalUSD
		}
		return list[i].Norm < list[j].Norm
	})
	if len(list) > MaxUnmatchedReview {
		list = list[:MaxUnmatchedReview]
	}
	queued := 0
	for _, u := range list {
		_, created, err := s.Loader.DB.EnqueueReview(ctx, "fec_indiv_employer", map[string]any{
			"norm":       u.Norm,
			"employer":   u.SampleRaw,
			"cycle":      u.Cycle,
			"amount_usd": u.TotalUSD,
		}, nil)
		if err != nil {
			return err
		}
		if created {
			queued++
		}
	}
	if s.Log != nil {
		s.Log.Info("queued top unmatched fec_indiv employers", "considered", len(list), "queued", queued)
	}
	return nil
}

func hashPerson(name, zip string) uint64 {
	h := fnv.New64a()
	n := strings.ToUpper(strings.Join(strings.Fields(name), " "))
	z := strings.TrimSpace(zip)
	if len(z) > 5 {
		z = z[:5]
	}
	_, _ = h.Write([]byte(n))
	_, _ = h.Write([]byte{'|'})
	_, _ = h.Write([]byte(z))
	return h.Sum64()
}

func splitCycleTag(tag string) (string, int, bool) {
	parts := strings.SplitN(tag, "|", 2)
	if len(parts) != 2 {
		return "", 0, false
	}
	c, err := strconv.Atoi(parts[1])
	if err != nil {
		return "", 0, false
	}
	return parts[0], c, true
}
