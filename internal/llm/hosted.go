package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

// BatchRequest is one request line in an OpenAI-compatible Batch API JSONL upload.
type BatchRequest struct {
	CustomID     string
	Model        string
	SystemPrompt string
	UserPrompt   string
	JSONSchema   map[string]any // strict structured output schema
	MaxTokens    int
}

// BatchStatus represents the state of a provider batch job.
type BatchStatus struct {
	ID            string `json:"id"`
	Status        string `json:"status"` // validating, in_progress, finalizing, completed, failed, expired, cancelled
	OutputFileID  string `json:"output_file_id"`
	ErrorFileID   string `json:"error_file_id"`
	RequestCounts struct {
		Total     int `json:"total"`
		Completed int `json:"completed"`
		Failed    int `json:"failed"`
	} `json:"request_counts"`
}

// BatchResult is one parsed line from a completed batch output JSONL file.
type BatchResult struct {
	CustomID  string
	Content   json.RawMessage
	TokensIn  int
	TokensOut int
	Err       string
}

// HostedBatchClient talks to an OpenAI-compatible hosted provider STRICTLY through
// its asynchronous Batch API (/files and /batches).
//
// By design (spec v2 §A.2), this client exposes NO synchronous completion method.
type HostedBatchClient struct {
	BaseURL string
	APIKey  string
	HTTP    *http.Client
}

// NewHostedBatchClient creates a batch-only hosted client.
func NewHostedBatchClient(baseURL, apiKey string) *HostedBatchClient {
	return &HostedBatchClient{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		APIKey:  strings.TrimSpace(apiKey),
		HTTP:    &http.Client{Timeout: 2 * time.Minute},
	}
}

// Submit uploads a JSONL batch file to /files and creates a 24h batch job at /batches.
func (c *HostedBatchClient) Submit(ctx context.Context, reqs []BatchRequest) (*BatchStatus, error) {
	if c.BaseURL == "" || c.APIKey == "" {
		return nil, fmt.Errorf("hosted batch client requires LLM_HOSTED_BASE_URL and LLM_HOSTED_API_KEY")
	}
	if len(reqs) == 0 {
		return nil, fmt.Errorf("cannot submit empty batch")
	}

	var jsonl bytes.Buffer
	enc := json.NewEncoder(&jsonl)
	enc.SetEscapeHTML(false)
	for _, r := range reqs {
		body := map[string]any{
			"model":       r.Model,
			"temperature": 0,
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
		line := map[string]any{
			"custom_id": r.CustomID,
			"method":    "POST",
			"url":       "/v1/chat/completions",
			"body":      body,
		}
		if err := enc.Encode(line); err != nil {
			return nil, fmt.Errorf("encode batch line %s: %w", r.CustomID, err)
		}
	}

	fileID, err := c.uploadBatchFile(ctx, jsonl.Bytes())
	if err != nil {
		return nil, err
	}

	payload, err := json.Marshal(map[string]any{
		"input_file_id":     fileID,
		"endpoint":          "/v1/chat/completions",
		"completion_window": "24h",
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/batches", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("create batch: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("create batch HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var st BatchStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("decode batch response: %w", err)
	}
	return &st, nil
}

func (c *HostedBatchClient) uploadBatchFile(ctx context.Context, jsonl []byte) (string, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("purpose", "batch"); err != nil {
		return "", err
	}
	part, err := mw.CreateFormFile("file", "batch.jsonl")
	if err != nil {
		return "", err
	}
	if _, err := part.Write(jsonl); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/files", &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", fmt.Errorf("upload batch file: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("upload batch file HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("decode upload response: %w", err)
	}
	if out.ID == "" {
		return "", fmt.Errorf("upload batch file returned empty id")
	}
	return out.ID, nil
}

// Poll fetches the current status of a submitted batch job.
func (c *HostedBatchClient) Poll(ctx context.Context, batchID string) (*BatchStatus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/batches/"+batchID, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("poll batch %s: %w", batchID, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("poll batch %s HTTP %d: %s", batchID, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var st BatchStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, fmt.Errorf("decode batch status: %w", err)
	}
	return &st, nil
}

// DownloadResults fetches and parses a completed batch's output JSONL file.
func (c *HostedBatchClient) DownloadResults(ctx context.Context, outputFileID string) ([]BatchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/files/"+outputFileID+"/content", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("download batch output %s: %w", outputFileID, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, fmt.Errorf("download batch output HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return ParseBatchOutputJSONL(resp.Body)
}

// ParseBatchOutputJSONL decodes an OpenAI-compatible batch output JSONL stream.
func ParseBatchOutputJSONL(r io.Reader) ([]BatchResult, error) {
	dec := json.NewDecoder(r)
	var out []BatchResult
	for {
		var line struct {
			CustomID string `json:"custom_id"`
			Response *struct {
				StatusCode int `json:"status_code"`
				Body       struct {
					Choices []struct {
						Message struct {
							Content string `json:"content"`
						} `json:"message"`
					} `json:"choices"`
					Usage struct {
						PromptTokens     int `json:"prompt_tokens"`
						CompletionTokens int `json:"completion_tokens"`
					} `json:"usage"`
				} `json:"body"`
			} `json:"response"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := dec.Decode(&line); err != nil {
			if err == io.EOF {
				return out, nil
			}
			return out, fmt.Errorf("decode batch output line: %w", err)
		}
		res := BatchResult{CustomID: line.CustomID}
		switch {
		case line.Error != nil && line.Error.Message != "":
			res.Err = line.Error.Message
		case line.Response == nil:
			res.Err = "missing response object"
		case line.Response.StatusCode >= 300:
			res.Err = fmt.Sprintf("HTTP %d", line.Response.StatusCode)
		case len(line.Response.Body.Choices) == 0:
			res.Err = "no choices returned"
		default:
			res.Content = json.RawMessage(strings.TrimSpace(line.Response.Body.Choices[0].Message.Content))
			res.TokensIn = line.Response.Body.Usage.PromptTokens
			res.TokensOut = line.Response.Body.Usage.CompletionTokens
		}
		out = append(out, res)
	}
}

func (c *HostedBatchClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 2 * time.Minute}
}
