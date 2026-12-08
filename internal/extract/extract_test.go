package extract

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/db"
	"github.com/ostenloo/corpoethics/internal/llm"
	"github.com/ostenloo/corpoethics/internal/score"
)

func TestVerifyQuote(t *testing.T) {
	src := `In 2024, Acme Corp agreed to pay $45 million to settle FTC charges over deceptive “dark pattern” billing practices.`
	if !VerifyQuote(src, `Acme Corp agreed to pay $45 million to settle FTC charges over deceptive "dark pattern" billing`) {
		t.Error("expected smart-quote normalized verbatim quote to verify")
	}
	if VerifyQuote(src, "Acme Corp paid $45 million in an FTC settlement.") {
		t.Error("paraphrased quote must fail VerifyQuote")
	}
	if VerifyQuote(src, "Acme Corp") {
		t.Error("quote shorter than 20 chars must fail VerifyQuote")
	}
}

func TestVerifyCitedPage(t *testing.T) {
	page := `<html><body><h1>FTC Orders Acme Corp to Pay $45 Million</h1><p>In March 2024, the Federal Trade Commission announced a settlement with Acme Corp.</p></body></html>`
	plain := StripHTML(page)
	pen := 45e6
	dt := time.Date(2024, 3, 15, 0, 0, 0, 0, time.UTC)

	if !VerifyCitedPage(plain, []string{"Acme Corp"}, dt, &pen, nil) {
		t.Error("expected cited page with party name and penalty/year to verify")
	}
	if VerifyCitedPage("Unrelated article from 2024 about weather.", []string{"Acme Corp"}, dt, &pen, nil) {
		t.Error("page without party name must not verify")
	}
	if VerifyCitedPage("Profile of Acme Corp founders and mission statement.", []string{"Acme Corp"}, dt, &pen, nil) {
		t.Error("page with party name but no date or number must not verify")
	}
}

func TestValidateAndConvertDropsUnverifiedQuotesAndFlagsHighSeverity(t *testing.T) {
	cfg, err := score.LoadConfig("../../config/scoring.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc := db.TextDocument{
		ID:     1,
		Source: "wikipedia",
		URL:    "https://en.wikipedia.org/wiki/Acme_Corp",
		Title:  "Acme Corp",
		Body:   `In 2024, Acme Corp pleaded guilty and paid $120 million in criminal fines for environmental dumping. [1]`,
		Refs:   []db.TextDocumentRef{{RefNum: 1, URL: "https://www.justice.gov/opa/pr/acme-2024"}},
	}
	raw := json.RawMessage(`{
	  "incidents": [
	    {
	      "title": "Acme criminal environmental dumping fine",
	      "summary": "Acme Corp pleaded guilty and paid $120M.",
	      "parties": ["Acme Corp"],
	      "issues": ["env.pollution"],
	      "status": "admitted",
	      "announced_on": "2024-06-01",
	      "penalty_usd": 120000000,
	      "criminal_conviction": true,
	      "quote": "Acme Corp pleaded guilty and paid $120 million in criminal fines for environmental dumping.",
	      "ref_nums": [1],
	      "confidence": 0.95
	    },
	    {
	      "title": "Hallucinated case",
	      "summary": "Made up quote.",
	      "parties": ["Acme Corp"],
	      "issues": ["env.pollution"],
	      "status": "settled",
	      "announced_on": "2024-01-01",
	      "quote": "This sentence does not exist anywhere in the source text at all.",
	      "confidence": 0.9
	    }
	  ]
	}`)
	validIssues := map[string]bool{"env.pollution": true}
	valid, rejected, err := ValidateAndConvert(doc, raw, cfg, validIssues, nil)
	if err != nil {
		t.Fatalf("ValidateAndConvert: %v", err)
	}
	if len(valid) != 1 || len(rejected) != 1 {
		t.Fatalf("valid=%d rejected=%d, want 1 and 1", len(valid), len(rejected))
	}
	if rejected[0].Reason != "unverified_quote" {
		t.Errorf("rejected[0].Reason = %q, want unverified_quote", rejected[0].Reason)
	}
	if !valid[0].NeedsSecondPass || valid[0].Severity < 4 {
		t.Errorf("expected severity >= 4 to trigger second pass; got sev=%d needs=%v",
			valid[0].Severity, valid[0].NeedsSecondPass)
	}
	if valid[0].Record.Via != "wikipedia" || valid[0].Record.SourceVerified == nil || *valid[0].Record.SourceVerified {
		t.Errorf("wikipedia incident should start via=wikipedia, source_verified=false until cited URL is checked")
	}
	if valid[0].Record.Evidence[0].URL != "https://www.justice.gov/opa/pr/acme-2024" {
		t.Errorf("evidence URL = %q, want cited ref URL", valid[0].Record.Evidence[0].URL)
	}
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEX21FallbackDropsHallucinatedSubsidiaries(t *testing.T) {
	tasks, err := llm.LoadTasks("../../config/llm_tasks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	prices, err := llm.LoadPrices("../../config/llm_prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	router := llm.NewRouter(config.LLMConfig{
		Enabled:      true,
		LocalBaseURL: "http://local.test/v1",
		LocalModel:   "qwen",
		Window:       "00:00-23:59",
		WindowTZ:     "UTC",
	}, tasks, prices, nil)
	router.Local.HTTP = &http.Client{Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
		body := `{"choices":[{"message":{"content":"{\"subsidiaries\":[{\"name\":\"Real Sub LLC\",\"jurisdiction\":\"Delaware\"},{\"name\":\"Invented Phantom Corp\",\"jurisdiction\":\"Texas\"}]}"}}],"usage":{"prompt_tokens":50,"completion_tokens":30}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	exhibit := "EXHIBIT 21.1\nSubsidiaries of Parent Inc.:\n- Real Sub LLC (Delaware)\n- Another Co Inc. (Nevada)"
	subs, err := EX21Fallback(context.Background(), router, exhibit)
	if err != nil {
		t.Fatalf("EX21Fallback: %v", err)
	}
	if len(subs) != 1 || subs[0].Name != "Real Sub LLC" {
		t.Fatalf("got %+v, want only [Real Sub LLC]", subs)
	}
}

func TestAliasMapRejectsUnknownEntityID(t *testing.T) {
	tasks, _ := llm.LoadTasks("../../config/llm_tasks.yaml")
	prices, _ := llm.LoadPrices("../../config/llm_prices.yaml")
	router := llm.NewRouter(config.LLMConfig{
		Enabled: true, LocalBaseURL: "http://local.test/v1", LocalModel: "qwen",
		Window: "00:00-23:59", WindowTZ: "UTC",
	}, tasks, prices, nil)
	router.Local.HTTP = &http.Client{Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
		body := `{"choices":[{"message":{"content":"{\"entity_id\":\"00000000-0000-0000-0000-000000000999\"}"}}],"usage":{"prompt_tokens":20,"completion_tokens":10}}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	id, err := AliasMap(context.Background(), router, "Kit Kat", []CandidateEntity{
		{ID: uuid.New(), Name: "Nestle S.A."},
	})
	if err != nil {
		t.Fatal(err)
	}
	if id != nil {
		t.Errorf("expected nil for hallucinated entity ID, got %v", id)
	}
}

func TestEvaluatePredictionsGoldenSet(t *testing.T) {
	ds, err := LoadEvalDataset("../../testdata/golden/extraction.json")
	if err != nil {
		t.Fatalf("load golden extraction set: %v", err)
	}
	if len(ds.Cases) < 10 {
		t.Fatalf("expected at least 10 golden cases, got %d", len(ds.Cases))
	}

	// Build a perfect prediction set and verify it passes every §A.5 bar.
	perfect := map[string]ExtractionOutput{}
	for _, c := range ds.Cases {
		if len(c.Expected) == 0 {
			perfect[c.ID] = ExtractionOutput{}
			continue
		}
		quote := c.Text
		if len(quote) > 80 {
			quote = quote[:80]
		}
		var incs []ExtractedIncident
		for _, exp := range c.Expected {
			incs = append(incs, ExtractedIncident{
				Title:       c.Title,
				Parties:     exp.Parties,
				Issues:      exp.Issues,
				Status:      exp.Status,
				AnnouncedOn: "2024-01-01",
				Quote:       quote,
			})
		}
		perfect[c.ID] = ExtractionOutput{Incidents: incs}
	}
	rep := EvaluatePredictions(ds, perfect)
	if !rep.Passed {
		t.Errorf("perfect predictions should pass eval; failures=%v", rep.FailureReasons)
	}

	// Inject a single unverified quote -> must fail immediately.
	bad := map[string]ExtractionOutput{}
	for k, v := range perfect {
		bad[k] = v
	}
	first := ds.Cases[0]
	bad[first.ID] = ExtractionOutput{Incidents: []ExtractedIncident{{
		Parties: first.Expected[0].Parties,
		Issues:  first.Expected[0].Issues,
		Status:  first.Expected[0].Status,
		Quote:   "Fabricated quote not in document text anywhere",
	}}}
	badRep := EvaluatePredictions(ds, bad)
	if badRep.Passed || badRep.UnverifiedQuotes != 1 {
		t.Errorf("expected failure on unverified quote; got passed=%v unverified=%d", badRep.Passed, badRep.UnverifiedQuotes)
	}
}
