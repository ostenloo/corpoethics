package llm

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/ostenloo/corpoethics/internal/config"
	"github.com/ostenloo/corpoethics/internal/db"
)

// Control errors returned when a safety gate blocks an LLM run.
var (
	ErrLLMDisabled          = errors.New("LLM is disabled (set LLM_ENABLED=true)")
	ErrLLMPaused            = errors.New("LLM queue is paused (run `ce llm resume`)")
	ErrHostedBudgetExceeded = errors.New("hosted LLM monthly spend cap exceeded (raise LLM_HOSTED_MAX_USD_PER_MONTH)")
	ErrOutsideLocalWindow   = errors.New("outside configured local LLM window")
	ErrLocalDailyBudget     = errors.New("local LLM daily token budget exhausted")
	ErrWrongProfile         = errors.New("task is routed to a different profile")
)

// Store is the subset of *db.DB needed by Router, making unit tests fast and isolated.
type Store interface {
	GetLLMCall(ctx context.Context, task, model, promptVersion string, sha []byte) (*db.LLMCall, bool, error)
	UpsertLLMCall(ctx context.Context, c db.LLMCall) (int64, error)
	HostedSpendMonth(ctx context.Context) (float64, error)
	LocalTokensToday(ctx context.Context) (int64, error)
	GetSetting(ctx context.Context, key string, dst any) (bool, error)
}

// RunEstimate is the pre-flight output of `ce llm estimate <task>` (spec v2 §A.2).
type RunEstimate struct {
	Task                 string
	Profile              string
	Model                string
	PromptVersion        string
	ItemCount            int
	InputTokens          int
	ExpectedOutputTokens int
	EstimatedUSD         float64
	CurrentMonthSpendUSD float64
	MonthlyCapUSD        float64
	WithinCap            bool
	EstimatedHours       *float64 // populated for local tasks when throughput is known
}

// Router dispatches LLM tasks according to config/llm_tasks.yaml while enforcing
// caching (llm_calls), spend caps, pause state, and local execution windows.
type Router struct {
	Cfg    config.LLMConfig
	Tasks  *TasksConfig
	Prices *PricesConfig
	Store  Store
	Hosted *HostedBatchClient
	Local  *LocalClient
	Now    func() time.Time
}

// NewRouter builds a Router wired to db and YAML configs.
func NewRouter(cfg config.LLMConfig, tasks *TasksConfig, prices *PricesConfig, store Store) *Router {
	return &Router{
		Cfg:    cfg,
		Tasks:  tasks,
		Prices: prices,
		Store:  store,
		Hosted: NewHostedBatchClient(cfg.HostedBaseURL, cfg.HostedAPIKey),
		Local:  NewLocalClient(cfg.LocalBaseURL, cfg.APIKey),
		Now:    time.Now,
	}
}

// TaskRoute resolves the task config and concrete model name for a named task.
func (r *Router) TaskRoute(task string) (TaskConfig, string, error) {
	tc, ok := r.Tasks.Tasks[task]
	if !ok {
		return TaskConfig{}, "", fmt.Errorf("unknown llm task %q", task)
	}
	model := tc.Model
	if model == "" {
		if tc.Profile == db.LLMProfileHosted {
			if task == "incident_extract_check" && r.Cfg.HostedCheckModel != "" {
				model = r.Cfg.HostedCheckModel
			} else {
				model = r.Cfg.HostedModel
			}
		} else {
			model = r.Cfg.LocalModel
		}
	}
	return tc, model, nil
}

// InputHash computes the cache key sha256(systemPrompt + "\x00" + userPrompt).
func InputHash(systemPrompt, userPrompt string) []byte {
	h := sha256.New()
	h.Write([]byte(systemPrompt))
	h.Write([]byte{0})
	h.Write([]byte(userPrompt))
	return h.Sum(nil)
}

// Estimate computes expected tokens, hosted batch USD cost, and whether a run fits
// within LLM_HOSTED_MAX_USD_PER_MONTH.
func (r *Router) Estimate(ctx context.Context, task string, inputs []string, localToksPerSec float64) (*RunEstimate, error) {
	tc, model, err := r.TaskRoute(task)
	if err != nil {
		return nil, err
	}
	inTok := 0
	for _, s := range inputs {
		inTok += EstimateTokens(s)
	}
	outTok := len(inputs) * tc.ExpectedOutputTokens
	est := &RunEstimate{
		Task:                 task,
		Profile:              tc.Profile,
		Model:                model,
		PromptVersion:        tc.PromptVersion,
		ItemCount:            len(inputs),
		InputTokens:          inTok,
		ExpectedOutputTokens: outTok,
		MonthlyCapUSD:        r.Cfg.HostedMaxUSDPerMonth,
	}
	if r.Store != nil {
		if spend, err := r.Store.HostedSpendMonth(ctx); err == nil {
			est.CurrentMonthSpendUSD = spend
		}
	}
	if tc.Profile == db.LLMProfileHosted {
		est.EstimatedUSD = r.Prices.ComputeCost(model, inTok, outTok)
		est.WithinCap = est.MonthlyCapUSD > 0 && (est.CurrentMonthSpendUSD+est.EstimatedUSD) <= est.MonthlyCapUSD
	} else {
		est.WithinCap = true
		if localToksPerSec > 0 {
			hrs := float64(inTok+outTok) / (localToksPerSec * 3600.0)
			est.EstimatedHours = &hrs
		}
	}
	return est, nil
}

// checkPaused returns ErrLLMPaused if `llm_paused` is true in settings.
func (r *Router) checkPaused(ctx context.Context) error {
	if r.Store == nil {
		return nil
	}
	var paused bool
	if ok, err := r.Store.GetSetting(ctx, "llm_paused", &paused); err != nil {
		return err
	} else if ok && paused {
		return ErrLLMPaused
	}
	return nil
}

// HostedItem is one document/prompt to submit in a hosted batch.
type HostedItem struct {
	CustomID     string
	SystemPrompt string
	UserPrompt   string
	JSONSchema   map[string]any
}

// SubmitHostedBatch checks cache, enabled flag, pause flag, and monthly spend cap
// before submitting uncached items to the hosted Batch API.
//
// Cached hits are returned immediately without billing; uncached items are submitted
// as one provider batch and its BatchStatus is returned.
func (r *Router) SubmitHostedBatch(ctx context.Context, task string, items []HostedItem) (cached map[string]*db.LLMCall, status *BatchStatus, err error) {
	if !r.Cfg.Enabled {
		return nil, nil, ErrLLMDisabled
	}
	if err := r.checkPaused(ctx); err != nil {
		return nil, nil, err
	}
	tc, model, err := r.TaskRoute(task)
	if err != nil {
		return nil, nil, err
	}
	if tc.Profile != db.LLMProfileHosted {
		return nil, nil, fmt.Errorf("%w: task %s uses profile %s", ErrWrongProfile, task, tc.Profile)
	}
	if model == "" {
		return nil, nil, fmt.Errorf("hosted model not configured for task %s", task)
	}

	cached = map[string]*db.LLMCall{}
	var uncached []BatchRequest
	var estInputs []string
	for _, it := range items {
		sha := InputHash(it.SystemPrompt, it.UserPrompt)
		if r.Store != nil {
			if hit, ok, err := r.Store.GetLLMCall(ctx, task, model, tc.PromptVersion, sha); err != nil {
				return nil, nil, err
			} else if ok && hit.OK {
				cached[it.CustomID] = hit
				continue
			}
		}
		uncached = append(uncached, BatchRequest{
			CustomID:     it.CustomID,
			Model:        model,
			SystemPrompt: it.SystemPrompt,
			UserPrompt:   it.UserPrompt,
			JSONSchema:   it.JSONSchema,
			MaxTokens:    tc.MaxOutputTokens,
		})
		estInputs = append(estInputs, it.SystemPrompt+"\n"+it.UserPrompt)
	}
	if len(uncached) == 0 {
		return cached, nil, nil
	}

	// Enforce LLM_HOSTED_MAX_USD_PER_MONTH BEFORE submitting (default 0 blocks all submissions).
	est, err := r.Estimate(ctx, task, estInputs, 0)
	if err != nil {
		return cached, nil, err
	}
	if !est.WithinCap {
		return cached, nil, fmt.Errorf("%w: month=$%.4f + est=$%.4f > cap=$%.2f",
			ErrHostedBudgetExceeded, est.CurrentMonthSpendUSD, est.EstimatedUSD, est.MonthlyCapUSD)
	}

	st, err := r.Hosted.Submit(ctx, uncached)
	if err != nil {
		return cached, nil, err
	}
	return cached, st, nil
}

// RecordBatchResults writes completed hosted batch results into llm_calls with exact
// computed batch USD cost and batch_id.
func (r *Router) RecordBatchResults(
	ctx context.Context,
	task, batchID string,
	itemsByID map[string]HostedItem,
	results []BatchResult,
) (map[string]int64, error) {
	tc, model, err := r.TaskRoute(task)
	if err != nil {
		return nil, err
	}
	callIDs := map[string]int64{}
	for _, res := range results {
		it, ok := itemsByID[res.CustomID]
		if !ok {
			continue
		}
		sha := InputHash(it.SystemPrompt, it.UserPrompt)
		cost := r.Prices.ComputeCost(model, res.TokensIn, res.TokensOut)
		bid := batchID
		validJSON := res.Err == "" && len(res.Content) > 0 && json.Valid(res.Content)
		var outJSON json.RawMessage
		if validJSON {
			outJSON = res.Content
		}
		call := db.LLMCall{
			Task:          task,
			Model:         model,
			PromptVersion: tc.PromptVersion,
			InputSHA256:   sha,
			Output:        outJSON,
			OK:            validJSON,
			TokensIn:      res.TokensIn,
			TokensOut:     res.TokensOut,
			Profile:       db.LLMProfileHosted,
			CostUSD:       cost,
			BatchID:       &bid,
		}
		if r.Store != nil {
			id, err := r.Store.UpsertLLMCall(ctx, call)
			if err != nil {
				return callIDs, err
			}
			callIDs[res.CustomID] = id
		}
	}
	return callIDs, nil
}

// CallLocal runs one local vLLM task, enforcing cache, enabled flag, pause flag,
// configured execution window (01:00-07:00), and daily token cap.
func (r *Router) CallLocal(ctx context.Context, task, systemPrompt, userPrompt string, schema map[string]any) (*db.LLMCall, error) {
	tc, model, err := r.TaskRoute(task)
	if err != nil {
		return nil, err
	}
	if tc.Profile != db.LLMProfileLocal {
		return nil, fmt.Errorf("%w: task %s uses profile %s (hosted tasks are batch-only)", ErrWrongProfile, task, tc.Profile)
	}
	sha := InputHash(systemPrompt, userPrompt)
	if r.Store != nil {
		if hit, ok, err := r.Store.GetLLMCall(ctx, task, model, tc.PromptVersion, sha); err != nil {
			return nil, err
		} else if ok && hit.OK {
			return hit, nil
		}
	}
	if !r.Cfg.Enabled {
		return nil, ErrLLMDisabled
	}
	if err := r.checkPaused(ctx); err != nil {
		return nil, err
	}
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	inWin, err := InWindow(now, r.Cfg.Window, r.Cfg.WindowTZ)
	if err != nil {
		return nil, err
	}
	if !inWin {
		return nil, fmt.Errorf("%w (%s %s)", ErrOutsideLocalWindow, r.Cfg.Window, r.Cfg.WindowTZ)
	}
	if r.Cfg.MaxTokensPerDay > 0 && r.Store != nil {
		used, err := r.Store.LocalTokensToday(ctx)
		if err != nil {
			return nil, err
		}
		if used >= int64(r.Cfg.MaxTokensPerDay) {
			return nil, fmt.Errorf("%w: used %d >= %d", ErrLocalDailyBudget, used, r.Cfg.MaxTokensPerDay)
		}
	}
	if model == "" {
		return nil, fmt.Errorf("local model not configured for task %s", task)
	}

	resp, err := r.Local.Complete(ctx, LocalRequest{
		Model:        model,
		SystemPrompt: systemPrompt,
		UserPrompt:   userPrompt,
		JSONSchema:   schema,
		MaxTokens:    tc.MaxOutputTokens,
	})
	if err != nil {
		return nil, err
	}
	if !json.Valid(resp.Content) {
		return nil, fmt.Errorf("local llm returned truncated or invalid JSON (%d bytes)", len(resp.Content))
	}
	call := &db.LLMCall{
		Task:          task,
		Model:         model,
		PromptVersion: tc.PromptVersion,
		InputSHA256:   sha,
		Output:        resp.Content,
		OK:            true,
		TokensIn:      resp.TokensIn,
		TokensOut:     resp.TokensOut,
		Profile:       db.LLMProfileLocal,
		CostUSD:       0,
	}
	if r.Store != nil {
		id, err := r.Store.UpsertLLMCall(ctx, *call)
		if err != nil {
			return nil, err
		}
		call.ID = id
	}
	return call, nil
}
