// Package rollcall ingests congressional roll-call votes (Voteview public-domain
// CSVs) and the congress-legislators bioguide_id <-> FEC candidate ID crosswalk,
// then computes dollar-weighted company political positions on the two v3 axes
// (Economy and Personal choices) with a 200-iteration bootstrap SD threshold.
package rollcall

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ostenloo/corpoethics/internal/sources"
)

// Public-domain bulk data endpoints:
//   - Voteview (UCLA, CC0 / public domain): https://voteview.com/static/data/out/
//   - unitedstates/congress-legislators (CC0 / public domain):
//     https://unitedstates.github.io/congress-legislators/
const (
	voteviewBase   = "https://voteview.com/static/data/out"
	legislatorBase = "https://unitedstates.github.io/congress-legislators"

	tagRollCalls  = "rollcalls"
	tagVotes      = "votes"
	tagMembers    = "members"
	tagCrosswalk  = "crosswalk"
)

// Source is the rollcall ingester.
type Source struct {
	*sources.Base
	Log        *slog.Logger
	Congresses []int
}

// New builds the rollcall adapter. Defaults to the 116th-119th Congresses so all
// seed statements and current/previous FEC cycles are covered.
func New(base *sources.Base, log *slog.Logger) *Source {
	s := &Source{
		Base:       base,
		Log:        log,
		Congresses: []int{116, 117, 118, 119},
	}
	if v := os.Getenv("ROLLCALL_CONGRESSES"); v != "" {
		s.Congresses = nil
		for _, part := range strings.Split(v, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && n > 0 {
				s.Congresses = append(s.Congresses, n)
			}
		}
	}
	base.Store.Limit("voteview.com", 2, 2)
	base.Store.Limit("unitedstates.github.io", 2, 2)
	return s
}

func (s *Source) Name() string { return "rollcall" }

func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "Voteview congressional roll-call votes and congress-legislators FEC crosswalk (public domain / CC0)",
		URL:         "https://voteview.com/data",
	}
}

func (s *Source) Schedule() string { return "0 5 * * 1" }

// Fetch downloads Voteview rollcalls, member votes, and members CSVs for each
// configured Congress, plus the congress-legislators FEC crosswalk YAMLs.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}

	for _, c := range s.Congresses {
		for _, spec := range []struct {
			path string
			tag  string
		}{
			{fmt.Sprintf("%s/rollcalls/HS%d_rollcalls.csv", voteviewBase, c), fmt.Sprintf("%s|%d", tagRollCalls, c)},
			{fmt.Sprintf("%s/votes/HS%d_votes.csv", voteviewBase, c), fmt.Sprintf("%s|%d", tagVotes, c)},
			{fmt.Sprintf("%s/members/HS%d_members.csv", voteviewBase, c), fmt.Sprintf("%s|%d", tagMembers, c)},
		} {
			f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, spec.path,
				sources.FetchOptions{Tag: spec.tag, Ext: ".csv"})
			if err != nil {
				// Current/newest Congress may not have files published yet; log and continue if earlier ones exist.
				if c >= 119 {
					s.Log.Warn("skipping unpublished congress file", "congress", c, "url", spec.path, "err", err)
					continue
				}
				return batch, fmt.Errorf("congress %d (%s): %w", c, spec.tag, err)
			}
			batch.Files = append(batch.Files, f)
		}
	}

	for _, name := range []string{"legislators-current.yaml", "legislators-historical.yaml"} {
		url := fmt.Sprintf("%s/%s", legislatorBase, name)
		f, err := s.Store.Fetch(ctx, s.Name(), s.RunID, url,
			sources.FetchOptions{Tag: tagCrosswalk + "|" + name, Ext: ".yaml"})
		if err != nil {
			return batch, fmt.Errorf("crosswalk %s: %w", name, err)
		}
		batch.Files = append(batch.Files, f)
	}
	return batch, nil
}

// Parse yields LegislatorFECRecord, RollCallRecord, and MemberVoteRecord rows.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		// 1. Parse congress-legislators YAML for bioguide_id <-> fec_candidate_id.
		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, tagCrosswalk+"|") {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			pairs, err := parseLegislatorsYAML(f.Path)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			for _, p := range pairs {
				if !yield(sources.LegislatorFECRecord{
					ID:             fmt.Sprintf("legfec|%s|%s", p.bioguide, p.fecID),
					BioguideID:     p.bioguide,
					FECCandidateID: p.fecID,
				}, nil) {
					return
				}
			}
		}

		// 2. Build (congress, icpsr) -> bioguide_id map from Voteview members CSVs.
		icpsrMap := map[string]string{}
		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, tagMembers+"|") {
				continue
			}
			if err := loadMembersCSV(f.Path, icpsrMap); err != nil {
				if !yield(nil, err) {
					return
				}
			}
		}

		// 3. Emit roll calls.
		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, tagRollCalls+"|") {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			recs, err := parseRollCallsCSV(f.Path)
			if err != nil {
				if !yield(nil, err) {
					return
				}
				continue
			}
			for _, rec := range recs {
				if !yield(rec, nil) {
					return
				}
			}
		}

		// 4. Emit member votes joined via icpsr -> bioguide_id.
		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, tagVotes+"|") {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			if err := streamVotesCSV(f.Path, icpsrMap, func(rec sources.MemberVoteRecord) bool {
				return yield(rec, nil)
			}); err != nil {
				if !yield(nil, err) {
					return
				}
			}
		}
	}
}

type legFEC struct {
	bioguide string
	fecID    string
}

func parseLegislatorsYAML(path string) ([]legFEC, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var entries []struct {
		ID struct {
			Bioguide string   `yaml:"bioguide"`
			FEC      []string `yaml:"fec"`
		} `yaml:"id"`
	}
	if err := yaml.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var out []legFEC
	for _, e := range entries {
		bg := strings.TrimSpace(e.ID.Bioguide)
		if bg == "" {
			continue
		}
		for _, fec := range e.ID.FEC {
			fid := strings.ToUpper(strings.TrimSpace(fec))
			if fid != "" {
				out = append(out, legFEC{bioguide: bg, fecID: fid})
			}
		}
	}
	return out, nil
}

func loadMembersCSV(path string, out map[string]string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	hdr, err := r.Read()
	if err != nil {
		return err
	}
	idx := headerIndex(hdr)
	cIdx, okC := idx["congress"]
	iIdx, okI := idx["icpsr"]
	bIdx, okB := idx["bioguide_id"]
	if !okC || !okI || !okB {
		return fmt.Errorf("%s: missing congress/icpsr/bioguide_id columns", path)
	}
	for {
		row, err := r.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if cIdx >= len(row) || iIdx >= len(row) || bIdx >= len(row) {
			continue
		}
		bg := strings.TrimSpace(row[bIdx])
		ic := strings.TrimSpace(row[iIdx])
		cg := strings.TrimSpace(row[cIdx])
		if bg != "" && ic != "" && cg != "" {
			out[cg+"|"+ic] = bg
		}
	}
}

func parseRollCallsCSV(path string) ([]sources.RollCallRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	hdr, err := r.Read()
	if err != nil {
		return nil, err
	}
	idx := headerIndex(hdr)
	var out []sources.RollCallRecord
	for {
		row, err := r.Read()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		cong, err := strconv.Atoi(col(row, idx, "congress"))
		if err != nil || cong <= 0 {
			continue
		}
		roll, err := strconv.Atoi(col(row, idx, "rollnumber"))
		if err != nil || roll <= 0 {
			continue
		}
		chamber := normalizeChamber(col(row, idx, "chamber"))
		if chamber == "" {
			continue
		}
		q := firstNonEmpty(
			col(row, idx, "vote_desc"),
			col(row, idx, "vote_question"),
			col(row, idx, "dtl_desc"),
			col(row, idx, "bill_number"),
		)
		if q == "" {
			q = fmt.Sprintf("%d %s roll %d", cong, chamber, roll)
		}
		var dt *time.Time
		if d := col(row, idx, "date"); d != "" {
			if parsed, err := time.Parse("2006-01-02", d); err == nil {
				dt = &parsed
			}
		}
		out = append(out, sources.RollCallRecord{
			ID:       fmt.Sprintf("rc|%d|%s|%d", cong, chamber, roll),
			Congress: cong,
			Chamber:  chamber,
			Roll:     roll,
			Date:     dt,
			Question: q,
		})
	}
}

func streamVotesCSV(path string, icpsrMap map[string]string, emit func(sources.MemberVoteRecord) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	hdr, err := r.Read()
	if err != nil {
		return err
	}
	idx := headerIndex(hdr)
	for {
		row, err := r.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		cgStr := col(row, idx, "congress")
		icStr := col(row, idx, "icpsr")
		bg := icpsrMap[cgStr+"|"+icStr]
		if bg == "" {
			continue
		}
		cong, err := strconv.Atoi(cgStr)
		if err != nil || cong <= 0 {
			continue
		}
		roll, err := strconv.Atoi(col(row, idx, "rollnumber"))
		if err != nil || roll <= 0 {
			continue
		}
		chamber := normalizeChamber(col(row, idx, "chamber"))
		if chamber == "" {
			continue
		}
		vote := castCodeToVote(col(row, idx, "cast_code"))
		if vote == "" {
			continue
		}
		if !emit(sources.MemberVoteRecord{
			ID:         fmt.Sprintf("mv|%d|%s|%d|%s", cong, chamber, roll, bg),
			Congress:   cong,
			Chamber:    chamber,
			Roll:       roll,
			BioguideID: bg,
			Vote:       vote,
		}) {
			return nil
		}
	}
}

// castCodeToVote maps Voteview cast_code (1-3 Yea, 4-6 Nay, 7-9 Present/Not voting)
// to our normalized vote enum.
func castCodeToVote(code string) string {
	switch strings.TrimSpace(code) {
	case "1", "2", "3":
		return "yea"
	case "4", "5", "6":
		return "nay"
	case "7", "8":
		return "present"
	case "9":
		return "not_voting"
	default:
		return ""
	}
}

func normalizeChamber(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "house":
		return "house"
	case "senate":
		return "senate"
	default:
		return ""
	}
}

func headerIndex(hdr []string) map[string]int {
	m := make(map[string]int, len(hdr))
	for i, h := range hdr {
		m[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))] = i
	}
	return m
}

func col(row []string, idx map[string]int, name string) string {
	i, ok := idx[name]
	if !ok || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
