package llm

import (
	"net/url"

	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/internal/llm/metrics"
	appmetrics "github.com/bhodgens/meept/internal/metrics"
	"github.com/bhodgens/meept/pkg/id"
)

const (
	defaultTimeout = 120 * time.Second
	// defaultShortRetries is the nil-safe ShortRetries budget for the
	// policy-engine retry loops (leaf 03 Task 5; mirrors
	// config.DefaultFailurePolicyShortRetries, D4/D8). The old
	// maxRetries/streamMaxRetries/30s-cap constants left with the loops
	// they hardcoded.
	defaultShortRetries = 3
)

// HTTP status codes that warrant a retry
var retryableStatusCodes = map[int]bool{
	429: true, // Too Many Requests
	500: true, // Internal Server Error
	502: true, // Bad Gateway
	503: true, // Service Unavailable
	504: true, // Gateway Timeout
	529: true, // Overloaded (Anthropic-specific)
}

// Error types

// APIError is returned when the remote API returns an error response.
type APIError struct {
	StatusCode int
	Detail     string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Detail)
}

func (e *APIError) UserMessage() string {
	switch e.StatusCode {
	case 401:
		return "authentication failed — check your API key"
	case 403:
		return "access denied — check your API key permissions"
	case 404:
		return "model not found — check your model configuration"
	case 429:
		return "rate limit exceeded — please wait and try again"
	case 500, 502, 503:
		return "provider is experiencing issues — will retry"
	default:
		return fmt.Sprintf("API error (status %d)", e.StatusCode)
	}
}

// ClientError is the base error for LLM client errors.
type ClientError struct {
	Message string
	Cause   error
}

func (e *ClientError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Cause)
	}
	return e.Message
}

func (e *ClientError) Unwrap() error {
	return e.Cause
}

func (e *ClientError) UserMessage() string {
	return e.Message
}

// Client is an HTTP client for OpenAI-compatible chat completions endpoints.
type Client struct {
	config        *ModelConfig
	configMu      sync.RWMutex
	budget        *Budget
	httpClient    *http.Client
	logger        *slog.Logger
	metricsStore  *metrics.Store
	tokenCache    ResponseCache
	keyBuilder    *CacheKeyBuilder
	semanticCache *SemanticCache
	tokenResolver TokenResolver
	oauthProvider string
	extraHeaders  map[string]string
	uploadStore   UploadStore
	// usageStore is the app-level metrics store (metrics.db). When set,
	// every completed call (success or terminal failure) appends to the
	// llm_calls ledger and the model_performance rollup for per-provider
	// /per-agent token accounting.
	usageStore *appmetrics.Store
	// usageGate tracks in-flight recordUsageStore goroutines so shutdown
	// can drain them under a hard ceiling (issue #226) instead of
	// dropping a ledger row when metrics.db closes mid-write.
	// Race-free counter (B-06): replaces the former usageWG — see
	// usage_gate.go. Lazily created under usageGateMu.
	usageGate   *usageGate
	usageGateMu sync.Mutex
	// quotaMaxWait is the upper bound applied to derived quota waits
	// (llm.quota_retry.max_wait). Zero falls back to DefaultQuotaMaxWait.
	// Classification itself is always on: a quota-window error must be
	// distinguishable regardless of retry config (retry-on-quota is the
	// caller's decision).
	quotaMaxWait time.Duration
	// failurePolicy is the injected tree-02 policy config (leaf 03 Task 5):
	// ShortRetries bounds every loop's retry budget; nil-safe default 3.
	failurePolicy *FailurePolicyConfig
	// swapDispatch is the llama-swap dispatch feed (llama-swap-runtime
	// 03-verification/01): fired from buildChatRequest on EVERY chat
	// dispatch with (providerID, sessionID, modelID, baseURL), before the
	// wire call. The RuntimeManager's idle-TTL driver and dispatch-fed
	// teardown registry consume it. Nil (unwired) = one nil compare, no-op.
	swapDispatch func(providerID, sessionID, taskID, modelID, baseURL string)
	// swapCompletion is the llama-swap COMPLETION feed (the dispatch twin):
	// a REQUEST-LIFECYCLE event fired exactly once per Chat /
	// ChatWithProgress / ChatWithDeltaCallback return — success, every
	// error class, ctx cancel — via a deferred fireSwapCompletion at each
	// chat entry point (bughunt 2026-11-30 W2; an errored request is still
	// DONE producing and must count toward idle, so the baseline never
	// stays dispatch-only for the slow/refusing requests most likely to
	// outlive the TTL). The RuntimeManager's idle-TTL driver keys its idle
	// baseline on max(dispatch, completion). Warm never fires it (and the
	// warm dispatch feed is suppressed — bughunt 2026-11-30 W3). Nil
	// (unwired) = one nil compare, no-op.
	swapCompletion func(providerID, sessionID, taskID, modelID, baseURL string)
	// toolcheckNames carries the request's offered tool function names
	// (Contract C9, sovereign-router-parity leaf 03) for post-parse
	// tool-call validation in doRequest/doStreamRequest. Request-scoped
	// state stamped by buildChatRequest from chatOpts.tools and read by the
	// transport layer within the same call — it never mutates shared client
	// configuration. Empty/nil on a tool-less request: validation skips
	// (the offered-empty rule keeps no-tool turns byte-identical).
	toolcheckNames []string
	// concurrencyGate limits concurrent requests for this model/provider.
	// When nil, no limit is enforced. Two-lane slot gate (tree 04 leaf
	// 03): replaces the raw buffered channel so interactive acquires
	// can jump the wait list under a starvation guard.
	concurrencyGate *slotGate

	// pacer is the adaptive 429 pacer (tree 02 leaf 05, D15). Nil =
	// feature off, zero overhead (typed-nil guard in SetPacer).
	pacer *AdaptivePacer

	// sessionAffinity is the injected llm.session_affinity config
	// (session-affinity tree leaf 02). Nil = header off (SetSession-
	// AffinityConfig guard; the daemon wires DefaultConfig() defaults).
	// Read by applyAffinityHeader on both request-builder paths.
	sessionAffinity *AffinityConfig

	// akvOnce lazily creates the AKV lane state (branch 06 leaf 03, C10);
	// akv holds the [llm.akv] config and the per-(host, session) capability
	// cache. Nil until first use — the disabled path allocates nothing on
	// the wire.
	akvOnce sync.Once
	akv     *akvState

	// llmCallObserver is the leaf-01 (llm-hop-tracing) seam: when set,
	// every completed llm_calls-shaped record (success AND failure) is
	// ALSO handed to the callback from recordUsageStore's async goroutine
	// -- it never runs on the request goroutine and never blocks the call
	// path. Nil = off (SetLLMCallObserver nil-guard).
	//
	// Atomic: the fan-out setter writes under ProviderManager's pm.mu while
	// every completed call's recordUsageStore goroutine reads this field; a
	// plain func-field write racing request-path reads is a data race
	// (bughunt 2026-11-07 infra-fixes F-3).
	llmCallObserver atomic.Pointer[func(appmetrics.LLMCallRecord)]

	// goalResolverSeam is the mission-control-foundation leaf 02 seam
	// (shared with the Anthropic/Codex twins, issue #254): when set,
	// recordUsageStore derives the GoalID for a task-attributed call by
	// resolving taskID -> goalID through it (the daemon wires a closure
	// over the task store; internal/llm never imports internal/task).
	goalResolverSeam
}

// SetGoalResolver attaches the taskID -> goalID resolver used to stamp
// GoalID on llm_calls records (mission-control-foundation leaf 02).
// Nil-safe (nil receiver and nil fn ignored, mirroring SetLLMCallObserver's
// attach-only contract). The resolver is called from the record goroutine
// OFF the request path; results are cached per client.
func (c *Client) SetGoalResolver(fn func(taskID string) string) {
	if c == nil {
		return
	}
	c.setGoalResolver(fn)
}

// llmCallObserverFn loads the attached observer (nil when unset).
func (c *Client) llmCallObserverFn() func(appmetrics.LLMCallRecord) {
	if p := c.llmCallObserver.Load(); p != nil {
		return *p
	}
	return nil
}

// DefaultQuotaMaxWait mirrors config.DefaultQuotaRetryMaxWait without
// importing internal/config (which would create a cycle via tools/mcp).
const DefaultQuotaMaxWait = 24 * time.Hour

// SetQuotaMaxWait sets the quota wait upper bound. Nil-receiver safe.
func (c *Client) SetQuotaMaxWait(d time.Duration) {
	if c == nil || d <= 0 {
		return
	}
	c.quotaMaxWait = d
}

// SetFailurePolicyConfig injects the tree-02 failure-policy config (leaf 03
// Task 5): ShortRetries bounds all retry loops; a nil or invalid (<=0)
// ShortRetries keeps the nil-safe default of 3 (config.DefaultFailurePolicy-
// ShortRetries). Nil-receiver safe. The wiring point mirrors SetQuotaMaxWait;
// the daemon maps config.FailurePolicyConfig onto *llm.FailurePolicyConfig
// there (internal/llm cannot import internal/config — import cycle).
func (c *Client) SetFailurePolicyConfig(cfg *FailurePolicyConfig) {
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

// SetPacer injects the adaptive 429 pacer (tree 02 leaf 05, D15). Nil
// pacer (or nil receiver) = pacing off, zero overhead — the guard is the
// typed-nil pattern (repo rule): a nil *AdaptivePacer must not produce a
// non-nil interface that later panics.
func (c *Client) SetPacer(p *AdaptivePacer) {
	if c == nil || p == nil {
		return
	}
	c.pacer = p
}

// shortRetryBudget returns the loop retry count: the injected config value
// or the nil-safe default (leaf 03 Task 5).
func (c *Client) shortRetryBudget() int {
	if c != nil && c.failurePolicy != nil && c.failurePolicy.ShortRetries > 0 {
		return c.failurePolicy.ShortRetries
	}
	return defaultShortRetries
}

// policyCfg resolves the injected policy config or the package defaults.
func (c *Client) policyCfg() FailurePolicyConfig {
	if c != nil && c.failurePolicy != nil {
		return *c.failurePolicy
	}
	return FailurePolicyConfig{
		Horizon:      24 * time.Hour,
		BaseThrottle: 30 * time.Second,
		PollFloor:    time.Hour,
	}
}

// isTransientTransportError reports whether err is a CONNECTION-level
// failure (the socket died: EOF mid-body, reset, broken pipe) rather than
// anything the provider answered. This is the shape a proxy leaves behind
// when its serving process is killed mid-stream (socrates litellm
// uvicorn-worker storm, 2026-11-23: "stream read failed: unexpected EOF"
// while the upstream kept generating at full speed). The transport-retry
// lane (ModelConfig.TransientRetries) funds one same-provider re-dial for
// exactly this class.
//
// Deliberately EXCLUDED: context deadline/cancel (the caller's budget —
// re-dialing into a dead ctx burns the alias timeout for nothing), and
// anything carrying an HTTP status (throttle/server/client lanes own
// those). The Cause chain is unwrapped via errors.Is, so a ClientError
// wrapping io.ErrUnexpectedEOF or a net.(*OpError) matching
// syscall.ECONNRESET/ EPIPE classifies; a wrapped context error does not.
func isTransientTransportError(err error) bool {
	if err == nil {
		return false
	}
	// Caller-budget errors are never transport flakes.
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	// Bughunt L3 (belt-and-braces): a typed error that declares itself
	// NonRetryable is never a transport flake, even when its message
	// happens to carry a transport substring ("... EOF"). Today every
	// typed NonRetryable error carries an HTTP status and already exits
	// via the status check below; this guard makes that safety explicit
	// instead of a side effect of construction.
	if nr, ok := errors.AsType[NonRetryableError](err); ok && nr.NonRetryable() {
		return false
	}
	// An HTTP status means the provider ANSWERED — the status lanes own it.
	if status, _ := errorStatusAndHeader(err); status != 0 {
		return false
	}
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return true
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true // reset/refused/pipe at the socket layer
	}
	// http2 / transport wrappers that carry no typed cause (rare): the
	// client's own wrappers stamp these message prefixes at the read and
	// dial sites. Bughunt L9: the bare 3-char "EOF" marker was removed —
	// ANY untyped error mentioning those three letters classified as
	// transient (the M2 shape: a TTSR StreamAbortedError whose condition
	// contains "EOF"). io.EOF / io.ErrUnexpectedEOF still classify through
	// the typed errors.Is above, and the real wire shape is the wrapped
	// "unexpected EOF" (uvicorn worker-kill, 2026-11-23), so "unexpected
	// EOF" stays as the substring form for untyped wrappers.
	msg := err.Error()
	for _, marker := range []string{
		"stream read failed",
		"failed to read response",
		"request failed: Post", // dial/round-trip wrapper (Go http client)
		"unexpected EOF",
		"connection reset",
		"broken pipe",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// doRequestRetryTransport wraps a dispatch closure with the per-model
// transient-transport re-dial lane (ModelConfig.TransientRetries). A
// connection-level failure (proxy worker killed mid-request: EOF/reset)
// re-dials the SAME provider immediately, up to cfg.TransientRetries
// times, WITHOUT consuming a shortRetries attempt and without surfacing
// to the rotation/alias-failure layer while budget remains. Zero budget
// (the default) makes this a transparent pass-through: byte-identical to
// the pre-feature single-dispatch behavior.
//
// The lane funds ONLY the transport class: every other error (status-
// carrying, quota, refusal, overflow, empty sentinel) returns to the
// caller's classification loop untouched. A dead caller ctx also returns
// immediately — re-dialing into a cancelled context cannot succeed.
func (c *Client) doRequestRetryTransport(
	ctx context.Context,
	cfg *ModelConfig,
	call func() (*Response, error),
) (*Response, error) {
	resp, err := call()
	left := 0
	if cfg != nil {
		left = cfg.TransientRetries
	}
	for left > 0 && err != nil && ctx.Err() == nil && isTransientTransportError(err) {
		left--
		c.logger.Warn("Transient transport failure, re-dialing same provider",
			"provider", cfg.ProviderID,
			"model", cfg.ModelID,
			"redials_remaining", left,
			"error", err,
		)
		resp, err = call()
	}
	return resp, err
}

// doStreamRequestRetryTransport is the streaming twin. Same lane, plus the
// DUPLICATION GUARD: a stream that already delivered user-visible deltas
// (content, reasoning (bughunt H7), or partial tool-call arguments captured
// into retryState) is NEVER re-dialed — the server restarts generation from
// scratch, so a second partial answer would concatenate with the first (the
// same duplicated-content defect the attempt-tagged PM callback solves at
// the rotation layer, internal/llm AGENTS.md / provider_manager.go
// "accumulate with attempt tagging"). The partial state lives in
// retryState only after savePartialState ran (every doStreamRequest error
// path calls it before returning), so the zero-delta check is: no
// accumulated content AND no accumulated reasoning AND no tool-call
// accumulators.
func (c *Client) doStreamRequestRetryTransport(
	ctx context.Context,
	cfg *ModelConfig,
	retryState *streamRetryState,
	call func() (*Response, int, error),
) (*Response, int, error) {
	resp, status, err := call()
	left := 0
	if cfg != nil {
		left = cfg.TransientRetries
	}
	for left > 0 && err != nil && ctx.Err() == nil && isTransientTransportError(err) {
		// Bughunt H7: the guard must also see REASONING deltas — a thinking
		// model that delivered reasoning tokens then died has
		// accumulated.Len()==0, and re-dialing would discard the dead
		// attempt's reasoning (the server restarts from scratch, so the
		// reasoning the caller already got is lost either way, and usage
		// under-counts). reasoning is now saved by savePartialState.
		if retryState != nil && (retryState.accumulated.Len() > 0 || len(retryState.toolCallAccums) > 0 || retryState.reasoning.Len() > 0) {
			c.logger.Warn("Mid-stream transport failure with delivered deltas: not re-dialing (duplication guard)",
				"provider", cfg.ProviderID,
				"model", cfg.ModelID,
				"error", err,
			)
			return resp, status, err
		}
		left--
		c.logger.Warn("Stream transport failure before first delta, re-dialing same provider",
			"provider", cfg.ProviderID,
			"model", cfg.ModelID,
			"redials_remaining", left,
			"error", err,
		)
		resp, status, err = call()
	}
	return resp, status, err
}

// shortThrottleSleep is the ONE throttle wait policy for all five retry
// loops (leaf 03: no sixth divergent copy). given the failed response
// headers, the plan, and the attempt index, it returns how long to wait:
//   - the server Retry-After (ParseRetryAfter, D6) always wins when later
//     than the plan's computed step — never hit a provider before it says;
//   - but never longer than the plan's Max step, so a huge Retry-After
//     cannot burn the short budget wall-clock (capped by the plan, D8).
//
// On a bare throttle with no server schedule the plan's exponential step
// applies. The returned time.Time is the absolute wake instant.
func shortThrottleSleep(header http.Header, plan BackoffPlan, now time.Time, attempt int) time.Duration {
	step := plan.NextAttempt(now, attempt, time.Time{}).Sub(now)
	if date, delta, present := ParseRetryAfter(header); present {
		serverAt := date
		if date.IsZero() {
			serverAt = now.Add(delta)
		}
		if wait := serverAt.Sub(now); wait > step {
			step = wait
		}
	}
	// F3 fix (property-test finding 2026-11-06): honor the doc contract —
	// raise to the server schedule but NEVER past the plan's Max step, so
	// a huge Retry-After cannot burn the short budget wall-clock (D8).
	if plan.Max > 0 && step > plan.Max {
		step = plan.Max
	}
	// The horizon is a hard ceiling too (D8: never wait past GiveUpAt).
	if g := plan.GiveUpAt.Sub(now); g >= 0 && step > g {
		step = g
	}
	if step < 0 {
		step = 0
	}
	return step
}

// ClientOption is a functional option for configuring a Client.
type ClientOption func(*Client)

// toolCallAccum accumulates tool call data across stream chunks and retry attempts.
type toolCallAccum struct {
	ID        string
	Name      string
	Arguments strings.Builder
}

// streamRetryState tracks state across stream retry attempts.
// D4: Used for retry with resume capability.
type streamRetryState struct {
	// lastEventID tracks the last successfully processed event for resume
	lastEventID string
	// accumulated content from prior attempts
	accumulated strings.Builder
	// reasoning from prior attempts (bughunt H7): savePartialState used to
	// skip reasoningBuilder, so a thinking model that emitted reasoning
	// tokens then died looked "zero-delta" to the transient re-dial guard
	// and got re-dialed, discarding the dead attempt's reasoning + usage.
	reasoning strings.Builder
	// tool call accumulators from prior attempts
	toolCallAccums map[int]*toolCallAccum
	// usage from prior attempts
	usage TokenUsage
	// deltasSent counts how many deltas were sent to the callback
	deltasSent int
	// isResume is true if this attempt should resume from lastEventID
	isResume bool
}

// WithBudget sets the token budget for the client.
func WithBudget(budget *Budget) ClientOption {
	return func(c *Client) {
		c.budget = budget
	}
}

// WithLogger sets the logger for the client.
func WithLogger(logger *slog.Logger) ClientOption {
	return func(c *Client) {
		c.logger = logger
	}
}

// WithTimeout sets the HTTP timeout for the client.
func WithTimeout(timeout time.Duration) ClientOption {
	return func(c *Client) {
		c.httpClient.Timeout = timeout
	}
}

// WithMetricsStore sets the metrics store for the client.
func WithMetricsStore(store *metrics.Store) ClientOption {
	return func(c *Client) {
		c.metricsStore = store
	}
}

// SetMetricsStore sets the metrics store after client creation.
// This is used when the metrics store is created after the client
// (e.g. in daemon wiring where the store lives in daemon.go).
func (c *Client) SetMetricsStore(store *metrics.Store) {
	if store != nil {
		c.metricsStore = store
	}
}

// SetUsageStore attaches the app-level metrics store (metrics.db) for
// per-provider/per-agent token accounting. Nil-safe.
func (c *Client) SetUsageStore(store *appmetrics.Store) {
	if c == nil || store == nil {
		return
	}
	c.usageStore = store
}

// waitForUsageRecords waits for in-flight recordUsageStore goroutines to
// finish, bounded by ctx (issue #226 shutdown drain + B-06 fix). The
// usageGate has no Add/Wait ordering constraint: a record created DURING
// the wait increments the same counter, so the wait extends and the
// record is captured — never orphaned (see usage_gate.go).
func (c *Client) waitForUsageRecords(ctx context.Context) {
	c.usageGateFor().waitBounded(ctx)
}

// usageGate lazily creates the client's usage gate. Created under
// usageGateMu so a concurrent drain + first record cannot lose the
// initialization race.
func (c *Client) usageGateFor() *usageGate {
	c.usageGateMu.Lock()
	defer c.usageGateMu.Unlock()
	if c.usageGate == nil {
		c.usageGate = newUsageGate()
	}
	return c.usageGate
}

// DrainUsageStores waits for in-flight recordUsageStore goroutines to
// finish their llm_calls ledger writes, bounded by ctx (issue #226). The
// daemon Stop path calls this under a hard ~2s ceiling BEFORE the metrics
// store closes, so a completed call's row lands instead of being dropped
// mid-shutdown. Nil-safe and cheap when nothing is in flight.
func (c *Client) DrainUsageStores(ctx context.Context) {
	if c == nil {
		return
	}
	c.waitForUsageRecords(ctx)
}

// SetLLMCallObserver attaches the llm-hop-tracing observer seam (leaf 01):
// fn receives one appmetrics.LLMCallRecord per completed call -- the same
// record shape recordUsageStore builds, including the TraceID/SpanID
// stamps -- fired from recordUsageStore's async goroutine so it never
// blocks the request path and never runs inside the request goroutine's
// critical section. Nil fn (or nil receiver) clears/disables the seam.
func (c *Client) SetLLMCallObserver(fn func(appmetrics.LLMCallRecord)) {
	if c == nil || fn == nil {
		return
	}
	c.llmCallObserver.Store(&fn)
}

// Semantic cache partition keys: lookup/store partition by (model,
// instruction scope) so answers never leak across models or scopes
// (llm-serving-tiers leaf 02; findings 1.3 item 5). semanticPartitionFor
// derives the partition from the request's EFFECTIVE model (request-scoped
// override first, then the client default).
func (c *Client) semanticPartitionFor(cfg *ModelConfig, o *chatOptions) string {
	if cfg == nil {
		return ""
	}
	part := cfg.ModelID
	if o != nil {
		_, modelID, _, ok := o.requestModelOverride(cfg)
		if ok && modelID != "" {
			part = modelID
		}
	}
	return part
}

// semanticLookupBehindMiss is the ONE wrapper all cache-consulting paths
// funnel through: exact-key FIRST (the caller already missed), then the
// semantic tier strictly behind the miss. A nil/disabled cache, any error
// shape, or an embedder failure all degrade to miss -- the turn proceeds
// to the budget gate exactly as before (never parked, never errored,
// ErrEmptyResponse accounting untouched).
func (c *Client) semanticLookupBehindMiss(ctx context.Context, cfg *ModelConfig, o *chatOptions, messages []ChatMessage) (*Response, bool) {
	if o != nil && o.noCache {
		return nil, false
	}
	if c.semanticCache == nil || !c.semanticCache.Enabled() || o == nil {
		return nil, false
	}
	part := c.semanticPartitionFor(cfg, o)
	if part == "" {
		return nil, false
	}
	resp, hit, err := c.semanticCache.LookupBehindMiss(ctx, part, messagesPromptText(messages))
	if err != nil || !hit {
		return nil, false
	}
	// Serve-side tool-call exemption (leaf 02 hard constraint): a
	// semantic hit NEVER serves a response carrying tool calls -- the
	// tool call IS the answer (classifyAnthropicEmpty exemption shape),
	// and serving one would replace the whole turn with the tool never
	// running. Falls through to the live path.
	if resp == nil || resp.HasToolCalls() {
		return nil, false
	}
	return resp, true
}

// cacheHitResponse returns a COPY of a stored cache response with CostUSD
// zeroed (bughunt budget-double-count fix): a prefix-cache or semantic-cache
// serve costs ~nothing at the provider, but the stored response carries the
// ORIGINAL call's dollar cost — and the agent loop accumulates
// Response.CostUSD into LastTurnCostUSD on every serve, re-charging the
// original call against the daily budget each time the cache hits. Token
// counts stay intact (usage telemetry is unaffected); only the dollar field
// is zeroed. The copy matters: the cache entry is a shared pointer, and
// mutating it in place would corrupt the stored response for every later
// reader. A nil response passes through nil (callers only reach this on a
// hit, but the guard keeps the helper standalone-safe).
//
// The copy is DEEP over the mutable fields (bughunt 2026-11-24 P4). A plain
// struct copy shares two things with the stored entry: the ToolCalls backing
// array — an element write through the copy lands in the STORED entry, and an
// append lands in the shared spare capacity, so the stored entry's elements
// change while its len stays put — and the Metadata map, where any write or
// delete through the copy is a write through to the stored entry. ToolCall is
// value-only (strings inside ToolCallFunction), so cloning the slice clones
// the elements. Metadata values are the frozen llm_tier scalar set (float64,
// bool, string), so a top-level map clone is sufficient; a future caller that
// stores a pointer or slice under a Metadata key must clone it there, not
// here. Nil slice and nil map stay nil: callers assert nil for "no signaling".
func cacheHitResponse(resp *Response) *Response {
	if resp == nil {
		return nil
	}
	cp := *resp
	cp.CostUSD = 0
	if resp.ToolCalls != nil {
		cp.ToolCalls = append([]ToolCall(nil), resp.ToolCalls...)
	}
	if resp.Metadata != nil {
		cp.Metadata = make(map[string]any, len(resp.Metadata))
		maps.Copy(cp.Metadata, resp.Metadata)
	}
	return &cp
}

// semanticStoreAfterSuccess records a completed LIVE response into the
// semantic tier after the exact-key Put. Best-effort: embedder failure is
// silent; tool-call-bearing responses are skipped entirely so they can
// never be served semantically later (leaf 02 hard constraint).
func (c *Client) semanticStoreAfterSuccess(ctx context.Context, cfg *ModelConfig, o *chatOptions, messages []ChatMessage, resp *Response) {
	if o != nil && o.noCache {
		return
	}
	if c.semanticCache == nil || !c.semanticCache.Enabled() || resp == nil || resp.HasToolCalls() {
		return
	}
	part := c.semanticPartitionFor(cfg, o)
	if part == "" {
		return
	}
	c.semanticCache.Store(ctx, part, messagesPromptText(messages), resp)
}

// messagesPromptText flattens the message list into the text the semantic
// tier embeds: every turn's role + content so conversation context is
// not erased (embedding the final user message alone would underdetermine
// the answer).
func messagesPromptText(messages []ChatMessage) string {
	var b strings.Builder
	for i, m := range messages {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(string(m.Role))
		b.WriteString(": ")
		b.WriteString(m.Content)
	}
	return b.String()
}

// WithSemanticCache attaches the opt-in semantic cache tier (leaf 02).
// A nil cache is the disabled posture: the lookup seam is never
// consulted and behavior is byte-identical to the pre-leaf client.
func WithSemanticCache(cache *SemanticCache) ClientOption {
	return func(c *Client) {
		if cache != nil {
			c.semanticCache = cache
		}
	}
}

// WithTokenCache sets the token cache for the client.
func WithTokenCache(cache ResponseCache) ClientOption {
	return func(c *Client) {
		if cache != nil {
			c.tokenCache = cache
			c.keyBuilder = NewCacheKeyBuilder(true) // Enable file-aware caching
		}
	}
}

// WithTokenResolver sets the OAuth token resolver and provider name for the
// client. When set, the client resolves a fresh access token from the resolver
// before each request and uses it as the Bearer token. A nil resolver is
// safely ignored.
func WithTokenResolver(tr TokenResolver, provider string) ClientOption {
	return func(c *Client) {
		if tr != nil {
			c.tokenResolver = tr
			c.oauthProvider = provider
		}
	}
}

// WithExtraHeaders sets additional HTTP headers sent with every request.
// For example, GitHub Models requires X-GitHub-Api-Version. A nil map is
// safely ignored.
func WithExtraHeaders(headers map[string]string) ClientOption {
	return func(c *Client) {
		if headers != nil {
			c.extraHeaders = headers
		}
	}
}

// sessionIDHeaderSentinel is the placeholder value recognized in extra
// header values. At request time it is substituted with the current turn's
// session ID (WithTaskScope). Exact full-value match only; a header whose
// value is empty after substitution is omitted from the request.
const sessionIDHeaderSentinel = "${session_id}"

// applyExtraHeaders writes the configured extra HTTP headers onto req.
// Sources, later winning per key: the active ModelConfig's ExtraHeaders
// (config-driven via models.json5 `extra_headers`, read per request so
// Reconfigure-based alias failover picks up the new model's headers
// immediately), then the client-level extras (WithExtraHeaders option).
// The sessionIDHeaderSentinel value is substituted with sessionID; a
// header whose value is empty after substitution is never sent.
func (c *Client) applyExtraHeaders(req *http.Request, cfg *ModelConfig, sessionID string) {
	if len(cfg.ExtraHeaders) == 0 && len(c.extraHeaders) == 0 {
		return
	}
	merged := make(map[string]string, len(cfg.ExtraHeaders)+len(c.extraHeaders))
	maps.Copy(merged, cfg.ExtraHeaders)
	maps.Copy(merged, c.extraHeaders)
	for k, v := range merged {
		if v == sessionIDHeaderSentinel {
			v = sessionID
		}
		if v == "" {
			continue
		}
		req.Header.Set(k, v)
	}
}

// AffinityConfig mirrors the canonical config.SessionAffinityConfig
// (llm.session_affinity knobs, session-affinity tree leaf 02 Contract 1).
// Defined locally to avoid the internal/llm -> internal/config import
// cycle (internal/config transitively imports internal/llm); the canonical
// type satisfies this shape 1:1 and the daemon maps onto it at the wiring
// point, mirroring SetFailurePolicyConfig (failure_policy.go precedent).
// IdleRelease and TeardownTimeout are carried for leaf 06's teardown
// adapters; the OpenAI-compatible client itself reads only Enabled+Header.
type AffinityConfig struct {
	// Enabled sends session headers. Default true (daemon wiring).
	Enabled bool
	// Header is the OpenAI-compatible affinity header name. Default
	// "session_id"; empty disables the header.
	Header string
	// AnthropicHeader is the Anthropic affinity header name (leaf 03).
	AnthropicHeader string
	// IdleRelease is the no-LLM-call window before teardown fires (leaf 06).
	IdleRelease time.Duration
	// TeardownTimeout is the per-teardown-call HTTP timeout (leaf 06).
	TeardownTimeout time.Duration
}

// SetSessionAffinityConfig injects the resolved llm.session_affinity config.
// Nil-receiver safe; a nil cfg disables the affinity header (the daemon
// wires DefaultConfig() defaults, so production keeps the header on).
// Nil-safe on the fields too: an empty Header or an unset session scope
// simply omits the header (applyAffinityHeader).
func (c *Client) SetSessionAffinityConfig(cfg *AffinityConfig) {
	if c == nil {
		return
	}
	// Under configMu, mirroring the Anthropic twin (anthropic.go
	// SetSessionAffinityConfig / applyAnthropicAffinityHeader): the PM
	// propagates config while in-flight request builders read it.
	c.configMu.Lock()
	defer c.configMu.Unlock()
	c.sessionAffinity = cfg
}

// applyAffinityHeader sets the DEFAULT session affinity header on req when
// enabled, the header name is configured, and the request carries a
// non-empty session scope. Runs AFTER applyExtraHeaders and checks
// req.Header.Get(key) == "" first, so an explicit extra_headers entry with
// the same key always wins (leaf 02 Contract 3 precedence; this is the ONE
// shared implementation for the streaming and non-streaming request
// builders — both call sites sit directly after applyExtraHeaders).
// The ${session_id} sentinel substitution in applyExtraHeaders is
// unchanged and independent of this path. Empty sessionID => header
// omitted, never sent empty.
func (c *Client) applyAffinityHeader(req *http.Request, sessionID string) {
	if c == nil {
		return
	}
	c.configMu.RLock()
	affinity := c.sessionAffinity
	c.configMu.RUnlock()
	if affinity == nil || !affinity.Enabled {
		return
	}
	if affinity.Header == "" || sessionID == "" {
		return
	}
	if req.Header.Get(affinity.Header) != "" {
		return
	}
	req.Header.Set(affinity.Header, sessionID)
}

// WithUploadStore sets the upload store for resolving image file references.
func WithUploadStore(store UploadStore) ClientOption {
	return func(c *Client) {
		if store != nil {
			c.uploadStore = store
		}
	}
}

// WithConcurrencyLimit sets the maximum concurrent requests for this client.
// When maxConcurrency is 0 or negative, no limit is enforced (unlimited).
// The limit is enforced using a two-lane slot gate (tree 04 leaf 03):
// interactive acquires jump background waiters, bounded by a starvation
// guard (slot_gate.go).
func WithConcurrencyLimit(maxConcurrency int) ClientOption {
	return func(c *Client) {
		if maxConcurrency > 0 {
			c.concurrencyGate = newSlotGate(maxConcurrency)
		}
	}
}

// NewClient creates a new LLM client.
func NewClient(config *ModelConfig, opts ...ClientOption) *Client {
	if config == nil {
		config = &ModelConfig{}
	}
	c := &Client{
		config: config,
		httpClient: &http.Client{
			Timeout: defaultTimeout,
		},
		logger: slog.Default(),
	}

	// Initialize concurrency gate from config if set (tree 04 leaf 03:
	// slotGate replaces the raw channel semaphore)
	if config.MaxConcurrency > 0 {
		c.concurrencyGate = newSlotGate(config.MaxConcurrency)
	}

	for _, opt := range opts {
		opt(c)
	}

	return c
}

// Reconfigure swaps the client's underlying ModelConfig under configMu so
// subsequent Chat calls target the new endpoint/model. Used by alias
// failover (leaf 03 of classifier-reliability): the classifier and intent
// analyzer keep a single *llm.Client and rotate its config when the active
// candidate fails. Safe for concurrent readers: Chat snapshots cfg under
// c.configMu.RLock, and all other reads go through the same lock.
func (c *Client) Reconfigure(cfg *ModelConfig) {
	if cfg == nil {
		return
	}
	c.configMu.Lock()
	c.config = cfg
	c.configMu.Unlock()
}

// buildChatRequest constructs the chat options and JSON payload shared by
// Chat(), ChatWithProgress(), and ChatWithDeltaCallback().
// If addStream is true, the payload includes "stream": true.
// Request entry points use buildChatRequestWithContext so context CallScope
// attribution fills missing chatOptions fields (C-D1); this wrapper keeps
// the context-free call shape used by tests/internal helpers.
func (c *Client) buildChatRequest(messages []ChatMessage, cfg *ModelConfig, opts []ChatOption, addStream bool) (*chatOptions, map[string]any, error) {
	return c.buildChatRequestWithContext(context.Background(), messages, cfg, opts, addStream)
}

// buildChatRequestWithContext is buildChatRequest with the request's
// context CallScope folded into chatOptions (explicit options win
// field-by-field; ctx scope fills missing attribution fields).
func (c *Client) buildChatRequestWithContext(ctx context.Context, messages []ChatMessage, cfg *ModelConfig, opts []ChatOption, addStream bool) (*chatOptions, map[string]any, error) {
	// Build chatOptions from config defaults
	chatOpts := &chatOptions{
		temperature:      cfg.Temperature,
		maxTokens:        cfg.MaxTokens,
		topP:             cfg.TopP,
		frequencyPenalty: cfg.FrequencyPenalty,
		presencePenalty:  cfg.PresencePenalty,
		stopSequences:    cfg.StopSequences,
	}
	for _, opt := range opts {
		opt(chatOpts)
	}
	applyCallScope(ctx, chatOpts)

	// llama-swap dispatch feed (llama-swap-runtime 03-verification/01):
	// the client is the layer that sees the FINAL effective request
	// (resolved model, session scope) regardless of which entry point
	// dispatched it (ProviderManager rotation, direct Client.Chat from the
	// single-provider daemon wiring, warm). Callback nil = unwired: this
	// is one comparison, the byte-identical pre-wiring path. The base URL
	// rides along: under swap mode the CONFIG provider id is not a
	// RuntimeManager registration, so the manager resolves the serving
	// endpoint by host:port (the /v1 suffix never matches the bare proxy
	// registration, hence the strip before the compare).
	//
	// Warm suppression (bughunt 2026-11-30 W3): dispatchWarm serializes
	// through THIS builder for prefix identity, so without the flag a
	// context-warm fires the dispatch feed and arms the idle driver with
	// a dispatch-only baseline for a model that may never get a real
	// request — the driver would then schedule an unload of warm-only
	// traffic, violating Warm's zero-side-effects contract R8
	// (internal/llm/AGENTS.md). The flag is stamped only by the warm lane;
	// every real turn path leaves it false.
	if fn := c.swapDispatch; fn != nil && cfg != nil && !chatOpts.noWarmSwapFeed {
		c.configMu.RLock()
		baseURL := ""
		if c.config != nil {
			baseURL = c.config.BaseURL
		}
		c.configMu.RUnlock()
		fn(cfg.ProviderID, chatOpts.sessionID, chatOpts.taskID, cfg.ModelID, baseURL)
	}

	// fireSwapCompletion is the COMPLETION-side llama-swap feed (the twin of
	// the dispatch feed above), fired when a request's transport lane is done
	// producing: the deferred seam at the top of each chat entry point covers
	// every return path of all three lanes. Success OR error both fire: completion means
	// the request is DONE producing, so an errored request must still count
	// toward idle (its model can unload normally). Exactly ONCE per request —
	// the per-attempt transport layer (doRequest/doStreamRequest) never fires
	// it, only the request-level seam does, so transient re-dials and
	// short-retry attempts collapse into one completion.
	//
	// Why it exists (accuracy over the real proxy): llama-swap v277's own TTL
	// goroutine (internal/process/process_command.go:376-390) already guards
	// with p.inflight — it never unloads mid-request — and stamps lastUse at
	// request COMPLETION (ServeHTTP defer), not dispatch. This feed does not
	// fix anything real llama-swap gets wrong; its value is making MEEPT's
	// OWN idle driver (llamaswap_idle.go) measure the same thing the proxy
	// does — idle since the last COMPLETED request — instead of wall-clock
	// since dispatch, and honoring the TTL for proxies/futures that lack an
	// inflight guard. Nil callback = the byte-identical pre-wiring path.
	// (The call itself sits at the completion sites; see fireSwapCompletion
	// at the end of this file's chat entry points — NOT here: this builder
	// runs on dispatch and on warm, and warm must never fire a completion.)

	// Request-scoped resolver selection (alias resolution) applies to THIS
	// call only: a copy of cfg with the resolved provider/model. Everything
	// below (wire model, tool-choice gating, grammar, reasoning) sees the
	// effective model; the client's stored config is untouched.
	cfg = withRequestModelOverride(cfg, chatOpts)

	// Build request payload
	msgDicts := make([]map[string]any, len(messages))
	for i, msg := range messages {
		// Strip the internal prompt cache boundary from system messages so
		// it is never leaked to the API. This keeps the system prompt prefix
		// stable across calls regardless of internal section ordering.
		if msg.Role == RoleSystem {
			msg.Content = StripPromptCacheBoundary(msg.Content)
		}
		msgDicts[i] = msg.ToOpenAIDictWithStore(c.uploadStore)
	}

	// Assistant prefill (WithAssistantPrefill): append the partial
	// assistant message so llama-server CONTINUES it instead of generating
	// free-form prose. Kept out of msgDicts truncation paths deliberately —
	// the prefill is per-turn, not conversation history.
	if chatOpts.assistantPrefill != "" {
		msgDicts = append(msgDicts, map[string]any{
			"role":    "assistant",
			"content": chatOpts.assistantPrefill,
		})
	}

	payload := map[string]any{
		"model":       cfg.ModelID,
		"messages":    msgDicts,
		"temperature": chatOpts.temperature,
		"max_tokens":  chatOpts.maxTokens,
	}

	// Add optional parameters if set
	if chatOpts.topP > 0 {
		payload["top_p"] = chatOpts.topP
	}
	if chatOpts.frequencyPenalty != 0 {
		payload["frequency_penalty"] = chatOpts.frequencyPenalty
	}
	if chatOpts.presencePenalty != 0 {
		payload["presence_penalty"] = chatOpts.presencePenalty
	}
	if len(chatOpts.stopSequences) > 0 {
		payload["stop"] = chatOpts.stopSequences
	}

	if len(chatOpts.tools) > 0 {
		// Stable wire order: sort a COPY by tool name. The tools slice
		// may come straight from a shared registry (insertion order, not
		// alphabetical), and any insertion-order drift shuffles the wire
		// bytes — the #1 prefix-cache buster under --jinja, where tools
		// render before the system prompt. The copy keeps registry state
		// untouched. OpenAI-compatible path only; the Anthropic client
		// marshals its own tools.
		sorted := make([]ToolDefinition, len(chatOpts.tools))
		copy(sorted, chatOpts.tools)
		sort.Slice(sorted, func(i, j int) bool {
			return sorted[i].Function.Name < sorted[j].Function.Name
		})
		payload["tools"] = sorted
		// Contract C9 (sovereign-router-parity leaf 03): capture the
		// offered names for post-parse tool-call validation. Declaration
		// order over the REQUEST's tools (OfferedToolNames dedups); the
		// wire sort is a payload concern and does not change the offered
		// set. A tool-less request leaves toolcheckNames nil so
		// doRequest/doStreamRequest skip validation byte-identically.
		c.toolcheckNames = OfferedToolNames(chatOpts.tools)
	}

	// Session-scoped prompt-cache routing hint (OpenAI spec): requests
	// sharing a key route to the same backend, raising prefix-hit rates
	// for per-session prefixes. omitempty semantics: absent session id
	// means the field never reaches the wire (never an empty string).
	if chatOpts.sessionID != "" {
		payload["prompt_cache_key"] = chatOpts.sessionID
	}

	// AKV payload fields (branch 06 leaf 03, C10): TOP-LEVEL beside
	// "messages", ONLY when the lane is enabled + capability proven +
	// policy produced ops. Disabled => the keys are NEVER constructed
	// (gate F19b). chatOpts.akvBaseURL carries the serving base URL for
	// the (host, session) capability key.
	chatOpts.akvBaseURL = cfg.BaseURL
	c.applyAKVToPayload(payload, messages, chatOpts)

	// Force a tool call when the model opted in AND the caller marked this
	// turn an action turn (see resolveToolChoice). Nothing is added by
	// default: cfg.ToolChoice empty => no field, byte-identical payload.
	if tc := resolveToolChoice(cfg, chatOpts); tc != "" {
		payload["tool_choice"] = tc
	}

	if addStream {
		payload["stream"] = true
		// B-02 FIX: Request usage in the final stream chunk so budget
		// accounting and cost tracking work for streaming completions.
		payload["stream_options"] = map[string]any{
			"include_usage": true,
		}
	}

	// Apply reasoning effort translation for OpenAI-compatible vendors
	// (spec §2). This covers OpenAI, Gemini, GLM, Kimi, Qwen, DeepSeek,
	// OpenRouter, etc. The Anthropic path is handled separately in
	// anthropic.go buildRequest via applyAnthropicReasoning.
	if chatOpts.reasoning != nil {
		applyOpenAICompatReasoning(payload, cfg, chatOpts.reasoning, nil)
	}

	// Call the runtime apply path. mlx_lm.server loads adapter weights only
	// when the body carries "adapters" (see applyRuntimeLoRA). "adapter_path"
	// is not read by that server or by llama-server, so sending it does not
	// apply weights.
	stampRuntimeAdapter(payload, chatOpts.adapterPath)

	c.attachToolGrammar(payload, cfg, chatOpts)
	attachRawGrammar(payload, cfg, chatOpts)

	return chatOpts, payload, nil
}

// Chat sends a chat completion request and returns the parsed response.
func (c *Client) Chat(ctx context.Context, messages []ChatMessage, opts ...ChatOption) (*Response, error) {
	// W2 (bughunt 2026-11-30): the swap completion feed is a REQUEST-
	// LIFECYCLE event - EVERY return of this entry point (success, every
	// error class, ctx cancel) fires it exactly once via the deferred
	// closer. swapCfg/swapOpts are the post-build plumb the closer reads:
	// both nil until buildChatRequest succeeds, so a pre-build error
	// return is a no-op fire. The former inline success/exhaustion sites
	// are REPLACED by this defer, not duplicated.
	var swapCfg *ModelConfig
	var swapOpts *chatOptions
	defer func() { c.swapCompletionOnce(&swapCfg, &swapOpts)() }()

	c.configMu.RLock()
	cfg := c.config
	c.configMu.RUnlock()

	chatOpts, payload, err := c.buildChatRequestWithContext(ctx, messages, cfg, opts, false)
	if err != nil {
		return nil, err
	}
	// Leaf 01 (llm-hop-tracing): wall-clock start for the llm_calls
	// latency stamp -- spans the whole failover/retry loop, not one HTTP hop.
	start := time.Now()
	// Effective model for this request: cache key, budget/timeout scoping,
	// and the metrics.db llm_calls row below must all use the model that
	// actually serves the call, not the client's configured default.
	cfg = withRequestModelOverride(cfg, chatOpts)
	swapCfg, swapOpts = cfg, chatOpts

	// Check cache
	if !chatOpts.noCache && c.tokenCache != nil && c.keyBuilder != nil {
		cacheKey := c.keyBuilder.BuildPrefixAwareKeyWithFiles(cfg.ModelID, SystemPromptSections(SystemPromptOf(messages)), messages)
		if cached, found := c.tokenCache.Get(ctx, cacheKey); found {
			return cacheHitResponse(cached.Response), nil
		}
		// Semantic tier (llm-serving-tiers leaf 02): strictly BEHIND
		// the exact-key miss, BEFORE the budget gate. Silent
		// exact-only degradation on any embedder failure; a hit never
		// carries tool calls (guard inside the seam).
		if semHit, ok := c.semanticLookupBehindMiss(ctx, cfg, chatOpts, messages); ok {
			return cacheHitResponse(semHit), nil
		}
	}

	// Budget gate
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

	// R2 admission gate (Contract C3, sovereign-router-parity leaf 02):
	// the ProviderManager rotation loops carry the same frozen check, but
	// a BARE client (single-provider daemons, auxiliary lanes) never
	// passes through them — without this check a 512-token-context model
	// receives a 4000-token prompt and burns the upstream call on a
	// guaranteed overflow. Same frozen rule: EstInput + min(MaxTokens,64)
	// > ContextLimit -> skip; ContextLimit <= 0 (unknown) allows; the
	// typed verdict is NonRetryable (never retried, never parked).
	if blocked, reserve, limit := admissionGateBlocked(cfg, admissionEstimateFor(messages, opts)); blocked {
		c.logger.Warn("Context too small: rejecting pre-dispatch (bare client)",
			"provider", cfg.ProviderID,
			"model", cfg.ModelID,
			"est_input", admissionEstimateFor(messages, opts),
			"reserve", reserve,
			"context_limit", limit,
		)
		return nil, &ContextTooSmallError{
			ProviderID:   cfg.ProviderID,
			ModelID:      cfg.ModelID,
			EstInput:     admissionEstimateFor(messages, opts),
			Reserve:      reserve,
			ContextLimit: limit,
		}
	}

	var lastErr error

	// D4 (leaf 03): every failure classifies through the policy engine
	// FIRST; the legacy local backoff constants are gone. Quota exits
	// immediately (quota-reset-resilience contract 1); throttle retries
	// within the short budget and then escalate to ThrottleBackoffError;
	// server errors keep the bounded retry + ClientError shape.
	shortRetries := c.shortRetryBudget()
	now := time.Now()
	plan := DefaultBackoffPlan(FailureThrottle, now, c.policyCfg())

	for attempt := 1; attempt <= shortRetries; attempt++ {
		// Per-model transient-transport re-dial lane (TransientRetries):
		// EOF/reset re-dials the SAME provider before the error enters the
		// classification switch, so a proxy hop-death never consumes a
		// shortRetries attempt nor reaches the rotation/alias-failure
		// layer while budget remains. Zero budget = pass-through.
		resp, err := c.doRequestRetryTransport(ctx, cfg, func() (*Response, error) {
			return c.doRequest(ctx, payload, cfg, chatOpts.priority, chatOpts.sessionID, chatOpts.assistantPrefill)
		})
		if err != nil {
			// Refusal errors never re-enter the short-retry loop: the
			// serving model declined by policy — retrying the SAME model
			// cannot change the verdict. Return immediately; the agent
			// loop's refusal branch re-dispatches to the configured
			// refusal model (refusal-fallback tree 01/03).
			// Bughunt F12: the refused call still consumed tokens — ledger
			// the provider-reported usage BEFORE surfacing the refusal.
			if refusal, ok := errors.AsType[*RefusalError](err); ok {
				c.recordUsageStore(refusalProviderOr(cfg.ProviderID, refusal), refusal.ModelID, chatOpts.agentID, chatOpts.sessionID, refusal.Usage, true, "model refusal", time.Since(start).Milliseconds(), chatOpts, nil, refusalCostUSD(refusal.Usage, cfg))
				c.recordRefusalBudget(refusal, cfg, chatOpts)
				return nil, err
			}

			// Quota errors never re-enter the short-retry loop: the window
			// is hours, not seconds. Return immediately; the caller decides
			// whether to wait/rotate (quota-reset-resilience contract 1).
			if _, ok := errors.AsType[*QuotaResetError](err); ok {
				return nil, err
			}

			// Context-overflow errors never re-enter the short-retry loop
			// (F-A1): the verdict is about THIS request's size — retrying
			// the same payload cannot shrink it. Return immediately; the
			// agent loop owns compaction + the single trim-and-retry.
			if _, ok := errors.AsType[*ContextOverflowError](err); ok {
				return nil, err
			}

			// Empty-completion classification (agnes-2.5-flash hardening,
			// 2026-09-26 e2e runs): a 200-OK body with blank/whitespace
			// content is a provider FLAKE, not a fatal verdict — Classify(0)
			// returns FailureNone and used to surface the sentinel with no
			// retry. Retry within the short budget (same bounded shape as
			// server errors, no status to key a plan step on) and return the
			// BARE sentinel on exhaustion: it must stay classified as an
			// empty response so the agent loop's generic branch records the
			// alias failure and rotation lands on the local fallback.
			// Refusal/quota/overflow early-exits above are untouched.
			if errors.Is(err, ErrEmptyResponse) {
				lastErr = err
				c.logger.Warn("Empty completion, retrying",
					"provider", cfg.ProviderID,
					"model", cfg.ModelID,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				// Immediate re-dispatch, NO plan sleep: the request was
				// served instantly and a blank body is not a rate-limit
				// window — waiting a 30s throttle step here burns the
				// turn's budget for nothing.
				if attempt < shortRetries {
					// Leaf 10 (C5): the blank-completion re-dispatch is
					// a retried transient failure — record it (its own
					// error_type; no Classify verdict behind it).
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						cfg.ProviderID, cfg.ModelID, errorTypeEmptyResponse, err, attempt)
					continue
				}
				// L4: exhaustion of blank completions still burned prompt
				// tokens (every 200-OK attempt carried a real prompt) —
				// ledger a failure-shaped row so the burn is visible (the
				// parser returns no usage on an empty body; the store's
				// zero-completion row is the valid failure shape).
				c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, TokenUsage{}, true, ErrEmptyResponse.Message, time.Since(start).Milliseconds(), chatOpts, nil)
				return nil, err
			}

			// D4/D7: Classify FIRST on the failure. The request layer
			// already resolved quota-shaped responses to QuotaResetError,
			// so a RateLimitError/APIError here is a bare throttle or
			// server error (D7: a Retry-After alone is never a quota
			// signal).
			status, header := errorStatusAndHeader(err)
			// AKV strict-400 probe retry (branch 06 leaf 03, C10): a 400
			// on a probe-carrying attempt is a strict server rejecting
			// the UNKNOWN FIELDS, not the turn — strip the fields, cache
			// not-capable, and re-dispatch ONCE without them so the
			// user's turn never dies to a probe.
			if apiErr, ok := err.(*APIError); ok && apiErr != nil && apiErr.StatusCode == http.StatusBadRequest &&
				c.probeWasPending(chatOpts) && c.retryWithoutAKVFields(payload, chatOpts) {
				c.logger.Info("akv: strict server rejected probe fields, retrying without them",
					"provider", cfg.ProviderID, "model", cfg.ModelID)
				resp, err = c.doRequestRetryTransport(ctx, cfg, func() (*Response, error) {
					return c.doRequest(ctx, payload, cfg, chatOpts.priority, chatOpts.sessionID, chatOpts.assistantPrefill)
				})
				if err == nil {
					c.classifyAKVResponse(resp, chatOpts)
					return resp, nil
				}
				// The retry failed too: fall through to the normal
				// classification with the retry's error.
			}
			verdict := Classify(status, header, nil, time.Now())
			if c.pacer != nil {
				c.pacer.Observe(verdict, cfg.ProviderID)
			}

			switch verdict.Class {
			case FailureThrottle:
				// Short-horizon retries honoring the server schedule; when
				// the short budget is exhausted, escalate to
				// ThrottleBackoffError so the CALLER can park (D4/D8) —
				// never a ClientError.
				lastErr = err
				c.logger.Warn("Retryable throttle",
					"status", status,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				if attempt < shortRetries {
					// Leaf 10 (C5): a retry IS scheduled here — one
					// error_records row per retried transient failure
					// (not per request, not on success/exhaustion).
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						cfg.ProviderID, cfg.ModelID, verdict.Reason, err, attempt)
					wait := shortThrottleSleep(header, plan, time.Now(), attempt-1)
					c.logger.Debug("Retry backoff", "attempt", attempt, "sleep", wait)
					select {
					case <-time.After(wait):
						continue
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return nil, &ThrottleBackoffError{
					ProviderID: cfg.ProviderID,
					ModelID:    cfg.ModelID,
					RetryAt:    plan.NextAttempt(time.Now(), attempt, errorRetryAt(err)),
					Attempt:    attempt,
					Cause:      err,
				}
			case FailureServerError:
				// Bounded retries via the plan; give up → the historical
				// ClientError shape (leaf Notes: only THROTTLE exhaustion
				// changes type).
				lastErr = err
				c.logger.Warn("Retryable server error",
					"status", status,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				if attempt < shortRetries {
					// Leaf 10 (C5): retry scheduled — record the retried
					// server error once (taxonomy: throttle vs server vs
					// empty, attempts-so-far, limit_type when known).
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						cfg.ProviderID, cfg.ModelID, verdict.Reason, err, attempt)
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
				// failure-shaped row (C-D3: error => unknown/none) so the
				// burn is visible and provenance stays honest.
				c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, TokenUsage{}, true, err.Error(), time.Since(start).Milliseconds(), chatOpts, nil)
				return nil, err
			}
		}

		// Dollars charged for THIS response (same per-million prices the
		// budget/cache/metrics rows below record); zero when prices are
		// unconfigured. Stamped on EVERY success so the response carries
		// its cost even when no budget or metrics store is wired.
		stampResponseCost(resp, cfg)

		// AKV usage-echo classification (branch 06 leaf 03, C10): a probe
		// attempt's response decides capable vs lenient-silent.
		c.classifyAKVResponse(resp, chatOpts)

		// Record usage with scope
		if c.budget != nil {
			c.budget.RecordUsageWithScope(resp.Usage, chatOpts.taskID, chatOpts.sessionID)
			// Record cost with scope if model pricing is available
			if c.config != nil {
				costUSD := float64(resp.Usage.PromptTokens)*cfg.CostPerMillionInput/1_000_000 + float64(resp.Usage.CompletionTokens)*cfg.CostPerMillionOutput/1_000_000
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
		if !chatOpts.noCache && c.tokenCache != nil && c.keyBuilder != nil {
			cacheKey := c.keyBuilder.BuildPrefixAwareKeyWithFiles(cfg.ModelID, SystemPromptSections(SystemPromptOf(messages)), messages)
			c.tokenCache.Put(ctx, cacheKey, resp)
			// Semantic tier store (leaf 02): best-effort vector
			// record after the live response; tool-call responses
			// skipped inside the seam.
			c.semanticStoreAfterSuccess(ctx, cfg, chatOpts, messages, resp)
		}

		// Per-provider/per-agent token accounting (metrics.db llm_calls).
		c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, resp.Usage, false, "", time.Since(start).Milliseconds(), chatOpts, resp)

		return resp, nil
	}

	// D8 exhaustion cap: every attempt was classified (throttle escalations
	// already returned ThrottleBackoffError above); reaching here means the
	// remaining retries were server errors — the historical ClientError
	// shape stands (leaf Notes).
	allFailed := &ClientError{
		Message: fmt.Sprintf("All %d attempts failed", shortRetries),
		Cause:   lastErr,
	}
	c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, TokenUsage{}, true, allFailed.Message, time.Since(start).Milliseconds(), chatOpts, nil)
	return nil, allFailed
}

// ChatWithProgress sends a chat completion request with progress reporting.
// The progress callback is invoked at various stages of the request lifecycle.
// If progress is nil, this behaves identically to Chat().
func (c *Client) ChatWithProgress(ctx context.Context, messages []ChatMessage, progress ProgressCallback, opts ...ChatOption) (*Response, error) {
	// Helper function to safely call progress callback
	reportProgress := func(stage ProgressStage, detail string) {
		if progress == nil {
			return
		}
		// Call progress in a goroutine to prevent callback errors from failing the request
		func() {
			defer func() {
				if r := recover(); r != nil {
					c.logger.Warn("Progress callback panicked", "stage", stage, "panic", r)
				}
			}()
			progress(stage, detail)
		}()
	}

	// Report starting stage
	reportProgress(ProgressStageStarting, "Starting LLM request...")

	// W2 (bughunt 2026-11-30): same REQUEST-LIFECYCLE deferred completion
	// fire as Chat() - every return of this entry point fires exactly
	// once; the former inline success/exhaustion sites are replaced.
	var swapCfg *ModelConfig
	var swapOpts *chatOptions
	defer func() { c.swapCompletionOnce(&swapCfg, &swapOpts)() }()

	c.configMu.RLock()
	cfg := c.config
	c.configMu.RUnlock()

	chatOpts, payload, err := c.buildChatRequestWithContext(ctx, messages, cfg, opts, false)
	if err != nil {
		return nil, err
	}
	// Leaf 01 (llm-hop-tracing): wall-clock start for the llm_calls
	// latency stamp -- spans the whole failover/retry loop, not one HTTP hop.
	start := time.Now()
	// Effective model for this request: cache key, budget/timeout scoping,
	// and the metrics.db llm_calls row below must all use the model that
	// actually serves the call, not the client's configured default.
	cfg = withRequestModelOverride(cfg, chatOpts)
	swapCfg, swapOpts = cfg, chatOpts

	// Check cache
	if !chatOpts.noCache && c.tokenCache != nil && c.keyBuilder != nil {
		cacheKey := c.keyBuilder.BuildPrefixAwareKeyWithFiles(cfg.ModelID, SystemPromptSections(SystemPromptOf(messages)), messages)
		if cached, found := c.tokenCache.Get(ctx, cacheKey); found {
			reportProgress(ProgressStageDone, "Cache hit")
			return cacheHitResponse(cached.Response), nil
		}
		// Semantic tier (llm-serving-tiers leaf 02): strictly BEHIND
		// the exact-key miss, BEFORE the budget gate. Silent
		// exact-only degradation on any embedder failure; a hit never
		// carries tool calls (guard inside the seam).
		if semHit, ok := c.semanticLookupBehindMiss(ctx, cfg, chatOpts, messages); ok {
			reportProgress(ProgressStageDone, "Semantic cache hit")
			return cacheHitResponse(semHit), nil
		}
	}

	// Budget gate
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

	if len(chatOpts.tools) > 0 {
		reportProgress(ProgressStageToolCall, fmt.Sprintf("Request includes %d tools", len(chatOpts.tools)))
	}

	// R2 admission gate (Contract C3, sovereign-router-parity leaf 02;
	// bughunt 2026-11-19 wave 3): mirror of the Chat() pre-dispatch gate.
	// The ProviderManager rotation loops carry the same frozen check,
	// but a BARE client never passes through them. Same frozen rule:
	// EstInput + min(MaxTokens,64) > ContextLimit -> refuse;
	// ContextLimit <= 0 (unknown) allows; the typed verdict is
	// NonRetryable (never retried, never parked, never an alias failure).
	// Pre-dispatch ONLY: the retry-loop classification below is untouched.
	if blocked, reserve, limit := admissionGateBlocked(cfg, admissionEstimateFor(messages, opts)); blocked {
		c.logger.Warn("Context too small: rejecting pre-dispatch (bare client, progress path)",
			"provider", cfg.ProviderID,
			"model", cfg.ModelID,
			"est_input", admissionEstimateFor(messages, opts),
			"reserve", reserve,
			"context_limit", limit,
		)
		tooSmall := &ContextTooSmallError{
			ProviderID:   cfg.ProviderID,
			ModelID:      cfg.ModelID,
			EstInput:     admissionEstimateFor(messages, opts),
			Reserve:      reserve,
			ContextLimit: limit,
		}
		reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", tooSmall))
		return nil, tooSmall
	}

	var lastErr error

	// D4 (leaf 03): classify-first policy engine, identical shape to the
	// non-streaming Chat loop — throttle escalates to ThrottleBackoffError,
	// server errors keep the bounded ClientError exhaustion shape.
	shortRetries := c.shortRetryBudget()
	now := time.Now()
	plan := DefaultBackoffPlan(FailureThrottle, now, c.policyCfg())

	for attempt := 1; attempt <= shortRetries; attempt++ {
		if attempt > 1 {
			reportProgress(ProgressStageThinking, fmt.Sprintf("Retry attempt %d/%d...", attempt, shortRetries))
		} else {
			reportProgress(ProgressStageThinking, "Model is thinking...")
		}

		// Transient-transport re-dial lane (see the Chat() site).
		resp, err := c.doRequestRetryTransport(ctx, cfg, func() (*Response, error) {
			return c.doRequest(ctx, payload, cfg, chatOpts.priority, chatOpts.sessionID, chatOpts.assistantPrefill)
		})
		if err != nil {
			// ChatWithProgress retry loop: same classification contract
			// as Chat() above.
			// Refusal errors never re-enter the short-retry loop: the
			// serving model declined by policy (refusal-fallback 01/03).
			// Bughunt F12: ledger the refused call's provider-reported
			// usage BEFORE surfacing the refusal.
			if refusal, ok := errors.AsType[*RefusalError](err); ok {
				c.recordUsageStore(refusalProviderOr(cfg.ProviderID, refusal), refusal.ModelID, chatOpts.agentID, chatOpts.sessionID, refusal.Usage, true, "model refusal", time.Since(start).Milliseconds(), chatOpts, nil, refusalCostUSD(refusal.Usage, cfg))
				c.recordRefusalBudget(refusal, cfg, chatOpts)
				reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", err))
				return nil, err
			}
			// Quota errors never re-enter the short-retry loop (streaming
			// path): hours-scale window, return immediately.
			if _, ok := errors.AsType[*QuotaResetError](err); ok {
				reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", err))
				return nil, err
			}
			// (bughunt 2026-11-19 wave 3: the former IsContextTooSmall
			// branch here was unreachable - doRequest never constructs
			// a *ContextTooSmallError. The admission verdict now fires
			// PRE-dispatch above; the post-hoc overflow lane below
			// (DetectContextOverflowFromBody -> *ContextOverflowError)
			// is unchanged.)
			// Context-overflow errors never re-enter the short-retry loop
			// (F-A1): the payload must be trimmed, not re-sent.
			if _, ok := errors.AsType[*ContextOverflowError](err); ok {
				reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", err))
				return nil, err
			}

			// AKV strict-400 probe retry (branch 06 leaf 03, C10; the
			// ChatWithProgress lane, fix leaf R2): same outcome-B shape as
			// the Chat loop — strip the fields, cache not-capable,
			// re-dispatch ONCE without them. Without it a probe 400 on this
			// lane surfaced as a fatal APIError and poisoned alias health.
			if apiErr, ok := err.(*APIError); ok && apiErr != nil && apiErr.StatusCode == http.StatusBadRequest &&
				c.probeWasPending(chatOpts) && c.retryWithoutAKVFields(payload, chatOpts) {
				c.logger.Info("akv: strict server rejected probe fields, retrying without them (progress)",
					"provider", cfg.ProviderID, "model", cfg.ModelID)
				resp, err = c.doRequestRetryTransport(ctx, cfg, func() (*Response, error) {
					return c.doRequest(ctx, payload, cfg, chatOpts.priority, chatOpts.sessionID, chatOpts.assistantPrefill)
				})
				if err == nil {
					if resp != nil {
						c.classifyAKVResponse(resp, chatOpts)
						stampResponseCost(resp, cfg)
					}
					reportProgress(ProgressStageDone, "")
					return resp, nil
				}
				// The retry failed too: fall through to the normal
				// classification with the retry's error.
			}

			// Empty-completion classification (ChatWithProgress retry loop;
			// agnes-2.5-flash hardening): same contract as the Chat loop
			// above — bounded retry, bare sentinel on exhaustion.
			if errors.Is(err, ErrEmptyResponse) {
				lastErr = err
				c.logger.Warn("Empty completion, retrying",
					"provider", cfg.ProviderID,
					"model", cfg.ModelID,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				// Immediate re-dispatch, NO plan sleep (see Chat loop).
				if attempt < shortRetries {
					// Leaf 10 (C5): retried transient failure — record.
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						cfg.ProviderID, cfg.ModelID, errorTypeEmptyResponse, err, attempt)
					continue
				}
				// L4: ledger the burned blank completions (see Chat loop).
				c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, TokenUsage{}, true, ErrEmptyResponse.Message, time.Since(start).Milliseconds(), chatOpts, nil)
				reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", err))
				return nil, err
			}

			// D4/D7: classify FIRST; the request layer already resolved
			// quota shapes to QuotaResetError (see Chat loop).
			status, header := errorStatusAndHeader(err)
			verdict := Classify(status, header, nil, time.Now())
			if c.pacer != nil {
				c.pacer.Observe(verdict, cfg.ProviderID)
			}

			switch verdict.Class {
			case FailureThrottle:
				// Short-horizon retries honoring the server schedule;
				// exhaustion escalates to ThrottleBackoffError (D4/D8),
				// never a ClientError.
				lastErr = err
				c.logger.Warn("Retryable throttle",
					"status", status,
					"attempt", attempt,
					"max_retries", shortRetries,
				)
				if attempt < shortRetries {
					// Leaf 10 (C5): retry scheduled — one error_records
					// row per retried transient failure.
					recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
						cfg.ProviderID, cfg.ModelID, verdict.Reason, err, attempt)
					wait := shortThrottleSleep(header, plan, time.Now(), attempt-1)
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
					ProviderID: cfg.ProviderID,
					ModelID:    cfg.ModelID,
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
						cfg.ProviderID, cfg.ModelID, verdict.Reason, err, attempt)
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
				c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, TokenUsage{}, true, err.Error(), time.Since(start).Milliseconds(), chatOpts, nil)
				reportProgress(ProgressStageDone, fmt.Sprintf("Error: %v", err))
				return nil, err
			}
		}

		// Dollars charged for THIS response (same per-million prices the
		// budget/cache/metrics rows below record); zero when prices are
		// unconfigured. Stamped on EVERY success.
		stampResponseCost(resp, cfg)

		// Streaming stage - response received
		reportProgress(ProgressStageStreaming, "Receiving response...")

		// Record usage with scope
		if c.budget != nil {
			c.budget.RecordUsageWithScope(resp.Usage, chatOpts.taskID, chatOpts.sessionID)
			// Record cost with scope if model pricing is available
			if c.config != nil {
				costUSD := float64(resp.Usage.PromptTokens)*cfg.CostPerMillionInput/1_000_000 + float64(resp.Usage.CompletionTokens)*cfg.CostPerMillionOutput/1_000_000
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
		if !chatOpts.noCache && c.tokenCache != nil && c.keyBuilder != nil {
			cacheKey := c.keyBuilder.BuildPrefixAwareKeyWithFiles(cfg.ModelID, SystemPromptSections(SystemPromptOf(messages)), messages)
			c.tokenCache.Put(ctx, cacheKey, resp)
			// Semantic tier store (leaf 02): best-effort vector
			// record after the live response; tool-call responses
			// skipped inside the seam.
			c.semanticStoreAfterSuccess(ctx, cfg, chatOpts, messages, resp)
		}

		// Check if response contains tool calls
		if resp.HasToolCalls() {
			reportProgress(ProgressStageToolCall, fmt.Sprintf("Response contains %d tool calls", len(resp.ToolCalls)))
		}

		// Report completion with token count
		reportProgress(ProgressStageDone, fmt.Sprintf("Complete: %d tokens", resp.Usage.TotalTokens))

		// Per-provider/per-agent token accounting (metrics.db llm_calls).
		c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, resp.Usage, false, "", time.Since(start).Milliseconds(), chatOpts, resp)

		return resp, nil
	}

	reportProgress(ProgressStageDone, fmt.Sprintf("Failed after %d attempts", shortRetries))
	allFailed := &ClientError{
		Message: fmt.Sprintf("All %d attempts failed", shortRetries),
		Cause:   lastErr,
	}
	c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, TokenUsage{}, true, allFailed.Message, time.Since(start).Milliseconds(), chatOpts, nil)
	return nil, allFailed
}

// chatOptions holds options for a chat request.
type chatOptions struct {
	tools            []ToolDefinition
	temperature      float64
	maxTokens        int
	topP             float64
	frequencyPenalty float64
	presencePenalty  float64
	stopSequences    []string
	taskID           string
	sessionID        string
	// goalID is the explicit/context goal attribution (session-fidelity
	// C-D1). Empty falls back to the taskID -> goalID resolver at record
	// time.
	goalID string
	// callScope retains the context-derived CallScope for record-time
	// canonical session resolution (a conv-* option session id can still
	// resolve through ctx scope or the injected session resolver).
	callScope CallScope
	// agentID is the calling agent's identity (coder/researcher/...),
	// stamped by the agent loop and recorded into per-agent token
	// accounting. Empty when the caller has no agent identity.
	agentID     string
	reasoning   *ReasoningConfig
	adapterPath string // LoRA adapter path for providers that support it
	// grammarMode is the tool-call grammar constraint mode for this request
	// ("", see gbnf.go constraint constants). Set via WithGrammar.
	grammarMode string
	// rawGrammar is a caller-supplied grammar body attached verbatim when
	// GBNFConstrainedEnabled() is on (tool-calling grammar path). Unlike
	// grammarMode, it does NOT require tools on the request — for
	// structured-output constraints on tool-free calls (e.g. SKILL.state
	// response envelopes).
	rawGrammar string
	// priority marks this turn INTERACTIVE for model-slot acquisition
	// (tree 04 leaf 03, D11): chat turns pass true; queue/specialist/goal
	// work stays false. It gates slot-GATE lane choice ONLY — it never
	// touches the wire payload. The queue job's Interactive flag is a
	// different layer (stamped at enqueue from the originating session)
	// and does not flow here; see docs/workflows/llm-management.md.
	priority bool
	// noWarmSwapFeed marks the request as a context-warm probe
	// (bughunt 2026-11-30 W3): the llama-swap DISPATCH feed must not
	// observe it. buildChatRequest fires the dispatch feed on every
	// request build, and Client.Warm serializes through the SAME builder
	// for prefix identity — without the suppression a warm arms the idle
	// driver with a dispatch-only baseline for a model that may never get
	// a real request, scheduling an unload of never-requested traffic
	// (violates Warm's zero-side-effects contract, internal/llm/AGENTS.md
	// R8). Stamped by dispatchWarm; read by buildChatRequest's feed site
	// only. Warm never fires the completion feed either: its request never
	// returns through a chat entry point, so there is nothing to suppress
	// there.
	noWarmSwapFeed bool
	// noCache (plan 20261113-filler-clips-and-context-warm C4, hard
	// rule 3) marks this call as a cache-warming probe: it NEVER reads
	// the exact-key token cache, NEVER queries the semantic tier, and
	// NEVER writes either back. A max_tokens=1 warm response stored
	// under the exact key would otherwise be SERVED to the real turn as
	// the completed answer whenever the final transcript matches the
	// partial. It is a bypass on the cache path ONLY — it never touches
	// the budget gate, the short-retry loop, or the wire payload.
	noCache bool
	// toolChoice is the caller's per-turn tool_choice request, set with
	// WithToolChoice. Non-empty means the caller marked THIS turn an
	// action turn. The wire value is still gated on the resolved model
	// opting in (ModelConfig.ToolChoice) and on tools being present; see
	// resolveToolChoice.
	toolChoice string
	// systemBlocks carries structured system-prompt blocks (tree 03 leaf
	// L03) built upstream via BuildSystemPromptBlocks, when the caller has
	// them. When present, the Anthropic client maps them 1:1 onto wire
	// system blocks (cache_control per CacheScope) instead of re-deriving
	// static/dynamic sections from the flat string. Nil/empty falls back to
	// the flat-string path, which splits ONLY on the boundary sentinel —
	// never on blank lines.
	systemBlocks []SystemPromptBlock
	// assistantPrefill is a partial assistant message appended after the
	// caller's messages (WithAssistantPrefill): llama-server continues the
	// assistant turn from it instead of generating free-form prose. Empty =
	// no prefill (payload unchanged).
	assistantPrefill string
	// resolvedProviderID/resolvedModelID carry the model the RESOLVER
	// selected for THIS single request (alias resolution), set with
	// WithResolvedModel. Empty means no per-request selection: the serving
	// client's own config decides, exactly as before. These are per-request
	// state carried on the call — they never mutate a client's or a
	// manager's shared configuration.
	resolvedProviderID string
	resolvedModelID    string
	// resolvedCostInput/resolvedCostOutput carry the RESOLVED model's
	// per-million prices alongside its identity (bughunt CostUSD fix):
	// resp.CostUSD must price the model that actually served, not the
	// client's default-model prices. Zero means the resolved model is
	// unpriced (e.g. a local runtime) — which is the correct price for it.
	resolvedCostInput  float64
	resolvedCostOutput float64
	// overrideProviderID/overrideModelID carry a USER directive (model
	// reassignment) naming the model that must serve THIS request, set with
	// WithModelOverride. PRECEDENCE (explicit, enforced in
	// requestModelOverride): user directive > alias resolution
	// (resolvedProviderID/resolvedModelID) > the client's configured
	// default. The fields are SEPARATE from the alias fields precisely so
	// option-append order can never demote a user directive: a caller's
	// WithModelOverride and a later WithResolvedModel write different
	// fields, and requestModelOverride — not slice order — picks the
	// winner. Same per-request, never-shared-state contract as the alias
	// channel.
	overrideProviderID string
	overrideModelID    string
	// overrideCostInput/overrideCostOutput carry the USER-directive
	// model's per-million prices (twin of resolvedCost*).
	overrideCostInput  float64
	overrideCostOutput float64
	// resolvedTransientRetries/overrideTransientRetries carry the SELECTED
	// model's same-provider re-dial budget alongside its identity/prices
	// (bughunt M1) — twins of the cost fields, set by WithResolvedModel /
	// WithModelOverride and folded by withRequestModelOverride: with a
	// selection active, eff.TransientRetries is the BUDGET OF THE MODEL
	// THAT ACTUALLY SERVES, not the client default model's. Without it,
	// setting transient_retries on a flaky alias member is a no-op for
	// every alias/directive-served call. Zero is the selected model's real
	// budget (byte-identical pre-feature handling), never "unset".
	resolvedTransientRetries int
	overrideTransientRetries int
	// difficulty is the caller's per-turn routing difficulty (1-5,
	// leaf 07 / Contract C11), set with WithDifficulty and consumed by
	// leaf 07's sticky difficulty predicate. Zero (the default) =
	// unclassified = difficulty-derived behavior inert; a ChatOption is
	// the request-scoped carrier — never shared client state.
	difficulty int
	// traceID/spanID carry the request-scoped trace identifiers (llm-hop-
	// tracing leaf 01), set with WithTraceID. Empty means no per-request
	// trace scope: records carry "" and no trace correlation happens,
	// exactly as before. Like the resolved-model channel these are
	// per-request state carried on the call -- never shared client state.
	// spanID is minted per call inside recordUsageStore when empty (span
	// identity is per-call; trace identity is per-turn).
	traceID string
	spanID  string
	// ttftStart is the wall-clock request-dispatch instant the TTFT
	// measurement runs from (llm-serving-tiers leaf 04, R0 Section 3):
	// set by the streaming entry points right before the HTTP request is
	// sent - NOT at queue entry - so the number is time-to-first-token on
	// the wire. Zero means "not measured" (non-streaming path, cache
	// hits, pre-stream errors): recordUsageStore maps it to TTFTMS -1.
	// A plain field written by the client's own goroutine; no lock.
	ttftStart time.Time
	// ttftCaptured marks that a first content delta was observed and
	// ttftFirstDelta holds its instant. Kept separate from the zero-time
	// check so a genuine capture is distinguishable from "never set".
	ttftCaptured   bool
	ttftFirstDelta time.Time
	// frozenPrompt marks the message list as a frozen snapshot: the
	// context firewall skips every reducer (compactor, compressor,
	// overflow, chunking) and applies only the safety system bound.
	// Default false.
	frozenPrompt bool
	// akvConfig/akvConfigSet carry the per-call AKV config stamp
	// (branch 06 leaf 03, C10; WithAKV). An explicit stamp wins over the
	// client-level SetAKVConfig default (request-scoped precedence).
	akvConfig    AKVConfig
	akvConfigSet bool
	// akvBaseURL is the serving config's base URL, stamped by
	// buildChatRequest so the AKV capability cache keys on the HOST the
	// request rides (Reconfigure/rotation safe).
	akvBaseURL string
	// toolsetHash/toolsetCount/toolsetJSON carry the request's tool-schema
	// provenance (session-fidelity C-C3), stamped by WithTools from the
	// exact []ToolDefinition slice offered to the model: sha256 hex of
	// json.Marshal(tools), the definition count, and the marshaled JSON
	// the blob store persists. Empty/nil tools leave all three zero
	// (hash "", count 0, nil JSON) and no blob is stored.
	toolsetHash  string
	toolsetCount int
	toolsetJSON  []byte
}

// ChatOption is a functional option for configuring a chat request.
type ChatOption func(*chatOptions)

// WithTools sets the tools for the chat request and stamps the toolset
// provenance (session-fidelity C-C3): the sha256 hex of json.Marshal over
// the exact slice passed here (order preserved, never re-sorted), the
// definition count, and the raw JSON the metrics blob store persists.
// Empty/nil tools clear the provenance ("", 0, no blob).
func WithTools(tools []ToolDefinition) ChatOption {
	return func(o *chatOptions) {
		o.tools = tools
		o.toolsetHash, o.toolsetJSON = ToolsetHash(tools)
		o.toolsetCount = len(tools)
		if o.toolsetHash == "" {
			o.toolsetCount = 0
			o.toolsetJSON = nil
		}
	}
}

// EffectiveToolsetProvenance folds the option slice and reports the
// request's toolset hash and definition count ("", 0 when no tools were
// offered). Inspection seam mirroring EffectiveTraceID: test-facing and for
// callers that re-derive provenance from options they already hold.
func EffectiveToolsetProvenance(opts []ChatOption) (hash string, count int) {
	var o chatOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o.toolsetHash, o.toolsetCount
}

// toolsetProvenanceOf returns the request's tool-schema provenance stamped
// by WithTools (session-fidelity C-C3). Nil chatOpts or a tool-less request
// yields ("", 0, nil).
func toolsetProvenanceOf(chatOpts *chatOptions) (hash string, count int, raw []byte) {
	if chatOpts == nil {
		return "", 0, nil
	}
	return chatOpts.toolsetHash, chatOpts.toolsetCount, chatOpts.toolsetJSON
}

// persistToolsetBlob upserts the tool-schema blob into the metrics store
// when the call offered tools (session-fidelity C-C3). INSERT OR IGNORE
// makes repeat sends of the same tool set a single row. Errors are logged
// and swallowed: the ledger write is best-effort, matching RecordLLMCall.
func persistToolsetBlob(store *appmetrics.Store, logger *slog.Logger, hash string, raw []byte, count int) {
	if store == nil || hash == "" || len(raw) == 0 {
		return
	}
	if err := store.UpsertToolSchemaBlob(hash, raw, count); err != nil {
		if logger != nil {
			logger.Warn("failed to persist tool schema blob", "hash", hash, "error", err)
		}
	}
}

// WithTemperature sets the temperature for the chat request.
func WithTemperature(temp float64) ChatOption {
	return func(o *chatOptions) {
		o.temperature = temp
	}
}

// WithMaxTokens sets the max tokens for the chat request.
func WithMaxTokens(tokens int) ChatOption {
	return func(o *chatOptions) {
		o.maxTokens = tokens
	}
}

// WithTopP sets the top_p (nucleus sampling) for the chat request.
func WithTopP(p float64) ChatOption {
	return func(o *chatOptions) {
		o.topP = p
	}
}

// WithFrequencyPenalty sets the frequency penalty for the chat request.
func WithFrequencyPenalty(p float64) ChatOption {
	return func(o *chatOptions) {
		o.frequencyPenalty = p
	}
}

// WithPresencePenalty sets the presence penalty for the chat request.
func WithPresencePenalty(p float64) ChatOption {
	return func(o *chatOptions) {
		o.presencePenalty = p
	}
}

// WithStopSequences sets the stop sequences for the chat request.
func WithStopSequences(seqs []string) ChatOption {
	return func(o *chatOptions) {
		o.stopSequences = seqs
	}
}

// WithTaskScope sets the task and session scope for budget tracking.
func WithTaskScope(taskID, sessionID string) ChatOption {
	return func(o *chatOptions) {
		o.taskID = taskID
		o.sessionID = sessionID
	}
}

// WithAgentScope sets the calling agent's identity for per-agent token
// accounting. Empty string is a no-op (unknown agent).
func WithAgentScope(agentID string) ChatOption {
	return func(o *chatOptions) {
		if agentID != "" {
			o.agentID = agentID
		}
	}
}

// WithResolvedModel carries the model the resolver selected for this ONE
// request (alias resolution) alongside the call, instead of mutating shared
// client state. ProviderManager uses the provider id to route the attempt to
// the named provider first (the rest stay as failover tail); the serving
// Client uses the model id for the wire payload and for the metrics.db
// llm_calls row, so the ledger records the provider/model that actually
// served the call. The model's per-million PRICES ride along too: the
// effective config's CostPerMillion* fields must describe the model that
// actually serves, or resp.CostUSD (which now feeds goal-loop budget
// enforcement) is priced with the client's default-model prices. Nil is a
// no-op. A selection whose ProviderID names a different provider than the
// client being invoked is ignored by that client (it cannot serve another
// provider's endpoint); see requestModelOverride.
func WithResolvedModel(mc *ModelConfig) ChatOption {
	return func(o *chatOptions) {
		if mc == nil {
			return
		}
		o.resolvedProviderID = mc.ProviderID
		o.resolvedModelID = mc.ModelID
		o.resolvedCostInput = mc.CostPerMillionInput
		o.resolvedCostOutput = mc.CostPerMillionOutput
		// Bughunt M1: the re-dial budget rides with the selection, mirroring
		// the cost fields — the lane must spend the ALIAS MEMBER's
		// transient_retries, not the client default model's.
		o.resolvedTransientRetries = mc.TransientRetries
	}
}

// WithModelOverride carries a USER model directive (model reassignment /
// PrepareNextTurn ModelOverride) naming the model that must serve THIS one
// request. It is the user-directive twin of WithResolvedModel: precedence is
// explicit and enforced in requestModelOverride — a user directive beats an
// alias resolution regardless of option-append order, because the two travel
// in separate chatOptions fields and requestModelOverride (not slice order)
// picks the winner. The directive's per-million prices ride along for
// CostUSD pricing (see WithResolvedModel). Nil is a no-op.
func WithModelOverride(mc *ModelConfig) ChatOption {
	return func(o *chatOptions) {
		if mc == nil {
			return
		}
		o.overrideProviderID = mc.ProviderID
		o.overrideModelID = mc.ModelID
		o.overrideCostInput = mc.CostPerMillionInput
		o.overrideCostOutput = mc.CostPerMillionOutput
		// Bughunt M1: budget rides with the directive too (twin of the
		// resolved channel above).
		o.overrideTransientRetries = mc.TransientRetries
	}
}

// WithDifficulty carries a caller-derived routing difficulty (1-5, leaf 07
// / Contract C11; produced by DeriveDifficulty in internal/agent). It is
// request-scoped (never shared state): leaf 07's sticky release predicate
// reads it inside resolveStickyCaller as fc.Difficulty. Zero =
// unclassified = the feature is inert (a pin created at 0 is never
// released for difficulty).
func WithDifficulty(d int) ChatOption {
	return func(o *chatOptions) {
		o.difficulty = d
	}
}

// requestModelOverride reports the provider/model this request must be served
// by, resolving the explicit precedence chain:
//
//	USER directive (WithModelOverride)  >  alias resolution (WithResolvedModel)  >  the client's configured default.
//
// The user-directive channel wins whenever it is set, even when the alias
// channel is also set — including the chatWithFailoverRaw hazard where the
// alias option is APPENDED AFTER the caller's options: the channels are
// separate fields, so append order cannot demote the user's choice.
//
// A selection that names a provider different from the client's own is NOT
// applied: the client cannot reach another provider's endpoint, and silently
// sending a foreign model id there would mis-attribute the call. An empty
// selection provider id inherits the client's provider. The returned string
// names the precedence lane that won ("user-directive", "alias", or "") for
// observability and testing.
func (o *chatOptions) requestModelOverride(cfg *ModelConfig) (providerID, modelID, lane string, ok bool) {
	if o == nil {
		return "", "", "", false
	}
	// Lane 1: explicit user directive. Always beats the alias channel.
	if o.overrideModelID != "" {
		if o.overrideProviderID != "" && cfg != nil && cfg.ProviderID != "" &&
			o.overrideProviderID != cfg.ProviderID {
			// The directive names a provider this client cannot reach.
			// FALL THROUGH to the alias lane (and then the default): the
			// directive is unfulfillable HERE, but this same request may
			// be routed to the directed provider by the ProviderManager
			// (which consults requestResolvedProviderID first) and then
			// the directive applies on that client. Ignoring it entirely
			// would lose the user's choice; mis-applying it to this
			// provider would hit the wrong endpoint.
			if o.resolvedModelID == "" {
				return "", "", "", false
			}
		} else {
			providerID := o.overrideProviderID
			if providerID == "" && cfg != nil {
				providerID = cfg.ProviderID
			}
			return providerID, o.overrideModelID, "user-directive", true
		}
	}
	// Lane 2: alias resolution (WithResolvedModel).
	if o.resolvedModelID == "" {
		return "", "", "", false
	}
	if o.resolvedProviderID != "" && cfg != nil && cfg.ProviderID != "" &&
		o.resolvedProviderID != cfg.ProviderID {
		return "", "", "", false
	}
	providerID = o.resolvedProviderID
	if providerID == "" && cfg != nil {
		providerID = cfg.ProviderID
	}
	return providerID, o.resolvedModelID, "alias", true
}

// withRequestModelOverride returns cfg with ProviderID/ModelID replaced by
// the request-scoped selection when one applies (precedence: user directive
// > alias resolution > the client's default, see requestModelOverride). It
// returns a COPY: the client's stored config is never mutated (the selection
// is per-turn state, and the client may be shared by concurrent sessions).
//
// The winning lane's per-million PRICES ride into the copy too (bughunt
// CostUSD fix): resp.CostUSD is computed from the effective config, so a
// request served by a different model must be priced at THAT model's rates
// — pricing it with the client's default-model prices mis-charges the goal
// loop's daily-budget enforcement. A selection carrying zero prices (an
// unpriced local runtime) zeroes the copy's prices, which is its correct
// cost, not a fallback to the client's.
func withRequestModelOverride(cfg *ModelConfig, o *chatOptions) *ModelConfig {
	providerID, modelID, lane, ok := o.requestModelOverride(cfg)
	if !ok || cfg == nil {
		return cfg
	}
	eff := *cfg
	eff.ProviderID = providerID
	eff.ModelID = modelID
	switch lane {
	case "user-directive":
		eff.CostPerMillionInput = o.overrideCostInput
		eff.CostPerMillionOutput = o.overrideCostOutput
		// Bughunt M1: the selected model's re-dial budget replaces the
		// client default's, exactly like the costs — transient_retries set
		// on an alias member must govern the calls that member serves.
		// Zero is that member's real budget (lane inert), never "inherit".
		eff.TransientRetries = o.overrideTransientRetries
	case "alias":
		eff.CostPerMillionInput = o.resolvedCostInput
		eff.CostPerMillionOutput = o.resolvedCostOutput
		eff.TransientRetries = o.resolvedTransientRetries
	}
	return &eff
}

// WithTraceID carries the turn's trace identifier on THIS single request
// (llm-hop-tracing leaf 01). It mirrors WithResolvedModel's request-scoped
// contract: the value travels on the call via chatOptions, never on the
// client -- the client object is shared by every session, so a shared trace
// field would leak one turn's correlation into every concurrent request.
// An empty traceID is a no-op (records carry "", the pre-leaf posture).
// Duplicate WithTraceID options follow ordinary last-write-wins option
// semantics (the last value wins, same precedence rules as
// WithResolvedModel's channel). The companion span ID is minted per call
// at ledger time, so one turn's N LLM calls share the trace but carry
// distinct spans.
func WithTraceID(traceID string) ChatOption {
	return func(o *chatOptions) {
		o.traceID = traceID
	}
}

// EffectiveTraceID folds the option slice and reports the request's trace
// ID ("" when the caller passed none, or only empty WithTraceID values).
// Inspection seam mirroring PriorityOf/ToolChoiceOf: test-facing and for
// callers (the agent loop's tool-executor hand-off) that must re-derive
// the trace scope from options they already hold.
func EffectiveTraceID(opts []ChatOption) string {
	var o chatOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o.traceID
}

// WithSystemBlocks carries structured system-prompt blocks (tree 03 leaf L03)
// built upstream via BuildSystemPromptBlocks. When present, the Anthropic
// client maps them 1:1 onto wire system blocks with per-scope cache_control
// instead of re-deriving static/dynamic sections from the flat system string —
// so a static section containing blank lines is never re-partitioned. Nil or
// empty falls back to the flat-string path. Blocks are request-scoped state,
// like every other chatOptions field.
func WithSystemBlocks(blocks []SystemPromptBlock) ChatOption {
	return func(o *chatOptions) {
		o.systemBlocks = blocks
	}
}

// WithAdapter sets the LoRA adapter directory for this request. The
// OpenAI-compatible client stamps it as the "adapters" field mlx_lm.server
// applies (load_adapters → model.load_weights). Providers that do not
// read that field ignore it.
func WithAdapter(path string) ChatOption {
	return func(o *chatOptions) {
		o.adapterPath = path
	}
}

// WithReasoning sets the reasoning/thinking effort for the chat request.
// The config is translated to vendor-specific wire formats via
// applyOpenAICompatReasoning (OpenAI-compatible path) or
// applyAnthropicReasoning (Anthropic path).
func WithReasoning(rc *ReasoningConfig) ChatOption {
	return func(o *chatOptions) {
		o.reasoning = rc
	}
}

// DisableThinking returns a ChatOption that explicitly disables
// reasoning/thinking for the request. It is the shared seam for small,
// fixed-prompt machine-parsed calls (intent classification,
// session/task summarization): a thinking model would otherwise burn
// the output budget on chain-of-thought and leak reasoning into the
// parsed result. The config is translated per-vendor by
// applyOpenAICompatReasoning / applyAnthropicReasoning (e.g.
// chat_template_kwargs.enable_thinking=false for llama.cpp-style
// servers). The wire field remains subject to capability gating
// (shouldSendReasoning), so pair with output-side stripping
// (stripThinking) for defense in depth.
func DisableThinking() ChatOption {
	noThinking := false
	return WithReasoning(&ReasoningConfig{Enabled: &noThinking})
}

// gbnfWarnOnce deduplicates the incomplete-grammar warning across calls
// (warn once per process/session, not per request).
var gbnfWarnOnce sync.Map // map[string]struct{}

// GBNFConstrained is the global kill-switch for grammar-constrained tool
// calling ([agent.tools] gbnf_constrained). Default FALSE: no grammar is
// attached anywhere until explicitly enabled. Set via SetGBNFConstrained
// at daemon wiring time.
var GBNFConstrained = false

// gbnfSwitchMu guards GBNFConstrained.
var gbncSwitchMu sync.RWMutex

// SetGBNFConstrained sets the global gbnf_constrained switch.
func SetGBNFConstrained(on bool) {
	gbncSwitchMu.Lock()
	GBNFConstrained = on
	gbncSwitchMu.Unlock()
}

// GBNFConstrainedEnabled reads the global switch atomically.
func GBNFConstrainedEnabled() bool {
	gbncSwitchMu.RLock()
	defer gbncSwitchMu.RUnlock()
	return GBNFConstrained
}

// attachToolGrammar attaches a grammar constraint to the request payload when:
//   - the caller opted in via WithGrammar (chatOpts.grammarMode != ""),
//   - the resolved model config declares a matching tool_constraint capability,
//   - tools are present on the request, and
//   - the global GBNFConstrained switch is enabled.
//
// Any other combination leaves the payload untouched (zero wire change for
// providers without declared capability or when the switch is off).
func (c *Client) attachToolGrammar(payload map[string]any, cfg *ModelConfig, chatOpts *chatOptions) {
	if chatOpts.grammarMode == "" || len(chatOpts.tools) == 0 {
		return
	}
	if !GBNFConstrainedEnabled() {
		return
	}
	mode := cfg.ToolConstraint
	if mode == "" && chatOpts.grammarMode != "" && cfg.HasCapability(CapToolConstraint) {
		// Model-level capability without an explicit mode: fall back to the
		// mode requested by the caller if it is recognized.
		mode = chatOpts.grammarMode
	}
	if mode == "" || mode != chatOpts.grammarMode {
		return
	}

	var grammar string
	var complete bool
	switch mode {
	case ToolConstraintJSONSchema:
		grammar = JSONSchemaForTools(chatOpts.tools)
		complete = len(chatOpts.tools) > 0
	default:
		grammar, complete = GrammarForTools(chatOpts.tools)
	}

	if !complete {
		key := "incomplete:" + strings.Join(toolNames(chatOpts.tools), ",")
		if _, dup := gbnfWarnOnce.LoadOrStore(key, struct{}{}); !dup {
			c.logger.Warn("gbnf: tool schemas contain unsupported constructs; excluding affected tools from grammar",
				"mode", mode)
		}
	}
	AttachGrammar(payload, mode, grammar)
}

// attachRawGrammar attaches a caller-supplied grammar to the payload. The
// caller opted in explicitly via WithRawGrammar and owns the grammar body —
// no config surface. The only gate is the endpoint: the "grammar" wire field
// is a llama.cpp extension, so it is attached only when the resolved endpoint
// is local (loopback). Cloud providers must never see the field.
func attachRawGrammar(payload map[string]any, cfg *ModelConfig, chatOpts *chatOptions) {
	if chatOpts.rawGrammar == "" {
		return
	}
	if !isLocalEndpoint(cfg.BaseURL) {
		return
	}
	payload["grammar"] = chatOpts.rawGrammar
}

// isLocalEndpoint reports whether the base URL points at a loopback host,
// where llama.cpp-style grammar support is guaranteed by the runtime floor.
func isLocalEndpoint(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Hostname() == "" {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1", "[::1]":
		return true
	}
	return false
}

func toolNames(defs []ToolDefinition) []string {
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Function.Name)
	}
	return names
}

// WithGrammar enables GBNF/grammar-constrained tool calling for this request
// using the given constraint mode ("llamacpp", "vllm", or "json_schema").
// The grammar is only attached when tools are present AND the resolved model
// config declares a matching tool_constraint capability AND the global
// [agent.tools] gbnf_constrained switch is on. An incomplete grammar warns
// once per session and is skipped.
func WithGrammar(mode string) ChatOption {
	return func(o *chatOptions) {
		o.grammarMode = mode
	}
}

// WithRawGrammar attaches the caller's GBNF grammar body directly to the
// request payload (llamacpp wire format: payload["grammar"]) when the global
// GBNFConstrained switch is on. Unlike WithGrammar, this does NOT require
// tools on the request or a model tool_constraint capability — it is for
// constraining free-form structured output (e.g. the SKILL.state response
// envelope) on tool-free calls. An empty grammar is a no-op.
func WithRawGrammar(grammar string) ChatOption {
	return func(o *chatOptions) {
		o.rawGrammar = grammar
	}
}

// WithPriority marks this chat turn INTERACTIVE for model-slot
// acquisition (tree 04 leaf 03): when model concurrency is capped, an
// interactive acquire is granted ahead of waiting background acquires,
// bounded by a starvation guard (3 interactive grants → 1 background).
// Default is false (background) for all callers that never pass this —
// byte-identical ordering semantics to the prior channel semaphore.
// This affects acquisition ordering only; nothing is added to the
// request payload. Per D11, exactly two tiers exist: interactive chat
// turns (true) and everything else (false, the default).
func WithPriority(interactive bool) ChatOption {
	return func(o *chatOptions) {
		o.priority = interactive
	}
}

// WithNoCache bypasses every response-cache tier for this call: no
// exact-key tokenCache Get/Put, no semantic-tier lookup/store. It is
// the context-warm seam's hard bypass (plan
// 20261113-filler-clips-and-context-warm, C4 hard rule 3): a
// max_tokens=1 warm must never be stored under the exact key, or the
// real turn would be served the warm's one-token completion as its
// "answer" whenever the transcript matched the partial. It does NOT
// affect the wire payload, the budget gate, the short-retry loop, or
// any rate limiter.
func WithNoCache() ChatOption {
	return func(o *chatOptions) {
		o.noCache = true
	}
}

// withNoWarmSwapFeed stamps the warm-dispatch-feed suppression flag
// (chatOptions.noWarmSwapFeed, bughunt 2026-11-30 W3). Unexported BY
// DESIGN: the only producer is the warm lane (dispatchWarm). Exporting it
// would let arbitrary callers send feed-invisible traffic, breaking the
// idle driver's dispatch invariant (every real request is observed).
func withNoWarmSwapFeed() ChatOption {
	return func(o *chatOptions) {
		o.noWarmSwapFeed = true
	}
}

// swapCompletionOnce is the W2 deferred-fire seam (bughunt 2026-11-30): a
// closure the chat entry points DEFER DIRECTLY - defer func() {
// fire() }() - firing the completion feed at most once per request. The
// swap completion feed is a REQUEST-LIFECYCLE event, not a success event -
// every Chat / ChatWithProgress / ChatWithDeltaCallback return (success,
// refusal, quota, overflow, empty exhaustion, throttle escalation, ctx
// cancel, fatal, streaming abort) fires it exactly once, so the idle
// driver's baseline never stays dispatch-only for the requests most likely
// to outlive the TTL. The entry point stamps the post-build cfg/chatOpts
// into the captured pointers before any return that reached the transport
// lane; both nil = the request never got past buildChatRequest (a builder
// error fired no dispatch feed, so there is no completion to pair with it
// - symmetric no-op; fireSwapCompletion also no-ops on nil). The inline
// success/exhaustion sites were REPLACED by this defer, never duplicated,
// so no once-guard is required - the closure is the only fire site.
// NOTE: the caller must defer a WRAPPER (defer func() { fire() }()), not
// the factory call itself - `defer makeFire()` would defer the FACTORY
// invocation and discard the closure it returns.
func (c *Client) swapCompletionOnce(cfg **ModelConfig, chatOpts **chatOptions) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			c.fireSwapCompletion(*cfg, *chatOpts)
		})
	}
}

// PriorityOf reports whether the given options mark the turn INTERACTIVE
// for model-slot acquisition (tree 04 leaf 03, D11). It is the inspection
// counterpart of WithPriority: a priority-less (nil / empty) option slice
// or one never passing WithPriority reads as false (background), which is
// exactly how the client's acquire path treats such callers. Test-facing
// seam for callers that stub the Chatter and assert on option contents.
func PriorityOf(opts []ChatOption) bool {
	var o chatOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o.priority
}

// NoCacheOf reports whether the given options mark the call as a
// cache-bypass probe (C4 hard rule 3). Inspection counterpart of
// WithNoCache, mirroring PriorityOf: tests and stubs that need the
// verdict without running the client can read it off the option
// slice instead of re-deriving chatOptions.
func NoCacheOf(opts []ChatOption) bool {
	var o chatOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o.noCache
}

// ResolvedModelOf reports the per-request model selection (user directive
// > alias resolution, per requestModelOverride precedence) carried on the
// given options, or nil when the call carries none. Inspection
// counterpart of WithResolvedModel / WithModelOverride — the public face
// of requestResolvedProviderID — so wiring tests can pin that the warmer
// layer performed its alias resolution BEFORE dispatching Warm (C4 rule 1)
// without re-deriving chatOptions.
func ResolvedModelOf(opts []ChatOption) *ModelConfig {
	return requestResolvedProviderID(opts)
}

// WithToolChoice marks THIS request as an action turn and sets the requested
// tool_choice value. It is the per-turn half of the forced-tool-call contract
// and the only signal the request builder has for turn type: the agent loop's
// intent/agent-capability information is not visible at the request-building
// layer (internal/llm cannot import internal/agent — import cycle), so the
// caller must mark action turns explicitly.
//
// Wiring the agent loop's intent (action vs prose) to this option is the
// follow-up: see docs/reference/agent-loop-tools.md ("Forced tool calls").
// Until that lands, passing this option is the only way to send tool_choice;
// with no option (or a prose turn that passes none) the payload is unchanged.
//
// Only ToolChoiceRequired is honored. An empty value is a no-op (prose).
func WithToolChoice(value string) ChatOption {
	return func(o *chatOptions) {
		o.toolChoice = value
	}
}

// ToolChoiceOf reports the per-turn tool_choice requested through the option
// slice ("" when none was passed). It is the inspection counterpart of
// WithToolChoice, for callers that stub the Chatter and assert on options.
func ToolChoiceOf(opts []ChatOption) string {
	var o chatOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o.toolChoice
}

// RawGrammarOf reports the raw grammar body attached through WithRawGrammar
// ("" when none was passed). It is the inspection counterpart of
// WithRawGrammar, for callers that stub the Chatter and assert on options.
func RawGrammarOf(opts []ChatOption) string {
	var o chatOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return o.rawGrammar
}

// resolveToolChoice returns the wire "tool_choice" value for the request, or
// "" when the field must be omitted. The field is sent ONLY when all three
// of the measured conditions hold:
//
//  1. the request carries tools — there is nothing to choose among otherwise;
//  2. the caller marked the turn an ACTION turn via WithToolChoice("required")
//     — a prose/analysis turn must not carry it. Sending "required" on a
//     prose question with a full tool list produced wrong or spurious calls
//     5/5 in the llama.cpp/LFM2.5 measurement;
//  3. the resolved model/provider opted in via models.json5 `tool_choice:
//     "required"` (the default "" is off, so nothing regresses).
//
// The model opt-in also keeps the wire value from ever exceeding what the
// operator enabled, and the action-turn mark keeps prose turns safe.
func resolveToolChoice(cfg *ModelConfig, o *chatOptions) string {
	if o == nil || len(o.tools) == 0 || o.toolChoice != ToolChoiceRequired {
		return ""
	}
	if cfg == nil || cfg.ToolChoice != ToolChoiceRequired {
		return ""
	}
	return ToolChoiceRequired
}

// doRequest performs the HTTP request and parses the response.
// cfg must be captured under lock by the caller.
// priority marks an interactive turn for slot-gate priority (tree 04
// leaf 03); priority-less callers pass false, unchanged behavior.
func (c *Client) doRequest(ctx context.Context, payload map[string]any, cfg *ModelConfig, priority bool, sessionID, assistantPrefill string) (*Response, error) {
	// Acquire concurrency slot (if configured)
	release, err := c.acquireConcurrencyLimit(ctx, priority)
	if err != nil {
		return nil, &ClientError{Message: "concurrency limit wait interrupted", Cause: err}
	}
	defer release()

	// Adaptive 429 pacing (tree 02 leaf 05, D15): stay under the learned
	// provider ceiling before egress. Nil pacer = feature off. Runs AFTER
	// the slot gate so a granted slot isn't held while pacing sleeps.
	if c.pacer != nil {
		if err := c.pacer.Wait(ctx, cfg.ProviderID); err != nil {
			return nil, &ClientError{Message: "pacing wait interrupted", Cause: err}
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, &ClientError{Message: "failed to marshal request", Cause: err}
	}

	// Build URL - baseURL should be the full API base (e.g., http://host/v1 or http://host/api)
	// We just append /chat/completions to whatever baseURL is configured
	c.configMu.RLock()
	baseURL := strings.TrimSuffix(cfg.BaseURL, "/")
	c.configMu.RUnlock()
	url := baseURL + "/chat/completions"
	// Use cfg for modelID, apiKey, providerID to avoid race with SwitchModel
	modelID := cfg.ModelID
	apiKey := cfg.APIKey
	providerID := cfg.ProviderID

	// Log request for diagnosis
	c.logger.Debug("Making LLM request", "url", url, "model", modelID, "payload_len", len(body), "messages_count", len(payload["messages"].([]map[string]any)))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, &ClientError{Message: "failed to create request", Cause: err}
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	// Resolve OAuth token if a token resolver is configured.
	if c.tokenResolver != nil && c.oauthProvider != "" {
		token, err := c.tokenResolver.ResolveToken(ctx, c.oauthProvider)
		if err != nil {
			return nil, &ClientError{Message: "failed to resolve OAuth token", Cause: err}
		}
		req.Header.Set("Authorization", "Bearer "+token)
	} else if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	// Apply extra headers (e.g. X-GitHub-Api-Version for GitHub Models).
	// Also substitutes the "${session_id}" sentinel from ModelConfig
	// extras so config-driven per-session headers (x-opencode-session)
	// work on the non-streaming path. Then the default session affinity
	// header (llm.session_affinity) — after extras, so an explicit
	// extra_headers entry with the same key wins.
	c.applyExtraHeaders(req, cfg, sessionID)
	c.applyAffinityHeader(req, sessionID)

	// Time the HTTP request
	start := time.Now()
	resp, err := c.httpClient.Do(req)
	latencyMs := time.Since(start).Milliseconds()

	// bodyclose requires unconditional defer for HTTP response bodies
	defer func() {
		if resp != nil {
			resp.Body.Close()
		}
	}()

	// Record error metrics only here; successful requests are recorded after parsing
	// with actual token counts (see below after parseResponse)
	if c.metricsStore != nil && (err != nil || (resp != nil && resp.StatusCode != http.StatusOK)) {
		errType := metrics.ErrorTypeNone
		if err != nil {
			errType = metrics.ClassifyError(err, 0)
		} else if resp != nil {
			errType = metrics.ClassifyError(nil, resp.StatusCode)
		}
		httpStatus := 0
		if resp != nil {
			httpStatus = resp.StatusCode
		}
		//nolint:gosec // goroutine outlives request context
		go func() {
			record := metrics.RequestRecord{
				Timestamp:  time.Now(),
				ProviderID: providerID,
				ModelID:    modelID,
				LatencyMs:  latencyMs,
				HTTPStatus: httpStatus,
				ErrorType:  errType,
				Success:    false,
				CostUSD:    0, // no usage data on error path
			}
			if rerr := c.metricsStore.Record(context.Background(), record); rerr != nil {
				c.logger.Debug("metrics record failed", "error", rerr)
			}
		}()
	}

	if err != nil {
		return nil, &ClientError{Message: "request failed", Cause: err}
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &ClientError{Message: "failed to read response", Cause: err}
	}

	// Log response body preview at debug level for diagnosis
	bodyPreview := string(respBody)
	if len(bodyPreview) > 500 {
		bodyPreview = bodyPreview[:500] + "..."
	}
	c.logger.Debug("LLM response received", "status", resp.StatusCode, "content_type", resp.Header.Get("Content-Type"), "body_preview", bodyPreview)

	// Refusal surfacing (refusal-fallback leaf 01): a typed safeguard /
	// content-filter error body on any non-429/402 status is a RefusalError,
	// not a bare APIError. Conservative marker list — no match, no change.
	// Gated to non-OK statuses: a 200 body can legitimately carry
	// "finish_reason":"content_filter", which contains the quoted marker.
	if resp.StatusCode != http.StatusOK {
		// Context-overflow surfacing (F-A1): a context-window-exceeded
		// body is a typed ContextOverflowError, not a retryable APIError.
		// Conservative marker list — no match, no change. Classified at
		// the SAME scan site as DetectRefusalFromBody and BEFORE the
		// retryable-status check below so the evidence shape (llama.cpp
		// HTTP 500 "Context size has been exceeded.") never short-retries.
		if overflow := DetectContextOverflowFromBody(providerID, modelID, resp.StatusCode, string(respBody)); overflow != nil {
			overflow.Cause = &APIError{StatusCode: resp.StatusCode, Detail: bodyPreview}
			return nil, overflow
		}
		if refusal := DetectRefusalFromBody(providerID, modelID, resp.StatusCode, string(respBody)); refusal != nil {
			refusal.Cause = &APIError{StatusCode: resp.StatusCode, Detail: bodyPreview}
			return nil, refusal
		}
	}

	// Check for rate limit (429) specifically
	if resp.StatusCode == http.StatusTooManyRequests {
		detail := string(respBody)
		if len(detail) > 500 {
			detail = detail[:500]
		}
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))

		// Try to parse structured error metadata from the response body.
		var providerDetail *ProviderError
		if len(respBody) > 0 {
			providerDetail = ParseRateLimitBody(respBody)
		}

		// Quota-window classification (quota-reset-resilience): short-cycle
		// retriable limits stay RateLimitError; usage-window/billing shapes
		// become QuotaResetError so callers rotate/block instead of retrying.
		if classifyQuotaDecision(resp.StatusCode, respBody, providerDetail) {
			qe := ParseQuotaResponse(resp.StatusCode, resp.Header, respBody, QuotaContext{
				ProviderID: providerID,
				ModelID:    modelID,
				MaxWait:    c.quotaMaxWait,
			})
			if qe != nil {
				qe.Cause = &APIError{StatusCode: resp.StatusCode, Detail: detail}
				return nil, qe
			}
		}

		rlErr := &RateLimitError{
			ProviderID: providerID,
			ModelID:    modelID,
			RetryAfter: retryAfter,
			Cause:      &APIError{StatusCode: resp.StatusCode, Detail: detail},
		}

		if providerDetail != nil {
			// Use provider-suggested retry-after if header was absent
			if retryAfter == 0 && providerDetail.RetryAfter > 0 {
				rlErr.RetryAfter = providerDetail.RetryAfter
			}
			if providerDetail.RetryStrategy != nil && providerDetail.RetryStrategy.Type != "" {
				rlErr.LimitType = providerDetail.RetryStrategy.Type
			} else if providerDetail.LimitBudget != nil {
				rlErr.LimitType = providerDetail.LimitBudget.Window
			}
			rlErr.RetryStrategy = providerDetail.RetryStrategy
			rlErr.LimitBudget = providerDetail.LimitBudget
		}

		return nil, rlErr
	}

	// Check for other retryable status codes
	if retryableStatusCodes[resp.StatusCode] {
		detail := string(respBody)
		if len(detail) > 500 {
			detail = detail[:500]
		}
		return nil, &APIError{StatusCode: resp.StatusCode, Detail: detail}
	}

	// Check for quota payment-required (402): billing exhaustion is treated
	// as retry-with-estimate (default posture: top-up resumes the queue).
	if resp.StatusCode == http.StatusPaymentRequired {
		detail := string(respBody)
		if len(detail) > 500 {
			detail = detail[:500]
		}
		qe := ParseQuotaResponse(resp.StatusCode, resp.Header, respBody, QuotaContext{
			ProviderID: providerID,
			ModelID:    modelID,
			MaxWait:    c.quotaMaxWait,
		})
		if qe != nil {
			qe.Cause = &APIError{StatusCode: resp.StatusCode, Detail: detail}
			return nil, qe
		}
	}

	// Check for other error status codes
	if resp.StatusCode != http.StatusOK {
		detail := string(respBody)
		if len(detail) > 1000 {
			detail = detail[:1000]
		}
		// Log full request payload for 400 errors to aid debugging
		if resp.StatusCode == http.StatusBadRequest {
			c.logger.Error("LLM request failed with 400 Bad Request",
				"url", url,
				"model", modelID,
				"provider", providerID,
				"status", resp.StatusCode,
				"error_detail", detail,
			)
		}
		return nil, &APIError{StatusCode: resp.StatusCode, Detail: detail}
	}

	// Parse response
	var chatResp ChatResponse
	if err := json.Unmarshal(respBody, &chatResp); err != nil {
		preview := string(respBody)
		if len(preview) > 200 {
			preview = preview[:200] + "..."
		}
		c.logger.Error("Failed to parse LLM response",
			"error", err,
			"status", resp.StatusCode,
			"content_type", resp.Header.Get("Content-Type"),
			"body_preview", preview,
		)
		return nil, &ClientError{Message: "failed to parse response", Cause: err}
	}

	// A response can only carry a real tool call when the request offered
	// tools. Without tools, a JSON object in the reply is the model's ANSWER,
	// not a call: mining it destroyed the intent analyzer's JSON reply and the
	// classifier stage failed with "intent analysis: empty content"
	// (fresh-rig run 5, 2026-09-12). So the ambiguous bare-JSON half is gated
	// on the request actually carrying tools.
	hasTools := false
	if rawTools, ok := payload["tools"]; ok && rawTools != nil {
		if list, isList := rawTools.([]any); isList {
			hasTools = len(list) > 0
		} else {
			hasTools = true
		}
	}

	parsedResp, err := c.parseResponseWithTools(&chatResp, hasTools, providerID, modelID, assistantPrefill)
	if err == nil && parsedResp != nil {
		// Dollars charged for THIS response (same per-million prices the
		// budget/metrics rows below record); zero when prices are
		// unconfigured. Stamped on EVERY success so the response carries
		// its cost even when no budget or metrics store is wired.
		stampResponseCost(parsedResp, cfg)
	}

	// Tool-call validation (Contract C9, sovereign-router-parity leaf 03,
	// narrowed by the 2026-11-17 wiring-split fix): AFTER a successful
	// parse, BEFORE the response returns to the retry loop / the executor.
	// The transport enforces ONLY the arguments-shape half — malformed /
	// non-object args are fatal because nothing downstream can execute
	// them. A call naming an unoffered function is NOT rejected here: the
	// executor's audited gates (group_deny decision line, unknown-tool
	// error result, exposure recovery directive) own name membership and
	// are pinned by the agent-groups suite. The bare ErrToolCallInvalid
	// sentinel classifies as a fatal, non-retried error in the caller's
	// loop (Classify(0) -> FailureNone -> immediate return), never
	// re-entering the empty-completion or throttle lanes. A tool-less
	// request leaves toolcheckNames nil and skips validation entirely
	// (the offered-empty rule keeps no-tool turns byte-identical).
	if parsedResp != nil && len(parsedResp.ToolCalls) > 0 {
		if verr := validateOfferedToolCalls(parsedResp.ToolCalls, c.toolcheckNames); verr != nil {
			c.logger.Warn("tool call failed validation",
				"provider", providerID,
				"model", modelID,
				"detail", firstInvalidToolCall(parsedResp.ToolCalls, c.toolcheckNames),
			)
			return nil, verr
		}
	}

	// Update metrics with actual token counts if available
	if c.metricsStore != nil && parsedResp != nil {
		costUSD := float64(chatResp.Usage.PromptTokens)*cfg.CostPerMillionInput/1_000_000 + float64(chatResp.Usage.CompletionTokens)*cfg.CostPerMillionOutput/1_000_000
		//nolint:gosec // goroutine outlives request context
		go func() {
			record := metrics.RequestRecord{
				Timestamp:        time.Now(),
				ProviderID:       providerID,
				ModelID:          modelID,
				PromptTokens:     chatResp.Usage.PromptTokens,
				CompletionTokens: chatResp.Usage.CompletionTokens,
				CachedTokens:     chatResp.Usage.PromptTokensDetails.CachedTokens,
				LatencyMs:        latencyMs,
				HTTPStatus:       resp.StatusCode,
				ErrorType:        metrics.ErrorTypeNone,
				Success:          true,
				CostUSD:          costUSD,
			}
			if rerr := c.metricsStore.Record(context.Background(), record); rerr != nil {
				c.logger.Debug("metrics record failed", "error", rerr)
			}
		}()
	}

	return parsedResp, err
}

// fireSwapCompletion is the COMPLETION-side llama-swap feed (the twin of
// the dispatch feed in buildChatRequest), fired when a request's transport
// lane is done producing: the deferred seam (deferSwapCompletionAfterBuild
// at the top of each chat entry point) fires it exactly once per REQUEST on
// EVERY return path - success, every error class, ctx cancel - never per
// attempt, so transient re-dials and short-retry attempts collapse into one
// completion. Success OR error both fire: completion means the request is
// DONE producing, so an errored request must still count toward idle (its
// model can unload normally). Warm never fires: a warm is not a turn, and
// its dispatch twin is suppressed at buildChatRequest (W3).
//
// Why it exists (accuracy over the real proxy, not a fix for one):
// llama-swap v277's own TTL goroutine (internal/process/process_command.go
// :376-390) already checks p.inflight != 0 before unloading — it never
// unloads mid-request — and its lastUse timestamp is stamped in a defer at
// request COMPLETION (ServeHTTP), not dispatch. This feed's value is (1)
// making MEEPT's OWN idle driver (llamaswap_idle.go) measure the same
// thing the proxy does — idle since the last COMPLETED request — instead
// of wall-clock since dispatch with no inflight check, and (2) honoring
// the TTL for proxies/futures that lack the inflight guard. Nil callback
// (unwired) = one comparison, the byte-identical pre-wiring path.
func (c *Client) fireSwapCompletion(cfg *ModelConfig, chatOpts *chatOptions) {
	if c == nil || chatOpts == nil || cfg == nil {
		return
	}
	fn := c.swapCompletion
	if fn == nil {
		return
	}
	c.configMu.RLock()
	baseURL := ""
	if c.config != nil {
		baseURL = c.config.BaseURL
	}
	c.configMu.RUnlock()
	fn(cfg.ProviderID, chatOpts.sessionID, chatOpts.taskID, cfg.ModelID, baseURL)
}

// SetSwapCompletionFeed wires the client-level llama-swap completion feed
// (the dispatch feed's twin): fired ONCE per chat request return when the
// transport lane is done producing — success OR any error class OR ctx
// cancel (request-lifecycle semantics, W2) — so the RuntimeManager's
// idle-TTL driver can key the idle baseline on max(dispatch, completion).
// Nil-safe both sides.
func (c *Client) SetSwapCompletionFeed(callback func(providerID, sessionID, taskID, modelID, baseURL string)) {
	if c == nil || callback == nil {
		return
	}
	c.configMu.Lock()
	c.swapCompletion = callback
	c.configMu.Unlock()
}

// ErrEmptyResponse is returned when the model replies with an empty body.
// It is a sentinel so callers (e.g. ClassifyClassificationFailure) can
// identify the failure kind without string matching.
var ErrEmptyResponse = &ClientError{Message: "empty content"}

// DefaultEmptyCompletionRetries is the number of HTTP requests an
// empty-completion flake consumes in the client retry loops before the
// bare ErrEmptyResponse sentinel surfaces for alias failover: the short
// budget itself (test seam — the loops read shortRetryBudget()).
const DefaultEmptyCompletionRetries = 3

// captureFirstDelta records the first streamed content delta's arrival
// instant (llm-serving-tiers leaf 04). Plain field assignment on the
// request-scoped chatOptions - no lock, idempotent (only the FIRST delta
// wins), and cheap enough to sit directly in the stream read loop.
func captureFirstDelta(chatOpts *chatOptions) {
	if chatOpts == nil || chatOpts.ttftCaptured {
		return
	}
	chatOpts.ttftCaptured = true
	chatOpts.ttftFirstDelta = time.Now()
}

// ttftMS computes the record's TTFTMS value from the request's capture
// state (llm-serving-tiers leaf 04, Contract C6): milliseconds from
// request dispatch to the first content delta; -1 when the start was
// never armed (non-streaming, cache hit) or no delta ever arrived
// (errors). It reads chatOptions ONLY - never shared client state.
func ttftMS(chatOpts *chatOptions) int64 {
	if chatOpts == nil || chatOpts.ttftStart.IsZero() || !chatOpts.ttftCaptured {
		return -1
	}
	ms := chatOpts.ttftFirstDelta.Sub(chatOpts.ttftStart).Milliseconds()
	if ms < 0 {
		return 0
	}
	return ms
}

// recordUsageStore appends one completed LLM call to the app-level metrics
// store (metrics.db llm_calls ledger + model_performance rollup). No-op when
// no usage store is attached. Storage errors are logged, never fatal.
// sessionID is the raw chatOptions.sessionID ("" when unknown) — it is
// stamped even on error rows.
//
// Leaf 01 (llm-hop-tracing): chatOpts.traceID (WithTraceID) is stamped into
// the record verbatim; when a trace is present but no span was supplied the
// span ID mints HERE -- span identity is per-call, trace identity is
// per-turn, so one turn's retried/failover calls each get a fresh span under
// the shared trace. With no trace the span still mints (a record can carry
// span-only identity); both fields are "" in the pre-leaf posture only when
// the caller passes neither.
//
// Leaf 02 (mission-control-foundation, contract C1 wiring): the record also
// carries cost_usd / task_id / goal_id. Cost precedence: an explicit
// costUSD argument (refusal sites price via refusalCostUSD; TokenUsage{}
// error sites keep 0) > resp.CostUSD (every success site stamps it from the
// effective config's per-million prices right before this call) > 0.
// Cache-hit responses never reach this function (the chat entry points
// return cacheHitResponse before any record), matching the pre-leaf posture.
// TaskID is chatOpts.taskID verbatim ("" when nil chatOpts). GoalID is derived via the
// SetGoalResolver seam (cached, bounded); nil resolver -> "". The goal
// resolution runs in the async record goroutine, never on the request path.
func (c *Client) recordUsageStore(providerID, modelID, agentID, sessionID string, usage TokenUsage, isErr bool, errMsg string, latencyMs int64, chatOpts *chatOptions, resp *Response, costUSD ...float64) {
	traceID, spanID := traceScopeOf(chatOpts)
	// TTFT (llm-serving-tiers leaf 04): captured from the request-scoped
	// first-delta state; -1 on non-streaming calls, cache hits, and
	// errors (nothing armed the clock or no delta ever arrived).
	ttftMs := ttftMS(chatOpts)
	// Serving-tier attribution (llm-serving-tiers TIER-1): the three
	// llm_tier* metadata keys stampMetadata wrote on the completed
	// response (same two-value assertions as loop.go's
	// tierMetadataFromResponse). No metadata = tier feature off / error
	// path: the record keeps the disabled-path defaults ("" / false /
	// -1), which is also what the schema's NOT NULL DEFAULTs backfill on
	// legacy rows.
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
	// Explicit cost argument wins (refusal sites); otherwise the response's
	// stamped CostUSD (every success site prices it from the effective
	// config just before this call); nil resp / no arg = 0.
	recordedCostUSD := 0.0
	if len(costUSD) > 0 {
		recordedCostUSD = costUSD[0]
	} else if resp != nil && resp.CostUSD > 0 {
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
	recordedCostStatus, recordedCostSource := costProvenanceForRecord(isErr, modelID, resp, recordedCostUSD)
	//nolint:gosec // goroutine outlives request context
	go func() {
		defer done()
		// Canonical session id (C-D1): a conv-* id is never written to
		// llm_calls; resolve it through the session resolver or fall back
		// to the ctx-scope session, else record empty. Runs here so any
		// resolver I/O stays off the request path.
		recordedSessionID := c.canonicalAttributionSession(sessionID, ctxScopeSession)
		// Goal precedence: explicit/ctx goal > taskID -> goalID resolver.
		if recordedGoalID == "" {
			recordedGoalID = c.resolveGoalID(recordedTaskID)
		}
		record := appmetrics.LLMCallRecord{
			Timestamp:           time.Now(),
			Provider:            providerID,
			ModelID:             modelID,
			AgentID:             agentID,
			SessionID:           recordedSessionID,
			TokensSent:          usage.PromptTokens,
			TokensRecv:          usage.CompletionTokens,
			TokensCached:        usage.CachedTokens,
			CacheCreationTokens: usage.CacheCreationTokens,
			ReasoningTokens:     usage.ReasoningTokens,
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

// trackUsageRecord registers the record in the client's usage gate and
// returns the decrement func the record goroutine MUST defer (B-06: the
// gate is a race-free counter — see usage_gate.go — so an add at any
// moment, including mid-drain, is legal and the drain captures it).
// Nil-safe (returns a no-op).
func (c *Client) trackUsageRecord() func() {
	if c == nil {
		return func() {}
	}
	return c.usageGateFor().add()
}

// UsageRecordsInFlightForTest reports the number of recordUsageStore
// goroutines still tracked by the client's usage gate. Test seam for
// cross-package shutdown-order pins (internal/daemon bughunt B-01/B-03):
// a pin must prove a record is mid-insert BEFORE it drains/closes.
// Read-only; nil receiver = 0.
func (c *Client) UsageRecordsInFlightForTest() int {
	if c == nil {
		return 0
	}
	return c.usageGateFor().inFlight()
}

// tierMetadataFromResponse extracts the serving-tier signaling keys
// (Contract C3) from a completed response's metadata map, mirroring the
// agent loop's helper of the same name. Nil response / nil metadata (tier
// feature off, error paths) yields the disabled-path defaults: "" / false
// / -1 — the -1 depth sentinel means "no tier signal", distinct from a
// tier-enabled primary call's 0.
func tierMetadataFromResponse(resp *Response) (tier string, degraded bool, depth int) {
	depth = -1
	if resp == nil || resp.Metadata == nil {
		return "", false, depth
	}
	if v, ok := resp.Metadata[MetaKeyLLMTier].(string); ok {
		tier = v
	}
	if v, ok := resp.Metadata[MetaKeyLLMTierDegraded].(bool); ok {
		degraded = v
	}
	if v, ok := resp.Metadata[MetaKeyLLMTierDepth].(int); ok {
		depth = v
	}
	return tier, degraded, depth
}

// traceScopeOf resolves the record's trace/span stamps from the request's
// chatOptions: the caller-supplied trace rides through unchanged; a missing
// span mints a fresh one (pkg/id, crypto/rand with the documented zero
// fallback). A nil/empty chatOptions yields a span-only scope with an empty
// trace.
func traceScopeOf(chatOpts *chatOptions) (traceID, spanID string) {
	if chatOpts == nil {
		return "", id.SpanID()
	}
	traceID = chatOpts.traceID
	spanID = chatOpts.spanID
	if spanID == "" {
		spanID = id.SpanID()
	}
	return traceID, spanID
}

// recordRefusalBudget charges a REFUSED call's provider-reported usage to the
// scoped budget, mirroring the success path's RecordUsageWithScope +
// RecordCostWithScope shape. Before the scopes-3 audit fix the refusal
// early-exit branch ledgered llm_calls but skipped the budget entirely — a
// refused call consumed tokens yet never billed them. Priced at the SERVING
// model's rates (cfg); nil budget is a no-op (typed-nil guard).
func (c *Client) recordRefusalBudget(refusal *RefusalError, cfg *ModelConfig, chatOpts *chatOptions) {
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

// parseResponseWithTools is parseResponse with the ambiguous bare-JSON call
// recovery gated on hasTools, which reports whether the REQUEST offered tools.
// Without tools offered, a JSON object in the reply is the model's ANSWER and
// must pass through untouched: mining it out of the intent analyzer's reply
// stripped it to empty content and the classifier stage failed with
// "intent analysis: empty content" (fresh-rig run 5, 2026-09-12).
//
// assistantPrefill is the request's WithAssistantPrefill value ("" when the
// request carried none). Non-empty enables the prefill-continuation recovery
// (parseLFMPrefillContinuation): a prefill-continued bare-JSON tool call
// completes as plain content with no tool_calls (the LFM2.5 server parser
// only recognizes markers), so without this the continuation is treated as
// prose and the unbacked-claims guard fires again.
//
// providerID and modelID attribute a detected refusal to the provider/model
// that served the request (empty modelID allowed on streaming paths).
func (c *Client) parseResponseWithTools(chatResp *ChatResponse, hasTools bool, providerID, modelID, assistantPrefill string) (*Response, error) {
	if len(chatResp.Choices) == 0 {
		return nil, ErrEmptyResponse
	}

	choice := chatResp.Choices[0]
	msg := choice.Message

	content := msg.ContentString()
	reasoning := msg.ReasoningText()

	// MLX-served LFM2.5 models emit tool calls in their native marker syntax
	// (<|tool_call_start|>[fn(...)]<|tool_call_end|>) as plain content —
	// mlx_lm server has no tool-call extractor (llama.cpp does). Recover the
	// structured calls before the empty-content check, since a reply can be
	// markers-only with empty plain content.
	var lfmCalls []ToolCall
	content, lfmCalls = parseLFMToolCallsWithBare(content, hasTools)

	// mlx_lm shape: when the model is still in thinking mode every byte of
	// the reply — including any native tool-call markers — lands in
	// `reasoning` with `content` absent. Recover markers from there too,
	// otherwise a markers-only mlx reply reads as an empty response and the
	// loop nudges forever instead of executing the call (2026-09-11).
	reasoningRest := reasoning
	if len(lfmCalls) == 0 && reasoning != "" {
		var fromReasoning []ToolCall
		reasoningRest, fromReasoning = parseLFMToolCallsWithBare(reasoning, hasTools)
		lfmCalls = append(lfmCalls, fromReasoning...)
	}

	// mlx_lm PROSE answers have the same shape as the tool-call case: the whole
	// reply is in `reasoning`, `content` is empty, and no call was recovered.
	// Promote the reasoning text to Content so the turn is not read as an empty
	// response — the exact failure the reasoning alias was added to fix, which
	// the alias-only change left open on every non-tool turn (audit finding
	// F59). A recovered call still wins: its reply is the call, not prose.
	//
	// The promotion is MARKED rather than silent: the agent loop's reasoning-only
	// watchdog has to recognize the turn as reasoning-only (no visible model
	// output) even though Content is now non-empty, otherwise a thinking-only
	// model rides to completion with its raw chain-of-thought as the answer
	// (audit finding F78/F80). The tool-call path above is unaffected: this
	// branch only runs when no call was recovered.
	reasoningPromoted := false
	if content == "" && len(msg.ToolCalls) == 0 && len(lfmCalls) == 0 && reasoning != "" {
		content = strings.TrimSpace(reasoningRest)
		reasoningPromoted = content != ""
	}

	// Prefill-continuation recovery (issue #57): when the request carried an
	// assistant prefill and the model continued it as bare JSON in content
	// (no native tool_calls — the LFM2.5 server parser only recognizes
	// markers), reconstruct the call. Shape-gated: only a prefill+content
	// concatenation that parses as ONE call-shaped JSON object converts;
	// anything else stays prose. Native tool_calls win when present — the
	// server parsed the reply authoritatively.
	if assistantPrefill != "" && len(msg.ToolCalls) == 0 && len(lfmCalls) == 0 {
		if prefillCalls, ok := parseLFMPrefillContinuation(assistantPrefill, content); ok {
			slog.Default().Warn("lfm tool-call recovered from prefill continuation (bare JSON content)",
				"calls", len(prefillCalls))
			// The content's whole payload became the call; leaving the raw
			// JSON fragment in Content would re-trigger the machine-shaped
			// output guard downstream.
			return &Response{
				Content:   "",
				ToolCalls: prefillCalls,
				Usage: TokenUsage{
					PromptTokens:        chatResp.Usage.PromptTokens,
					CompletionTokens:    chatResp.Usage.CompletionTokens,
					TotalTokens:         chatResp.Usage.TotalTokens,
					CachedTokens:        chatResp.Usage.PromptTokensDetails.CachedTokens,
					DropSkippedTokens:   chatResp.Usage.PromptTokensDetails.DropSkippedTokens,
					ReposTokens:         chatResp.Usage.PromptTokensDetails.ReposTokens,
					CacheCreationTokens: chatResp.Usage.CacheCreationTokens,
					ReasoningTokens:     chatResp.Usage.CompletionTokensDetails.ReasoningTokens,
				},
				Model: func() string {
					if chatResp.Model != "" {
						return chatResp.Model
					}
					c.configMu.RLock()
					defer c.configMu.RUnlock()
					return c.config.ModelID
				}(),
				FinishReason: choice.FinishReason,
				Reasoning:    reasoning,
			}, nil
		}
	}

	// Refusal surfacing (refusal-fallback leaf 01): a content_filter /
	// refusal finish reason is a typed RefusalError (NonRetryable), not a
	// generic completion or the empty-content sentinel. Checked BEFORE the
	// empty-content check so a refusal with no text still classifies.
	// Bughunt F12: the provider-reported usage rides on the refusal — the
	// refused call consumed tokens and must be ledgered by the caller
	// before the refusal surfaces.
	if refusal := DetectRefusal(providerID, modelID, choice.FinishReason); refusal != nil {
		refusal.Usage = TokenUsage{
			PromptTokens:        chatResp.Usage.PromptTokens,
			CompletionTokens:    chatResp.Usage.CompletionTokens,
			TotalTokens:         chatResp.Usage.TotalTokens,
			CachedTokens:        chatResp.Usage.PromptTokensDetails.CachedTokens,
			DropSkippedTokens:   chatResp.Usage.PromptTokensDetails.DropSkippedTokens,
			ReposTokens:         chatResp.Usage.PromptTokensDetails.ReposTokens,
			CacheCreationTokens: chatResp.Usage.CacheCreationTokens,
			ReasoningTokens:     chatResp.Usage.CompletionTokensDetails.ReasoningTokens,
		}
		return nil, refusal
	}

	// Empty content with no tool calls is the "model said nothing" failure.
	// Surface the sentinel so ClassifyClassificationFailure sees
	// ClassificationFailureEmptyResponse instead of falling back to
	// string-matching heuristics. Whitespace-only content (e.g. a bare
	// "\n\n" body from a flaky cloud provider) is the same failure —
	// leading whitespace on real content is normal (agnes-2.5-flash
	// prefixes "\n\nok"-style bodies), so only a fully-blank completion
	// classifies as empty.
	if strings.TrimSpace(content) == "" && len(msg.ToolCalls) == 0 && len(lfmCalls) == 0 {
		return nil, ErrEmptyResponse
	}

	var toolCalls []ToolCall
	if len(msg.ToolCalls) > 0 {
		toolCalls = make([]ToolCall, len(msg.ToolCalls))
		for i, tc := range msg.ToolCalls {
			toolCalls[i] = tc.ToToolCall()
		}
	}
	if len(lfmCalls) > 0 {
		toolCalls = append(toolCalls, lfmCalls...)
	}

	model := chatResp.Model
	if model == "" {
		c.configMu.RLock()
		model = c.config.ModelID
		c.configMu.RUnlock()
	}

	return &Response{
		Content:   content,
		ToolCalls: toolCalls,
		Usage: TokenUsage{
			PromptTokens:        chatResp.Usage.PromptTokens,
			CompletionTokens:    chatResp.Usage.CompletionTokens,
			TotalTokens:         chatResp.Usage.TotalTokens,
			CachedTokens:        chatResp.Usage.PromptTokensDetails.CachedTokens,
			DropSkippedTokens:   chatResp.Usage.PromptTokensDetails.DropSkippedTokens,
			ReposTokens:         chatResp.Usage.PromptTokensDetails.ReposTokens,
			CacheCreationTokens: chatResp.Usage.CacheCreationTokens,
			ReasoningTokens:     chatResp.Usage.CompletionTokensDetails.ReasoningTokens,
		},
		Model:             model,
		FinishReason:      choice.FinishReason,
		Reasoning:         msg.ReasoningText(),
		ReasoningPromoted: reasoningPromoted,
	}, nil
}

// ChatWithDeltaCallback sends a streaming chat completion request and invokes
// onDelta for each content chunk. If onDelta returns a non-nil error, the
// stream is cancelled and that error is returned. The final accumulated
// Response is returned on successful completion.
// D4: Added retry with resume capability for transient errors.
func (c *Client) ChatWithDeltaCallback(ctx context.Context, messages []ChatMessage, onDelta DeltaCallback, opts ...ChatOption) (*Response, error) {
	// Time the HTTP request
	start := time.Now()

	// W2 (bughunt 2026-11-30): same REQUEST-LIFECYCLE deferred completion
	// fire as Chat() - covers the streaming lane's early aborts (ctx
	// cancel mid-stream, refusal, quota, fatal) that the former inline
	// success/exhaustion sites never reached. Exactly once per request via
	// the once-guard. Note the nil-callback fallback below returns through
	// c.Chat, which carries its OWN defer - that is a different stack
	// frame, never a double fire.
	var swapCfg *ModelConfig
	var swapOpts *chatOptions
	defer func() { c.swapCompletionOnce(&swapCfg, &swapOpts)() }()

	if onDelta == nil {
		// Fallback to non-streaming when no callback provided
		return c.Chat(ctx, messages, opts...)
	}

	c.configMu.RLock()
	cfg := c.config
	c.configMu.RUnlock()

	chatOpts, payload, err := c.buildChatRequestWithContext(ctx, messages, cfg, opts, true)
	if err != nil {
		return nil, err
	}
	// Effective model for the streaming request (see Chat()): the streamed
	// call and its metrics.db llm_calls row are attributed to the model
	// that actually serves the request.
	cfg = withRequestModelOverride(cfg, chatOpts)
	swapCfg, swapOpts = cfg, chatOpts

	// Cache check (leaf 04, wiring-followups-final): the exact-key tier
	// then the semantic tier, IDENTICAL to the non-streaming Chat() site
	// and strictly BEFORE the budget gate. A semantic hit short-circuits
	// BEFORE the first delta (the TTFT sentinel stays -1: no clock was
	// ever armed -- chatOpts.ttftStart arms per live attempt below). A
	// hit never carries tool calls (guard inside the seam).
	if !chatOpts.noCache && c.tokenCache != nil && c.keyBuilder != nil {
		cacheKey := c.keyBuilder.BuildPrefixAwareKeyWithFiles(cfg.ModelID, SystemPromptSections(SystemPromptOf(messages)), messages)
		if cached, found := c.tokenCache.Get(ctx, cacheKey); found {
			return cacheHitResponse(cached.Response), nil
		}
		if semHit, ok := c.semanticLookupBehindMiss(ctx, cfg, chatOpts, messages); ok {
			return cacheHitResponse(semHit), nil
		}
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, &ClientError{Message: "failed to marshal request", Cause: err}
	}
	// AKV strict-400 probe retry (branch 06 leaf 03, C10; streaming lane,
	// fix leaf R2): the body is marshaled ONCE outside the retry loop, so
	// the outcome-B re-dispatch below must RE-marshal after stripping the
	// fields. attemptAkvRetried gates the single retry.
	attemptAkvRetried := false

	// Budget gate with scope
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

	// R2 admission gate (Contract C3, sovereign-router-parity leaf 02;
	// bughunt 2026-11-19 wave 3): mirror of the Chat() pre-dispatch gate
	// for the streaming-delta variant. Same frozen rule: EstInput +
	// min(MaxTokens,64) > ContextLimit -> refuse; ContextLimit <= 0
	// (unknown) allows; the typed verdict is NonRetryable (never
	// retried, never parked, never an alias failure). Pre-dispatch ONLY:
	// the retry-loop classification below is untouched.
	if blocked, reserve, limit := admissionGateBlocked(cfg, admissionEstimateFor(messages, opts)); blocked {
		c.logger.Warn("Context too small: rejecting pre-dispatch (bare client, streaming delta path)",
			"provider", cfg.ProviderID,
			"model", cfg.ModelID,
			"est_input", admissionEstimateFor(messages, opts),
			"reserve", reserve,
			"context_limit", limit,
		)
		return nil, &ContextTooSmallError{
			ProviderID:   cfg.ProviderID,
			ModelID:      cfg.ModelID,
			EstInput:     admissionEstimateFor(messages, opts),
			Reserve:      reserve,
			ContextLimit: limit,
		}
	}

	// D4: Retry loop for transient errors with resume capability.
	// Leaf 03: the count comes from the policy config (shortRetries; the
	// old streamMaxRetries constant is gone) and every failure goes through
	// Classify FIRST. Streaming subtlety: the pre-first-token gating is
	// preserved exactly — doStreamRequest only returns HTTP-status errors
	// BEFORE the SSE scanner starts, so a throttle that survived the short
	// retries surfaces as ThrottleBackoffError only when no tokens flowed;
	// a mid-stream failure returns its own error (existing behavior).
	var lastErr error
	// L4 (bughunt 2026-11-24): retryState is RE-CREATED per outer attempt.
	// It used to persist across the short-retry loop: after a ctx-cancel
	// (or any B-03 savePartialState) left accumulated content, a LATER
	// legitimate pre-first-delta transport death on a fresh outer attempt
	// was suppressed by the duplication guard reading stale partial state.
	// Fresh-per-attempt keeps the guard honest: it only ever sees the
	// CURRENT attempt's delivered deltas.
	var retryState *streamRetryState
	shortRetries := c.shortRetryBudget()
	now := time.Now()
	plan := DefaultBackoffPlan(FailureThrottle, now, c.policyCfg())

	for attempt := range shortRetries {
		retryState = &streamRetryState{
			toolCallAccums: make(map[int]*toolCallAccum),
		}
		if attempt > 0 {
			// D4: Set resume flag for retry attempts
			retryState.isResume = true
			c.logger.Debug("stream retry attempt", "attempt", attempt+1, "max", shortRetries)
		}
		// TTFT clock arm (llm-serving-tiers leaf 04): dispatch instant of
		// THIS attempt, refreshed per short-retry so the number measures
		// the serving attempt's first-token wait. First delta captures.
		// The capture state resets with the clock: a delta captured by an
		// earlier (failed) attempt must not stamp this attempt's wait —
		// stale pair vs a fresh ttftMS read clamped to 0 (bughunt
		// 2026-11-06 llm-daemon F-2).
		chatOpts.ttftStart = time.Now()
		chatOpts.ttftCaptured = false
		chatOpts.ttftFirstDelta = time.Time{}
		// Transient-transport re-dial lane (streaming twin): a stream that
		// died before delivering ANY content re-dials the same provider
		// inside this one outer attempt; a stream that already delivered
		// deltas keeps the outer loop's tested B-03 resume path (see
		// doStreamRequestRetryTransport).
		resp, httpStatus, err := c.doStreamRequestRetryTransport(ctx, cfg, retryState, func() (*Response, int, error) {
			return c.doStreamRequest(ctx, body, onDelta, retryState, cfg, chatOpts.priority, chatOpts.sessionID, chatOpts.assistantPrefill, chatOpts)
		})
		if err == nil {
			// AKV usage-echo classification (branch 06 leaf 03, C10): a
			// streaming probe attempt's usage chunk decides capable vs
			// lenient-silent (same verdict rules as the Chat loop).
			if resp != nil {
				c.classifyAKVResponse(resp, chatOpts)
			}
			// Dollars charged for THIS streamed response (same per-million
			// prices the budget/cache/metrics rows below record); zero when
			// prices are unconfigured. Stamped on EVERY success.
			if resp != nil {
				stampResponseCost(resp, cfg)
			}

			// Record usage with scope
			if c.budget != nil && resp != nil {
				c.budget.RecordUsageWithScope(resp.Usage, chatOpts.taskID, chatOpts.sessionID)
				// Record cost with scope if model pricing is available
				if c.config != nil {
					costUSD := float64(resp.Usage.PromptTokens)*cfg.CostPerMillionInput/1_000_000 + float64(resp.Usage.CompletionTokens)*cfg.CostPerMillionOutput/1_000_000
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

			// Record metrics on success
			if c.metricsStore != nil && resp != nil && httpStatus > 0 {
				latencyMs := time.Since(start).Milliseconds()
				costUSD := float64(resp.Usage.PromptTokens)*cfg.CostPerMillionInput/1_000_000 + float64(resp.Usage.CompletionTokens)*cfg.CostPerMillionOutput/1_000_000
				// Snapshot values accessed by the goroutine to avoid races
				// on resp/httpResp which are scoped to the outer for loop.
				promptTokens := resp.Usage.PromptTokens
				completionTokens := resp.Usage.CompletionTokens
				cachedTokens := resp.Usage.CachedTokens
				//nolint:gosec // goroutine outlives request context
				go func() {
					record := metrics.RequestRecord{
						Timestamp:        time.Now(),
						ProviderID:       cfg.ProviderID,
						ModelID:          cfg.ModelID,
						PromptTokens:     promptTokens,
						CompletionTokens: completionTokens,
						CachedTokens:     cachedTokens,
						LatencyMs:        latencyMs,
						HTTPStatus:       httpStatus,
						ErrorType:        metrics.ErrorTypeNone,
						Success:          true,
						CostUSD:          costUSD,
					}
					_ = c.metricsStore.Record(context.Background(), record)
				}()
			}

			// Per-provider/per-agent token accounting (metrics.db llm_calls).
			if resp != nil {
				c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, resp.Usage, false, "", time.Since(start).Milliseconds(), chatOpts, resp)
				// Cache store (leaf 04, wiring-followups-final): the
				// exact-key Put then the semantic tier, identical shape
				// to the ChatWithProgress() success site. Tool-call
				// responses are skipped inside the seam (the streaming
				// hard exemption mirrors the non-streaming sites).
				if !chatOpts.noCache && c.tokenCache != nil && c.keyBuilder != nil {
					cacheKey := c.keyBuilder.BuildPrefixAwareKeyWithFiles(cfg.ModelID, SystemPromptSections(SystemPromptOf(messages)), messages)
					c.tokenCache.Put(ctx, cacheKey, resp)
					c.semanticStoreAfterSuccess(ctx, cfg, chatOpts, messages, resp)
				}
			}
			return resp, nil
		}
		lastErr = err

		// Refusal errors never re-enter the short-retry loop (streaming
		// delta path): the serving model declined by policy — retrying the
		// SAME model cannot change the verdict. Return immediately; the
		// agent loop's refusal branch re-dispatches to the configured
		// refusal model (refusal-fallback tree 01/03).
		// Bughunt F12: ledger the refused call's provider-reported usage
		// BEFORE surfacing the refusal. (The duplicated branch below was
		// collapsed into this one — identical semantics.)
		if refusal, ok := errors.AsType[*RefusalError](err); ok {
			c.recordUsageStore(refusalProviderOr(cfg.ProviderID, refusal), refusal.ModelID, chatOpts.agentID, chatOpts.sessionID, refusal.Usage, true, "model refusal", time.Since(start).Milliseconds(), chatOpts, nil, refusalCostUSD(refusal.Usage, cfg))
			c.recordRefusalBudget(refusal, cfg, chatOpts)
			return nil, err
		}

		// Quota errors never re-enter the short-retry loop (streaming
		// delta path): the window is hours, not seconds. Return immediately;
		// the caller decides whether to wait/rotate (quota-reset-resilience
		// contract 1). QuotaResetError wraps a 429 APIError, so without this
		// branch the retryable check would short-retry it. Placement is
		// BEFORE any retryable check — semantically unchanged (leaf 03).
		if _, ok := errors.AsType[*QuotaResetError](err); ok {
			return nil, err
		}

		// Context-overflow errors never re-enter the short-retry loop
		// (streaming delta path, F-A1): the request only shrinks by trimming,
		// never by retrying — the 2026-09-18 e2e burned 3 hopeless attempts
		// ("streaming failed after 3 attempts") on exactly this shape. Return
		// immediately; the agent loop owns compaction + the single retry.
		if _, ok := errors.AsType[*ContextOverflowError](err); ok {
			return nil, err
		}

		// AKV strict-400 probe retry (branch 06 leaf 03, C10; streaming
		// lane, fix leaf R2): a 400 on a probe-carrying attempt is a
		// strict server rejecting the UNKNOWN FIELDS, not the turn —
		// strip the fields, cache not-capable, re-marshal the body, and
		// re-dispatch ONCE without them so the user's turn never dies to
		// a probe. Without this lane the probe 400 surfaced as a fatal
		// APIError, advanced the alias cooldown, armed the timeout
		// block, and parked the turn (the F19 RED signature).
		if !attemptAkvRetried && func() bool {
			apiErr, ok := err.(*APIError)
			return ok && apiErr != nil && apiErr.StatusCode == http.StatusBadRequest
		}() && c.probeWasPending(chatOpts) && c.retryWithoutAKVFields(payload, chatOpts) {
			attemptAkvRetried = true
			c.logger.Info("akv: strict server rejected probe fields, retrying without them (stream)",
				"provider", cfg.ProviderID, "model", cfg.ModelID)
			body, mErr := json.Marshal(payload)
			if mErr != nil {
				return nil, &ClientError{Message: "failed to marshal request", Cause: mErr}
			}
			resp, _, err = c.doStreamRequestRetryTransport(ctx, cfg, retryState, func() (*Response, int, error) {
				return c.doStreamRequest(ctx, body, onDelta, retryState, cfg, chatOpts.priority, chatOpts.sessionID, chatOpts.assistantPrefill, chatOpts)
			})
			if err == nil {
				if resp != nil {
					c.classifyAKVResponse(resp, chatOpts)
					stampResponseCost(resp, cfg)
					c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, resp.Usage, false, "", time.Since(start).Milliseconds(), chatOpts, resp)
				}
				return resp, nil
			}
			// The retry failed too: fall through to the normal
			// classification with the retry's error.
		}

		// Empty-completion classification (streaming delta path; agnes-2.5-
		// flash hardening): same contract as the non-streaming Chat loop —
		// a blank completion is a provider flake, retried within the short
		// budget, and the BARE sentinel surfaces on exhaustion so the alias
		// failure path classifies it as empty.
		if errors.Is(err, ErrEmptyResponse) {
			lastErr = err
			c.logger.Warn("Empty completion, retrying (stream)",
				"provider", cfg.ProviderID,
				"model", cfg.ModelID,
				"attempt", attempt,
				"max_retries", shortRetries,
			)
			// Immediate re-dispatch, NO plan sleep (see Chat loop). The
			// loop is 0-INDEXED (for attempt := range shortRetries), so
			// the last attempt is shortRetries-1 and the exhaustion guard
			// must compare against that — a 1-indexed bound here returned
			// a wrapped ClientError instead of the bare sentinel (audit
			// finding L2, sibling loops are correct).
			if attempt < shortRetries-1 {
				// Leaf 10 (C5): retried transient failure — record (the
				// loop is 0-indexed: attempts made = attempt+1).
				recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
					cfg.ProviderID, cfg.ModelID, errorTypeEmptyResponse, err, attempt+1)
				continue
			}
			// L4: exhaustion means shortRetries blank completions were
			// served (200 OK each) — the prompt tokens they burned are
			// invisible unless the ledger records a failure-shaped row
			// (the streaming site has no parsed usage to attach; the
			// store schema's zero-value row is valid for consumers).
			c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, TokenUsage{}, true, ErrEmptyResponse.Message, time.Since(start).Milliseconds(), chatOpts, nil)
			return nil, err
		}

		// D4/D7 (leaf 03): classify FIRST, then obey. The quota early-exit
		// above already peeled off quota-shaped responses, so a throttle
		// verdict here is a bare 429/503 (Retry-After alone is never a
		// quota signal). Preserves the loop's own mid-stream gating: a
		// mid-stream failure is a ClientError whose message carries
		// "stream"/EOF markers and Classify(0,...) returns FailureNone,
		// which returns it unchanged (existing behavior).
		status, header := errorStatusAndHeader(err)
		verdict := Classify(status, header, nil, time.Now())
		if c.pacer != nil {
			c.pacer.Observe(verdict, cfg.ProviderID)
		}

		switch verdict.Class {
		case FailureThrottle:
			// D4: Don't retry if we're on the last attempt — exhaust the
			// short budget into ThrottleBackoffError (NOT a wrapped
			// ClientError), letting the caller park until RetryAt (D4/D8).
			if attempt >= shortRetries-1 {
				c.logger.Warn("stream throttle budget exhausted",
					"attempt", attempt+1,
					"max", shortRetries,
				)
				return nil, &ThrottleBackoffError{
					ProviderID: cfg.ProviderID,
					ModelID:    cfg.ModelID,
					RetryAt:    plan.NextAttempt(time.Now(), attempt, errorRetryAt(err)),
					Attempt:    attempt + 1,
					Cause:      err,
				}
			}

			// D4: backoff honoring the server Retry-After (ParseRetryAfter)
			// over the plan's computed step, capped by the plan (D8).
			// Leaf 10 (C5): the exhaustion guard above returned; reaching
			// here means a retry IS scheduled — record it once.
			recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
				cfg.ProviderID, cfg.ModelID, verdict.Reason, err, attempt+1)
			backoff := shortThrottleSleep(header, plan, time.Now(), attempt)
			if rl, ok := errors.AsType[*RateLimitError](err); ok && rl.RetryAfter > 0 && rl.RetryAfter < backoff {
				// Parity with the legacy loop: a server-suggested shorter
				// wait (body retry_after) is honored — never wait longer
				// than the provider demands when it gave a smaller number.
				backoff = rl.RetryAfter
			}
			c.logger.Debug("stream throttle backoff", "attempt", attempt+1, "sleep", backoff)

			select {
			case <-time.After(backoff):
				// Continue to next attempt
			case <-ctx.Done():
				return nil, ctx.Err()
			}

		case FailureServerError:
			// D4: Don't retry if we're on the last attempt
			if attempt >= shortRetries-1 {
				break
			}

			// D4: bounded backoff via the plan (server-error path carries
			// no Retry-After schedule). Leaf 10 (C5): retry scheduled —
			// record once (0-indexed loop: attempts made = attempt+1).
			recordRetryError(ctx, c.usageStore, c.trackUsageRecord, c.logger,
				cfg.ProviderID, cfg.ModelID, verdict.Reason, err, attempt+1)
			backoff := shortThrottleSleep(nil, plan, time.Now(), attempt)
			c.logger.Debug("stream server-error backoff", "attempt", attempt+1, "sleep", backoff)

			select {
			case <-time.After(backoff):
				// Continue to next attempt
			case <-ctx.Done():
				return nil, ctx.Err()
			}

		default:
			// FailureFatal and everything the engine does not schedule
			// (transport errors, mid-stream aborts): return immediately
			// (existing behavior).
			c.logger.Debug("non-retryable stream error", "error", err)
			return nil, err
		}
	}

	streamFailed := &ClientError{
		Message: fmt.Sprintf("streaming failed after %d attempts", shortRetries),
		Cause:   lastErr,
	}
	c.recordUsageStore(cfg.ProviderID, cfg.ModelID, chatOpts.agentID, chatOpts.sessionID, TokenUsage{}, true, streamFailed.Message, time.Since(start).Milliseconds(), chatOpts, nil)
	return nil, streamFailed
}

// doStreamRequest performs a single streaming HTTP request and invokes onDelta for each chunk.
// D4: Extracted to enable retry with resume capability.
// retryState tracks state from prior attempts (accumulated content, tool calls, usage).
// If retryState.isResume is true, the request includes Last-Event-ID header for resume.
// NOTE: resp.Body is closed before the function returns (the non-200 path
// near :1851, the ctx-cancel path near :1947, the read-error path near :2027,
// and the normal exit at :2061). Callers only access resp.StatusCode and must
// not read resp.Body.
// Returns HTTP status code as int so callers don't manage *http.Response lifecycle.
// cfg must be captured under lock by the caller.
// priority marks an interactive turn for slot-gate priority (tree 04 leaf 03).
// chatOpts carries the request-scoped TTFT capture state (llm-serving-tiers
// leaf 04): the first content delta stamps chatOpts.ttftFirstDelta. May be
// nil (legacy callers) - capture is then skipped and the record stays -1.
func (c *Client) doStreamRequest(ctx context.Context, body []byte, onDelta DeltaCallback, retryState *streamRetryState, cfg *ModelConfig, priority bool, sessionID, assistantPrefill string, chatOpts *chatOptions) (*Response, int, error) {
	// Acquire concurrency slot (if configured)
	release, err := c.acquireConcurrencyLimit(ctx, priority)
	if err != nil {
		c.logger.Debug("stream concurrency limit wait interrupted", "error", err)
		// Release the RPM slot reserved by WaitForRateLimit since the request
		// will not reach the API.
		if c.budget != nil {
			c.budget.ReleaseRateLimitSlot()
		}
		return nil, 0, &ClientError{Message: "concurrency limit wait interrupted", Cause: err}
	}
	defer release()

	c.configMu.RLock()
	baseURL := strings.TrimSuffix(cfg.BaseURL, "/")
	c.configMu.RUnlock()
	url := baseURL + "/chat/completions"
	// Use cfg for modelID, apiKey, providerID to avoid race with SwitchModel
	modelID := cfg.ModelID
	apiKey := cfg.APIKey
	providerID := cfg.ProviderID

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		c.logger.Debug("stream request failed at creation", "error", err)
		return nil, 0, &ClientError{Message: "failed to create request", Cause: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")

	// D4: Add Last-Event-ID header for resume on retry attempts
	if retryState != nil && retryState.isResume && retryState.lastEventID != "" {
		req.Header.Set("Last-Event-ID", retryState.lastEventID)
		c.logger.Debug("stream resume", "last_event_id", retryState.lastEventID)
	}

	// Resolve OAuth token if a token resolver is configured.
	if c.tokenResolver != nil && c.oauthProvider != "" {
		token, err := c.tokenResolver.ResolveToken(ctx, c.oauthProvider)
		if err != nil {
			return nil, 0, &ClientError{Message: "failed to resolve OAuth token", Cause: err}
		}
		req.Header.Set("Authorization", "Bearer "+token)
	} else if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	// Apply extra headers (e.g. X-GitHub-Api-Version for GitHub Models).
	// Also substitutes the "${session_id}" sentinel from ModelConfig
	// extras so config-driven per-session headers (x-opencode-session)
	// work on the streaming path. Then the default session affinity
	// header (llm.session_affinity) — after extras, so an explicit
	// extra_headers entry with the same key wins.
	c.applyExtraHeaders(req, cfg, sessionID)
	c.applyAffinityHeader(req, sessionID)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		c.logger.Debug("stream request failed", "error", err)
		// Bughunt L10: a transport death BEFORE the response headers used
		// to write no provider_requests row at all (the M3 mid-body branch
		// covers only scanner.Err) — the exact shape this lane exists for
		// (proxy worker killed before answering) was dark in the ledger.
		// Mirror the doRequest failure-row shape: no status (the server
		// never answered), transport class for the dial-death shape, zero
		// tokens (nothing streamed).
		if c.metricsStore != nil {
			errType := metrics.ClassifyError(err, 0)
			if isTransientTransportError(err) {
				errType = metrics.ErrorTypeNetwork
			}
			providerID, modelID := cfg.ProviderID, cfg.ModelID
			ms := c.metricsStore
			logger := c.logger
			//nolint:gosec // goroutine outlives request context
			go func() {
				record := metrics.RequestRecord{
					Timestamp:    time.Now(),
					ProviderID:   providerID,
					ModelID:      modelID,
					HTTPStatus:   0,
					ErrorType:    errType,
					ErrorMessage: "stream request failed before response",
					Success:      false,
					CostUSD:      0, // nothing streamed
				}
				if rerr := ms.Record(context.Background(), record); rerr != nil {
					logger.Debug("pre-response stream-death metrics record failed", "error", rerr)
				}
			}()
		}
		return nil, 0, &ClientError{Message: "request failed", Cause: err}
	}

	if resp.StatusCode != http.StatusOK {
		retryAfter := extractRetryAfter(resp)
		detail, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if len(detail) > 1000 {
			detail = detail[:1000]
		}

		apiErr := &APIError{StatusCode: resp.StatusCode, Detail: string(detail)}

		// Context-overflow surfacing (F-A1): classify BEFORE the
		// retryable-status lanes so a 500 overflow body never short-retries.
		if overflow := DetectContextOverflowFromBody(providerID, modelID, resp.StatusCode, string(detail)); overflow != nil {
			overflow.Cause = apiErr
			return nil, 0, overflow
		}

		// Refusal surfacing (refusal-fallback leaf 01, #229 follow-up):
		// mirrors the non-streaming twin above — a typed safeguard /
		// content-filter error body on any non-OK status is a RefusalError,
		// not a bare APIError, so the streaming short-retry loop (which
		// honors NonRetryable) exits immediately instead of burning the
		// empty-retry storm on marker bodies. Conservative marker list —
		// no match, no change.
		if refusal := DetectRefusalFromBody(providerID, modelID, resp.StatusCode, string(detail)); refusal != nil {
			refusal.Cause = apiErr
			return nil, 0, refusal
		}

		// Quota-window classification (quota-reset-resilience): 429/402
		// usage-window/billing shapes become QuotaResetError so callers
		// rotate/block instead of short-retrying; short-cycle retriable
		// OpenRouter limits keep the RateLimitError path below.
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusPaymentRequired {
			if classifyQuotaDecision(resp.StatusCode, detail, ParseRateLimitBody(detail)) {
				if qe := ParseQuotaResponse(resp.StatusCode, resp.Header, detail, QuotaContext{
					ProviderID: providerID,
					ModelID:    modelID,
					MaxWait:    c.quotaMaxWait,
				}); qe != nil {
					qe.Cause = apiErr
					return nil, 0, qe
				}
			}
		}

		// Wrap in RateLimitError for 429 to preserve Retry-After
		if resp.StatusCode == 429 && retryAfter > 0 {
			return nil, 0, &RateLimitError{
				ProviderID: providerID,
				ModelID:    modelID,
				RetryAfter: retryAfter,
				Cause:      apiErr,
			}
		}
		// S3-9 FIX: return nil resp — body is already closed; returning it
		// would let callers dereference a closed-body http.Response.
		return nil, 0, apiErr
	}

	// Parse stream
	var accumulated strings.Builder
	var reasoningBuilder strings.Builder
	var finishReason string
	var usage TokenUsage

	// Pre-populate from retryState if resuming
	if retryState != nil && retryState.accumulated.Len() > 0 {
		accumulated.WriteString(retryState.accumulated.String())
		usage = retryState.usage
	}
	// Bughunt H7 (mirrors the content replay above): reasoning from a prior
	// partial attempt carries into this attempt's builder so a resumed
	// stream's final Response keeps the full reasoning. NOTE: reasoning
	// deltas are never re-sent through onDelta (the callback is content-
	// only), so the operative protection for already-delivered reasoning
	// is the transient lane's no-re-dial guard, not this replay.
	if retryState != nil && retryState.reasoning.Len() > 0 {
		reasoningBuilder.WriteString(retryState.reasoning.String())
	}

	scanner := bufio.NewScanner(resp.Body)
	// B-05 FIX: Raise scanner buffer to 10 MiB so large SSE lines
	// (e.g. tool-call arguments) don't fail the stream.
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024)
	// Pre-populate tool calls from retryState
	toolCallAccums := make(map[int]*toolCallAccum)
	if retryState != nil && retryState.toolCallAccums != nil {
		for idx, accum := range retryState.toolCallAccums {
			toolCallAccums[idx] = &toolCallAccum{
				ID:   accum.ID,
				Name: accum.Name,
			}
			toolCallAccums[idx].Arguments.WriteString(accum.Arguments.String())
		}
	}

	deltasSent := 0
	if retryState != nil {
		deltasSent = retryState.deltasSent
	}

	// savePartialState copies accumulated content, reasoning, tool calls,
	// usage, and deltasSent into retryState so a retry attempt can skip
	// already-delivered deltas (B-03 fix) and so the transient re-dial guard
	// sees delivered reasoning (bughunt H7).
	savePartialState := func() {
		if retryState == nil {
			return
		}
		retryState.accumulated = strings.Builder{}
		retryState.accumulated.WriteString(accumulated.String())
		retryState.reasoning = strings.Builder{}
		retryState.reasoning.WriteString(reasoningBuilder.String())
		retryState.usage = usage
		retryState.deltasSent = deltasSent
		retryState.toolCallAccums = make(map[int]*toolCallAccum, len(toolCallAccums))
		for idx, accum := range toolCallAccums {
			clone := &toolCallAccum{
				ID:   accum.ID,
				Name: accum.Name,
			}
			clone.Arguments.WriteString(accum.Arguments.String())
			retryState.toolCallAccums[idx] = clone
		}
	}

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			resp.Body.Close()
			// B-03 FIX: Save partial state so retry can skip delivered deltas.
			savePartialState()
			// S3-9 FIX: body is now closed; don't return resp.
			return nil, 0, ctx.Err()
		default:
		}

		line := scanner.Text()
		// RFC 8895 allows optional space after "data:" colon.
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimPrefix(data, " ")
		if data == "[DONE]" {
			break
		}

		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content,omitempty"`
					// Reasoning: mlx_lm's field name for the same
					// chain-of-thought stream (verified BY TEST,
					// 2026-09-11); see ResponseMessage.Reasoning.
					Reasoning string `json:"reasoning,omitempty"`
					Role      string `json:"role"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens        int `json:"prompt_tokens"`
				CompletionTokens    int `json:"completion_tokens"`
				TotalTokens         int `json:"total_tokens"`
				PromptTokensDetails struct {
					CachedTokens int `json:"cached_tokens"`
					// AKV echoes (branch 06 leaf 03, C10): absent on
					// non-AKV servers, decode to 0 with no error.
					DropSkippedTokens int `json:"drop_skipped_tokens"`
					ReposTokens       int `json:"repos_tokens"`
				} `json:"prompt_tokens_details"`
				CacheCreationTokens     int `json:"cache_creation_tokens"`
				CompletionTokensDetails struct {
					ReasoningTokens int `json:"reasoning_tokens"`
				} `json:"completion_tokens_details"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			c.logger.Warn("failed to parse stream chunk", "error", err, "data", data)
			continue
		}
		// B-02 FIX: Capture usage BEFORE the empty-choices check.
		// OpenAI sends the final usage in a chunk with empty choices.
		if chunk.Usage != nil {
			usage = TokenUsage{
				PromptTokens:        chunk.Usage.PromptTokens,
				CompletionTokens:    chunk.Usage.CompletionTokens,
				TotalTokens:         chunk.Usage.TotalTokens,
				CachedTokens:        chunk.Usage.PromptTokensDetails.CachedTokens,
				DropSkippedTokens:   chunk.Usage.PromptTokensDetails.DropSkippedTokens,
				ReposTokens:         chunk.Usage.PromptTokensDetails.ReposTokens,
				CacheCreationTokens: chunk.Usage.CacheCreationTokens,
				ReasoningTokens:     chunk.Usage.CompletionTokensDetails.ReasoningTokens,
			}
		}
		if len(chunk.Choices) == 0 {
			continue
		}

		// Accumulate reasoning (DeepSeek/o1 emit reasoning_content; mlx_lm
		// emits the same content under the name `reasoning` — verified BY
		// TEST 2026-09-11).
		if d := chunk.Choices[0].Delta; d.ReasoningContent != "" || d.Reasoning != "" {
			if d.ReasoningContent != "" {
				reasoningBuilder.WriteString(d.ReasoningContent)
			} else {
				reasoningBuilder.WriteString(d.Reasoning)
			}
		}

		// Handle content delta
		delta := chunk.Choices[0].Delta.Content
		if delta != "" {
			// TTFT: first non-empty content delta after dispatch
			// (llm-serving-tiers leaf 04). Reasoning deltas do NOT
			// start the clock - R0 Section 3 pins first CONTENT delta.
			captureFirstDelta(chatOpts)
			accumulated.WriteString(delta)
			// Skip deltas already sent (on resume)
			if retryState == nil || !retryState.isResume || deltasSent >= retryState.deltasSent {
				if err := onDelta(delta); err != nil {
					resp.Body.Close()
					// Bughunt M2: this exit is the only doStreamRequest
					// error path that used to skip savePartialState, so
					// the transient lane's duplication guard saw zero
					// delivered deltas and re-dialed a callback abort
					// whose message happened to carry a transport marker
					// (a TTSR rule condition containing "EOF"), re-emitting
					// every already-delivered delta. Mirror the scanner.Err
					// / ctx error exits: save what was delivered BEFORE
					// returning so the guard sees the partial state.
					savePartialState()
					// S3-9 FIX: body is now closed; don't return resp.
					return nil, 0, err
				}
				deltasSent++
			}
		}

		// Handle tool call deltas
		for _, tcDelta := range chunk.Choices[0].Delta.ToolCalls {
			idx := tcDelta.Index
			if accum, exists := toolCallAccums[idx]; exists {
				// B-10 FIX: Update ID and name if provided in later deltas.
				// Some providers send the ID and name in separate chunks.
				if tcDelta.ID != "" {
					accum.ID = tcDelta.ID
				}
				if tcDelta.Function.Name != "" {
					accum.Name = tcDelta.Function.Name
				}
				accum.Arguments.WriteString(tcDelta.Function.Arguments)
			} else {
				toolCallAccums[idx] = &toolCallAccum{
					ID:   tcDelta.ID,
					Name: tcDelta.Function.Name,
				}
				toolCallAccums[idx].Arguments.WriteString(tcDelta.Function.Arguments)
			}
		}

		if chunk.Choices[0].FinishReason != nil {
			finishReason = *chunk.Choices[0].FinishReason
		}
	}
	resp.Body.Close()

	if err := scanner.Err(); err != nil {
		// B-03 FIX: Save partial state so retry can skip delivered deltas.
		savePartialState()
		// Bughunt M3: a stream that died mid-body previously wrote NO
		// metrics row at all (the non-streaming doRequest failure site
		// records one) — the provider answered 200 and burned tokens, but
		// the observability ledger saw zero requests for the attempt.
		// Mirror the doRequest failure-row shape: Success:false, tokens
		// from the usage chunks captured before the death, HTTP 200 (the
		// status the server actually sent), transport class for the
		// connection-death shape (ClassifyError alone would bucket EOF as
		// "other").
		if c.metricsStore != nil {
			errType := metrics.ClassifyError(err, 0)
			if isTransientTransportError(err) {
				errType = metrics.ErrorTypeNetwork
			}
			latencyMs := int64(0)
			if chatOpts != nil && !chatOpts.ttftStart.IsZero() {
				latencyMs = time.Since(chatOpts.ttftStart).Milliseconds()
			}
			promptTokens := usage.PromptTokens
			completionTokens := usage.CompletionTokens
			cachedTokens := usage.CachedTokens
			status := resp.StatusCode
			//nolint:gosec // goroutine outlives request context
			go func() {
				record := metrics.RequestRecord{
					Timestamp:        time.Now(),
					ProviderID:       providerID,
					ModelID:          modelID,
					PromptTokens:     promptTokens,
					CompletionTokens: completionTokens,
					CachedTokens:     cachedTokens,
					LatencyMs:        latencyMs,
					HTTPStatus:       status,
					ErrorType:        errType,
					ErrorMessage:     "stream transport death",
					Success:          false,
					CostUSD:          0, // no completed-answer cost on error path
				}
				if rerr := c.metricsStore.Record(context.Background(), record); rerr != nil {
					c.logger.Debug("stream-death metrics record failed", "error", rerr)
				}
			}()
		}
		// S3-9 FIX: body is already closed above; don't return resp.
		return nil, 0, &ClientError{Message: "stream read failed", Cause: err}
	}

	// Build tool calls from accumulators, sorted by index for deterministic order.
	// B-09 FIX: Ranging over map[int]*toolCallAccum gives non-deterministic
	// iteration order, which can reverse multi-tool turns.
	var toolCalls []ToolCall
	indices := make([]int, 0, len(toolCallAccums))
	for idx := range toolCallAccums {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	for _, idx := range indices {
		accum := toolCallAccums[idx]
		toolCalls = append(toolCalls, ToolCall{
			ID:   accum.ID,
			Type: "function",
			Function: ToolCallFunction{
				Name:      accum.Name,
				Arguments: accum.Arguments.String(),
			},
		})
	}

	// MLX-served LFM2.5 models emit tool calls in their native marker
	// syntax (<|tool_call_start|>[fn(...)]<|tool_call_end|>) as plain
	// content deltas — mlx_lm server has no tool-call extractor (llama.cpp
	// does). The non-streaming Chat path recovers these via
	// parseLFMToolCalls before the empty-content check; the streaming path
	// needs the same recovery, or a markers-only reply reaches the agent
	// loop as unexecutable text and the turn dies on the empty-content
	// streak ("stopped after extended thinking").
	content, lfmCalls := parseLFMToolCalls(accumulated.String())
	toolCalls = append(toolCalls, lfmCalls...)

	// Prefill-continuation recovery (issue #57), streaming twin of the
	// parseResponseWithTools branch: a WithAssistantPrefill continuation
	// completes as bare JSON content with NO tool_calls (the LFM2.5 server
	// parser only recognizes <|tool_call_start|> markers), so without this
	// the loop reads the call as prose. Prefill- AND shape-gated: only when
	// no other call was recovered and prefill+content joins into ONE
	// call-shaped JSON object.
	if assistantPrefill != "" && len(toolCalls) == 0 {
		if prefillCalls, ok := parseLFMPrefillContinuation(assistantPrefill, content); ok {
			c.logger.Warn("lfm tool-call recovered from prefill continuation in stream content (bare JSON)",
				"model", modelID, "calls", len(prefillCalls))
			content = ""
			toolCalls = append(toolCalls, prefillCalls...)
		}
	}

	// mlx_lm shape: while the model is still in thinking mode the entire
	// reply — markers included — arrives as reasoning deltas with no
	// content deltas at all. Recover markers from the reasoning text too,
	// otherwise the turn reads as empty content and dies on the nudge
	// ladder (verified BY TEST against mlx_lm 0.31.3, 2026-09-11).
	if len(lfmCalls) == 0 && reasoningBuilder.Len() > 0 {
		if _, fromReasoning := parseLFMToolCalls(reasoningBuilder.String()); len(fromReasoning) > 0 {
			toolCalls = append(toolCalls, fromReasoning...)
			c.logger.Info("recovered LFM tool calls from the reasoning field (mlx_lm shape)",
				"model", modelID, "calls", len(fromReasoning))
		}
	}

	// A stream cut off mid-marker leaves an unclosed <|tool_call_start|> in
	// the accumulated text: parseLFMToolCalls can't recover it (no end
	// marker) and the raw marker text stays in content. Don't strip it
	// silently — log so the truncated tool call is diagnosable.
	// Guard FIRST: LastIndex returns -1 on marker-free content, and the
	// slice expression below would panic on content[-1:] if evaluated first.
	if idx := strings.LastIndex(content, "<|tool_call_start|>"); idx >= 0 {
		rest := content[idx:]
		if !strings.Contains(rest, "<|tool_call_end|>") {
			c.logger.Warn("LFM tool-call marker truncated at stream cutoff; raw marker text kept in content",
				"model", modelID, "remainder", rest)
		}
	}

	// Same guard for the Anthropic-style <function_calls> shape: a stream
	// cut off before </function_calls> leaves the raw opening tag in
	// content. parseLFMToolCalls already recovered any calls it could from
	// the truncated body above — if the tag STILL sits in content, the
	// truncated body held nothing recoverable (e.g. cut off before the
	// first '{'). Log it; don't strip silently.
	if idx := strings.LastIndex(content, "<function_calls>"); idx >= 0 &&
		!strings.Contains(content[idx:], "</function_calls>") {
		c.logger.Warn("LFM <function_calls> block truncated at stream cutoff; raw text kept in content",
			"model", modelID, "remainder", content[idx:])
	}

	// Contract C9 (sovereign-router-parity leaf 03): streamed tool-call
	// chunks are buffered to completion (the toolCallAccums above) and the
	// ASSEMBLED calls are validated ONCE, at stream end, before the
	// response is returned — validation.py:113-126's "buffered to
	// completion and validated before anything is sent to the client",
	// never per chunk. chatOpts.tools names the request's offered set; a
	// tool-less request passes nil and skips byte-identically (the
	// offered-empty rule). The bare sentinel classifies as a fatal error in
	// the ChatWithDeltaCallback retry loop (Classify(0) -> FailureNone ->
	// immediate return), never the empty-completion lane.
	if len(toolCalls) > 0 && len(chatOpts.tools) > 0 {
		offered := OfferedToolNames(chatOpts.tools)
		if verr := validateOfferedToolCalls(toolCalls, offered); verr != nil {
			c.logger.Warn("tool call failed validation (stream)",
				"provider", providerID,
				"model", modelID,
				"detail", firstInvalidToolCall(toolCalls, offered),
			)
			return nil, resp.StatusCode, verr
		}
	}

	// Refusal surfacing (refusal-fallback leaf 01): a stream that ends with
	// a refusal finish reason surfaces as a typed RefusalError instead of a
	// generic completion.
	// Bughunt F12: the provider-reported stream usage rides on the refusal —
	// the refused call consumed tokens; the caller records the ledger row
	// from RefusalError.Usage before surfacing it.
	if refusal := DetectRefusal(providerID, modelID, finishReason); refusal != nil {
		refusal.Usage = usage
		return nil, resp.StatusCode, refusal
	}

	// Empty-completion classification (agnes-2.5-flash hardening): a stream
	// that ends with no content, no tool calls, and no reasoning produced
	// NOTHING — surface the same ErrEmptyResponse sentinel the non-streaming
	// parser uses, so the delta retry loop retries the flake and the alias
	// failure path classifies it as empty instead of completing the turn
	// with blank text. Trailing-whitespace-only accumulation is empty too.
	if strings.TrimSpace(content) == "" && len(toolCalls) == 0 &&
		strings.TrimSpace(reasoningBuilder.String()) == "" {
		return nil, resp.StatusCode, ErrEmptyResponse
	}

	result := &Response{
		Content:      content,
		ToolCalls:    toolCalls,
		Usage:        usage,
		Model:        modelID,
		FinishReason: finishReason,
		Reasoning:    reasoningBuilder.String(),
	}

	return result, resp.StatusCode, nil
}

// SwitchModel switches to a different model/endpoint at runtime.
func (c *Client) SwitchModel(config *ModelConfig) error {
	if config == nil {
		return &ClientError{Message: "SwitchModel: config must not be nil"}
	}
	c.configMu.Lock()
	c.config = config
	c.configMu.Unlock()
	c.logger.Info("Switched model",
		"model", config.ModelID,
		"base_url", config.BaseURL,
	)
	return nil
}

// Close closes the client (releases resources).
func (c *Client) Close() error {
	c.httpClient.CloseIdleConnections()
	return nil
}

// Config returns the current model configuration.
// Compile-time assertion that Client implements io.Closer.
var _ io.Closer = (*Client)(nil)

func (c *Client) Config() *ModelConfig {
	c.configMu.RLock()
	defer c.configMu.RUnlock()
	return c.config
}

// errorStatusAndHeader extracts the failure's HTTP status and headers so the
// loops can call Classify (D4). RateLimitError wraps the APIError cause, and
// doStreamRequest returns bare APIErrors; the status alone is authoritative
// here (quota-shaped responses were already resolved to QuotaResetError by
// the request layer, and Classify only needs the status for the
// throttle/server/fatal buckets once quota is off the table).
func errorStatusAndHeader(err error) (int, http.Header) {
	if _, ok := errors.AsType[*RateLimitError](err); ok {
		if apiErr, ok := errors.AsType[*APIError](err); ok {
			return apiErr.StatusCode, nil
		}
		return http.StatusTooManyRequests, nil
	}
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		return apiErr.StatusCode, nil
	}
	return 0, nil
}

// errorRetryAt surfaces a server-provided retry instant from the error chain
// for the plan's prior-instant input: a RateLimitError carries RetryAfter as
// a duration from the exhaustion moment. Zero when absent (plan step only).
func errorRetryAt(err error) time.Time {
	if err == nil {
		return time.Time{}
	}
	var rlErr *RateLimitError
	if errors.As(err, &rlErr) && rlErr.RetryAfter > 0 {
		return time.Now().Add(rlErr.RetryAfter)
	}
	return time.Time{}
}

// extractRetryAfter extracts Retry-After duration from HTTP response headers.
// D4: Parses Retry-After header before creating APIError.
func extractRetryAfter(resp *http.Response) time.Duration {
	if resp == nil {
		return 0
	}
	header := resp.Header.Get("Retry-After")
	if header == "" {
		return 0
	}
	// Try parsing as seconds
	if seconds, err := strconv.Atoi(header); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	// Try parsing as RFC1123 date
	if t, err := time.Parse(time.RFC1123, header); err == nil {
		duration := time.Until(t)
		if duration > 0 {
			return duration
		}
	}
	return 0
}

// Budget returns the token budget tracker, if one is configured.
func (c *Client) Budget() *Budget {
	return c.budget
}

// acquireConcurrencyLimit blocks until the gate grants a slot or context is
// cancelled. Returns a release function that must be called when the request
// completes. If no limit is configured (gate is nil), returns a no-op release
// function. priority=true (interactive chat turn) jumps background waiters,
// bounded by the starvation guard (tree 04 leaf 03, D11 two-tier rule).
func (c *Client) acquireConcurrencyLimit(ctx context.Context, priority bool) (release func(), err error) {
	if c.concurrencyGate == nil {
		return func() {}, nil
	}

	if err := c.concurrencyGate.acquire(ctx, priority); err != nil {
		return nil, err
	}
	return func() {
		c.concurrencyGate.release()
	}, nil
}

// parseResponse converts a raw ChatResponse to a Response. It recovers tool
// calls from every recognized shape, including the ambiguous bare-JSON one;
// callers that know whether tools were offered should use parseResponseWithTools.
func (c *Client) parseResponse(chatResp *ChatResponse) (*Response, error) {
	return c.parseResponseWithTools(chatResp, true, "", chatResp.Model, "")
}
