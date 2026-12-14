package fec

import (
	"context"
	"fmt"
	"iter"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/resolve"
	"github.com/ostenloo/corpoethics/internal/sources"
)

// CorpSource ingests direct corporate/organization treasury contributions to
// independent-expenditure-only committees (super PACs, CMTE_TP = 'O') from FEC
// bulk files (spec v6 §3.2).
type CorpSource struct {
	*sources.Base
	Log    *slog.Logger
	Cycles []int
}

// NewCorp builds the fec_corp adapter.
func NewCorp(base *sources.Base, log *slog.Logger) *CorpSource {
	cur := currentCycle(time.Now())
	s := &CorpSource{
		Base:   base,
		Log:    log,
		Cycles: []int{cur, cur - 2},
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

func (s *CorpSource) Name() string { return "fec_corp" }

func (s *CorpSource) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. Federal Election Commission, bulk contributions to super PACs (public domain)",
		URL:         "https://www.fec.gov/data/browse-data/?tab=bulk-data",
	}
}

func (s *CorpSource) Schedule() string { return "0 10 3 * *" }

// Fetch downloads cm<yy>.zip and indiv<yy>.zip (which holds Schedule A itemized
// receipts including ORG/CORP contributions to super PACs) for each cycle.
func (s *CorpSource) Fetch(ctx context.Context, _ time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	for _, cycle := range s.Cycles {
		yy := fmt.Sprintf("%02d", cycle%100)
		for _, f := range []struct{ name, tag string }{
			{"cm" + yy, tagCommittees},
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

type superPACMeta struct {
	ID    string
	Name  string
	Party string
}

type corpSuperPACKey struct {
	normOrg string
	cmteID  string
}

// Parse streams indiv<yy>.zip, keeping ORG/CORP contributions to super PACs
// (CMTE_TP == 'O' in cm<yy>.zip), aggregated by (contributor, cycle, recipient committee).
func (s *CorpSource) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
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
			cmFile, hasCM := files[tagCommittees]
			indivFile, hasIndiv := files[tagIndiv]
			if !hasCM || !hasIndiv {
				continue
			}

			superPACs := map[string]superPACMeta{}
			if err := eachBulkRow(cmFile.Path, "cm.txt", func(f []string) {
				// cm.txt: 0=CMTE_ID, 1=CMTE_NM, 9=CMTE_TP, 10=CMTE_PTY_AFFILIATION
				id := at(f, 0)
				tp := strings.ToUpper(at(f, 9))
				if id != "" && tp == "O" {
					superPACs[id] = superPACMeta{
						ID:    id,
						Name:  at(f, 1),
						Party: normalizeParty(at(f, 10)),
					}
				}
			}); err != nil {
				yield(nil, err)
				return
			}

			totals := map[corpSuperPACKey]float64{}
			sampleRaw := map[string]string{}

			if err := eachBulkRow(indivFile.Path, "itcont.txt", func(f []string) {
				cmteID := at(f, 0)
				if _, isSuperPAC := superPACs[cmteID]; !isSuperPAC {
					return
				}
				entityTP := strings.ToUpper(at(f, 6))
				if entityTP != "ORG" && entityTP != "CORP" {
					return
				}
				if strings.EqualFold(at(f, 18), "X") {
					return // memo item duplicate
				}
				orgName := strings.Join(strings.Fields(at(f, 7)), " ")
				if orgName == "" {
					return
				}
				amt := sources.USD(at(f, 14))
				if amt == nil || *amt <= 0 {
					return
				}
				norm := resolve.Normalize(orgName)
				if norm == "" {
					return
				}
				if sampleRaw[norm] == "" {
					sampleRaw[norm] = orgName
				}
				totals[corpSuperPACKey{normOrg: norm, cmteID: cmteID}] += *amt
			}); err != nil {
				yield(nil, err)
				return
			}

			keys := make([]corpSuperPACKey, 0, len(totals))
			for k := range totals {
				keys = append(keys, k)
			}
			sort.Slice(keys, func(i, j int) bool {
				if keys[i].normOrg != keys[j].normOrg {
					return keys[i].normOrg < keys[j].normOrg
				}
				return keys[i].cmteID < keys[j].cmteID
			})

			for _, k := range keys {
				cmteID := k.cmteID
				meta := superPACs[cmteID]
				var partyPtr *string
				if meta.Party != "" {
					p := meta.Party
					partyPtr = &p
				}
				rec := sources.PoliticalRecord{
					ID: fmt.Sprintf("fec_corp:%d:%s:%s", cycle, k.normOrg, cmteID),
					Entity: sources.EntityRef{
						Name:            sampleRaw[k.normOrg],
						Kind:            db.KindCompany,
						Country:         "US",
						AllowFuzzy:      false,
						CreateIfMissing: false,
					},
					Cycle:                cycle,
					Channel:              db.ChannelCorpSuperPAC,
					Party:                partyPtr,
					RecipientCommitteeID: &cmteID,
					AmountUSD:            totals[k],
				}
				if !yield(rec, nil) {
					return
				}
			}
		}
	}
}
