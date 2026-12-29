package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	appmetrics "github.com/bhodgens/meept/internal/metrics"
)

// Cloudflare-required headers for the ChatGPT Codex backend, mirroring the
// best-known-working codex-rs CLI contract. Sources:
//   - User-Agent shape: openai/codex codex-rs/login/src/auth/default_client.rs
//     get_codex_user_agent(): "<originator>/<version> (<os type> <os version>;
//     <arch>) <terminal>" — upstream's own macOS test asserts
//     ^codex_cli_rs/\d+\.\d+\.\d+ \(Mac OS \d+\.\d+\.\d+; (x86_64|arm64)\) (\S+)$
//   - OpenAI-Beta + session_id: openai/codex commit 6f2b01b (core request
//     builder: .header("OpenAI-Beta", "responses=experimental")).
const (
	// codexCLIVersion is the codex-rs release whose wire fingerprint this
	// client mirrors: rust-v0.153.2 (github.com/openai/codex/releases,
	// 2026-09-03, latest stable at time of writing). Upstream has rejected
	// placeholder versions such as 0.0.0, so this must track a real release.
	codexCLIVersion = "0.153.2"

	codexOriginator  = "codex_cli_rs"
	codexAuthClaimNS = "https://api.openai.com/auth"

	// codexResponsesBeta is the value codex-rs sends in its OpenAI-Beta
	// request header on every /responses call.
	codexResponsesBeta = "responses=experimental"

	// codexUserAgentProduct fills the trailing <terminal> slot of the
	// codex-rs User-Agent (upstream puts the detected terminal, e.g.
	// "iTerm2"). meept is headless, so it identifies itself here.
	codexUserAgentProduct = "meept"
)

// codexUserAgent is the default User-Agent sent with every Codex request,
// computed once at init via codexClientUserAgent. It is a var (not a const)
// only so tests can pin the header value verbatim.
var codexUserAgent = codexClientUserAgent()

// codexUAInvocations counts codexClientUserAgent calls; the loopback tests
// use the delta to prove the UA is computed once, not per request.
var codexUAInvocations atomic.Uint64

// codexOSVersion is the sanitized OS version used in the User-Agent
// (lazy: the uname syscall result is cached for process lifetime).
var codexOSVersion = sync.OnceValue(func() string {
	return sanitizeOSVersion(codexOSVersionRaw())
})

// codexClientUserAgent builds the codex-rs-shaped User-Agent:
//
//	codex_cli_rs/<version> (<os type> <os version>; <arch>) <terminal>
//
// e.g. "codex_cli_rs/0.153.2 (Mac OS 26.5.2; arm64) meept". The version is
// the pinned codexCLIVersion (a real upstream release), the OS type/version
// and arch mirror the os_info-derived shape codex-rs emits, and the
// trailing token identifies the client.
func codexClientUserAgent() string {
	codexUAInvocations.Add(1)
	return fmt.Sprintf("%s/%s (%s %s; %s) %s",
		codexOriginator, codexCLIVersion,
		codexOSFamily(), codexOSVersion(),
		codexArch(), codexUserAgentProduct,
	)
}

// codexOSFamily maps runtime.GOOS onto the OS-type label the codex-rs
// os_info crate emits (macOS hosts report "Mac OS").
func codexOSFamily() string {
	switch runtime.GOOS {
	case "darwin":
		return "Mac OS"
	case "windows":
		return "Windows"
	default:
		return "Linux"
	}
}

// codexArch maps runtime.GOARCH onto the architecture labels codex-rs
// emits ("x86_64", not Go's "amd64").
func codexArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "386":
		return "x86"
	default:
		return runtime.GOARCH
	}
}

// sanitizeOSVersion keeps the leading dotted-numeric prefix of an OS
// version string ("26.5.2" → "26.5.2", "6.12.34-1-MANJARO" → "6.12.34",
// ".5.2" or "garbage" → "0.0.0") so the value always matches the
// \d+(\.\d+)* shape upstream expects.
func sanitizeOSVersion(s string) string {
	if s == "" || s[0] < '0' || s[0] > '9' {
		return "0.0.0"
	}
	end := 1
	for end < len(s) && (s[end] >= '0' && s[end] <= '9' || s[end] == '.') {
		end++
	}
	return s[:end]
}

// codexDefaultTimeout is the per-request HTTP timeout for Codex calls.
const codexDefaultTimeout = 120 * time.Second

// codexAccountID extracts the ChatGPT account ID from the ACCESS TOKEN JWT.
// The claim lives at claims["https://api.openai.com/auth"]["chatgpt_account_id"].
// Any parse failure — malformed token, undecodable payload, missing claim —
// returns "" so the caller can silently omit the ChatGPT-Account-ID header.
func codexAccountID(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		// Some issuers emit padded standard-encoded segments; retry with
		// StdEncoding (DecodeString handles the padding).
		payload, err = base64.StdEncoding.DecodeString(parts[1])
		if err != nil {
			return ""
		}
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	auth, ok := claims[codexAuthClaimNS].(map[string]any)
	if !ok {
		return ""
	}
	id, ok := auth["chatgpt_account_id"].(string)
	if !ok {
		return ""
	}
	return id
}

// CodexClient talks to the ChatGPT Codex backend (Responses API dialect)
// with the Cloudflare-required client headers. Streaming callers go through
// ChatWithDeltaCallback (stream:true + text/event-stream, mirroring the
// codex-rs contract); plain Chat keeps the single-JSON exchange.
type CodexClient struct {
	configMu      sync.RWMutex
	config        *ModelConfig
	budget        *Budget
	httpClient    *http.Client
	logger        *slog.Logger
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
	// llmCallObserver is the leaf-01 (llm-hop-tracing) seam -- see
	// Client.llmCallObserver. Fired from recordUsageStore's async
	// goroutine; nil = off (SetLLMCallObserver nil-guard). Atomic for the
	// same reason as Client's (bughunt 2026-11-07 infra-fixes F-3).
	llmCallObserver atomic.Pointer[func(appmetrics.LLMCallRecord)]
	// toolcheckNames carries the request's offered tool function names
	// (Contract C9, sovereign-router-parity leaf 03) for post-parse
	// tool-call validation in parseResponse/parseResponsesSSE.
	// Request-scoped state stamped by buildPayload from chatOpts.tools and
	// read within the same call chain — it never mutates shared client
	// configuration. Empty/nil on a tool-less request: validation skips
	// byte-identically (the offered-empty rule).
	toolcheckNames []string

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
func (c *CodexClient) SetGoalResolver(fn func(taskID string) string) {
	c.setGoalResolver(fn)
}

// llmCallObserverFn loads the attached observer (nil when unset).
func (c *CodexClient) llmCallObserverFn() func(appmetrics.LLMCallRecord) {
	if p := c.llmCallObserver.Load(); p != nil {
		return *p
	}
	return nil
}

// CodexClientOption is a functional option for NewCodexClient.
type CodexClientOption func(*CodexClient)

// WithCodexLogger sets the client logger.
func WithCodexLogger(l *slog.Logger) CodexClientOption {
	return func(c *CodexClient) {
		if l != nil {
			c.logger = l
		}
	}
}

// WithCodexBudget attaches a token budget for usage recording.
func WithCodexBudget(b *Budget) CodexClientOption {
	return func(c *CodexClient) {
		if b != nil {
			c.budget = b
		}
	}
}

// WithCodexTimeout sets the per-request HTTP timeout.
func WithCodexTimeout(d time.Duration) CodexClientOption {
	return func(c *CodexClient) {
		if d > 0 {
			c.httpClient.Timeout = d
		}
	}
}

// SetUsageStore attaches the app-level metrics store (metrics.db) for
// per-provider/per-agent token accounting. Nil-safe.
func (c *CodexClient) SetUsageStore(store *appmetrics.Store) {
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
func (c *CodexClient) DrainUsageStores(ctx context.Context) {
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
func (c *CodexClient) usageGateFor() *usageGate {
	c.usageGateMu.Lock()
	defer c.usageGateMu.Unlock()
	if c.usageGate == nil {
		c.usageGate = newUsageGate()
	}
	return c.usageGate
}

// waitForUsageRecordsLocked is the Codex twin of
// Client.waitForUsageRecords (B-06 race-free usageGate — see
// usage_gate.go).
func (c *CodexClient) waitForUsageRecordsLocked(ctx context.Context) {
	c.usageGateFor().waitBounded(ctx)
}

// trackUsageRecord is the Codex Add-path gate — see
// Client.trackUsageRecord: returns the decrement func the record
// goroutine MUST defer. Nil-safe (returns a no-op).
func (c *CodexClient) trackUsageRecord() func() {
	if c == nil {
		return func() {}
	}
	return c.usageGateFor().add()
}

// WithCodexTokenResolver wires an OAuth token resolver. A nil resolver is
// ignored so callers can pass through unset values unconditionally.
func WithCodexTokenResolver(tr TokenResolver, provider string) CodexClientOption {
	return func(c *CodexClient) {
		if tr != nil {
			c.tokenResolver = tr
			c.oauthProvider = provider
		}
	}
}

// NewCodexClient creates a CodexClient with defaults: 120s HTTP timeout,
// slog.Default() logger.
func NewCodexClient(cfg *ModelConfig, opts ...CodexClientOption) *CodexClient {
	if cfg == nil {
		cfg = &ModelConfig{}
	}
	c := &CodexClient{
		config: cfg,
		httpClient: &http.Client{
			Timeout: codexDefaultTimeout,
		},
		logger: slog.Default(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Config returns the current model configuration.
func (c *CodexClient) Config() *ModelConfig {
	c.configMu.RLock()
	defer c.configMu.RUnlock()
	return c.config
}

// codexResponsesPayload is the wire shape of the /responses call. Stream is
// a codexResponsesStreamRequest (bool wire form) rather than a bare bool so
// the streaming and non-streaming callers share one payload type.
type codexResponsesPayload struct {
	Model        string                      `json:"model"`
	Input        string                      `json:"input"`
	Instructions string                      `json:"instructions,omitempty"`
	Stream       codexResponsesStreamRequest `json:"stream"`
	Store        bool                        `json:"store"`
	Tools        []map[string]any            `json:"tools,omitempty"`
	ToolChoice   string                      `json:"tool_choice,omitempty"`
	MaxTokens    int                         `json:"max_output_tokens,omitempty"`
}

// codexResponsesResponse is the subset of the /responses response we parse.
type codexResponsesResponse struct {
	Output []struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Summary []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"summary"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"output"`
	Usage struct {
		InputTokens        int `json:"input_tokens"`
		OutputTokens       int `json:"output_tokens"`
		InputTokensDetails struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"input_tokens_details"`
	} `json:"usage"`
}

// recordUsageStore appends one completed call to the app-level metrics
// store (metrics.db llm_calls + model_performance). No-op without a store
// or observer. Leaf 01 (llm-hop-tracing): the chatOptions trace scope
// (WithTraceID) rides into the record and a missing span ID mints per call
// -- see Client.recordUsageStore.
//
// Leaf 02 (mission-control-foundation, issue #254): the record also carries
// cost_usd / task_id / goal_id, mirroring Client.recordUsageStore. CostUSD
// is resp.CostUSD (the Chat success path prices it from the effective
// config's per-million prices right before this call; nil resp / error
// path = 0). TaskID is chatOpts.taskID verbatim ("" when nil chatOpts);
// GoalID derives via the SetGoalResolver seam (cached, bounded); nil
// resolver -> "". The goal resolution runs in the async record goroutine,
// never on the request path.
func (c *CodexClient) recordUsageStore(cfg *ModelConfig, chatOpts *chatOptions, usage TokenUsage, isErr bool, errMsg string, latencyMs int64, resp *Response) {
	traceID, spanID := traceScopeOf(chatOpts)
	// Serving-tier attribution (llm-serving-tiers TIER-1), same
	// extraction as Client.recordUsageStore; nil response = error path /
	// tier feature off → disabled-path defaults ("" / false / -1).
	tier, tierDegraded, tierDepth := tierMetadataFromResponse(resp)
	observer := c.llmCallObserverFn()
	if c.usageStore == nil && observer == nil {
		return
	}
	// Task attribution is a chatOptions read (request-scoped, safe here).
	recordedTaskID := ""
	if chatOpts != nil {
		recordedTaskID = chatOpts.taskID
	}
	// The response's stamped CostUSD (the Chat success path prices it
	// from the effective config just before this call); nil resp / error
	// path = 0.
	recordedCostUSD := 0.0
	if resp != nil && resp.CostUSD > 0 {
		recordedCostUSD = resp.CostUSD
	}
	agentID := ""
	sessionID := ""
	providerID, modelID := "", ""
	if cfg != nil {
		providerID = cfg.ProviderID
		modelID = cfg.ModelID
	}
	if chatOpts != nil {
		agentID = chatOpts.agentID
		sessionID = chatOpts.sessionID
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
	recordedCostStatus, recordedCostSource := costProvenanceForRecord(isErr, modelID, resp, recordedCostUSD)
	done := c.trackUsageRecord()
	//nolint:gosec // goroutine outlives request context
	go func() {
		defer done()
		sessionID = c.canonicalAttributionSession(sessionID, ctxScopeSession)
		if recordedGoalID == "" {
			recordedGoalID = c.resolveGoalID(recordedTaskID)
		}
		record := appmetrics.LLMCallRecord{
			Timestamp: time.Now(),
			Provider:  providerID,
			ModelID:   modelID,
			AgentID:   agentID,
			SessionID: sessionID,
			// Codex usage payloads decode input/output/cached only;
			// ReasoningTokens stays 0 (not reported).
			TokensSent:      usage.PromptTokens,
			TokensRecv:      usage.CompletionTokens,
			TokensCached:    usage.CachedTokens,
			IsError:         isErr,
			ErrorMessage:    errMsg,
			LatencyMs:       latencyMs,
			LLMTier:         tier,
			LLMTierDegraded: tierDegraded,
			LLMTierDepth:    tierDepth,
			TraceID:         traceID,
			SpanID:          spanID,
			CostUSD:         recordedCostUSD,
			TaskID:          recordedTaskID,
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
// on the Codex client -- same contract as Client.SetLLMCallObserver:
// nil-guarded, fired from recordUsageStore's async goroutine, never blocks
// the request path.
func (c *CodexClient) SetLLMCallObserver(fn func(appmetrics.LLMCallRecord)) {
	if c == nil || fn == nil {
		return
	}
	c.llmCallObserver.Store(&fn)
}

// Chat sends a non-streaming Responses request (stream:false + single JSON
// body) and returns the parsed Response. Callers wanting incremental deltas
// use ChatWithDeltaCallback, which streams via the Responses-API SSE
// protocol (codex_sse.go).
func (c *CodexClient) Chat(ctx context.Context, messages []ChatMessage, opts ...ChatOption) (*Response, error) {
	c.configMu.RLock()
	cfg := c.config
	c.configMu.RUnlock()

	// Apply ChatOption funcs onto the shared chatOptions struct (same
	// package), seeded with config defaults like buildChatRequest does.
	chatOpts := &chatOptions{
		temperature: cfg.Temperature,
		maxTokens:   cfg.MaxTokens,
		topP:        cfg.TopP,
	}
	for _, opt := range opts {
		opt(chatOpts)
	}
	applyCallScope(ctx, chatOpts)
	// Leaf 01 (llm-hop-tracing): wall-clock start for the llm_calls
	// latency stamp (spans the empty-completion retry lane too).
	start := time.Now()

	// Request-scoped model selection (precedence: USER directive
	// WithModelOverride > alias resolution WithResolvedModel > this
	// client's configured default). Per-request copy; stored config
	// untouched. The ledger records the model that actually served.
	effCfg := withRequestModelOverride(cfg, chatOpts)

	payload := c.buildPayload(messages, effCfg, chatOpts, false)
	resp, err := c.doRequestWithEmptyRetry(ctx, payload, effCfg, chatOpts.sessionID, nil)
	if err != nil {
		c.recordUsageStore(effCfg, chatOpts, TokenUsage{}, true, err.Error(), time.Since(start).Milliseconds(), nil)
		return nil, err
	}

	// Dollars charged for THIS response (same per-million prices the
	// budget row below records); zero when prices are unconfigured.
	// Stamped on EVERY success so the response carries its cost even when
	// no budget is wired.
	stampResponseCost(resp, effCfg)

	// Record usage against the budget (mutex-free; Budget locks internally).
	if c.budget != nil {
		c.budget.RecordUsageWithScope(resp.Usage, chatOpts.taskID, chatOpts.sessionID)
		if effCfg.CostPerMillionInput > 0 || effCfg.CostPerMillionOutput > 0 {
			costUSD := float64(resp.Usage.PromptTokens)*effCfg.CostPerMillionInput/1_000_000 +
				float64(resp.Usage.CompletionTokens)*effCfg.CostPerMillionOutput/1_000_000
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

	// Per-provider/per-agent token accounting (metrics.db llm_calls).
	c.recordUsageStore(effCfg, chatOpts, resp.Usage, false, "", time.Since(start).Milliseconds(), resp)

	return resp, nil
}

// ChatWithProgress behaves like Chat, reporting start/done progress stages.
// The Responses call is non-streaming, so intermediate stages are not
// available; the callback receives ProgressStageStarting before the request
// and ProgressStageDone after a successful parse.
func (c *CodexClient) ChatWithProgress(ctx context.Context, messages []ChatMessage, progress ProgressCallback, opts ...ChatOption) (*Response, error) {
	report := func(stage ProgressStage, detail string) {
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
	report(ProgressStageStarting, "Sending Codex request")
	resp, err := c.Chat(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	report(ProgressStageDone, "Response complete")
	return resp, nil
}

// buildPayload converts ChatMessages into the Codex Responses payload:
// last user message → input, concatenated system messages → instructions,
// tools in the flat Responses shape (name/description/parameters at top
// level, not nested under "function"). stream selects wire streaming:
// true POSTs stream:true + Accept: text/event-stream (the codex-rs
// contract), false keeps the single-JSON non-streaming exchange.
func (c *CodexClient) buildPayload(messages []ChatMessage, cfg *ModelConfig, chatOpts *chatOptions, stream bool) *codexResponsesPayload {
	payload := &codexResponsesPayload{
		Model:  cfg.ModelID,
		Stream: codexResponsesStreamRequest{Enabled: stream},
		Store:  false,
	}

	var systemParts []string
	inputText := ""
	for _, msg := range messages {
		switch msg.Role {
		case RoleSystem:
			if msg.Content != "" {
				systemParts = append(systemParts, msg.Content)
			}
		case RoleUser:
			if msg.Content != "" {
				inputText = msg.Content
			}
			// Parts (multimodal) take precedence for serialization; extract
			// text parts since Responses input here is plain text.
			if len(msg.Parts) > 0 {
				var textParts []string
				for _, p := range msg.Parts {
					if p.Type == ContentTypeText && p.Text != "" {
						textParts = append(textParts, p.Text)
					}
				}
				if len(textParts) > 0 {
					inputText = strings.Join(textParts, "\n")
				}
			}
		}
	}
	payload.Input = inputText
	payload.Instructions = strings.Join(systemParts, "\n\n")

	if len(chatOpts.tools) > 0 {
		// Stable wire order: sorted COPY by name (same rule as the OpenAI
		// client — insertion-order drift shuffles the wire bytes and busts
		// provider-side prefix caches; bughunt 2026-10-14).
		sorted := make([]ToolDefinition, len(chatOpts.tools))
		copy(sorted, chatOpts.tools)
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].Function.Name < sorted[j].Function.Name
		})
		tools := make([]map[string]any, len(sorted))
		for i, td := range sorted {
			tool := map[string]any{
				"type": "function",
			}
			if td.Type != "" {
				tool["type"] = td.Type
			}
			tool["name"] = td.Function.Name
			if td.Function.Description != "" {
				tool["description"] = td.Function.Description
			}
			tool["parameters"] = td.Function.Parameters
			tools[i] = tool
		}
		payload.Tools = tools
		payload.ToolChoice = "auto"
		// Contract C9 (sovereign-router-parity leaf 03): capture the
		// offered names for post-parse tool-call validation in
		// parseResponse / parseResponsesSSE. The wire sort is a payload
		// concern; the offered set is the request's declaration
		// (OfferedToolNames dedups). A tool-less request leaves
		// toolcheckNames nil so validation skips byte-identically.
		c.toolcheckNames = OfferedToolNames(chatOpts.tools)
	}

	if chatOpts.maxTokens > 0 {
		payload.MaxTokens = chatOpts.maxTokens
	}

	return payload
}

// doRequest sends the payload and parses the response. cfg must be captured
// under lock by the caller. sessionID is the current turn's session ID
// (WithTaskScope) used for session-affinity headers; empty when unset.
// onDelta selects the wire protocol: non-nil consumes the Responses-API SSE
// event stream (payload must be built with stream=true); nil parses the
// legacy single-JSON body.
func (c *CodexClient) doRequest(ctx context.Context, payload *codexResponsesPayload, cfg *ModelConfig, sessionID string, onDelta DeltaCallback) (*Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, &ClientError{Message: "failed to marshal request", Cause: err}
	}

	url := strings.TrimSuffix(cfg.BaseURL, "/") + "/responses"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, &ClientError{Message: "failed to create request", Cause: err}
	}

	req.Header.Set("Content-Type", "application/json")
	// codex-rs streams every /responses call: its request builder inserts
	// Accept: text/event-stream (codex-rs/codex-api/src/endpoint/responses.rs,
	// ResponsesClient::stream). Mirror that on the streaming path.
	if payload.Stream.Enabled {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	req.Header.Set("User-Agent", codexUserAgent)
	req.Header.Set("originator", codexOriginator)
	// Session affinity: codex-rs sends its per-session UUID in a `session_id`
	// HEADER (openai/codex commit 6f2b01b). The value is the current turn's
	// session ID (WithTaskScope → chatOptions.sessionID); when unset the
	// header is omitted entirely, matching codex-rs. The sentinel-
	// substitution pass over ExtraHeaders below can override or supply this
	// same header config-side.
	if sessionID != "" {
		req.Header.Set("session_id", sessionID)
	}

	req.Header.Set("OpenAI-Beta", codexResponsesBeta)

	// Resolve OAuth token when a resolver is wired; otherwise fall back to
	// the static API key.
	token := ""
	if c.tokenResolver != nil && c.oauthProvider != "" {
		token, err = c.tokenResolver.ResolveToken(ctx, c.oauthProvider)
		if err != nil {
			return nil, &ClientError{Message: "failed to resolve OAuth token", Cause: err}
		}
	} else if cfg.APIKey != "" {
		token = cfg.APIKey
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		// ChatGPT-Account-ID is derived from the access-token JWT; any
		// parse failure silently omits the header.
		if accountID := codexAccountID(token); accountID != "" {
			req.Header.Set("ChatGPT-Account-ID", accountID)
		}
	}

	// Static configured headers (ModelConfig.ExtraHeaders) are applied last
	// so they can override the Cloudflare/client defaults above. Values
	// support the "${session_id}" sentinel (exact full-value match, same
	// contract as the OpenAI-shaped client's applyExtraHeaders): it is
	// substituted with the current turn's session ID, and a value empty
	// after substitution omits the header.
	for k, v := range cfg.ExtraHeaders {
		if v == sessionIDHeaderSentinel {
			v = sessionID
		}
		if v == "" {
			continue
		}
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, &ClientError{Message: "request failed", Cause: err}
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil {
			c.logger.Debug("codex: close response body", "error", cerr)
		}
	}()

	// Read the body ONLY on paths that consume it. The streaming SUCCESS
	// path must consume resp.Body incrementally (A-HIGH, bughunt
	// 2026-09-04): a preemptive io.ReadAll made streaming cosmetic —
	// deltas fired only after server close, and an SSE keep-alive stream
	// that stayed open stalled the turn until the 120s http timeout. The
	// ERROR path drains the body on BOTH modes: on a non-200 the stream
	// never starts, and quota-window 429 bodies must reach
	// codexErrorFromResponse on the streaming path too, or every
	// streaming 429 degrades to RateLimitError and short-retries a
	// hours-long quota window (anthropic.go handles streaming errors the
	// same way).
	var respBody []byte
	if resp.StatusCode != http.StatusOK || !payload.Stream.Enabled {
		respBody, err = io.ReadAll(resp.Body)
		if err != nil {
			return nil, &ClientError{Message: "failed to read response", Cause: err}
		}
	}

	if resp.StatusCode != http.StatusOK {
		// Typed classification (codex_errors.go): 429 becomes
		// *RateLimitError (Retry-After honored; quota-window bodies become
		// *QuotaResetError), other non-200s become *APIError — the same
		// lanes the OpenAI-compat client produces, so PM rotation and the
		// quota early-exits classify codex failures correctly. The
		// streaming path has no buffered body (it is consumed
		// incrementally), so only the header feeds the classification.
		return nil, codexErrorFromResponse(
			resp.StatusCode,
			respBody,
			resp.Header.Get("Retry-After"),
			cfg.ProviderID,
			cfg.ModelID,
		)
	}

	if payload.Stream.Enabled {
		// Streaming exchange: the body is a Responses-API SSE event stream
		// (response.output_text.delta / response.completed lifecycle). The
		// accumulated Response is equivalent to the non-streaming parse;
		// see codex_sse.go for the event grammar and upstream citations.
		// resp.Body is consumed INCREMENTALLY by the scanner (deltas fire
		// as events arrive; stop-at-terminal ends the read without needing
		// EOF); Close stays with the defer above.
		return c.parseResponsesSSE(resp.Body, cfg, onDelta)
	}

	var parsed codexResponsesResponse
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, &ClientError{Message: "failed to parse response", Cause: err}
	}
	return c.parseResponse(&parsed, cfg)
}

// doRequestWithEmptyRetry wraps doRequest with the empty-completion retry
// contract of internal/llm/AGENTS.md: a blank/whitespace completion with no
// tool call is a provider FLAKE, re-dispatched IMMEDIATELY within the short
// budget (no plan sleep — a served-but-blank body is not a rate-limit window)
// and surfaced as the BARE ErrEmptyResponse sentinel on exhaustion so the
// agent loop's generic branch records the alias failure and rotation lands on
// the local fallback instead of terminalizing the turn with an empty reply.
//
// ONLY the empty sentinel is retried: every other failure keeps Codex's
// existing single-shot shape (its transport errors are already classified by
// codexErrorFromResponse for the caller's PM rotation, and short-retrying
// them here would double-retry a 429/quota window). Codex had no retry loop
// before this — this is the empty-completion lane only.
func (c *CodexClient) doRequestWithEmptyRetry(ctx context.Context, payload *codexResponsesPayload, cfg *ModelConfig, sessionID string, onDelta DeltaCallback) (*Response, error) {
	var lastErr error
	for attempt := 1; attempt <= DefaultEmptyCompletionRetries; attempt++ {
		resp, err := c.doRequest(ctx, payload, cfg, sessionID, onDelta)
		if err == nil {
			return resp, nil
		}
		if !errors.Is(err, ErrEmptyResponse) {
			return nil, err
		}
		lastErr = err
		c.logger.Warn("Empty completion, retrying (codex)",
			"provider", cfg.ProviderID,
			"model", cfg.ModelID,
			"attempt", attempt,
			"max_retries", DefaultEmptyCompletionRetries,
		)
		// Leaf 10 (C5): retry scheduled — one error_records row per
		// retried transient failure (exhaustion stays unrecorded).
		if attempt < DefaultEmptyCompletionRetries {
			recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
				cfg.ProviderID, cfg.ModelID, errorTypeEmptyResponse, err, attempt)
		}
	}
	return nil, lastErr
}

// parseResponse converts the Responses output items into the common Response.
//
// Empty-completion classification (parity with the openai and anthropic
// parsers): a 200-OK body with no output_text and no function call produced
// NOTHING the caller can send — return the BARE ErrEmptyResponse sentinel
// instead of a success with empty content, so the caller rotates to the local
// fallback rather than completing the turn with garbage. A reasoning summary
// ALONE is not an answer (the agent loop would have nothing to reply with), so
// it classifies too — the same rule this client's streaming parser applies.
// Whitespace-only output_text is the same failure; leading whitespace on REAL
// content passes byte-identical.
func (c *CodexClient) parseResponse(parsed *codexResponsesResponse, cfg *ModelConfig) (*Response, error) {
	resp := &Response{
		Model: cfg.ModelID,
	}

	var contentB strings.Builder
	var reasoningB strings.Builder
	hasFunctionCall := false

	for _, item := range parsed.Output {
		switch item.Type {
		case "message":
			for _, part := range item.Content {
				if part.Type == "output_text" && part.Text != "" {
					contentB.WriteString(part.Text)
				}
			}
		case "reasoning":
			for _, part := range item.Summary {
				if part.Type == "summary_text" && part.Text != "" {
					reasoningB.WriteString(part.Text)
				}
			}
		case "function_call":
			hasFunctionCall = true
			resp.ToolCalls = append(resp.ToolCalls, ToolCall{
				ID:   item.CallID,
				Type: "function",
				Function: ToolCallFunction{
					Name:      item.Name,
					Arguments: item.Arguments,
				},
			})
		}
	}

	resp.Content = contentB.String()
	resp.Reasoning = reasoningB.String()
	resp.Usage = TokenUsage{
		PromptTokens:     parsed.Usage.InputTokens,
		CompletionTokens: parsed.Usage.OutputTokens,
		TotalTokens:      parsed.Usage.InputTokens + parsed.Usage.OutputTokens,
		CachedTokens:     parsed.Usage.InputTokensDetails.CachedTokens,
	}
	if hasFunctionCall {
		resp.FinishReason = "tool_calls"
	} else {
		resp.FinishReason = "stop"
	}

	// Empty-completion classification (see the doc comment). Reasoning
	// summaries alone are not an answer — the caller would have nothing to
	// reply with — so judge text+reasoning TOGETHER, matching the openai
	// streaming parser's rule.
	if !hasFunctionCall &&
		strings.TrimSpace(resp.Content) == "" &&
		strings.TrimSpace(resp.Reasoning) == "" {
		return nil, ErrEmptyResponse
	}

	// Contract C9 (sovereign-router-parity leaf 03): function_call items are
	// validated AFTER the empty-completion gate (which keeps its precedence)
	// and BEFORE the Response returns to doRequestWithEmptyRetry / the
	// executor. The bare ErrToolCallInvalid sentinel is NOT the empty
	// sentinel, so the empty-retry wrapper returns it single-shot (existing
	// behavior for every non-empty error). toolcheckNames is nil on a
	// tool-less request: validation skips byte-identically.
	if verr := validateOfferedToolCalls(resp.ToolCalls, c.toolcheckNames); verr != nil {
		c.logger.Warn("tool call failed validation (codex)",
			"model", cfg.ModelID,
			"detail", firstInvalidToolCall(resp.ToolCalls, c.toolcheckNames),
		)
		return nil, verr
	}

	return resp, nil
}

// Ensure CodexClient satisfies Chatter.
var _ Chatter = (*CodexClient)(nil)
