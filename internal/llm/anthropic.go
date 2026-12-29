// Package llm provides LLM client functionality for various providers.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/internal/llm/metrics"
	appmetrics "github.com/bhodgens/meept/internal/metrics"
)

const (
	anthropicDefaultTimeout = 5 * time.Minute
	anthropicAPIVersion     = "2023-06-01"
	// D4/D8 (leaf 03): anthropicMaxRetries / anthropicRetryBackoff and the
	// 30s retryBackoffMaxDelay cap are gone — both loops take their count
	// from FailurePolicyConfig.ShortRetries (nil-safe default 3,
	// defaultShortRetries in client.go) and their schedule from
	// DefaultBackoffPlan + ParseRetryAfter.
)

// Anthropic HTTP status codes that warrant a retry
var anthropicRetryableStatusCodes = map[int]bool{
	429: true, // Too Many Requests
	500: true, // Internal Server Error
	502: true, // Bad Gateway
	503: true, // Service Unavailable
	504: true, // Gateway Timeout
	529: true, // Overloaded
}

// AnthropicClient implements the Chatter interface for Anthropic's Messages API.
// It provides native support for Anthropic-specific features including extended thinking.
type AnthropicClient struct {
	configMu      sync.RWMutex
	config        *ModelConfig
	budget        *Budget
	httpClient    *http.Client
	logger        *slog.Logger
	metricsStore  *metrics.Store
	tokenCache    ResponseCache
	keyBuilder    *CacheKeyBuilder
	uploadStore   UploadStore
	tokenResolver TokenResolver
	oauthProvider string
	// usageStore is the app-level metrics store (metrics.db). See
	// Client.usageStore.
	usageStore *appmetrics.Store
	// usageGate tracks in-flight recordUsageStore goroutines (issue #226
	// shutdown drain, B-06 race-free counter). See Client.usageGate and
	// usage_gate.go. Lazily created under usageGateMu.
	usageGate   *usageGate
	usageGateMu sync.Mutex
	// quotaMaxWait is the upper bound applied to derived quota waits. Zero
	// falls back to DefaultQuotaMaxWait. See Client.quotaMaxWait.
	quotaMaxWait time.Duration
	// failurePolicy is the injected tree-02 policy config (leaf 03 Task 5):
	// ShortRetries bounds both anthropic retry loops; nil-safe default 3.
	failurePolicy *FailurePolicyConfig
	// sessionAffinity is the injected llm.session_affinity config
	// (session-affinity tree leaf 03). Read by applyAnthropicAffinityHeader
	// on both request-builder paths; nil disables the Anthropic header.
	// Guarded by configMu (set via SetSessionAffinityConfig, read on the
	// request path alongside the config copy).
	sessionAffinity *AffinityConfig
	// toolcheckNames carries the request's offered tool function names
	// (Contract C9, sovereign-router-parity leaf 03) for post-parse
	// tool-call validation. Request-scoped state stamped by buildRequest
	// from opts.tools and read within the same call chain — it never
	// mutates shared client configuration. Empty/nil on a tool-less
	// request: validation skips byte-identically (the offered-empty rule).
	toolcheckNames []string

	// llmCallObserver is the leaf-01 (llm-hop-tracing) seam -- see
	// Client.llmCallObserver. Fired from recordUsageStore's async
	// goroutine; nil = off (SetLLMCallObserver nil-guard). Atomic for the
	// same reason as Client's (bughunt 2026-11-07 infra-fixes F-3).
	llmCallObserver atomic.Pointer[func(appmetrics.LLMCallRecord)]

	// goalResolverSeam is the mission-control-foundation leaf 02 seam
	// (shared with Client, issue #254): when set, recordUsageStore
	// derives the GoalID for a task-attributed call via the injected
	// taskID -> goalID closure. See goal_resolver.go.
	goalResolverSeam
}

// SetGoalResolver attaches the taskID -> goalID resolver used to stamp
// GoalID on llm_calls records (mission-control-foundation leaf 02) --
// same contract as Client.SetGoalResolver: nil-guarded, called from the
// record goroutine OFF the request path, results cached per client.
func (c *AnthropicClient) SetGoalResolver(fn func(taskID string) string) {
	c.setGoalResolver(fn)
}

// llmCallObserverFn loads the attached observer (nil when unset).
func (c *AnthropicClient) llmCallObserverFn() func(appmetrics.LLMCallRecord) {
	if p := c.llmCallObserver.Load(); p != nil {
		return *p
	}
	return nil
}

// SetQuotaMaxWait sets the quota wait upper bound. Nil-receiver safe.
func (c *AnthropicClient) SetQuotaMaxWait(d time.Duration) {
	if c == nil || d <= 0 {
		return
	}
	c.quotaMaxWait = d
}

// SetFailurePolicyConfig injects the tree-02 failure-policy config (leaf 03
// Task 5). Mirrors Client.SetFailurePolicyConfig: nil-safe, and a non-
// positive ShortRetries falls back to the default 3.
func (c *AnthropicClient) SetFailurePolicyConfig(cfg *FailurePolicyConfig) {
	if c == nil {
		return
	}
	if cfg != nil && cfg.ShortRetries <= 0 {
		clone := *cfg
		clone.ShortRetries = defaultShortRetries
		c.failurePolicy = &clone
		return
	}
	c.failurePolicy = cfg
}

// shortRetryBudget returns the loop retry count: the injected config value
// or the nil-safe default (leaf 03 Task 5).
func (c *AnthropicClient) shortRetryBudget() int {
	if c != nil && c.failurePolicy != nil && c.failurePolicy.ShortRetries > 0 {
		return c.failurePolicy.ShortRetries
	}
	return defaultShortRetries
}

// policyCfg resolves the injected policy config or the package defaults.
func (c *AnthropicClient) policyCfg() FailurePolicyConfig {
	if c != nil && c.failurePolicy != nil {
		return *c.failurePolicy
	}
	return FailurePolicyConfig{
		Horizon:      24 * time.Hour,
		BaseThrottle: 30 * time.Second,
		PollFloor:    time.Hour,
	}
}

// quotaDetailFromBody returns a truncated body detail for quota error causes,
// preferring the parsed Anthropic error message when present.
func (c *AnthropicClient) quotaDetailFromBody(respBody []byte) string {
	var anthErr anthropicErrorResponse
	if err := json.Unmarshal(respBody, &anthErr); err == nil && anthErr.Error.Message != "" {
		return anthErr.Error.Message
	}
	bodyStr := string(respBody)
	if len(bodyStr) > 500 {
		bodyStr = bodyStr[:500]
	}
	return bodyStr
}

// AnthropicClientOption is a functional option for configuring an AnthropicClient.
type AnthropicClientOption func(*AnthropicClient)

// WithAnthropicBudget sets the token budget for the client.
func WithAnthropicBudget(budget *Budget) AnthropicClientOption {
	return func(c *AnthropicClient) {
		c.budget = budget
	}
}

// WithAnthropicTokenResolver sets the OAuth token resolver and provider
// name for subscription (Bearer) auth. The resolver takes precedence over
// the static API key. A nil resolver is ignored.
func WithAnthropicTokenResolver(tr TokenResolver, provider string) AnthropicClientOption {
	return func(c *AnthropicClient) {
		if tr != nil {
			c.tokenResolver = tr
			c.oauthProvider = provider
		}
	}
}

// WithAnthropicLogger sets the logger for the client.
func WithAnthropicLogger(logger *slog.Logger) AnthropicClientOption {
	return func(c *AnthropicClient) {
		c.logger = logger
	}
}

// SetUsageStore attaches the app-level metrics store (metrics.db) for
// per-provider/per-agent token accounting. Nil-safe.
func (c *AnthropicClient) SetUsageStore(store *appmetrics.Store) {
	if c == nil || store == nil {
		return
	}
	c.usageStore = store
}

// DrainUsageStores waits for in-flight recordUsageStore goroutines to
// finish their llm_calls ledger writes, bounded by ctx (issue #226).
// Nil-safe and cheap when nothing is in flight. recordUsageStore arms
// the client's usageGate through trackUsageRecord (usage_gate.go); the
// drain only waits it down. The gate has no Add/Wait ordering
// constraint — a record created DURING the wait increments the same
// counter, so the wait extends and the record is captured — never
// orphaned. The second wait below is a belt-and-braces re-check after
// a ctx-canceled first pass, not a two-phase barrier.
func (c *AnthropicClient) DrainUsageStores(ctx context.Context) {
	if c == nil {
		return
	}
	c.waitForUsageRecordsLocked(ctx)
	if ctx.Err() != nil {
		return
	}
	c.waitForUsageRecordsLocked(ctx)
}

// usageGateFor lazily creates the client's usage gate. Created under
// usageGateMu so a concurrent drain + first record cannot lose the
// initialization race.
func (c *AnthropicClient) usageGateFor() *usageGate {
	c.usageGateMu.Lock()
	defer c.usageGateMu.Unlock()
	if c.usageGate == nil {
		c.usageGate = newUsageGate()
	}
	return c.usageGate
}

// waitForUsageRecordsLocked is the Anthropic twin of
// Client.waitForUsageRecords (B-06 race-free usageGate — see
// usage_gate.go).
func (c *AnthropicClient) waitForUsageRecordsLocked(ctx context.Context) {
	c.usageGateFor().waitBounded(ctx)
}

// trackUsageRecord is the Anthropic Add-path gate — see
// Client.trackUsageRecord: returns the decrement func the record
// goroutine MUST defer. Nil-safe (returns a no-op).
func (c *AnthropicClient) trackUsageRecord() func() {
	if c == nil {
		return func() {}
	}
	return c.usageGateFor().add()
}

// WithAnthropicTimeout sets the HTTP timeout for the client.
func WithAnthropicTimeout(timeout time.Duration) AnthropicClientOption {
	return func(c *AnthropicClient) {
		c.httpClient.Timeout = timeout
	}
}

// WithAnthropicMetricsStore sets the metrics store for the client.
func WithAnthropicMetricsStore(store *metrics.Store) AnthropicClientOption {
	return func(c *AnthropicClient) {
		c.metricsStore = store
	}
}

// WithAnthropicTokenCache sets the token cache for the Anthropic client.
func WithAnthropicTokenCache(cache ResponseCache) AnthropicClientOption {
	return func(c *AnthropicClient) {
		if cache != nil {
			c.tokenCache = cache
			c.keyBuilder = NewCacheKeyBuilder(true) // Enable file-aware caching
		}
	}
}

// WithAnthropicUploadStore sets the upload store for resolving image file references.
func WithAnthropicUploadStore(store UploadStore) AnthropicClientOption {
	return func(c *AnthropicClient) {
		if store != nil {
			c.uploadStore = store
		}
	}
}

// NewAnthropicClient creates a new Anthropic API client.
func NewAnthropicClient(config *ModelConfig, opts ...AnthropicClientOption) *AnthropicClient {
	if config == nil {
		config = &ModelConfig{}
	}
	c := &AnthropicClient{
		config: config,
		httpClient: &http.Client{
			Timeout: anthropicDefaultTimeout,
		},
		logger: slog.Default(),
	}

	for _, opt := range opts {
		opt(c)
	}

	return c
}

// anthropicRequestURL constructs the request URL honoring provider quirks.
// cfg is the effective config for the call (withRequestModelOverride
// output): the Bedrock model path uses the request-scoped ModelID, and the
// provider-specific suffix rules key off the request-scoped ProviderID.
// Bedrock uses /model/{modelId}/invoke[_with_response_stream]; all others
// use {baseURL}/v1/messages. OpenRouter and similar providers whose BaseURL
// already ends in /v1 have that suffix stripped to avoid a doubled /v1/v1/.
func (c *AnthropicClient) anthropicRequestURL(cfg *ModelConfig, streaming bool) string {
	base := strings.TrimSuffix(cfg.BaseURL, "/")
	if cfg.ProviderID == ProviderIDBedrock {
		suffix := "invoke"
		if streaming {
			// Hyphenated form per the Bedrock InvokeModelWithResponseStream
			// REST route (the underscored variant does not exist).
			suffix = "invoke-with-response-stream"
		}
		// url.PathEscape preserves ':' (valid pchar per RFC 3986) so
		// "anthropic.claude-sonnet-4-6-v2:0" round-trips correctly.
		return base + "/model/" + url.PathEscape(cfg.ModelID) + "/" + suffix
	}
	// OpenRouter and other OpenAI-compatible gateways expose Anthropic
	// behind /api/v1; strip a trailing /v1 so appending /v1/messages
	// doesn't yield /v1/v1/messages.
	base = strings.TrimSuffix(base, "/v1")
	return base + "/v1/messages"
}

// recordUsageStore appends one completed call to the app-level metrics
// store (metrics.db llm_calls + model_performance). No-op without a store
// or observer. cfg is the EFFECTIVE config for the call: after a
// request-scoped selection (WithModelOverride user directive /
// WithResolvedModel alias resolution) it names the provider/model that
// actually served the call, not the client's configured default.
//
// Leaf 01 (llm-hop-tracing): chatOpts.traceID (WithTraceID) rides into the
// record verbatim and a missing span ID mints per call (trace identity is
// per-turn, span identity per-call) -- see Client.recordUsageStore.
//
// Leaf 02 (mission-control-foundation, issue #254): the record also carries
// cost_usd / task_id / goal_id, mirroring Client.recordUsageStore. CostUSD
// is resp.CostUSD (every success site prices it from the effective config's
// per-million prices right before this call; nil resp / error path = 0).
// TaskID is chatOpts.taskID verbatim ("" when nil chatOpts); GoalID derives
// via the SetGoalResolver seam (cached, bounded); nil resolver -> "". The
// goal resolution runs in the async record goroutine, never on the request
// path.
func (c *AnthropicClient) recordUsageStore(cfg *ModelConfig, usage TokenUsage, isErr bool, errMsg string, latencyMs int64, chatOpts *chatOptions, resp *Response) {
	traceID, spanID := traceScopeOf(chatOpts)
	// TTFT (llm-serving-tiers leaf 04): captured from the request-scoped
	// first-delta state; -1 on non-streaming calls, cache hits, and
	// errors (nothing armed the clock or no delta ever arrived).
	ttftMs := ttftMS(chatOpts)
	// Serving-tier attribution (llm-serving-tiers TIER-1), same
	// extraction as Client.recordUsageStore; nil response = error path /
	// tier feature off → disabled-path defaults ("" / false / -1).
	tier, tierDegraded, tierDepth := tierMetadataFromResponse(resp)
	observer := c.llmCallObserverFn()
	if c.usageStore == nil && observer == nil {
		return
	}
	done := c.trackUsageRecord()
	// Task attribution is a chatOptions read (request-scoped, safe here).
	recordedTaskID := ""
	if chatOpts != nil {
		recordedTaskID = chatOpts.taskID
	}
	// The response's stamped CostUSD (every success site prices it from
	// the effective config just before this call); nil resp / error path
	// = 0.
	recordedCostUSD := 0.0
	if resp != nil && resp.CostUSD > 0 {
		recordedCostUSD = resp.CostUSD
	}
	// Tool-schema provenance (session-fidelity C-C3): stamped by WithTools
	// from the exact slice offered to the model; empty/no tools = ("", 0,
	// nil) and no blob is stored.
	recordedToolsetHash, recordedToolsetCount, recordedToolsetJSON := toolsetProvenanceOf(chatOpts)
	ctxScopeSession := callScopeSessionFromChatOpts(chatOpts)
	recordedGoalID := goalIDFromChatOpts(chatOpts)
	// Cost provenance (session-fidelity C-D3): list-price estimate on a
	// priced success, unpriced/none on a no-price model, unknown/none on
	// errors and unknown models.
	recordedModelID := ""
	recordedProviderID := ""
	if cfg != nil {
		recordedProviderID = cfg.ProviderID
		recordedModelID = cfg.ModelID
	}
	recordedCostStatus, recordedCostSource := costProvenanceForRecord(isErr, recordedModelID, resp, recordedCostUSD)
	//nolint:gosec // goroutine outlives request context
	go func() {
		defer done()
		agentID := ""
		sessionID := ""
		providerID, modelID := recordedProviderID, recordedModelID
		if chatOpts != nil {
			agentID = chatOpts.agentID
			sessionID = chatOpts.sessionID
		}
		sessionID = c.canonicalAttributionSession(sessionID, ctxScopeSession)
		if recordedGoalID == "" {
			recordedGoalID = c.resolveGoalID(recordedTaskID)
		}
		record := appmetrics.LLMCallRecord{
			Timestamp:           time.Now(),
			Provider:            providerID,
			ModelID:             modelID,
			AgentID:             agentID,
			SessionID:           sessionID,
			TokensSent:          usage.PromptTokens,
			TokensRecv:          usage.CompletionTokens,
			TokensCached:        usage.CachedTokens,
			CacheCreationTokens: usage.CacheCreationTokens,
			IsError:             isErr,
			ErrorMessage:        errMsg,
			LatencyMs:           latencyMs,
			TTFTMS:              ttftMs,
			LLMTier:             tier,
			LLMTierDegraded:     tierDegraded,
			LLMTierDepth:        tierDepth,
			TraceID:             traceID,
			SpanID:              spanID,
			CostUSD:             recordedCostUSD,
			TaskID:              recordedTaskID,
			// Goal attribution: explicit/context goal wins; otherwise
			// derive from the task via the injected resolver (cached).
			GoalID:      recordedGoalID,
			ToolsetHash: recordedToolsetHash,
			ToolCount:   recordedToolsetCount,
			CostStatus:  recordedCostStatus,
			CostSource:  recordedCostSource,
		}
		if c.usageStore != nil {
			persistToolsetBlob(c.usageStore, c.logger, recordedToolsetHash, recordedToolsetJSON, recordedToolsetCount)
			c.usageStore.RecordLLMCall(record)
		}
		if observer != nil {
			observer(record)
		}
	}()
}

// SetLLMCallObserver attaches the llm-hop-tracing observer seam (leaf 01)
// on the Anthropic client -- same contract as Client.SetLLMCallObserver:
// nil-guarded, fired from recordUsageStore's async goroutine, never blocks
// the request path.
func (c *AnthropicClient) SetLLMCallObserver(fn func(appmetrics.LLMCallRecord)) {
	if c == nil || fn == nil {
		return
	}
	c.llmCallObserver.Store(&fn)
}

// recordRefusalBudget charges a REFUSED call's provider-reported usage to the
// scoped budget, mirroring the success path's RecordUsageWithScope +
// RecordCostWithScope shape. Before the scopes-3 audit fix the refusal
// early-exit branch ledgered llm_calls but skipped the budget entirely — a
// refused call consumed tokens yet never billed them. Priced at the SERVING
// model's rates (cfg — the effective config for the call); nil budget is a
// no-op (typed-nil guard).
func (c *AnthropicClient) recordRefusalBudget(refusal *RefusalError, cfg *ModelConfig, chatOpts *chatOptions) {
	if c.budget == nil || refusal == nil {
		return
	}
	taskID, sessionID := "", ""
	if chatOpts != nil {
		taskID = chatOpts.taskID
		sessionID = chatOpts.sessionID
	}
	c.budget.RecordUsageWithScope(refusal.Usage, taskID, sessionID)
	if costUSD := refusalCostUSD(refusal.Usage, cfg); costUSD > 0 {
		c.budget.RecordCostWithScope(CostRecord{
			Timestamp:        time.Now(),
			CostUSD:          costUSD,
			PromptTokens:     refusal.Usage.PromptTokens,
			CompletionTokens: refusal.Usage.CompletionTokens,
		}, taskID, sessionID)
	}
}

// Chat sends a chat completion request to Anthropic's Messages API.
func (c *AnthropicClient) Chat(ctx context.Context, messages []ChatMessage, opts ...ChatOption) (*Response, error) {
	// Capture config under lock to avoid race with SwitchModel
	c.configMu.RLock()
	cfg := c.config
	c.configMu.RUnlock()
	chatOpts := &chatOptions{
		temperature:   cfg.Temperature,
		maxTokens:     cfg.MaxTokens,
		topP:          cfg.TopP,
		stopSequences: cfg.StopSequences,
		// Note: Anthropic doesn't support frequency_penalty or presence_penalty
	}
	for _, opt := range opts {
		opt(chatOpts)
	}
	applyCallScope(ctx, chatOpts)
	// Leaf 01 (llm-hop-tracing): wall-clock start for the llm_calls
	// latency stamp -- spans the whole retry loop, not one HTTP hop.
	start := time.Now()

	// Request-scoped model selection (precedence: USER directive
	// WithModelOverride > alias resolution WithResolvedModel > this
	// client's configured default). The effective config is a per-request
	// COPY — the client's stored config is never mutated (the selection is
	// per-turn, and the client may be shared by concurrent sessions).
	effCfg := withRequestModelOverride(cfg, chatOpts)

	// Check cache
	if c.tokenCache != nil && c.keyBuilder != nil {
		cacheKey := c.keyBuilder.Build("", effCfg.ModelID, messages)
		if cached, found := c.tokenCache.Get(ctx, cacheKey); found {
			return cacheHitResponse(cached.Response), nil
		}
	}

	if c.budget != nil {
		result := c.budget.CheckBudgetWithScope(chatOpts.taskID, chatOpts.sessionID)
		if result.Exceeded {
			return nil, &BudgetExceededError{
				Message: result.Reason.Message(result.Used, result.Limit),
				Reason:  result.Reason,
				Used:    result.Used,
				Limit:   result.Limit,
			}
		}
		if err := c.budget.WaitForRateLimit(ctx); err != nil {
			return nil, err
		}
	}

	// Build Anthropic API request. effCfg supplies the wire model: a
	// request-scoped selection (user directive or alias resolution) names
	// the model that must serve THIS call.
	reqBody, err := c.buildRequest(effCfg, messages, chatOpts, false)
	if err != nil {
		return nil, &ClientError{Message: "failed to build request", Cause: err}
	}

	var lastErr error

	// D4 (leaf 03): classify-first policy engine, identical shape to the
	// openai loops. Quota exits immediately (quota-reset-resilience
	// contract 1, placement unchanged); throttle retries within the short
	// budget and escalates to ThrottleBackoffError; server errors keep the
	// bounded retry + ClientError shape; fatal returns immediately.
	shortRetries := c.shortRetryBudget()
	now := time.Now()
	plan := DefaultBackoffPlan(FailureThrottle, now, c.policyCfg())

	for attempt := 1; attempt <= shortRetries; attempt++ {
		resp, err := c.doRequest(ctx, reqBody, effCfg, chatOpts.sessionID)
		if err != nil {
			// Refusal errors never re-enter the short-retry loop: the
			// serving model declined by policy — retrying the SAME model
			// cannot change the verdict. Bughunt F12: ledger the refused
			// call's provider-reported usage BEFORE surfacing the refusal
			// (the non-streaming doRequest site stamps refusal.Usage but
			// has no chatOpts for the llm_calls ledger).
			if refusal, ok := errors.AsType[*RefusalError](err); ok {
				c.recordUsageStore(effCfg, refusal.Usage, true, "model refusal", time.Since(start).Milliseconds(), chatOpts, nil)
				c.recordRefusalBudget(refusal, effCfg, chatOpts)
				return nil, err
			}

			// Quota errors never re-enter the short-retry loop: the window
			// is hours, not seconds. Return immediately (quota-reset-
			// resilience contract 1).
			if _, ok := errors.AsType[*QuotaResetError](err); ok {
				return nil, err
			}

			// Context-overflow errors never re-enter the short-retry loop
			// (F-A1): the payload must be trimmed, not re-sent.
			if _, ok := errors.AsType[*ContextOverflowError](err); ok {
				return nil, err
			}

			// Empty-completion classification (parity with the openai
			// Chat loop, internal/llm/AGENTS.md): a 200-OK body with
			// blank/whitespace content and no tool_use block is a
			// provider FLAKE — Classify(0) returns FailureNone and would
			// otherwise surface it with no retry. Re-dispatch IMMEDIATELY
			// within the short budget (no plan sleep: a blank body is not a
			// rate-limit window) and return the BARE sentinel on
			// exhaustion so the agent loop's generic branch records the
			// alias failure and rotation lands on the local fallback.
			// Refusal/quota/overflow early-exits above keep precedence.
			if errors.Is(err, ErrEmptyResponse) {
				lastErr = err
				c.logger.Warn("Empty completion, retrying",
					"provider", effCfg.ProviderID,
					"model", effCfg.ModelID,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				if attempt < shortRetries {
					// Leaf 10 (C5): retried transient failure — record.
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						effCfg.ProviderID, effCfg.ModelID, errorTypeEmptyResponse, err, attempt)
					continue
				}
				// Ledger the burned blank completions (every 200-OK
				// attempt carried a real prompt).
				c.recordUsageStore(effCfg, TokenUsage{}, true, ErrEmptyResponse.Message, time.Since(start).Milliseconds(), chatOpts, nil)
				return nil, err
			}

			// D4/D7: classify FIRST. The request layer already resolved
			// quota shapes (rate_limit_error / quota_exceeded / 402) to
			// QuotaResetError, so a surviving error is a bare throttle or
			// server error.
			status, header := errorStatusAndHeader(err)
			verdict := Classify(status, header, nil, time.Now())

			switch verdict.Class {
			case FailureThrottle:
				// Short-horizon retries honoring the server schedule
				// (ParseRetryAfter over the plan step, capped by the plan);
				// exhaustion escalates to ThrottleBackoffError (D4/D8).
				lastErr = err
				c.logger.Warn("Retryable throttle",
					"status", status,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				if attempt < shortRetries {
					// Leaf 10 (C5): retry scheduled — one error_records
					// row per retried transient failure (not per request,
					// not on success/exhaustion).
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						effCfg.ProviderID, effCfg.ModelID, verdict.Reason, err, attempt)
					wait := shortThrottleSleep(header, plan, time.Now(), attempt-1)
					if rlErr, ok := errors.AsType[*RateLimitError](err); ok && rlErr.RetryAfter > 0 && rlErr.RetryAfter < wait {
						// Parity with the legacy loop: a smaller
						// server-suggested wait is honored.
						wait = rlErr.RetryAfter
					}
					c.logger.Debug("Retry backoff", "attempt", attempt, "sleep", wait)
					select {
					case <-time.After(wait):
						continue
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return nil, &ThrottleBackoffError{
					ProviderID: effCfg.ProviderID,
					ModelID:    effCfg.ModelID,
					RetryAt:    plan.NextAttempt(time.Now(), attempt, errorRetryAt(err)),
					Attempt:    attempt,
					Cause:      err,
				}
			case FailureServerError:
				// Bounded retries via the plan; give up → the historical
				// ClientError shape (leaf Notes).
				lastErr = err
				c.logger.Warn("Retryable server error",
					"status", status,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				if attempt < shortRetries {
					// Leaf 10 (C5): retry scheduled — record the retried
					// server error once.
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						effCfg.ProviderID, effCfg.ModelID, verdict.Reason, err, attempt)
					wait := shortThrottleSleep(nil, plan, time.Now(), attempt-1)
					c.logger.Debug("Retry backoff", "attempt", attempt, "sleep", wait)
					select {
					case <-time.After(wait):
						continue
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				continue
			default:
				// FailureFatal and anything unclassifiable: return
				// immediately (existing behavior). Still ledger one
				// failure-shaped row (C-D3: error => unknown/none).
				c.recordUsageStore(effCfg, TokenUsage{}, true, err.Error(), time.Since(start).Milliseconds(), chatOpts, nil)
				return nil, err
			}
		}

		// Dollars charged for THIS response (same per-million prices the
		// budget/metrics rows below record); zero when prices are
		// unconfigured. Stamped on EVERY success so the response carries
		// its cost even when no budget or metrics store is wired.
		stampResponseCost(resp, effCfg)

		// Per-provider/per-agent token accounting (metrics.db llm_calls).
		c.recordUsageStore(effCfg, resp.Usage, false, "", time.Since(start).Milliseconds(), chatOpts, resp)

		if c.budget != nil {
			c.budget.RecordUsageWithScope(resp.Usage, chatOpts.taskID, chatOpts.sessionID)
			// Record cost with scope if model pricing is available
			if effCfg != nil {
				costUSD := float64(resp.Usage.PromptTokens)*effCfg.CostPerMillionInput/1_000_000 + float64(resp.Usage.CompletionTokens)*effCfg.CostPerMillionOutput/1_000_000
				if costUSD > 0 {
					c.budget.RecordCostWithScope(CostRecord{
						Timestamp:        time.Now(),
						CostUSD:          costUSD,
						PromptTokens:     resp.Usage.PromptTokens,
						CompletionTokens: resp.Usage.CompletionTokens,
					}, chatOpts.taskID, chatOpts.sessionID)
				}
			}
		}

		// Store in cache
		if c.tokenCache != nil && c.keyBuilder != nil {
			cacheKey := c.keyBuilder.Build("", effCfg.ModelID, messages)
			c.tokenCache.Put(ctx, cacheKey, resp)
		}

		return resp, nil
	}

	// D8 exhaustion cap: throttle escalations already returned
	// ThrottleBackoffError above; reaching here means the remaining retries
	// were server errors — the historical ClientError shape stands.
	allFailed := &ClientError{
		Message: fmt.Sprintf("All %d attempts failed", shortRetries),
		Cause:   lastErr,
	}
	c.recordUsageStore(effCfg, TokenUsage{}, true, allFailed.Message, time.Since(start).Milliseconds(), chatOpts, nil)
	return nil, allFailed
}

// ChatWithProgress sends a chat completion request with progress reporting.
// It emits ProgressStageThinking events during extended thinking phases.
func (c *AnthropicClient) ChatWithProgress(ctx context.Context, messages []ChatMessage, progress ProgressCallback, opts ...ChatOption) (*Response, error) {
	reportProgress := func(stage ProgressStage, detail string) {
		if progress == nil {
			return
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					c.logger.Warn("Progress callback panicked", "stage", stage, "panic", r)
				}
			}()
			progress(stage, detail)
		}()
	}

	// Capture config under lock to avoid race with SwitchModel
	c.configMu.RLock()
	cfg := c.config
	c.configMu.RUnlock()

	reportProgress(ProgressStageStarting, "Starting Anthropic request...")

	chatOpts := &chatOptions{
		temperature:   cfg.Temperature,
		maxTokens:     cfg.MaxTokens,
		topP:          cfg.TopP,
		stopSequences: cfg.StopSequences,
		// Note: Anthropic doesn't support frequency_penalty or presence_penalty
	}
	for _, opt := range opts {
		opt(chatOpts)
	}
	applyCallScope(ctx, chatOpts)
	// Leaf 01 (llm-hop-tracing): wall-clock start for the llm_calls
	// latency stamp -- spans the whole retry loop, not one HTTP hop.
	start := time.Now()

	// Request-scoped model selection (same precedence chain as Chat):
	// user directive > alias resolution > configured default; per-request
	// copy, stored config untouched.
	effCfg := withRequestModelOverride(cfg, chatOpts)

	// Check cache
	if c.tokenCache != nil && c.keyBuilder != nil {
		cacheKey := c.keyBuilder.Build("", effCfg.ModelID, messages)
		if cached, found := c.tokenCache.Get(ctx, cacheKey); found {
			reportProgress(ProgressStageDone, "Cache hit")
			return cacheHitResponse(cached.Response), nil
		}
	}

	if c.budget != nil {
		reportProgress(ProgressStageStarting, "Checking token budget...")
		result := c.budget.CheckBudgetWithScope(chatOpts.taskID, chatOpts.sessionID)
		if result.Exceeded {
			return nil, &BudgetExceededError{
				Message: result.Reason.Message(result.Used, result.Limit),
				Reason:  result.Reason,
				Used:    result.Used,
				Limit:   result.Limit,
			}
		}

		reportProgress(ProgressStageStarting, "Waiting for rate limit...")
		if err := c.budget.WaitForRateLimit(ctx); err != nil {
			return nil, err
		}
	}

	// Build Anthropic API request with streaming enabled for progress.
	// effCfg supplies the wire model (request-scoped selection; see Chat).
	reqBody, err := c.buildRequest(effCfg, messages, chatOpts, true)
	if err != nil {
		return nil, &ClientError{Message: "failed to build request", Cause: err}
	}

	if len(chatOpts.tools) > 0 {
		reportProgress(ProgressStageToolCall, fmt.Sprintf("Request includes %d tools", len(chatOpts.tools)))
	}

	// Check if model supports extended thinking
	supportsExtendedThinking := cfg.HasCapability("extended_thinking")
	if supportsExtendedThinking {
		reportProgress(ProgressStageThinking, "Model supports extended thinking")
	}

	var lastErr error

	// D4 (leaf 03): classify-first policy engine, identical shape to the
	// anthropic non-streaming loop. Streaming subtlety: the pre-first-token
	// gating is preserved exactly — doStreamingRequest only returns HTTP-
	// status errors before parseStreamingResponse runs, so a throttle that
	// survived the short retries surfaces as ThrottleBackoffError only
	// when no tokens flowed; a mid-stream failure returns its own error.
	shortRetries := c.shortRetryBudget()
	now := time.Now()
	plan := DefaultBackoffPlan(FailureThrottle, now, c.policyCfg())

	for attempt := 1; attempt <= shortRetries; attempt++ {
		if attempt > 1 {
			reportProgress(ProgressStageThinking, fmt.Sprintf("Retry attempt %d/%d...", attempt, shortRetries))
		} else {
			reportProgress(ProgressStageThinking, "Model is thinking...")
		}

		// TTFT clock arm (llm-serving-tiers leaf 04): dispatch instant of
		// THIS attempt, refreshed per short-retry so the number measures
		// the serving attempt's first-token wait. First text delta captures.
		// Capture state resets with the clock (stale-pair fix shared with
		// the OpenAI-compatible client; bughunt 2026-11-06 llm-daemon F-2).
		chatOpts.ttftStart = time.Now()
		chatOpts.ttftCaptured = false
		chatOpts.ttftFirstDelta = time.Time{}
		resp, err := c.doStreamingRequest(ctx, reqBody, effCfg, reportProgress, chatOpts.sessionID, chatOpts)
		if err != nil {
			// Refusal errors never re-enter the short-retry loop: the
			// serving model declined by policy — retrying the SAME model
			// cannot change the verdict. Bughunt F12: ledger the refused
			// call's provider-reported usage BEFORE surfacing the refusal.
			if refusal, ok := errors.AsType[*RefusalError](err); ok {
				c.recordUsageStore(effCfg, refusal.Usage, true, "model refusal", time.Since(start).Milliseconds(), chatOpts, nil)
				c.recordRefusalBudget(refusal, effCfg, chatOpts)
				reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", err))
				return nil, err
			}

			// Quota errors never re-enter the short-retry loop (streaming
			// path): hours-scale window, return immediately.
			if _, ok := errors.AsType[*QuotaResetError](err); ok {
				reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", err))
				return nil, err
			}

			// Context-overflow errors never re-enter the short-retry loop
			// (F-A1, streaming path): the payload must be trimmed, not
			// re-sent.
			if _, ok := errors.AsType[*ContextOverflowError](err); ok {
				reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", err))
				return nil, err
			}

			// Empty-completion classification (streaming twin of the
			// non-streaming branch above; internal/llm/AGENTS.md): a
			// clean stream with no text, no tool_use and no thinking
			// answer is the provider flake — bounded immediate
			// re-dispatch, BARE sentinel on exhaustion so the alias
			// failure path classifies it as empty.
			if errors.Is(err, ErrEmptyResponse) {
				lastErr = err
				c.logger.Warn("Empty completion, retrying (stream)",
					"provider", effCfg.ProviderID,
					"model", effCfg.ModelID,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				if attempt < shortRetries {
					// Leaf 10 (C5): retried transient failure — record.
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						effCfg.ProviderID, effCfg.ModelID, errorTypeEmptyResponse, err, attempt)
					continue
				}
				c.recordUsageStore(effCfg, TokenUsage{}, true, ErrEmptyResponse.Message, time.Since(start).Milliseconds(), chatOpts, nil)
				reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", err))
				return nil, err
			}

			// D4/D7: classify FIRST (quota already peeled off above).
			status, header := errorStatusAndHeader(err)
			verdict := Classify(status, header, nil, time.Now())

			switch verdict.Class {
			case FailureThrottle:
				// Short-horizon retries honoring the server schedule;
				// exhaustion escalates to ThrottleBackoffError (D4/D8).
				lastErr = err
				c.logger.Warn("Retryable throttle",
					"status", status,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				if attempt < shortRetries {
					// Leaf 10 (C5): retry scheduled — one error_records
					// row per retried transient failure (not per request,
					// not on success/exhaustion).
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						effCfg.ProviderID, effCfg.ModelID, verdict.Reason, err, attempt)
					wait := shortThrottleSleep(header, plan, time.Now(), attempt-1)
					if rlErr, ok := errors.AsType[*RateLimitError](err); ok && rlErr.RetryAfter > 0 && rlErr.RetryAfter < wait {
						// Parity with the legacy loop: a smaller
						// server-suggested wait is honored.
						wait = rlErr.RetryAfter
					}
					c.logger.Debug("Retry backoff", "attempt", attempt, "sleep", wait)
					select {
					case <-time.After(wait):
						continue
					case <-ctx.Done():
						reportProgress(ProgressStageDone, "Request cancelled")
						return nil, ctx.Err()
					}
				}
				reportProgress(ProgressStageDone, "Throttled: parked for backoff")
				return nil, &ThrottleBackoffError{
					ProviderID: effCfg.ProviderID,
					ModelID:    effCfg.ModelID,
					RetryAt:    plan.NextAttempt(time.Now(), attempt, errorRetryAt(err)),
					Attempt:    attempt,
					Cause:      err,
				}
			case FailureServerError:
				// Bounded retries via the plan; give up → the historical
				// ClientError shape (leaf Notes).
				lastErr = err
				c.logger.Warn("Retryable server error",
					"status", status,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				if attempt < shortRetries {
					// Leaf 10 (C5): retry scheduled — record the retried
					// server error once.
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						effCfg.ProviderID, effCfg.ModelID, verdict.Reason, err, attempt)
					wait := shortThrottleSleep(nil, plan, time.Now(), attempt-1)
					c.logger.Debug("Retry backoff", "attempt", attempt, "sleep", wait)
					select {
					case <-time.After(wait):
						continue
					case <-ctx.Done():
						reportProgress(ProgressStageDone, "Request cancelled")
						return nil, ctx.Err()
					}
				}
				continue
			default:
				// FailureFatal and anything unclassifiable: return
				// immediately (existing behavior). Still ledger one
				// failure-shaped row (C-D3: error => unknown/none).
				c.recordUsageStore(effCfg, TokenUsage{}, true, err.Error(), time.Since(start).Milliseconds(), chatOpts, nil)
				reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", err))
				return nil, err
			}
		}

		// Dollars charged for THIS streamed response (same per-million
		// prices the budget/metrics rows below record); zero when prices
		// are unconfigured. Stamped on EVERY success.
		stampResponseCost(resp, effCfg)

		reportProgress(ProgressStageStreaming, "Receiving response...")

		// Per-provider/per-agent token accounting (metrics.db llm_calls).
		c.recordUsageStore(effCfg, resp.Usage, false, "", time.Since(start).Milliseconds(), chatOpts, resp)

		if c.budget != nil {
			c.budget.RecordUsageWithScope(resp.Usage, chatOpts.taskID, chatOpts.sessionID)
			// Record cost with scope if model pricing is available
			if effCfg != nil {
				costUSD := float64(resp.Usage.PromptTokens)*effCfg.CostPerMillionInput/1_000_000 + float64(resp.Usage.CompletionTokens)*effCfg.CostPerMillionOutput/1_000_000
				if costUSD > 0 {
					c.budget.RecordCostWithScope(CostRecord{
						Timestamp:        time.Now(),
						CostUSD:          costUSD,
						PromptTokens:     resp.Usage.PromptTokens,
						CompletionTokens: resp.Usage.CompletionTokens,
					}, chatOpts.taskID, chatOpts.sessionID)
				}
			}
		}

		// Store in cache
		if c.tokenCache != nil && c.keyBuilder != nil {
			cacheKey := c.keyBuilder.Build("", effCfg.ModelID, messages)
			c.tokenCache.Put(ctx, cacheKey, resp)
		}

		if resp.HasToolCalls() {
			reportProgress(ProgressStageToolCall, fmt.Sprintf("Response contains %d tool calls", len(resp.ToolCalls)))
		}

		reportProgress(ProgressStageDone, fmt.Sprintf("Complete: %d tokens", resp.Usage.TotalTokens))

		return resp, nil
	}

	reportProgress(ProgressStageDone, fmt.Sprintf("Failed after %d attempts", shortRetries))
	allFailed := &ClientError{
		Message: fmt.Sprintf("All %d attempts failed", shortRetries),
		Cause:   lastErr,
	}
	c.recordUsageStore(effCfg, TokenUsage{}, true, allFailed.Message, time.Since(start).Milliseconds(), chatOpts, nil)
	return nil, allFailed
}

// Anthropic API request structures

// anthropicCacheControl marks a content block for prompt caching.
type anthropicCacheControl struct {
	Type string `json:"type"` // "ephemeral"
}

// anthropicSystemBlock is a single block in the system prompt array. When
// CacheControl is set, Anthropic caches the prefix up to and including this
// block.
type anthropicSystemBlock struct {
	Type         string                 `json:"type"` // "text"
	Text         string                 `json:"text"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicRequest struct {
	Model         string                 `json:"model"`
	MaxTokens     int                    `json:"max_tokens"`
	System        string                 `json:"-"` // marshaled via MarshalJSON
	SystemBlocks  []anthropicSystemBlock `json:"-"` // marshaled via MarshalJSON
	Messages      []anthropicMessage     `json:"messages"`
	Tools         []anthropicTool        `json:"tools,omitempty"`
	Temperature   *float64               `json:"temperature,omitempty"`
	TopP          *float64               `json:"top_p,omitempty"`
	StopSequences []string               `json:"stop_sequences,omitempty"`
	Stream        bool                   `json:"stream,omitempty"`
	// AnthropicVersion is Bedrock-only: the API version travels in-band
	// ("bedrock-2023-05-31") rather than as the anthropic-version header.
	AnthropicVersion string `json:"anthropic_version,omitempty"`
	// Extended thinking configuration
	Thinking *anthropicThinkingConfig `json:"thinking,omitempty"`
}

// MarshalJSON implements custom marshaling so that the system field is emitted
// as either a plain string (System) or an array of content blocks
// (SystemBlocks), matching the Anthropic API's polymorphic system parameter.
func (r *anthropicRequest) MarshalJSON() ([]byte, error) {
	type requestAlias struct {
		Model            string                   `json:"model"`
		MaxTokens        int                      `json:"max_tokens"`
		System           json.RawMessage          `json:"system,omitempty"`
		Messages         []anthropicMessage       `json:"messages"`
		Tools            []anthropicTool          `json:"tools,omitempty"`
		Temperature      *float64                 `json:"temperature,omitempty"`
		TopP             *float64                 `json:"top_p,omitempty"`
		StopSequences    []string                 `json:"stop_sequences,omitempty"`
		Stream           bool                     `json:"stream,omitempty"`
		AnthropicVersion string                   `json:"anthropic_version,omitempty"`
		Thinking         *anthropicThinkingConfig `json:"thinking,omitempty"`
	}

	a := requestAlias{
		Model:            r.Model,
		MaxTokens:        r.MaxTokens,
		Messages:         r.Messages,
		Tools:            r.Tools,
		Temperature:      r.Temperature,
		TopP:             r.TopP,
		StopSequences:    r.StopSequences,
		Stream:           r.Stream,
		AnthropicVersion: r.AnthropicVersion,
		Thinking:         r.Thinking,
	}

	if len(r.SystemBlocks) > 0 {
		raw, err := json.Marshal(r.SystemBlocks)
		if err != nil {
			return nil, fmt.Errorf("marshal system blocks: %w", err)
		}
		a.System = raw
	} else if r.System != "" {
		raw, err := json.Marshal(r.System)
		if err != nil {
			return nil, fmt.Errorf("marshal system string: %w", err)
		}
		a.System = raw
	}

	return json.Marshal(a)
}

type anthropicThinkingConfig struct {
	Type         string `json:"type"`
	BudgetTokens *int   `json:"budget_tokens,omitempty"`
}

type anthropicMessage struct {
	Role    string             `json:"role"`
	Content []anthropicContent `json:"content"`
}

type anthropicContent struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	// For tool results
	ToolUseID string `json:"tool_use_id,omitempty"`
	IsError   bool   `json:"is_error,omitempty"`
	Content   string `json:"content,omitempty"`
	// For tool use
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// For images
	Source *anthropicImageSource `json:"source,omitempty"`
}

// anthropicImageSource holds base64-encoded image data for the Anthropic API.
type anthropicImageSource struct {
	Type      string `json:"type"`       // "base64"
	MediaType string `json:"media_type"` // "image/png", etc.
	Data      string `json:"data"`       // base64-encoded image bytes
}

type anthropicTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

// Anthropic API response structures

type anthropicResponse struct {
	ID           string                  `json:"id"`
	Type         string                  `json:"type"`
	Role         string                  `json:"role"`
	Content      []anthropicContentBlock `json:"content"`
	StopReason   string                  `json:"stop_reason"`
	StopSequence *string                 `json:"stop_sequence,omitempty"`
	Usage        anthropicUsage          `json:"usage"`
	Model        string                  `json:"model"`
}

type anthropicContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
	// Tool use fields
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// Thinking fields
	Thinking string `json:"thinking,omitempty"`
}

type anthropicUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

type anthropicErrorResponse struct {
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// Streaming event structures

type anthropicStreamEvent struct {
	Type  string          `json:"type"`
	Index int             `json:"index,omitempty"`
	Delta *anthropicDelta `json:"delta,omitempty"`
	// For content_block_start
	ContentBlock *anthropicContentBlock `json:"content_block,omitempty"`
	// For message_start/message_delta
	Message *anthropicMessageMeta `json:"message,omitempty"`
	Usage   *anthropicUsage       `json:"usage,omitempty"`
}

type anthropicDelta struct {
	Type        string `json:"type,omitempty"`
	Text        string `json:"text,omitempty"`
	Thinking    string `json:"thinking,omitempty"`
	PartialJSON string `json:"partial_json,omitempty"`
	StopReason  string `json:"stop_reason,omitempty"`
}

type anthropicMessageMeta struct {
	ID      string                  `json:"id,omitempty"`
	Type    string                  `json:"type,omitempty"`
	Role    string                  `json:"role,omitempty"`
	Content []anthropicContentBlock `json:"content,omitempty"`
	Usage   *anthropicUsage         `json:"usage,omitempty"`
}

// contentBlockAccum accumulates content during streaming response parsing.
type contentBlockAccum struct {
	Type      string
	Text      strings.Builder
	ID        string
	Name      string
	InputJSON strings.Builder
	Thinking  strings.Builder
}

// buildRequest constructs an Anthropic API request from our internal message format.
// buildRequest constructs an Anthropic API request from our internal message format.
// cfg is the EFFECTIVE config for the call (withRequestModelOverride output):
// its ModelID/ProviderID put the request-scoped selection (user directive or
// alias resolution) on the wire — Model field and Bedrock model path — while
// falling back to the client's configured default when no selection applies.
// TimeoutCalc and retry loops also receive this cfg so ThrottleBackoffError
// attributes to the actually-serving model.
func (c *AnthropicClient) buildRequest(cfg *ModelConfig, messages []ChatMessage, opts *chatOptions, stream bool) (*anthropicRequest, error) {
	// Extract system prompt from messages
	var systemPrompt string
	var apiMessages []anthropicMessage

	// LLM-2 FIX: Track mapping from input messages index to apiMessages index
	// This is needed because system messages are extracted and don't appear in apiMessages,
	// causing index divergence between the input slice and output slice.
	msgIndexToAPIIndex := make(map[int]int)

	for i, msg := range messages {
		switch msg.Role {
		case RoleSystem:
			// Accumulate system prompts - these do NOT get added to apiMessages
			if systemPrompt != "" {
				systemPrompt += "\n\n" + msg.Content
			} else {
				systemPrompt = msg.Content
			}
		case RoleTool:
			// LLM-1 FIX: Tool results must be separate user messages per Anthropic API spec
			// Do NOT append to assistant message content - create a new user message
			msgIndexToAPIIndex[i] = len(apiMessages)
			// EC-6: IsError is now set from the structured IsToolError field
			// (populated by ExecutionResult.ToChatMessage via Success bool)
			// instead of substring content matching.
			apiMessages = append(apiMessages, anthropicMessage{
				Role: "user",
				Content: []anthropicContent{{
					Type:      "tool_result",
					ToolUseID: msg.ToolCallID,
					Content:   msg.Content,
					IsError:   msg.IsToolError,
				}},
			})
		case RoleUser, RoleAssistant:
			msgIndexToAPIIndex[i] = len(apiMessages)
			if len(msg.Parts) > 0 {
				apiMessages = append(apiMessages, anthropicMessage{
					Role:    string(msg.Role),
					Content: c.partsToAnthropicContent(msg.Parts, c.uploadStore),
				})
			} else {
				apiMessages = append(apiMessages, anthropicMessage{
					Role: string(msg.Role),
					Content: []anthropicContent{{
						Type: ContentTypeText,
						Text: msg.Content,
					}},
				})
			}
		}
	}

	// Handle tool calls in assistant messages
	// LLM-2 FIX: Use the mapping to find the correct apiMessages index
	for i, msg := range messages {
		if msg.Role != RoleAssistant || len(msg.ToolCalls) == 0 {
			continue
		}
		apiIdx, ok := msgIndexToAPIIndex[i]
		if !ok {
			continue // System message or other non-mapped message
		}
		// Replace the simple text content with structured content
		var content []anthropicContent
		if msg.Content != "" {
			content = append(content, anthropicContent{
				Type: ContentTypeText,
				Text: msg.Content,
			})
		}
		for _, tc := range msg.ToolCalls {
			// B-12 FIX: Empty Arguments must produce valid JSON for the
			// Anthropic "input" field. An empty string is not valid JSON.
			// The streaming response path defaults to "{}" (see
			// buildResponseFromBlocks); mirror that here.
			input := json.RawMessage(tc.Function.Arguments)
			if len(input) == 0 {
				input = json.RawMessage("{}")
			}
			content = append(content, anthropicContent{
				Type:  ContentTypeToolUse,
				ID:    tc.ID,
				Name:  tc.Function.Name,
				Input: input,
			})
		}
		if apiIdx < len(apiMessages) && apiMessages[apiIdx].Role == "assistant" {
			apiMessages[apiIdx].Content = content
		}
	}

	req := &anthropicRequest{
		Model:       cfg.ModelID,
		MaxTokens:   opts.maxTokens,
		Messages:    apiMessages,
		Stream:      stream,
		Temperature: &opts.temperature,
	}
	if cfg.ProviderID == ProviderIDBedrock {
		// Bedrock carries the API version in-band instead of the
		// anthropic-version HTTP header (which its endpoint rejects).
		req.AnthropicVersion = bedrockAnthropicVersion
	}

	// Prompt-cache classification (tree 03 leaf L03). The static/dynamic
	// partition is derived by splitting ONLY on the PromptCacheBoundary
	// sentinel — never on blank lines — so a static section containing blank
	// lines is carried whole into the Static block and the cache_control
	// breakpoint lands at the true static/session boundary. Callers that
	// built structured blocks pass them via WithSystemBlocks and are mapped
	// 1:1; the flat string falls back to BuildSystemPromptBlocks' boundary
	// split. The boundary is consumed and never sent to the API. When
	// caching is disabled or no boundary is present, strip any stray
	// boundary markers and send as a plain string.
	//
	// Breakpoints (Anthropic allows up to 4): cache_control is emitted on
	// the trailing Static block AND on the trailing Session block (2 total)
	// when prompt caching is enabled — the Session breakpoint makes the
	// growing session tail cacheable across turns.
	if c.config.PromptCache.IsEnabled() && strings.Contains(systemPrompt, PromptCacheBoundary) {
		var blocks []SystemPromptBlock
		if len(opts.systemBlocks) > 0 {
			blocks = opts.systemBlocks
		} else {
			blocks = BuildSystemPromptBlocks(SplitSystemPromptOnBoundary(systemPrompt))
		}
		for _, b := range blocks {
			block := anthropicSystemBlock{Type: "text", Text: b.Text}
			if b.CacheScope == CacheScopeStatic || b.CacheScope == CacheScopeSession {
				block.CacheControl = &anthropicCacheControl{Type: "ephemeral"}
			}
			req.SystemBlocks = append(req.SystemBlocks, block)
		}
	} else {
		req.System = StripPromptCacheBoundary(systemPrompt)
	}

	// Add optional parameters if set
	if opts.topP > 0 {
		req.TopP = &opts.topP
	}
	if len(opts.stopSequences) > 0 {
		req.StopSequences = opts.stopSequences
	}

	// Add tools if present — sorted COPY by name (stable wire order). The
	// tools slice may come straight from a shared registry (insertion
	// order), and any insertion-order drift shuffles the wire bytes: the
	// #1 prefix-cache buster. The copy keeps registry state untouched
	// (bughunt 2026-10-14: the sort existed only on the OpenAI client).
	if len(opts.tools) > 0 {
		sortedTools := make([]ToolDefinition, len(opts.tools))
		copy(sortedTools, opts.tools)
		sort.Slice(sortedTools, func(i, j int) bool {
			return sortedTools[i].Function.Name < sortedTools[j].Function.Name
		})
		req.Tools = make([]anthropicTool, len(sortedTools))
		for i, tool := range sortedTools {
			schema, err := json.Marshal(tool.Function.Parameters)
			if err != nil {
				return nil, fmt.Errorf("failed to marshal tool schema: %w", err)
			}
			req.Tools[i] = anthropicTool{
				Name:        tool.Function.Name,
				Description: tool.Function.Description,
				InputSchema: json.RawMessage(schema),
			}
		}
		// Contract C9 (sovereign-router-parity leaf 03): capture the
		// offered names for post-parse tool-call validation in
		// parseResponse / buildResponseFromBlocks. The wire sort is a
		// payload concern; the offered set is the request's declaration
		// (OfferedToolNames dedups). A tool-less request leaves
		// toolcheckNames nil so validation skips byte-identically.
		c.toolcheckNames = OfferedToolNames(opts.tools)
	}

	// Apply reasoning effort from chatOptions (spec §2, line 737).
	// When no ReasoningConfig is provided, fall back to capability-based
	// detection (legacy behavior).
	if opts.reasoning != nil {
		applyAnthropicReasoning(req, c.config, opts.reasoning, nil)
	} else if c.config.HasCapability("extended_thinking") {
		req.Thinking = &anthropicThinkingConfig{
			Type: "enabled",
			// BudgetTokens is optional - let Anthropic use default
		}
	}

	return req, nil
}

// partsToAnthropicContent converts ContentParts to Anthropic content blocks.
// When an image has a Description, it is substituted as text (cached vision result).
// When store is available and description is empty, image bytes are loaded and
// sent as an image source block.
func (c *AnthropicClient) partsToAnthropicContent(parts []ContentPart, store UploadStore) []anthropicContent {
	var out []anthropicContent
	for _, p := range parts {
		switch p.Type {
		case "text":
			out = append(out, anthropicContent{
				Type: ContentTypeText,
				Text: p.Text,
			})
		case "image_url":
			if p.ImageURL == nil {
				continue
			}
			if p.ImageURL.Description != "" {
				out = append(out, anthropicContent{
					Type: ContentTypeText,
					Text: fmt.Sprintf("[image: %s]", p.ImageURL.Description),
				})
			} else {
				dataURL, err := resolveImageURL(p.ImageURL.URL, store)
				if err != nil {
					c.logger.Warn("Failed to resolve image URL", "url", p.ImageURL.URL, "error", err)
					out = append(out, anthropicContent{
						Type: ContentTypeText,
						Text: fmt.Sprintf("[image: unable to load %s]", p.ImageURL.URL),
					})
					continue
				}
				mimeType, data := parseDataURL(dataURL)
				out = append(out, anthropicContent{
					Type: "image",
					Source: &anthropicImageSource{
						Type:      "base64",
						MediaType: mimeType,
						Data:      data,
					},
				})
			}
		}
	}
	return out
}

// doRequest performs a non-streaming HTTP request to Anthropic's API.
// anthropicOAuthBeta is the beta header value required for Claude
// subscription (Pro/Max) OAuth access tokens on the Messages API.
const anthropicOAuthBeta = "oauth-2025-04-20"

// applyAnthropicAuth sets authentication headers. When an OAuth token
// resolver is configured (Claude Pro/Max subscription auth), Bearer auth
// with the oauth beta header replaces x-api-key; anthropic-version stays
// set in both modes. Bedrock requests are signed in place with AWS SigV4
// (stdlib implementation, see sigv4.go) instead of using Anthropic headers.
func (c *AnthropicClient) applyAnthropicAuth(ctx context.Context, httpReq *http.Request, body []byte) error {
	if c.config.ProviderID == ProviderIDBedrock {
		return c.applyBedrockSigV4(httpReq, body)
	}
	httpReq.Header.Set("anthropic-version", anthropicAPIVersion)
	if c.tokenResolver != nil && c.oauthProvider != "" {
		token, err := c.tokenResolver.ResolveToken(ctx, c.oauthProvider)
		if err != nil {
			return &ClientError{Message: "failed to resolve OAuth token", Cause: err}
		}
		httpReq.Header.Set("Authorization", "Bearer "+token)
		httpReq.Header.Set("anthropic-beta", anthropicOAuthBeta)
		return nil
	}
	httpReq.Header.Set("x-api-key", c.config.APIKey)
	return nil
}

// applyAnthropicExtraHeaders writes the static configured extra HTTP
// headers (ModelConfig.ExtraHeaders, models.json5 `extra_headers`) onto
// req, then applies the default session affinity header. Called after
// applyAnthropicAuth so config headers can override the defaults (e.g. a
// custom anthropic-version). Values exactly equal to
// sessionIDHeaderSentinel ("${session_id}") are substituted with
// sessionID (exact full-value match, matching client.go applyExtraHeaders
// semantics); a header whose value is empty after substitution is never
// sent. The default llm.session_affinity.anthropic_header is set when
// enabled and the request carries a non-empty session scope, but an
// explicit extra_headers entry with the same key always wins (same
// precedence rule as the OpenAI-compatible applyAffinityHeader, leaf 02).
// On Bedrock the SigV4 signature covers a fixed header set (content-type,
// host, x-amz-*), so config headers ride unsigned — valid, but overriding
// a signed x-amz-* header would break auth, so x-amz-* keys should not be
// configured on Bedrock providers.
func (c *AnthropicClient) applyAnthropicExtraHeaders(httpReq *http.Request, sessionID string) {
	for k, v := range c.config.ExtraHeaders {
		if v == sessionIDHeaderSentinel {
			v = sessionID
		}
		if v == "" {
			continue
		}
		httpReq.Header.Set(k, v)
	}
	c.applyAnthropicAffinityHeader(httpReq, sessionID)
}

// applyAnthropicAffinityHeader sets the DEFAULT session affinity header on
// req when enabled, the Anthropic header name is configured, and the
// request carries a non-empty session scope. Must run AFTER
// applyAnthropicExtraHeaders: the req.Header.Get(key) == "" check makes an
// explicit extra_headers entry with the same key win (leaf 02 Contract 3
// precedence, mirrored from client.go applyAffinityHeader). Empty
// sessionID => header omitted, never sent empty.
func (c *AnthropicClient) applyAnthropicAffinityHeader(httpReq *http.Request, sessionID string) {
	c.configMu.RLock()
	affinity := c.sessionAffinity
	c.configMu.RUnlock()
	if affinity == nil || !affinity.Enabled {
		return
	}
	if affinity.AnthropicHeader == "" || sessionID == "" {
		return
	}
	if httpReq.Header.Get(affinity.AnthropicHeader) != "" {
		return
	}
	httpReq.Header.Set(affinity.AnthropicHeader, sessionID)
}

// SetSessionAffinityConfig injects the resolved llm.session_affinity config
// onto this Anthropic client (session-affinity tree leaf 03). Nil-receiver
// and nil-config safe; a nil cfg disables the Anthropic affinity header.
// Propagated by ProviderManager.SetSessionAffinityConfig, mirroring the
// OpenAI-compatible Client wiring.
func (c *AnthropicClient) SetSessionAffinityConfig(cfg *AffinityConfig) {
	if c == nil {
		return
	}
	c.configMu.Lock()
	defer c.configMu.Unlock()
	c.sessionAffinity = cfg
}

func (c *AnthropicClient) doRequest(ctx context.Context, reqBody *anthropicRequest, cfg *ModelConfig, sessionID string) (*Response, error) {
	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, &ClientError{Message: "failed to marshal request", Cause: err}
	}

	url := c.anthropicRequestURL(cfg, false)

	c.logger.Debug("Making Anthropic request", "url", url, "model", cfg.ModelID)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, &ClientError{Message: "failed to create request", Cause: err}
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if err := c.applyAnthropicAuth(ctx, httpReq, body); err != nil {
		return nil, err
	}
	c.applyAnthropicExtraHeaders(httpReq, sessionID)

	start := time.Now()
	resp, err := c.httpClient.Do(httpReq)
	latencyMs := time.Since(start).Milliseconds()

	// Record error metrics if request failed (non-200 responses and network errors).
	// Successful request metrics are recorded after parsing the response body below.
	if c.metricsStore != nil && (err != nil || (resp != nil && resp.StatusCode != http.StatusOK)) {
		errType := metrics.ErrorTypeNone
		if err != nil {
			errType = metrics.ClassifyError(err, 0)
		} else if resp != nil {
			errType = metrics.ClassifyError(nil, resp.StatusCode)
		}
		record := metrics.RequestRecord{
			Timestamp:  time.Now(),
			ProviderID: cfg.ProviderID,
			ModelID:    cfg.ModelID,
			LatencyMs:  latencyMs,
			HTTPStatus: 0,
			ErrorType:  errType,
			Success:    false,
			CostUSD:    0, // no usage data on error path
		}
		if resp != nil {
			record.HTTPStatus = resp.StatusCode
		}
		store := c.metricsStore
		logger := c.logger
		//nolint:gosec // goroutine outlives request context
		go func() {
			if rerr := store.Record(context.Background(), record); rerr != nil {
				logger.Debug("metrics record failed", "error", rerr)
			}
		}()
	}

	if resp != nil {
		defer resp.Body.Close()
	}

	if err != nil {
		return nil, &ClientError{Message: "request failed", Cause: err}
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &ClientError{Message: "failed to read response", Cause: err}
	}

	c.logger.Debug("Anthropic response received", "status", resp.StatusCode)

	// Handle rate limit (429) specifically with Retry-After and structured error.
	// Quota-window classification first (quota-reset-resilience): spend-cap
	// shapes become QuotaResetError; short-cycle retriable limits keep the
	// existing RateLimitError path.
	if resp.StatusCode == http.StatusTooManyRequests {
		if classifyQuotaDecision(resp.StatusCode, respBody, ParseRateLimitBody(respBody)) {
			if qe := ParseQuotaResponse(resp.StatusCode, resp.Header, respBody, QuotaContext{
				ProviderID: cfg.ProviderID,
				ModelID:    cfg.ModelID,
				MaxWait:    c.quotaMaxWait,
			}); qe != nil {
				qe.Cause = &APIError{StatusCode: resp.StatusCode, Detail: c.quotaDetailFromBody(respBody)}
				return nil, qe
			}
		}
		return nil, c.buildRateLimitError(respBody, resp.StatusCode, resp.Header.Get("Retry-After"), cfg)
	}

	// Quota payment-required (402): treat as retry-with-estimate.
	if resp.StatusCode == http.StatusPaymentRequired {
		qe := ParseQuotaResponse(resp.StatusCode, resp.Header, respBody, QuotaContext{
			ProviderID: cfg.ProviderID,
			ModelID:    cfg.ModelID,
			MaxWait:    c.quotaMaxWait,
		})
		if qe != nil {
			qe.Cause = &APIError{StatusCode: resp.StatusCode, Detail: c.quotaDetailFromBody(respBody)}
			return nil, qe
		}
	}

	// Check for other retryable status codes (500, 502, 503, 504, 529)
	if anthropicRetryableStatusCodes[resp.StatusCode] {
		detail := string(respBody)
		if len(detail) > 500 {
			detail = detail[:500]
		}
		return nil, &APIError{StatusCode: resp.StatusCode, Detail: detail}
	}

	// Check for other error status codes
	if resp.StatusCode != http.StatusOK {
		// Context-overflow surfacing (F-A1): a context-window-exceeded
		// body is a typed ContextOverflowError, not a retryable APIError.
		// Same scan site as DetectRefusalFromBody; conservative markers.
		if overflow := DetectContextOverflowFromBody(cfg.ProviderID, cfg.ModelID, resp.StatusCode, string(respBody)); overflow != nil {
			var apiErrBody anthropicErrorResponse
			if err := json.Unmarshal(respBody, &apiErrBody); err == nil && apiErrBody.Error.Message != "" {
				overflow.Cause = &APIError{StatusCode: resp.StatusCode, Detail: apiErrBody.Error.Message}
			}
			return nil, overflow
		}
		// Refusal surfacing (refusal-fallback leaf 01): a typed safeguard /
		// content-filter error body is a RefusalError, not a bare APIError.
		// Conservative marker list — no match, no change.
		if refusal := DetectRefusalFromBody(cfg.ProviderID, cfg.ModelID, resp.StatusCode, string(respBody)); refusal != nil {
			var apiErrBody anthropicErrorResponse
			if err := json.Unmarshal(respBody, &apiErrBody); err == nil && apiErrBody.Error.Message != "" {
				refusal.Cause = &APIError{StatusCode: resp.StatusCode, Detail: apiErrBody.Error.Message}
			}
			return nil, refusal
		}
		var apiErr anthropicErrorResponse
		if err := json.Unmarshal(respBody, &apiErr); err == nil && apiErr.Error.Message != "" {
			return nil, &APIError{StatusCode: resp.StatusCode, Detail: apiErr.Error.Message}
		}
		detail := string(respBody)
		if len(detail) > 1000 {
			detail = detail[:1000]
		}
		return nil, &APIError{StatusCode: resp.StatusCode, Detail: detail}
	}

	// Parse response
	var apiResp anthropicResponse
	if err := json.Unmarshal(respBody, &apiResp); err != nil {
		preview := string(respBody)
		if len(preview) > 200 {
			preview = preview[:200] + "..."
		}
		c.logger.Error("Failed to parse Anthropic response",
			"error", err,
			"status", resp.StatusCode,
			"body_preview", preview,
		)
		return nil, &ClientError{Message: "failed to parse response", Cause: err}
	}

	// Refusal surfacing (refusal-fallback leaf 01): Anthropic's
	// stop_reason:"refusal" surfaces as a typed RefusalError instead of a
	// generic completion.
	// Bughunt F12: record the refused call's usage + metrics BEFORE
	// returning — a refusal consumed prompt/output tokens and previously
	// vanished from budget and the llm_calls ledger. The usage rides on the
	// refusal too, so callers without a store still see it.
	if refusal := DetectRefusal(cfg.ProviderID, cfg.ModelID, apiResp.StopReason); refusal != nil {
		refusal.Usage = TokenUsage{
			PromptTokens:        apiResp.Usage.InputTokens,
			CompletionTokens:    apiResp.Usage.OutputTokens,
			TotalTokens:         apiResp.Usage.InputTokens + apiResp.Usage.OutputTokens,
			CachedTokens:        apiResp.Usage.CacheReadInputTokens,
			CacheCreationTokens: apiResp.Usage.CacheCreationInputTokens,
		}
		// The usage-store path (metrics.db llm_calls) has no chatOpts inside
		// doRequest — it lives one frame up in Chat/ChatWithProgress, which
		// ledger the refusal retry-loop branch. Metrics + refusal.Usage here
		// cover the consumed tokens (bughunt F12).
		if c.metricsStore != nil {
			costUSD := float64(apiResp.Usage.InputTokens)*cfg.CostPerMillionInput/1_000_000 + float64(apiResp.Usage.OutputTokens)*cfg.CostPerMillionOutput/1_000_000
			record := metrics.RequestRecord{
				Timestamp:        time.Now(),
				ProviderID:       cfg.ProviderID,
				ModelID:          cfg.ModelID,
				PromptTokens:     apiResp.Usage.InputTokens,
				CompletionTokens: apiResp.Usage.OutputTokens,
				CachedTokens:     apiResp.Usage.CacheReadInputTokens,
				LatencyMs:        latencyMs,
				HTTPStatus:       resp.StatusCode,
				ErrorType:        metrics.ErrorTypeNone,
				Success:          true,
				CostUSD:          costUSD,
			}
			store := c.metricsStore
			logger := c.logger
			//nolint:gosec // goroutine outlives request context
			go func() {
				if rerr := store.Record(context.Background(), record); rerr != nil {
					logger.Debug("metrics record failed", "error", rerr)
				}
			}()
		}
		return nil, refusal
	}

	// Record successful request metrics with actual usage data
	if c.metricsStore != nil {
		costUSD := float64(apiResp.Usage.InputTokens)*cfg.CostPerMillionInput/1_000_000 + float64(apiResp.Usage.OutputTokens)*cfg.CostPerMillionOutput/1_000_000
		record := metrics.RequestRecord{
			Timestamp:        time.Now(),
			ProviderID:       cfg.ProviderID,
			ModelID:          cfg.ModelID,
			PromptTokens:     apiResp.Usage.InputTokens,
			CompletionTokens: apiResp.Usage.OutputTokens,
			CachedTokens:     apiResp.Usage.CacheReadInputTokens,
			LatencyMs:        latencyMs,
			HTTPStatus:       resp.StatusCode,
			ErrorType:        metrics.ErrorTypeNone,
			Success:          true,
			CostUSD:          costUSD,
		}
		store := c.metricsStore
		logger := c.logger
		//nolint:gosec // goroutine outlives request context
		go func() {
			if rerr := store.Record(context.Background(), record); rerr != nil {
				logger.Debug("metrics record failed", "error", rerr)
			}
		}()
	}

	// Log prompt cache metrics when present.
	if apiResp.Usage.CacheCreationInputTokens > 0 || apiResp.Usage.CacheReadInputTokens > 0 {
		c.logger.Debug("prompt cache",
			"cache_creation", apiResp.Usage.CacheCreationInputTokens,
			"cache_read", apiResp.Usage.CacheReadInputTokens,
			"input", apiResp.Usage.InputTokens,
		)
	}

	// Empty-completion classification happens INSIDE parseResponse, so the
	// sentinel flows through this return and the Chat/ChatWithProgress retry
	// loops treat it as a flake (bare sentinel on exhaustion).
	parsed, parseErr := c.parseResponse(&apiResp)
	if parseErr == nil && parsed != nil {
		// Stamp the response with the dollars this call charged, using the
		// same per-million prices the metrics row above records.
		parsed.CostUSD = float64(apiResp.Usage.InputTokens)*cfg.CostPerMillionInput/1_000_000 +
			float64(apiResp.Usage.OutputTokens)*cfg.CostPerMillionOutput/1_000_000
	}
	return parsed, parseErr
}

// doStreamingRequest performs a streaming HTTP request to Anthropic's API.
// It processes server-sent events and reports progress via the callback.
func (c *AnthropicClient) doStreamingRequest(ctx context.Context, reqBody *anthropicRequest, cfg *ModelConfig, progress func(ProgressStage, string), sessionID string, chatOpts ...*chatOptions) (*Response, error) {
	body, err := json.Marshal(reqBody)
	if err != nil {
		return nil, &ClientError{Message: "failed to marshal request", Cause: err}
	}

	url := c.anthropicRequestURL(cfg, true)

	c.logger.Debug("Making Anthropic streaming request", "url", url, "model", cfg.ModelID)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, &ClientError{Message: "failed to create request", Cause: err}
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if err := c.applyAnthropicAuth(ctx, httpReq, body); err != nil {
		return nil, err
	}
	c.applyAnthropicExtraHeaders(httpReq, sessionID)

	start := time.Now()
	resp, err := c.httpClient.Do(httpReq)
	latencyMs := time.Since(start).Milliseconds()

	// Record error metrics if request failed (non-200 responses and network errors).
	// Successful request metrics are recorded after parsing the stream below.
	if c.metricsStore != nil && (err != nil || (resp != nil && resp.StatusCode != http.StatusOK)) {
		errType := metrics.ErrorTypeNone
		if err != nil {
			errType = metrics.ClassifyError(err, 0)
		} else if resp != nil {
			errType = metrics.ClassifyError(nil, resp.StatusCode)
		}
		record := metrics.RequestRecord{
			Timestamp:  time.Now(),
			ProviderID: cfg.ProviderID,
			ModelID:    cfg.ModelID,
			LatencyMs:  latencyMs,
			ErrorType:  errType,
			Success:    false,
			CostUSD:    0, // no usage data on error path
		}
		if resp != nil {
			record.HTTPStatus = resp.StatusCode
		}
		store := c.metricsStore
		logger := c.logger
		//nolint:gosec // goroutine outlives request context
		go func() {
			if rerr := store.Record(context.Background(), record); rerr != nil {
				logger.Debug("metrics record failed", "error", rerr)
			}
		}()
	}

	if resp != nil {
		defer resp.Body.Close()
	}

	if err != nil {
		return nil, &ClientError{Message: "request failed", Cause: err}
	}

	// Check for error status before streaming
	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)

		// Handle rate limit (429) specifically with Retry-After and structured
		// error. Quota-window classification first (quota-reset-resilience).
		if resp.StatusCode == http.StatusTooManyRequests {
			if classifyQuotaDecision(resp.StatusCode, respBody, ParseRateLimitBody(respBody)) {
				if qe := ParseQuotaResponse(resp.StatusCode, resp.Header, respBody, QuotaContext{
					ProviderID: cfg.ProviderID,
					ModelID:    cfg.ModelID,
					MaxWait:    c.quotaMaxWait,
				}); qe != nil {
					qe.Cause = &APIError{StatusCode: resp.StatusCode, Detail: c.quotaDetailFromBody(respBody)}
					return nil, qe
				}
			}
			return nil, c.buildRateLimitError(respBody, resp.StatusCode, resp.Header.Get("Retry-After"), cfg)
		}

		// Quota payment-required (402): treat as retry-with-estimate.
		if resp.StatusCode == http.StatusPaymentRequired {
			if qe := ParseQuotaResponse(resp.StatusCode, resp.Header, respBody, QuotaContext{
				ProviderID: cfg.ProviderID,
				ModelID:    cfg.ModelID,
				MaxWait:    c.quotaMaxWait,
			}); qe != nil {
				qe.Cause = &APIError{StatusCode: resp.StatusCode, Detail: c.quotaDetailFromBody(respBody)}
				return nil, qe
			}
		}

		if anthropicRetryableStatusCodes[resp.StatusCode] {
			detail := string(respBody)
			if len(detail) > 500 {
				detail = detail[:500]
			}
			return nil, &APIError{StatusCode: resp.StatusCode, Detail: detail}
		}
		// Context-overflow surfacing (F-A1, streaming path): classify
		// BEFORE the generic APIError fallback so a 500 overflow body
		// never short-retries.
		if overflow := DetectContextOverflowFromBody(cfg.ProviderID, cfg.ModelID, resp.StatusCode, string(respBody)); overflow != nil {
			overflow.Cause = &APIError{StatusCode: resp.StatusCode, Detail: truncateContextOverflowMessage(string(respBody))}
			return nil, overflow
		}
		// Refusal surfacing (refusal-fallback leaf 01, #229 follow-up):
		// mirrors the non-streaming twin's scan-site order (overflow, then
		// refusal) — a typed safeguard / content-filter error body is a
		// RefusalError, not a bare APIError, so the streaming retry lane
		// exits on NonRetryable instead of short-retrying. Conservative
		// marker list — no match, no change.
		if refusal := DetectRefusalFromBody(cfg.ProviderID, cfg.ModelID, resp.StatusCode, string(respBody)); refusal != nil {
			refusal.Cause = &APIError{StatusCode: resp.StatusCode, Detail: truncateContextOverflowMessage(string(respBody))}
			return nil, refusal
		}
		var apiErr anthropicErrorResponse
		if err := json.Unmarshal(respBody, &apiErr); err == nil && apiErr.Error.Message != "" {
			return nil, &APIError{StatusCode: resp.StatusCode, Detail: apiErr.Error.Message}
		}
		detail := string(respBody)
		if len(detail) > 1000 {
			detail = detail[:1000]
		}
		return nil, &APIError{StatusCode: resp.StatusCode, Detail: detail}
	}

	// Parse the stream. Bedrock wraps the Anthropic SSE events in AWS
	// event-stream binary framing (vnd.amazon.eventstream); the adapter
	// unwraps it into SSE-shaped bytes so the shared parser is unchanged.
	// effCfg is threaded through (bughunt F14): the streaming refusal must
	// attribute to the request-selected model, not c.config's default.
	streamBody := io.Reader(resp.Body)
	if cfg.ProviderID == ProviderIDBedrock || hasBedrockEventStreamBody(resp.Header) {
		streamBody = newBedrockEventStreamAdapter(resp.Body)
	}
	// TTFT capture (llm-serving-tiers leaf 04): thread the request-scoped
	// options into the parser when the caller supplied them, so the first
	// content delta stamps the capture instant.
	var capture *chatOptions
	if len(chatOpts) > 0 {
		capture = chatOpts[0]
	}
	parsedResp, parseErr := c.parseStreamingResponse(streamBody, progress, cfg, capture)

	// Record successful request metrics with actual usage from the stream
	if c.metricsStore != nil && parseErr == nil && parsedResp != nil {
		costUSD := float64(parsedResp.Usage.PromptTokens)*cfg.CostPerMillionInput/1_000_000 + float64(parsedResp.Usage.CompletionTokens)*cfg.CostPerMillionOutput/1_000_000
		record := metrics.RequestRecord{
			Timestamp:        time.Now(),
			ProviderID:       cfg.ProviderID,
			ModelID:          cfg.ModelID,
			PromptTokens:     parsedResp.Usage.PromptTokens,
			CompletionTokens: parsedResp.Usage.CompletionTokens,
			CachedTokens:     parsedResp.Usage.CachedTokens,
			LatencyMs:        latencyMs,
			HTTPStatus:       resp.StatusCode,
			ErrorType:        metrics.ErrorTypeNone,
			Success:          true,
			CostUSD:          costUSD,
		}
		store := c.metricsStore
		logger := c.logger
		//nolint:gosec // goroutine outlives request context
		go func() {
			if rerr := store.Record(context.Background(), record); rerr != nil {
				logger.Debug("metrics record failed", "error", rerr)
			}
		}()
	}

	return parsedResp, parseErr
}

// buildRateLimitError constructs a *RateLimitError from a 429 response,
// parsing the Retry-After header and Anthropic's structured JSON error body.
// cfg is the effective config: the error attributes to the model that
// actually served (or attempted to serve) the request.
func (c *AnthropicClient) buildRateLimitError(respBody []byte, statusCode int, retryAfterHeader string, cfg *ModelConfig) *RateLimitError {
	retryAfter := parseRetryAfter(retryAfterHeader)

	detail := &ProviderError{}
	var anthErr anthropicErrorResponse
	if err := json.Unmarshal(respBody, &anthErr); err == nil && anthErr.Error.Type != "" {
		detail.Type = anthErr.Error.Type
		detail.Message = anthErr.Error.Message
	}

	apiErr := &APIError{StatusCode: statusCode, Detail: detail.Error()}
	if detail.Message == "" {
		bodyStr := string(respBody)
		if len(bodyStr) > 500 {
			bodyStr = bodyStr[:500]
		}
		apiErr.Detail = bodyStr
	}

	rlErr := &RateLimitError{
		ProviderID: cfg.ProviderID,
		ModelID:    cfg.ModelID,
		RetryAfter: retryAfter,
		LimitType:  detail.Type,
		Cause:      apiErr,
	}
	if detail.RetryStrategy != nil {
		rlErr.RetryStrategy = detail.RetryStrategy
	}
	if detail.LimitBudget != nil {
		rlErr.LimitBudget = detail.LimitBudget
	}
	return rlErr
}

// parseStreamingResponse parses server-sent events from Anthropic's
// streaming API. cfg is the EFFECTIVE config for this request (bughunt F14):
// after a request-scoped model selection it names the model that actually
// served the stream — the streaming refusal must attribute to it, not to the
// client's configured default (which is stale under override/refusal
// fallback). May be nil (legacy callers); the client's stored config is the
// then-fallback attribution source. ttftOpts carries the request-scoped TTFT
// capture state (llm-serving-tiers leaf 04): the first text content delta
// stamps ttftFirstDelta on it. Nil (legacy/test callers) = no capture, the
// record stays -1.
func (c *AnthropicClient) parseStreamingResponse(body io.Reader, progress func(ProgressStage, string), cfg ...any) (*Response, error) {
	effective := c.config
	var ttftOpts *chatOptions
	for _, arg := range cfg {
		switch v := arg.(type) {
		case *ModelConfig:
			if v != nil {
				effective = v
			}
		case *chatOptions:
			ttftOpts = v
		}
	}
	var blocks []contentBlockAccum
	var stopReason = "end_turn"
	var usage anthropicUsage

	scanner := newSSEScanner(body)
	for scanner.Scan() {
		event := scanner.Event()
		if event == nil {
			continue
		}

		var streamEvent anthropicStreamEvent
		if err := json.Unmarshal([]byte(event.Data), &streamEvent); err != nil {
			// Skip unparseable events (like ping)
			continue
		}

		switch streamEvent.Type {
		case "message_start":
			if streamEvent.Message != nil && streamEvent.Message.Usage != nil {
				usage.InputTokens = streamEvent.Message.Usage.InputTokens
				usage.CacheCreationInputTokens = streamEvent.Message.Usage.CacheCreationInputTokens
				usage.CacheReadInputTokens = streamEvent.Message.Usage.CacheReadInputTokens
			}

		case "content_block_start":
			if streamEvent.ContentBlock != nil {
				accum := contentBlockAccum{Type: streamEvent.ContentBlock.Type}
				if streamEvent.ContentBlock.ID != "" {
					accum.ID = streamEvent.ContentBlock.ID
				}
				if streamEvent.ContentBlock.Name != "" {
					accum.Name = streamEvent.ContentBlock.Name
				}
				blocks = append(blocks, accum)

				// Report extended thinking start
				if streamEvent.ContentBlock.Type == ContentTypeThinking && progress != nil {
					progress(ProgressStageThinking, "Extended thinking in progress...")
				}
			}

		case "content_block_delta":
			if len(blocks) == 0 || streamEvent.Delta == nil {
				continue
			}

			currentBlock := &blocks[len(blocks)-1]
			switch currentBlock.Type {
			case "text":
				if streamEvent.Delta.Text != "" {
					// TTFT: first non-empty TEXT delta after dispatch
					// (llm-serving-tiers leaf 04). Thinking deltas do NOT
					// start the clock - R0 Section 3 pins first CONTENT
					// delta. Nil ttftOpts (legacy callers) skips capture.
					captureFirstDelta(ttftOpts)
					currentBlock.Text.WriteString(streamEvent.Delta.Text)
					if progress != nil {
						progress(ProgressStageStreaming, "Receiving text...")
					}
				}
			case ContentTypeThinking:
				if streamEvent.Delta.Thinking != "" {
					currentBlock.Thinking.WriteString(streamEvent.Delta.Thinking)
					// Don't spam progress for each thinking delta
				}
			case ContentTypeToolUse:
				if streamEvent.Delta.PartialJSON != "" {
					currentBlock.InputJSON.WriteString(streamEvent.Delta.PartialJSON)
				}
			}

		case "content_block_stop":
			// Block complete, nothing special to do

		case "message_delta":
			if streamEvent.Delta != nil && streamEvent.Delta.StopReason != "" {
				stopReason = streamEvent.Delta.StopReason
			}
			if streamEvent.Usage != nil {
				usage.OutputTokens = streamEvent.Usage.OutputTokens
			}

		case "message_stop":
			// Message complete
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, &ClientError{Message: "error reading stream", Cause: err}
	}

	// Refusal surfacing (refusal-fallback leaf 01): a stream whose
	// message_delta carries stop_reason "refusal" surfaces as a typed
	// RefusalError instead of a generic completion.
	// Bughunt F14: attribute to the EFFECTIVE config's model (the
	// request-selected one), not c.config's stale default. Bughunt F12:
	// the stream usage rides on the refusal so the caller can ledger it.
	if refusal := DetectRefusal(effective.ProviderID, effective.ModelID, stopReason); refusal != nil {
		refusal.Usage = TokenUsage{
			PromptTokens:        usage.InputTokens,
			CompletionTokens:    usage.OutputTokens,
			TotalTokens:         usage.InputTokens + usage.OutputTokens,
			CachedTokens:        usage.CacheReadInputTokens,
			CacheCreationTokens: usage.CacheCreationInputTokens,
		}
		return nil, refusal
	}

	// Build the response from accumulated blocks
	resp, err := c.buildResponseFromBlocks(blocks, stopReason, usage)
	if err != nil {
		return nil, err
	}
	// Dollars charged for THIS streamed response, priced at the same
	// per-million rates the caller's success metrics row records; zero
	// when the model has no price config (local runtimes).
	stampResponseCost(resp, effective)

	// Log prompt cache metrics when present.
	if usage.CacheCreationInputTokens > 0 || usage.CacheReadInputTokens > 0 {
		c.logger.Debug("prompt cache",
			"cache_creation", usage.CacheCreationInputTokens,
			"cache_read", usage.CacheReadInputTokens,
			"input", usage.InputTokens,
		)
	}

	return resp, nil
}

// buildResponseFromBlocks constructs a Response from accumulated content blocks.
func (c *AnthropicClient) buildResponseFromBlocks(blocks []contentBlockAccum, stopReason string, usage anthropicUsage) (*Response, error) {
	var content strings.Builder
	var toolCalls []ToolCall
	var thinking strings.Builder

	for _, block := range blocks {
		switch block.Type {
		case "text":
			content.WriteString(block.Text.String())
		case ContentTypeThinking:
			thinking.WriteString(block.Thinking.String())
		case ContentTypeToolUse:
			// Parse the accumulated input JSON
			var input json.RawMessage
			if block.InputJSON.Len() > 0 {
				input = json.RawMessage(block.InputJSON.String())
			} else {
				input = json.RawMessage("{}")
			}
			toolCalls = append(toolCalls, ToolCall{
				ID:   block.ID,
				Type: ContentTypeFunction,
				Function: ToolCallFunction{
					Name:      block.Name,
					Arguments: string(input),
				},
			})
		}
	}

	// Prepend thinking to content if present (for transparency)
	finalContent := content.String()
	if thinking.Len() > 0 {
		// In extended thinking mode, we include the thinking in the response
		// This allows the system to see the model's reasoning process
		finalContent = fmt.Sprintf("[Thinking]\n%s\n\n[Response]\n%s", thinking.String(), finalContent)
	}

	// Empty-completion classification (streaming twin of the non-streaming
	// parser; see internal/llm/AGENTS.md). A clean stream that ends with no
	// tool_use block and no non-blank answer text produced NOTHING — surface
	// the BARE ErrEmptyResponse sentinel so the retry loop re-dispatches it
	// and the alias failure path rotates, instead of completing the turn
	// with an empty reply. Judge the RAW answer text: a thinking-only reply
	// leaves it blank and must classify.
	if err := classifyAnthropicEmpty(toolCalls, content.String()); err != nil {
		return nil, err
	}

	// Contract C9 (sovereign-router-parity leaf 03): assembled tool_use
	// blocks are validated AFTER the empty-completion gate (which keeps its
	// precedence) and BEFORE the Response returns — streamed input_Json
	// partial_json deltas are already buffered to completion above, so the
	// check runs once on the assembled calls, never per chunk. toolcheckNames
	// is nil on a tool-less request: validation skips byte-identically.
	if verr := validateOfferedToolCalls(toolCalls, c.toolcheckNames); verr != nil {
		c.logger.Warn("tool call failed validation (anthropic stream)",
			"model", c.config.ModelID,
			"detail", firstInvalidToolCall(toolCalls, c.toolcheckNames),
		)
		return nil, verr
	}

	return &Response{
		Content:   finalContent,
		ToolCalls: toolCalls,
		Usage: TokenUsage{
			PromptTokens:        usage.InputTokens,
			CompletionTokens:    usage.OutputTokens,
			TotalTokens:         usage.InputTokens + usage.OutputTokens,
			CachedTokens:        usage.CacheReadInputTokens,
			CacheCreationTokens: usage.CacheCreationInputTokens,
		},
		Model:        c.config.ModelID,
		FinishReason: stopReason,
	}, nil
}

// classifyAnthropicEmpty is the shared empty-completion gate for BOTH anthropic
// response parsers (non-streaming parseResponse and the streaming
// buildResponseFromBlocks). A reply carrying no tool_use block and no
// non-blank answer text is the provider flake described in
// internal/llm/AGENTS.md: the BARE ErrEmptyResponse sentinel is returned so the
// retry loops re-dispatch immediately and the alias failure path rotates to
// the local fallback instead of completing the turn with an empty reply.
//
// answerText is the RAW answer text (before the [Thinking]/[Response]
// decoration): a thinking-only reply leaves it blank and must classify, since
// the caller still has no answer. Whitespace-only is the same failure —
// leading whitespace on REAL content passes byte-identical.
func classifyAnthropicEmpty(toolCalls []ToolCall, answerText string) error {
	if len(toolCalls) == 0 && strings.TrimSpace(answerText) == "" {
		return ErrEmptyResponse
	}
	return nil
}

// parseResponse converts an Anthropic API response to our internal Response
// format.
//
// Empty-completion classification (parity with the openai parser, L4 of the
// 2026-10-05 bughunt): a 200-OK body that carries NO tool_use block and only
// blank/whitespace text — or extended-thinking output with no answer text at
// all — is the "model said nothing" provider flake, NOT a success with empty
// content. It returns the BARE ErrEmptyResponse sentinel so the retry loops
// re-dispatch it immediately within the short budget and the agent loop's
// generic branch records the alias failure (rotation lands on the local
// fallback) instead of terminalizing the turn with garbage. Leading
// whitespace on REAL content passes byte-identical (only a fully-blank
// completion classifies), mirroring client.go's parseResponseWithTools.
//
// Ordering matches the openai parser: callers must run the refusal/quota
// detection FIRST (doRequest already does — a stop_reason:"refusal" with no
// text returns a typed RefusalError there), so a refusal can never be
// reclassified as an empty flake.
func (c *AnthropicClient) parseResponse(apiResp *anthropicResponse) (*Response, error) {
	var content strings.Builder
	var toolCalls []ToolCall
	var thinking strings.Builder

	for _, block := range apiResp.Content {
		switch block.Type {
		case "text":
			content.WriteString(block.Text)
		case ContentTypeThinking:
			thinking.WriteString(block.Thinking)
		case ContentTypeToolUse:
			var input = block.Input
			if input == nil {
				input = json.RawMessage("{}")
			}
			toolCalls = append(toolCalls, ToolCall{
				ID:   block.ID,
				Type: ContentTypeFunction,
				Function: ToolCallFunction{
					Name:      block.Name,
					Arguments: string(input),
				},
			})
		}
	}

	// Prepend thinking to content if present
	finalContent := content.String()
	if thinking.Len() > 0 {
		finalContent = fmt.Sprintf("[Thinking]\n%s\n\n[Response]\n%s", thinking.String(), finalContent)
	}

	// Empty-completion classification (see the doc comment). A thinking-only
	// reply that produced no answer text is ALSO blank to the caller once the
	// [Thinking]/[Response] wrapper is stripped, so the shared gate judges
	// the raw answer text.
	if err := classifyAnthropicEmpty(toolCalls, content.String()); err != nil {
		return nil, err
	}

	// Contract C9 (sovereign-router-parity leaf 03): assembled tool_use
	// blocks are validated AFTER the empty-completion gate (which keeps its
	// precedence) and BEFORE the Response returns to the retry loop /
	// executor. toolcheckNames is nil on a tool-less request: validation
	// skips byte-identically.
	if verr := validateOfferedToolCalls(toolCalls, c.toolcheckNames); verr != nil {
		c.logger.Warn("tool call failed validation (anthropic)",
			"model", apiResp.Model,
			"detail", firstInvalidToolCall(toolCalls, c.toolcheckNames),
		)
		return nil, verr
	}

	return &Response{
		Content:   finalContent,
		ToolCalls: toolCalls,
		Usage: TokenUsage{
			PromptTokens:        apiResp.Usage.InputTokens,
			CompletionTokens:    apiResp.Usage.OutputTokens,
			TotalTokens:         apiResp.Usage.InputTokens + apiResp.Usage.OutputTokens,
			CachedTokens:        apiResp.Usage.CacheReadInputTokens,
			CacheCreationTokens: apiResp.Usage.CacheCreationInputTokens,
		},
		Model:        apiResp.Model,
		FinishReason: apiResp.StopReason,
	}, nil
}

// Close closes the client and releases resources.
func (c *AnthropicClient) Close() error {
	c.httpClient.CloseIdleConnections()
	return nil
}

// Config returns the current model configuration.
func (c *AnthropicClient) Config() *ModelConfig {
	return c.config
}

// SSE scanner for server-sent events

type sseScanner struct {
	reader io.Reader
	buffer []byte
	err    error
	event  *sseEvent
}

type sseEvent struct {
	Type string
	Data string
}

func newSSEScanner(reader io.Reader) *sseScanner {
	return &sseScanner{
		reader: reader,
		buffer: make([]byte, 0, 4096),
	}
}

func (s *sseScanner) Scan() bool {
	s.event = nil
	s.event = &sseEvent{}

	var currentLine strings.Builder
	chunk := make([]byte, 4096)

	for {
		// Read more data if buffer is empty
		if len(s.buffer) == 0 {
			n, err := s.reader.Read(chunk)
			// Tree-02 leaf-03 fix: process the bytes returned WITH io.EOF
			// before honoring the EOF. Readers like http bodies and
			// iotest.DataErrReader deliver the final bytes TOGETHER with
			// EOF; the old code discarded them, silently dropping every
			// event in the trailing read (streaming responses parsed as
			// empty). n>0 must always be appended first.
			if n > 0 {
				s.buffer = append(s.buffer, chunk[:n]...)
			}
			if err == io.EOF {
				if len(s.buffer) == 0 {
					// B-06 FIX: Flush any pending line into the event, then
					// return the event if it has data. Without this, the last
					// SSE event is silently dropped when the connection ends
					// without a trailing blank line.
					if currentLine.Len() > 0 {
						s.processLine(currentLine.String())
					}
					return s.event.Data != ""
				}
				// Bytes arrived with the EOF — fall through and parse them;
				// the NEXT Scan's Read returns (0, io.EOF) and the flush
				// above still runs for any trailing line.
				err = nil
			}
			if err != nil {
				s.err = err
				return false
			}
		}

		// Process buffer
		// Leaf-03 fix (tree 02): the old loop dropped the byte at
		// i == len(s.buffer)-1 (s.buffer[:0] discarded it before it was
		// ever written to currentLine), so ANY line split across two
		// Read() chunks lost its tail — chunked SSE delivery (real HTTP
		// bodies) silently yielded zero events. Iterate by index and
		// keep the unconsumed remainder in the buffer instead.
		i := 0
		for i < len(s.buffer) {
			c := s.buffer[i]

			switch c {
			case '\r':
				// Skip \r, look for \n
				if i+1 < len(s.buffer) && s.buffer[i+1] == '\n' {
					i++
				}
				// End of line
				if currentLine.Len() > 0 {
					s.processLine(currentLine.String())
					currentLine.Reset()
				} else if s.event.Data != "" {
					// Empty line means end of event
					s.buffer = s.buffer[i+1:]
					return true
				}
				i++
			case '\n':
				// End of line
				if currentLine.Len() > 0 {
					s.processLine(currentLine.String())
					currentLine.Reset()
				} else if s.event.Data != "" {
					// Empty line means end of event
					s.buffer = s.buffer[i+1:]
					return true
				}
				i++
			default:
				currentLine.WriteByte(c)
				i++
			}
		}
		// Chunk fully consumed — every byte was either folded into
		// currentLine / s.event or terminated a line above.
		s.buffer = s.buffer[:0]
	}
}

func (s *sseScanner) processLine(line string) {
	// RFC 8895 allows optional space after "data:" / "event:" colon.
	// Use CutPrefix without trailing space, then trim at most one leading space.
	if after, ok := strings.CutPrefix(line, "event:"); ok {
		s.event.Type = strings.TrimPrefix(after, " ")
	} else if after, ok := strings.CutPrefix(line, "data:"); ok {
		data := strings.TrimPrefix(after, " ")
		if s.event.Data != "" {
			s.event.Data += "\n" + data
		} else {
			s.event.Data = data
		}
	}
}

func (s *sseScanner) Event() *sseEvent {
	return s.event
}

func (s *sseScanner) Err() error {
	return s.err
}
