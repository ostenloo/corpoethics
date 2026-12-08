package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/db"
)

type memStore struct {
	calls       map[string]*db.LLMCall
	nextID      int64
	hostedSpend float64
	localTokens int64
	paused      bool
}

func newMemStore() *memStore {
	return &memStore{calls: map[string]*db.LLMCall{}, nextID: 1}
}

func cacheKey(task, model, pv string, sha []byte) string {
	return task + "|" + model + "|" + pv + "|" + string(sha)
}

func (m *memStore) GetLLMCall(_ context.Context, task, model, pv string, sha []byte) (*db.LLMCall, bool, error) {
	c, ok := m.calls[cacheKey(task, model, pv, sha)]
	return c, ok, nil
}

func (m *memStore) UpsertLLMCall(_ context.Context, c db.LLMCall) (int64, error) {
	c.ID = m.nextID
	m.nextID++
	cp := c
	m.calls[cacheKey(c.Task, c.Model, c.PromptVersion, c.InputSHA256)] = &cp
	if c.Profile == db.LLMProfileHosted {
		m.hostedSpend += c.CostUSD
	} else {
		m.localTokens += int64(c.TokensIn + c.TokensOut)
	}
	return c.ID, nil
}

func (m *memStore) HostedSpendMonth(_ context.Context) (float64, error) { return m.hostedSpend, nil }
func (m *memStore) LocalTokensToday(_ context.Context) (int64, error)   { return m.localTokens, nil }
func (m *memStore) GetSetting(_ context.Context, key string, dst any) (bool, error) {
	if key == "llm_paused" {
		if p, ok := dst.(*bool); ok {
			*p = m.paused
			return true, nil
		}
	}
	return false, nil
}

type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func jsonResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

// Spec v2 §A.2: A test fails if any hosted client code invokes the synchronous
// /chat/completions HTTP endpoint directly.
func TestHostedClientHasNoSynchronousChatPath(t *testing.T) {
	raw, err := os.ReadFile("hosted.go")
	if err != nil {
		t.Fatalf("read hosted.go: %v", err)
	}
	src := string(raw)
	if strings.Contains(src, `BaseURL+"/chat/completions"`) ||
		strings.Contains(src, `BaseURL + "/chat/completions"`) ||
		strings.Contains(src, `BaseURL+"/v1/chat/completions"`) {
		t.Fatal("hosted.go must never make synchronous HTTP requests to /chat/completions (spec v2 §A.2)")
	}

	// Verify at runtime that Submit only calls /files and /batches.
	var paths []string
	c := NewHostedBatchClient("https://api.example.test/v1", "sk-test")
	c.HTTP = &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/v1/files":
			return jsonResp(200, `{"id":"file-123"}`), nil
		case "/v1/batches":
			return jsonResp(200, `{"id":"batch-456","status":"validating"}`), nil
		default:
			t.Fatalf("unexpected hosted HTTP path: %s", r.URL.Path)
			return nil, nil
		}
	})}
	st, err := c.Submit(context.Background(), []BatchRequest{{
		CustomID: "doc-1", Model: "gpt-4.1-mini", SystemPrompt: "sys", UserPrompt: "usr",
	}})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}
	if st.ID != "batch-456" {
		t.Errorf("batch id = %q, want batch-456", st.ID)
	}
	if len(paths) != 2 || paths[0] != "POST /v1/files" || paths[1] != "POST /v1/batches" {
		t.Errorf("hosted paths = %v, want [POST /v1/files, POST /v1/batches]", paths)
	}
}

func TestZeroHostedSpendCapBlocksSubmissions(t *testing.T) {
	tasks, err := LoadTasks("../../config/llm_tasks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	prices, err := LoadPrices("../../config/llm_prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r := NewRouter(config.LLMConfig{
		Enabled:              true,
		HostedBaseURL:        "https://api.example.test/v1",
		HostedModel:          "gpt-4.1-mini",
		HostedAPIKey:         "sk-test",
		HostedMaxUSDPerMonth: 0, // default $0 blocks every submission
	}, tasks, prices, newMemStore())

	_, _, err = r.SubmitHostedBatch(context.Background(), "incident_extract", []HostedItem{{
		CustomID: "1", SystemPrompt: "extract", UserPrompt: "Company X fined $10M",
	}})
	if !errors.Is(err, ErrHostedBudgetExceeded) {
		t.Fatalf("got err=%v, want ErrHostedBudgetExceeded", err)
	}
}

func TestRouterBlocksHostedTaskOnLocalPath(t *testing.T) {
	tasks, err := LoadTasks("../../config/llm_tasks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	prices, err := LoadPrices("../../config/llm_prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r := NewRouter(config.LLMConfig{Enabled: true, LocalModel: "qwen", Window: "00:00-23:59", WindowTZ: "UTC"},
		tasks, prices, newMemStore())
	_, err = r.CallLocal(context.Background(), "incident_extract", "sys", "usr", nil)
	if !errors.Is(err, ErrWrongProfile) {
		t.Fatalf("got err=%v, want ErrWrongProfile", err)
	}
}

func TestLocalWindowAndCaching(t *testing.T) {
	tasks, err := LoadTasks("../../config/llm_tasks.yaml")
	if err != nil {
		t.Fatal(err)
	}
	prices, err := LoadPrices("../../config/llm_prices.yaml")
	if err != nil {
		t.Fatal(err)
	}
	store := newMemStore()
	calls := 0
	r := NewRouter(config.LLMConfig{
		Enabled:         true,
		LocalBaseURL:    "http://local.test/v1",
		LocalModel:      "qwen-7b",
		Window:          "01:00-07:00",
		WindowTZ:        "UTC",
		MaxTokensPerDay: 5000,
	}, tasks, prices, store)
	r.Local.HTTP = &http.Client{Transport: rtFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return jsonResp(200, `{"choices":[{"message":{"content":"{\"same_event\":true}"}}],"usage":{"prompt_tokens":40,"completion_tokens":10}}`), nil
	})}

	// Outside window (12:00 UTC) must be rejected.
	r.Now = func() time.Time { return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC) }
	if _, err := r.CallLocal(context.Background(), "dedupe_same_event", "sys", "pair1", nil); !errors.Is(err, ErrOutsideLocalWindow) {
		t.Fatalf("outside window err=%v, want ErrOutsideLocalWindow", err)
	}

	// Inside window (03:00 UTC) succeeds and caches.
	r.Now = func() time.Time { return time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC) }
	c1, err := r.CallLocal(context.Background(), "dedupe_same_event", "sys", "pair1", nil)
	if err != nil {
		t.Fatalf("CallLocal 1: %v", err)
	}
	c2, err := r.CallLocal(context.Background(), "dedupe_same_event", "sys", "pair1", nil)
	if err != nil {
		t.Fatalf("CallLocal 2: %v", err)
	}
	if calls != 1 {
		t.Errorf("HTTP calls = %d, want 1 (second call should hit llm_calls cache)", calls)
	}
	if c1.ID != c2.ID || !bytes.Equal(c1.Output, json.RawMessage(`{"same_event":true}`)) {
		t.Errorf("unexpected cached response: c1=%+v c2=%+v", c1, c2)
	}
}

func TestParseBatchOutputJSONL(t *testing.T) {
	jsonl := `{"custom_id":"doc-1","response":{"status_code":200,"body":{"choices":[{"message":{"content":"{\"incidents\":[]}"}}],"usage":{"prompt_tokens":120,"completion_tokens":15}}}}
{"custom_id":"doc-2","error":{"message":"rate limit"}}
`
	res, err := ParseBatchOutputJSONL(strings.NewReader(jsonl))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(res) != 2 {
		t.Fatalf("got %d results, want 2", len(res))
	}
	if res[0].TokensIn != 120 || res[0].TokensOut != 15 || string(res[0].Content) != `{"incidents":[]}` {
		t.Errorf("res[0] = %+v", res[0])
	}
	if res[1].Err != "rate limit" {
		t.Errorf("res[1].Err = %q, want rate limit", res[1].Err)
	}
}
