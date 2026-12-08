package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ostenloo/corpoethics/internal/config"
)

// LocalRequest is one structured-output prompt sent to the local vLLM server on fedora.
type LocalRequest struct {
	Model        string
	SystemPrompt string
	UserPrompt   string
	JSONSchema   map[string]any
	MaxTokens    int
}

// LocalResponse is the parsed response from local vLLM.
type LocalResponse struct {
	Content   json.RawMessage
	TokensIn  int
	TokensOut int
	Duration  time.Duration
}

// LocalClient calls an OpenAI-compatible local vLLM endpoint at temperature 0.
type LocalClient struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// NewLocalClient constructs a local vLLM client.
func NewLocalClient(baseURL, apiKey string) *LocalClient {
	return &LocalClient{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		APIKey:  strings.TrimSpace(apiKey),
		HTTP:    &http.Client{Timeout: 3 * time.Minute},
	}
}

// InWindow reports whether now falls inside the configured local LLM time window
// (e.g. "01:00-07:00" in America/Chicago; handles overnight wrap such as "22:00-06:00").
func InWindow(now time.Time, window, tz string) (bool, error) {
	start, end, err := config.ParseWindow(window)
	if err != nil {
		return false, err
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	t := now.In(loc)
	offset := time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second
	if start <= end {
		return offset >= start && offset < end, nil
	}
	// Overnight wrap (e.g., 22:00-06:00).
	return offset >= start || offset < end, nil
}

// Complete runs one temperature-0 JSON-schema chat completion against local vLLM.
func (c *LocalClient) Complete(ctx context.Context, r LocalRequest) (*LocalResponse, error) {
	if c.BaseURL == "" {
		return nil, fmt.Errorf("local LLM client requires LLM_LOCAL_BASE_URL")
	}
	if r.Model == "" {
		return nil, fmt.Errorf("local LLM request requires a model name")
	}
	body := map[string]any{
		"model":       r.Model,
		"temperature": 0,
		// Disable chain-of-thought reasoning on local Qwen3-style models so short
		// JSON-schema tasks (128-256 max_tokens) never spend their budget in reasoning_content.
		"chat_template_kwargs": map[string]any{"enable_thinking": false},
		"messages": []map[string]string{
			{"role": "system", "content": r.SystemPrompt},
			{"role": "user", "content": r.UserPrompt},
		},
	}
	if r.MaxTokens > 0 {
		body["max_tokens"] = r.MaxTokens
	}
	if len(r.JSONSchema) > 0 {
		body["response_format"] = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "structured_output",
				"strict": true,
				"schema": r.JSONSchema,
			},
		}
	} else {
		body["response_format"] = map[string]any{"type": "json_object"}
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	started := time.Now()
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("local llm complete: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("local llm HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("decode local llm response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return nil, fmt.Errorf("local llm returned no choices")
	}
	return &LocalResponse{
		Content:   json.RawMessage(strings.TrimSpace(parsed.Choices[0].Message.Content)),
		TokensIn:  parsed.Usage.PromptTokens,
		TokensOut: parsed.Usage.CompletionTokens,
		Duration:  time.Since(started),
	}, nil
}

func (c *LocalClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 3 * time.Minute}
}
