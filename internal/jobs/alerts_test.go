package jobs

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestEvaluateAlertsCoversEveryCondition(t *testing.T) {
	// Clean snapshot produces no alerts.
	if got := EvaluateAlerts(HealthSnapshot{
		OpenReviewCount:      500,
		HostedSpendUSD:       5,
		HostedMaxUSDPerMonth: 20,
		DiskUsedPct:          60,
	}); len(got) != 0 {
		t.Fatalf("clean snapshot produced alerts: %+v", got)
	}

	// Trigger all 6 spec v2 §E.3 conditions at once.
	got := EvaluateAlerts(HealthSnapshot{
		StaleSources:         []string{"echo"},
		FailedSources:        []string{"sec"},
		OpenReviewCount:      2500,
		HostedSpendUSD:       16.5,
		HostedMaxUSDPerMonth: 20,
		DiskUsedPct:          88.4,
		EvalFailed:           true,
		EvalFailureDetail:    "party_matches precision 0.94 < 0.98",
	})
	wantKeys := map[string]bool{
		"stale_source:echo":    true,
		"failed_run:sec":       true,
		"llm_budget":           true,
		"review_queue_backlog": true,
		"disk_usage":           true,
		"eval_failed":          true,
	}
	if len(got) != len(wantKeys) {
		t.Fatalf("got %d alerts (%+v), want %d", len(got), got, len(wantKeys))
	}
	for _, al := range got {
		if !wantKeys[al.Key] {
			t.Errorf("unexpected alert key %q", al.Key)
		}
		if al.Message == "" {
			t.Errorf("alert %q has empty message", al.Key)
		}
	}
}

func TestAlertCooldownSuppressesRepeatsForSixHours(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	lastSent := map[string]time.Time{}
	alerts := []Alert{{Key: "stale_source:echo", Message: "echo is stale"}}

	// First check fires.
	due := FilterByCooldown(alerts, lastSent, t0, AlertCooldown)
	if len(due) != 1 {
		t.Fatalf("first pass due = %d, want 1", len(due))
	}
	// Three hours later: suppressed.
	due = FilterByCooldown(alerts, lastSent, t0.Add(3*time.Hour), AlertCooldown)
	if len(due) != 0 {
		t.Fatalf("within cooldown due = %d, want 0", len(due))
	}
	// Six hours later: fires again.
	due = FilterByCooldown(alerts, lastSent, t0.Add(6*time.Hour), AlertCooldown)
	if len(due) != 1 {
		t.Fatalf("after cooldown due = %d, want 1", len(due))
	}
}

func TestSendWebhookPostsJSONPayload(t *testing.T) {
	var received map[string]string
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodPost {
				t.Errorf("method = %s, want POST", r.Method)
			}
			if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
				t.Errorf("decode body: %v", err)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("ok")),
				Header:     make(http.Header),
			}, nil
		}),
	}

	runner := &AlertRunner{
		WebhookURL: "https://alerts.example.test/webhook",
		Client:     client,
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	err := runner.sendWebhook(context.Background(), Alert{
		Key:     "stale_source:echo",
		Message: "echo is stale",
	})
	if err != nil {
		t.Fatalf("sendWebhook: %v", err)
	}
	if received["condition"] != "stale_source:echo" || received["text"] != "echo is stale" {
		t.Errorf("unexpected webhook payload: %+v", received)
	}
}
