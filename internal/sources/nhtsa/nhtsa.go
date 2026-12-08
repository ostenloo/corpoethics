// Package nhtsa ingests U.S. National Highway Traffic Safety Administration vehicle
// safety recalls via the keyless NHTSA Recalls REST API (spec v2 §B.1).
//
// Because NHTSA retired its bulk flat file (FLAT_RCL.zip -> 404), this adapter walks
// make/model/year only for consumer makes whose manufacturers are in the ownership
// graph, and deduplicates by NHTSACampaignNumber so multi-model recalls are stored once.
package nhtsa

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
	"github.com/ostenloo/corpoethics/internal/score"
	"github.com/ostenloo/corpoethics/internal/sources"
)

const (
	modelsURL  = "https://api.nhtsa.gov/products/vehicle/models"
	recallsURL = "https://api.nhtsa.gov/recalls/recallsByVehicle"
)

// DefaultMakes are the major consumer vehicle makes whose manufacturers sit in our
// corporate ownership graph (spec v2 §B.1). Overridable via NHTSA_MAKES.
var DefaultMakes = []string{
	"ACURA", "ALFA ROMEO", "AUDI", "BMW", "BUICK", "CADILLAC", "CHEVROLET",
	"CHRYSLER", "DODGE", "FIAT", "FORD", "GENESIS", "GMC", "HONDA", "HYUNDAI",
	"INFINITI", "JAGUAR", "JEEP", "KIA", "LAND ROVER", "LEXUS", "LINCOLN",
	"LUCID", "MAZDA", "MERCEDES-BENZ", "MINI", "MITSUBISHI", "NISSAN",
	"POLESTAR", "PORSCHE", "RAM", "RIVIAN", "SUBARU", "TESLA", "TOYOTA",
	"VOLKSWAGEN", "VOLVO",
}

// Source is the NHTSA recalls ingester.
type Source struct {
	*sources.Base
	Log *slog.Logger
}

// New builds the adapter with a polite 4 req/s rate limit on api.nhtsa.gov.
func New(base *sources.Base, log *slog.Logger) *Source {
	base.Store.Limit("api.nhtsa.gov", 4, 4)
	return &Source{Base: base, Log: log}
}

// Name implements sources.Source.
func (s *Source) Name() string { return "nhtsa" }

// License implements sources.Source.
func (s *Source) License() sources.License {
	return sources.License{
		SPDXID:      "public-domain",
		Attribution: "U.S. National Highway Traffic Safety Administration recalls (public domain)",
		URL:         "https://www.nhtsa.gov/recalls",
	}
}

// Schedule implements sources.Source: weekly.
func (s *Source) Schedule() string { return "0 7 * * 4" }

func configuredMakes() []string {
	if raw := strings.TrimSpace(os.Getenv("NHTSA_MAKES")); raw != "" {
		var out []string
		for _, p := range strings.Split(raw, ",") {
			if m := strings.ToUpper(strings.TrimSpace(p)); m != "" {
				out = append(out, m)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return DefaultMakes
}

func configuredYears(now time.Time, since time.Time) []int {
	if raw := strings.TrimSpace(os.Getenv("NHTSA_YEARS")); raw != "" {
		var out []int
		for _, p := range strings.Split(raw, ",") {
			if y, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && y >= 1990 && y <= now.Year()+2 {
				out = append(out, y)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	// Default: recent 3 model years + current + next model year on first run,
	// or trailing 2 model years + next on incremental runs.
	span := 3
	if !since.IsZero() {
		span = 1
	}
	var years []int
	for y := now.Year() - span; y <= now.Year()+1; y++ {
		years = append(years, y)
	}
	return years
}

type modelsResp struct {
	Results []struct {
		Model string `json:"model"`
	} `json:"results"`
}

type recallsResp struct {
	Results []recallItem `json:"results"`
}

type recallItem struct {
	Manufacturer        string `json:"Manufacturer"`
	NHTSACampaignNumber string `json:"NHTSACampaignNumber"`
	ReportReceivedDate  string `json:"ReportReceivedDate"`
	Component           string `json:"Component"`
	Summary             string `json:"Summary"`
	Consequence         string `json:"Consequence"`
	Remedy              string `json:"Remedy"`
	Model               string `json:"Model"`
	Make                string `json:"Make"`
	ModelYear           string `json:"ModelYear"`
	ParkIt              bool   `json:"parkIt"`
	ParkOutside         bool   `json:"parkOutSide"`
}

// Fetch queries NHTSA's models-with-recalls endpoint per (make, year) and fetches
// recall details per model, saving one merged JSON file per make to RawStore.
func (s *Source) Fetch(ctx context.Context, since time.Time) (sources.RawBatch, error) {
	batch := sources.RawBatch{RunID: s.RunID}
	makes := configuredMakes()
	years := configuredYears(time.Now().UTC(), since)

	for _, mk := range makes {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		seenCampaign := map[string]recallItem{}
		for _, yr := range years {
			mURL := fmt.Sprintf("%s?modelYear=%d&issueType=r&make=%s",
				modelsURL, yr, url.QueryEscape(mk))
			body, err := s.Store.GetJSON(ctx, mURL)
			if err != nil {
				s.Log.Warn("nhtsa models fetch failed", "make", mk, "year", yr, "err", err)
				continue
			}
			var mr modelsResp
			if err := json.Unmarshal(body, &mr); err != nil {
				continue
			}
			seenModel := map[string]bool{}
			for _, row := range mr.Results {
				model := strings.TrimSpace(row.Model)
				if model == "" || seenModel[model] {
					continue
				}
				seenModel[model] = true

				rURL := fmt.Sprintf("%s?make=%s&model=%s&modelYear=%d",
					recallsURL, url.QueryEscape(mk), url.QueryEscape(model), yr)
				rBody, err := s.Store.GetJSON(ctx, rURL)
				if err != nil {
					continue
				}
				var rr recallsResp
				if err := json.Unmarshal(rBody, &rr); err != nil {
					continue
				}
				for _, it := range rr.Results {
					camp := strings.TrimSpace(it.NHTSACampaignNumber)
					if camp == "" {
						continue
					}
					if _, exists := seenCampaign[camp]; !exists {
						seenCampaign[camp] = it
					}
				}
			}
		}
		if len(seenCampaign) == 0 {
			continue
		}
		items := make([]recallItem, 0, len(seenCampaign))
		for _, it := range seenCampaign {
			items = append(items, it)
		}
		sort.Slice(items, func(i, j int) bool {
			return items[i].NHTSACampaignNumber < items[j].NHTSACampaignNumber
		})
		merged, err := json.Marshal(recallsResp{Results: items})
		if err != nil {
			return batch, err
		}
		f, err := s.Store.Save(ctx, s.Name(), s.RunID,
			fmt.Sprintf("%s?make=%s", recallsURL, url.QueryEscape(mk)), merged,
			sources.FetchOptions{Tag: "nhtsa:" + strings.ToLower(mk), Ext: ".json"})
		if err != nil {
			return batch, err
		}
		batch.Files = append(batch.Files, f)
		s.Log.Info("fetched nhtsa recalls", "source", s.Name(), "make", mk, "campaigns", len(items))
	}
	return batch, nil
}

// Parse emits one deduplicated IncidentRecord per NHTSA recall campaign.
func (s *Source) Parse(ctx context.Context, batch sources.RawBatch) iter.Seq2[sources.Record, error] {
	return func(yield func(sources.Record, error) bool) {
		emitted := map[string]bool{}
		for _, f := range batch.Files {
			if !strings.HasPrefix(f.Tag, "nhtsa:") {
				continue
			}
			if err := ctx.Err(); err != nil {
				yield(nil, err)
				return
			}
			raw, err := os.ReadFile(f.Path)
			if err != nil {
				yield(nil, err)
				return
			}
			var page recallsResp
			if err := json.Unmarshal(raw, &page); err != nil {
				yield(nil, fmt.Errorf("decode %s: %w", f.Path, err))
				return
			}
			for _, it := range page.Results {
				camp := strings.TrimSpace(it.NHTSACampaignNumber)
				if camp == "" || emitted[camp] {
					continue
				}
				rec, ok := toIncident(it, f.ID)
				if !ok {
					continue
				}
				emitted[camp] = true
				if !yield(rec, nil) {
					return
				}
			}
		}
	}
}

func toIncident(it recallItem, rawFileID int64) (sources.IncidentRecord, bool) {
	camp := strings.TrimSpace(it.NHTSACampaignNumber)
	mfr := strings.TrimSpace(sources.CleanUTF8(it.Manufacturer))
	if camp == "" || mfr == "" {
		return sources.IncidentRecord{}, false
	}
	announced, err := parseNHTSADate(it.ReportReceivedDate)
	if err != nil {
		return sources.IncidentRecord{}, false
	}
	comp := strings.TrimSpace(sources.CleanUTF8(it.Component))
	title := fmt.Sprintf("NHTSA safety recall %s: %s", camp, comp)
	if comp == "" {
		title = fmt.Sprintf("NHTSA safety recall %s (%s)", camp, mfr)
	}
	summary := strings.TrimSpace(sources.CleanUTF8(it.Summary))
	if cons := strings.TrimSpace(sources.CleanUTF8(it.Consequence)); cons != "" {
		summary = summary + " " + cons
	}
	if summary == "" {
		summary = fmt.Sprintf("%s issued NHTSA safety recall campaign %s.", mfr, camp)
	}

	pub := "U.S. National Highway Traffic Safety Administration (NHTSA)"
	quoteParts := []string{
		"campaign=" + camp,
		"manufacturer=" + mfr,
		"report_received=" + it.ReportReceivedDate,
	}
	if comp != "" {
		quoteParts = append(quoteParts, "component="+comp)
	}
	if it.Summary != "" {
		quoteParts = append(quoteParts, "summary="+strings.Join(strings.Fields(sources.CleanUTF8(it.Summary)), " "))
	}

	return sources.IncidentRecord{
		ID:          "nhtsa:" + camp,
		Title:       sources.Truncate(title, 200),
		Summary:     sources.Truncate(summary, 500),
		Status:      db.StatusSettled, // corrective safety recall, consistent with openFDA & CPSC
		Facts:       score.Facts{},    // risk/remedy notice, not verified realised deaths/injuries
		Issues:      []string{"consumer.product_safety"},
		AnnouncedOn: announced,
		Agency:      "NHTSA",
		Country:     "US",
		Confidence:  1.0,
		DedupeKey:   "nhtsa:" + camp,
		RawFileID:   &rawFileID,
		Parties: []sources.PartyRecord{{
			RawName: mfr,
			Role:    db.RoleRespondent,
			Country: "US",
		}},
		Evidence: []db.Evidence{{
			URL:       "https://www.nhtsa.gov/recalls?nhtsaId=" + url.QueryEscape(camp),
			Publisher: &pub,
			Quote:     sources.Truncate(strings.Join(quoteParts, "; "), 1000),
			Verified:  true,
			RawFileID: &rawFileID,
		}},
	}, true
}

// parseNHTSADate parses NHTSA's DD/MM/YYYY format (verified live 2026-12-08: "28/06/2024")
// with fallback to YYYY-MM-DD and MM/DD/YYYY.
func parseNHTSADate(raw string) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{"02/01/2006", "2006-01-02", "01/02/2006"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("unparseable nhtsa date %q", raw)
}
