package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"syscall"
	"time"

	"github.com/ostenloo/corpoethics/internal/db"
)

// Alert thresholds (spec v2 §E.3).
const (
	AlertCooldown          = 6 * time.Hour
	AlertReviewQueueLimit  = 2000
	AlertDiskUsagePctLimit = 85.0
	AlertHostedSpendRatio  = 0.80
)

// Alert is one operational condition that crossed its threshold.
type Alert struct {
	Key     string `json:"condition"`
	Message string `json:"message"`
}

// HealthSnapshot holds the observed state fed into EvaluateAlerts. Keeping it as a
// plain struct lets unit tests exercise every threshold without Postgres or statfs.
type HealthSnapshot struct {
	StaleSources         []string
	FailedSources        []string
	OpenReviewCount      int64
	HostedSpendUSD       float64
	HostedMaxUSDPerMonth float64
	DiskUsedPct          float64
	EvalFailed           bool
	EvalFailureDetail    string
}

// EvaluateAlerts returns every active alert condition in the snapshot (spec v2 §E.3).
func EvaluateAlerts(s HealthSnapshot) []Alert {
	var out []Alert
	for _, src := range s.StaleSources {
		out = append(out, Alert{
			Key:     "stale_source:" + src,
			Message: fmt.Sprintf("Corpoethics alert: source %q is stale (past max_staleness).", src),
		})
	}
	for _, src := range s.FailedSources {
		out = append(out, Alert{
			Key:     "failed_run:" + src,
			Message: fmt.Sprintf("Corpoethics alert: latest ingest run for %q failed.", src),
		})
	}
	if s.HostedMaxUSDPerMonth > 0 && s.HostedSpendUSD >= s.HostedMaxUSDPerMonth*AlertHostedSpendRatio {
		pct := (s.HostedSpendUSD / s.HostedMaxUSDPerMonth) * 100
		out = append(out, Alert{
			Key: "llm_budget",
			Message: fmt.Sprintf("Corpoethics alert: hosted LLM spend is $%.2f / $%.2f (%.0f%% of monthly cap).",
				s.HostedSpendUSD, s.HostedMaxUSDPerMonth, pct),
		})
	}
	if s.OpenReviewCount > AlertReviewQueueLimit {
		out = append(out, Alert{
			Key:     "review_queue_backlog",
			Message: fmt.Sprintf("Corpoethics alert: review queue has %d open items (threshold %d).", s.OpenReviewCount, AlertReviewQueueLimit),
		})
	}
	if s.DiskUsedPct > AlertDiskUsagePctLimit {
		out = append(out, Alert{
			Key:     "disk_usage",
			Message: fmt.Sprintf("Corpoethics alert: disk usage is %.1f%% (threshold %.0f%%).", s.DiskUsedPct, AlertDiskUsagePctLimit),
		})
	}
	if s.EvalFailed {
		detail := s.EvalFailureDetail
		if detail == "" {
			detail = "ce eval below bar"
		}
		out = append(out, Alert{
			Key:     "eval_failed",
			Message: fmt.Sprintf("Corpoethics alert: evaluation failed (%s).", detail),
		})
	}
	return out
}

// FilterByCooldown drops alerts that fired within cooldown of now, updating lastSent
// for the ones that will fire.
func FilterByCooldown(alerts []Alert, lastSent map[string]time.Time, now time.Time, cooldown time.Duration) []Alert {
	var due []Alert
	for _, a := range alerts {
		if prev, ok := lastSent[a.Key]; ok && now.Sub(prev) < cooldown {
			continue
		}
		due = append(due, a)
		lastSent[a.Key] = now
	}
	return due
}

// AlertRunner inspects the database and disk and dispatches webhooks (spec v2 §E.3).
type AlertRunner struct {
	DB                   *db.DB
	WebhookURL           string
	DiskPath             string
	HostedMaxUSDPerMonth float64
	Client               *http.Client
	Log                  *slog.Logger
}

// Run collects the live health snapshot, applies the 6-hour per-condition cooldown,
// and posts any due alerts to ALERT_WEBHOOK_URL.
func (a *AlertRunner) Run(ctx context.Context) error {
	snap, err := a.collect(ctx)
	if err != nil {
		return err
	}
	alerts := EvaluateAlerts(snap)
	if len(alerts) == 0 {
		return nil
	}

	lastSent := map[string]time.Time{}
	_, _ = a.DB.GetSetting(ctx, "alert_last_sent", &lastSent)
	now := time.Now().UTC()
	due := FilterByCooldown(alerts, lastSent, now, AlertCooldown)
	if len(due) == 0 {
		return nil
	}

	for _, al := range due {
		a.Log.Warn("operational alert", "condition", al.Key, "message", al.Message)
		if strings.TrimSpace(a.WebhookURL) == "" {
			continue
		}
		if err := a.sendWebhook(ctx, al); err != nil {
			a.Log.Error("send alert webhook failed", "condition", al.Key, "err", err)
			// Do not record cooldown when delivery failed so the next pass retries.
			delete(lastSent, al.Key)
		}
	}

	return a.DB.SetSetting(ctx, "alert_last_sent", lastSent)
}

func (a *AlertRunner) collect(ctx context.Context) (HealthSnapshot, error) {
	snap := HealthSnapshot{
		HostedMaxUSDPerMonth: a.HostedMaxUSDPerMonth,
	}

	srcs, err := a.DB.ListSources(ctx)
	if err != nil {
		return snap, err
	}
	for _, s := range srcs {
		if s.Enabled && s.Stale {
			snap.StaleSources = append(snap.StaleSources, s.Name)
		}
	}

	runs, err := a.DB.LatestSourceRuns(ctx)
	if err != nil {
		return snap, err
	}
	for _, r := range runs {
		if r.Status == string(db.RunFailed) {
			snap.FailedSources = append(snap.FailedSources, r.SourceName)
		}
	}

	counts, err := a.DB.CountOpenReviewByKind(ctx)
	if err != nil {
		return snap, err
	}
	for _, n := range counts {
		snap.OpenReviewCount += n
	}

	var hostedSpend float64
	_, _ = a.DB.GetSetting(ctx, "llm_hosted_spend_usd_month", &hostedSpend)
	snap.HostedSpendUSD = hostedSpend

	var evalRes struct {
		Passed  *bool  `json:"passed"`
		Summary string `json:"summary"`
	}
	if ok, _ := a.DB.GetSetting(ctx, "eval_results", &evalRes); ok && evalRes.Passed != nil && !*evalRes.Passed {
		snap.EvalFailed = true
		snap.EvalFailureDetail = evalRes.Summary
	}

	diskPath := a.DiskPath
	if diskPath == "" {
		diskPath = "/"
	}
	if pct, err := diskUsedPercent(diskPath); err == nil {
		snap.DiskUsedPct = pct
	}
	return snap, nil
}

func (a *AlertRunner) sendWebhook(ctx context.Context, al Alert) error {
	// Include text (Slack), content (Discord), and message (ntfy/generic) so one
	// plain JSON POST works across all three webhook receivers (spec v2 §E.3).
	payload, err := json.Marshal(map[string]string{
		"condition": al.Key,
		"message":   al.Message,
		"text":      al.Message,
		"content":   al.Message,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.WebhookURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := a.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func diskUsedPercent(path string) (float64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	if st.Blocks == 0 {
		return 0, nil
	}
	used := float64(st.Blocks-st.Bavail) / float64(st.Blocks) * 100
	return used, nil
}
