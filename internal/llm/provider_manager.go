// Package llm provides LLM client functionality for OpenAI-compatible APIs.
package llm

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	appmetrics "github.com/bhodgens/meept/internal/metrics"
)

// ProviderStatus represents the health status of a provider.
type ProviderStatus string

const (
	ProviderStatusHealthy   ProviderStatus = "healthy"
	ProviderStatusDegraded  ProviderStatus = "degraded"
	ProviderStatusUnhealthy ProviderStatus = "unhealthy"
	ProviderStatusDisabled  ProviderStatus = "disabled"
)

// ProviderHealth tracks health metrics for a provider.
type ProviderHealth struct {
	ProviderID       string         `json:"provider_id"`
	Status           ProviderStatus `json:"status"`
	LastSuccess      time.Time      `json:"last_success"`
	LastFailure      time.Time      `json:"last_failure"`
	SuccessCount     int64          `json:"success_count"`
	FailureCount     int64          `json:"failure_count"`
	ConsecutiveFails int            `json:"consecutive_fails"`
	AvgLatencyMs     float64        `json:"avg_latency_ms"`
	TotalCost        float64        `json:"total_cost"`
	TotalTokens      int64          `json:"total_tokens"`
	LastError        string         `json:"last_error,omitempty"`

	// successTimestamps and failureTimestamps track timestamps of successes/failures
	// within the sliding 5-minute window used for recovery decisions.
	successTimestamps []time.Time `json:"-"`
	failureTimestamps []time.Time `json:"-"`
}

// ProviderEntry represents a configured provider with its health state.
type ProviderEntry struct {
	Config   *ModelConfig
	Chatter  Chatter
	Health   *ProviderHealth
	Priority int // Lower = higher priority (0 = primary)
}

// ProviderManagerConfig holds configuration for the provider manager.
type ProviderManagerConfig struct {
	// Providers in priority order (first = primary)
	Providers []*ModelConfig

	// HealthCheckInterval is how often to check provider health (default: 5m)
	HealthCheckInterval time.Duration

	// FailureThreshold is how many consecutive failures before marking unhealthy (default: 3)
	FailureThreshold int

	// RecoveryThreshold is how many consecutive successes to recover from unhealthy (default: 2)
	RecoveryThreshold int

	// FailoverTimeout is the timeout for individual provider calls during failover (default: 30s)
	FailoverTimeout time.Duration

	// CostOptimized routes to cheapest available provider when true
	CostOptimized bool

	// Budget for tracking total usage
	Budget *Budget

	// Logger for operations
	Logger *slog.Logger

	// TokenResolver resolves OAuth access tokens for providers that use
	// device-code authentication. If nil, OAuth providers will fail at chat
	// time with a clear error.
	TokenResolver TokenResolver

	// failurePolicy is the internal seam for SetFailurePolicyConfig
	// (unexported so production constructors cannot set it inline; tests
	// call pm.SetFailurePolicyConfig after NewProviderManager). Nil =
	// client-level defaults.
	failurePolicy *FailurePolicyConfig
}

// ProviderManager manages multiple LLM providers with failover and health tracking.
type ProviderManager struct {
	mu sync.RWMutex

	providers []*ProviderEntry
	config    ProviderManagerConfig
	logger    *slog.Logger

	// TokenResolver resolves OAuth access tokens for providers that use
	// device-code authentication.
	tokenResolver TokenResolver

	// quotaBlocks maps QuotaCredentialKey(providerID, modelConfig) to the
	// time the credential's quota window lifts. Blocked credentials are
	// skipped by getOrderedProviders and re-probed by runHealthCheck only
	// after expiry. Guarded by mu (collect-under-lock, act-after-unlock).
	quotaBlocks map[string]time.Time
	// quotaMaxWait caps how far into the future a quota block is persisted.
	// Zero means DefaultQuotaMaxWait.
	quotaMaxWait time.Duration
	// usageStore is the app-level metrics store fanned out to every
	// managed chatter (metrics.db llm_calls accounting). Guarded by mu.
	usageStore *appmetrics.Store
	// failurePolicy is the failure-policy config propagated onto
	// OpenAI-compatible Client chatters (SetFailurePolicyConfig). Nil =
	// clients keep their package defaults (30s throttle / 1h floor / 24h
	// horizon). Guarded by mu.
	failurePolicy *FailurePolicyConfig
	// stickyResolver is the *llm.Resolver the session-endpoint
	// preference map lives on (session-affinity tree leaf 04, master
	// Contract 4). Nil (unwired) = the reporting seam below is inert —
	// no preference is ever recorded, PreferredEndpoint always misses.
	// Guarded by mu; wired ONCE at daemon construction via
	// SetStickyEndpointResolver (components.go constructs the resolver
	// before the manager, so no re-wire race exists in production).
	stickyResolver *Resolver
	// sessionActivity is the optional callback fired from
	// reportSessionEndpoint on every successful scoped LLM call
	// (session-affinity leaf 06): it feeds the daemon's shared
	// session.ActivityTracker so the idle reaper sees LLM traffic as
	// activity. Signature takes the raw parts (sessionID, endpointKey,
	// provider, model) so internal/llm needs no session import (the
	// import direction session -> llm forbids the reverse). Nil =
	// no-op. Guarded by mu; wired via SetSessionActivityCallback.
	sessionActivity func(sessionID, endpointKey, providerID, modelID string)
	// swapDispatch is the DISPATCH-side llama-swap feed (llama-swap-runtime
	// 03-verification/01): the idle-TTL unload driver and the dispatch-fed
	// teardown registry key on dispatch, not success. Nil (unwired) = no-op.
	// Guarded by mu; wired via SetSwapDispatchFeed.
	swapDispatch func(providerID, sessionID, taskID, modelID, baseURL string)
	// sessionAffinity is the resolved llm.session_affinity config
	// propagated onto OpenAI-compatible Client chatters
	// (SetSessionAffinityConfig, session-affinity tree leaf 02). Nil =
	// header off. Guarded by mu.
	sessionAffinity *AffinityConfig
	// akvConfig is the [llm.akv] mirror (context-engineering 06-03, C10)
	// propagated onto OpenAI-compatible Client chatters at registration
	// time (SetAKVConfig, mirroring SetSessionAffinityConfig).
	akvConfig AKVConfig
	// swapCompletion is the completion-side llama-swap feed retained for
	// post-reload chatter re-attachment (SetSwapCompletionFeed). Nil = off.
	swapCompletion func(providerID, sessionID, taskID, modelID, baseURL string)

	// llmCallObserverFn is the llm-hop-tracing observer attached across
	// the boot by the daemon (SetLLMCallObserver fan-out), so Anthropic/
	// Codex chatters fire llm.call spans too, not just the primary
	// OpenAI-compatible client (bughunt 2026-11-06 llm-daemon F-1).
	// Guarded by mu; nil = off.
	llmCallObserverFn func(appmetrics.LLMCallRecord)

	// tierPolicy is the resolved llm.tiers serving-policy config
	// (SetTierPolicy, llm-serving-tiers tree leaf 01). Nil (or
	// Enabled=false) = disabled: rotation is unbounded exactly as before
	// the leaf and no metadata keys are written. The per-call depth
	// counter NEVER lives here - this field is shared by every session;
	// bookkeeping rides the stack of one rotation loop (tierGate,
	// tier_policy.go). Guarded by mu.
	tierPolicy *TierPolicy

	// Circuit breaker state
	lastHealthCheck time.Time
	stopChan        chan struct{}
	initialized     bool
}

// SetStickyEndpointResolver wires the resolver backing the per-session
// endpoint preference map (session-affinity tree leaf 04, master Contract
// 4). Nil disables the seam (typed-nil setter rule, AGENTS.md). Call once
// at daemon wiring time — components.go constructs the resolver before the
// manager, so a re-wire with a different resolver is not a supported
// operation (the setter panics on a non-nil re-wire to surface wiring
// order bugs in tests and daemon startup alike).
func (pm *ProviderManager) SetStickyEndpointResolver(r *Resolver) {
	if pm == nil {
		return
	}
	if r == nil {
		return // typed-nil setter rule: no-op, never clears a wired resolver
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	if pm.stickyResolver != nil && pm.stickyResolver != r {
		panic("llm: SetStickyEndpointResolver re-wired to a different resolver")
	}
	pm.stickyResolver = r
}

// reportSessionEndpoint is THE single success-reporting seam for the
// session-endpoint preference map (leaf 04). It is called from BOTH
// non-streaming and streaming success paths (Chat / chatWithAttemptTaggedDeltas)
// — two call sites, ONE seam function, one writer: RememberSessionEndpoint.
// Never add a second reporting path from the client layer (OpenAI /
// Anthropic / Codex clients do NOT report: this manager is the only
// component that sees the provider rotation outcome together with the
// request's WithTaskScope session scope, which is exactly the choke point
// Contract 4 demands).
//
// EndpointKey = host + credential fingerprint — the same identity the
// endpoint-level timeout cooldowns use (Resolver.endpointBlocks), so a
// remembered preference and a cooldown skip refer to the same object.
//
// Debug-level logging only; session IDs and endpoint keys never reach
// Info+ logs (leaf checklist: "No session content logged").
func (pm *ProviderManager) reportSessionEndpoint(entry *ProviderEntry, opts []ChatOption) {
	if entry == nil || entry.Config == nil {
		return
	}
	pm.mu.RLock()
	resolver := pm.stickyResolver
	pm.mu.RUnlock()
	if resolver == nil {
		return
	}
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		probe := &chatOptions{}
		opt(probe)
		if probe.sessionID == "" {
			continue
		}
		key := EndpointKey(entry.Config)
		resolver.RememberSessionEndpoint(probe.sessionID, key)
		resolver.logger.Debug("Session endpoint preference reported",
			"session_id", probe.sessionID,
			"endpoint_key", key,
			"provider", entry.Config.ProviderID,
			"model", entry.Config.ModelID,
		)
		pm.mu.RLock()
		activity := pm.sessionActivity
		pm.mu.RUnlock()
		if activity != nil {
			activity(probe.sessionID, key, entry.Config.ProviderID, entry.Config.ModelID)
		}
		return
	}
}

// SetSessionActivityCallback wires the daemon-side activity feed (leaf 06):
// on every successful scoped LLM call the manager invokes callback with the
// serving endpoint identity so the caller can record session activity (the
// idle reaper's data source). Nil-receiver and nil-callback safe; wiring
// happens once at daemon construction, before any request can succeed.
func (pm *ProviderManager) SetSessionActivityCallback(callback func(sessionID, endpointKey, providerID, modelID string)) {
	if pm == nil || callback == nil {
		return
	}
	pm.mu.Lock()
	pm.sessionActivity = callback
	pm.mu.Unlock()
}

// swapDispatchFeed snapshots the llama-swap dispatch feed callback (the
// RuntimeManager's observeSwapDispatch, wired via SetSwapDispatchFeed).
// Nil when unwired: the rotation loop skips the feed one-liner.
func (pm *ProviderManager) swapDispatchFeed() func(providerID, sessionID, taskID, modelID, baseURL string) {
	if pm == nil {
		return nil
	}
	pm.mu.RLock()
	fn := pm.swapDispatch
	pm.mu.RUnlock()
	return fn
}

// SetSwapDispatchFeed wires the DISPATCH-time llama-swap feed (the twin of
// the success-only SetSessionActivityCallback): the manager invokes
// callback with (providerID, sessionID, resolved modelID) for EVERY
// dispatch attempt, before the wire call. The RuntimeManager consumes it
// for the idle-TTL unload driver and the dispatch-fed teardown registry.
// Nil-receiver and nil-callback safe; unwired = byte-identical rotation.
func (pm *ProviderManager) SetSwapDispatchFeed(callback func(providerID, sessionID, taskID, modelID, baseURL string)) {
	if pm == nil || callback == nil {
		return
	}
	pm.mu.Lock()
	pm.swapDispatch = callback
	pm.mu.Unlock()
	for _, entry := range pm.providers {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetSwapDispatchFeed(callback)
		}
	}
}

// SetSwapCompletionFeed wires the COMPLETION-time llama-swap feed (the
// dispatch feed's twin, same plumbed-to-all-chatters shape): the manager
// fans callback out onto every OpenAI-compatible Client chatter, and
// retains it for rotation-loop completion sites. The callback fires ONCE
// per request when the transport lane is done producing (success OR
// error); the RuntimeManager's idle-TTL driver keys its idle baseline on
// max(dispatch, completion). Nil-receiver and nil-callback safe; unwired =
// byte-identical rotation.
func (pm *ProviderManager) SetSwapCompletionFeed(callback func(providerID, sessionID, taskID, modelID, baseURL string)) {
	if pm == nil || callback == nil {
		return
	}
	// The callback is retained on the PM only so Reload can re-attach it to
	// freshly built chatters; completion fires inside each *Client at its
	// chat entry points (mirrors how the dispatch feed's PM-level snapshot
	// is consumed).
	pm.mu.Lock()
	pm.swapCompletion = callback
	providers := append([]*ProviderEntry(nil), pm.providers...)
	pm.mu.Unlock()
	for _, entry := range providers {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetSwapCompletionFeed(callback)
		}
	}
}

// Reload rebuilds the provider pool from a freshly loaded set of provider
// configs while keeping the ProviderManager object identity stable (issue
// #598 models.json5 hot reload). Every consumer that captured the *PM at
// boot keeps working; chatters are rebuilt with the new model/baseURL/api
// key values and re-attached to the manager's retained settings (failure
// policy, session affinity, AKV, llm-call observer, llama-swap feeds,
// tier policy). Health status is preserved for provider IDs that survive;
// quota blocks are credential-keyed and remain valid. Old chatters are not
// closed here: an in-flight request may still be streaming on one.
//
// Never call while holding pm.mu.
func (pm *ProviderManager) Reload(providerConfigs []*ModelConfig) error {
	if pm == nil {
		return fmt.Errorf("provider manager: reload on nil manager")
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()

	oldHealth := make(map[string]*ProviderHealth, len(pm.providers))
	for _, e := range pm.providers {
		if e != nil && e.Health != nil && e.Config != nil {
			oldHealth[e.Config.ProviderID+"\x00"+e.Config.ModelID] = e.Health
			if _, ok := oldHealth[e.Config.ProviderID]; !ok {
				oldHealth[e.Config.ProviderID] = e.Health
			}
		}
	}

	entries := make([]*ProviderEntry, 0, len(providerConfigs))
	for i, cfg := range providerConfigs {
		if cfg == nil {
			continue
		}
		health := &ProviderHealth{ProviderID: cfg.ProviderID, Status: ProviderStatusHealthy}
		if h, ok := oldHealth[cfg.ProviderID+"\x00"+cfg.ModelID]; ok && h != nil {
			health = h
			health.ProviderID = cfg.ProviderID
		} else if h, ok := oldHealth[cfg.ProviderID]; ok && h != nil {
			health = h
			health.ProviderID = cfg.ProviderID
		}
		entry := &ProviderEntry{
			Config:   cfg,
			Chatter:  createChatterFor(cfg, pm.config.Budget, pm.logger, pm.tokenResolver),
			Priority: i,
			Health:   health,
		}
		pm.attachRetainedSettingsLocked(entry)
		entries = append(entries, entry)
	}
	pm.providers = entries
	pm.config.Providers = providerConfigs
	pm.logger.Info("Provider pool reloaded", "providers", len(entries))
	return nil
}

// attachRetainedSettingsLocked applies the settings the manager retained
// across reloads onto a freshly built chatter. Callers must hold pm.mu.
func (pm *ProviderManager) attachRetainedSettingsLocked(entry *ProviderEntry) {
	if entry == nil {
		return
	}
	if pm.failurePolicy != nil {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetFailurePolicyConfig(pm.failurePolicy)
		}
	}
	if pm.sessionAffinity != nil {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetSessionAffinityConfig(pm.sessionAffinity)
		}
		if c, ok := entry.Chatter.(*AnthropicClient); ok {
			c.SetSessionAffinityConfig(pm.sessionAffinity)
		}
	}
	if pm.akvConfig.Enabled {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetAKVConfig(pm.akvConfig)
		}
	}
	if pm.llmCallObserverFn != nil {
		if s, ok := entry.Chatter.(llmCallObserverSetter); ok {
			s.SetLLMCallObserver(pm.llmCallObserverFn)
		}
	}
	if pm.swapDispatch != nil {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetSwapDispatchFeed(pm.swapDispatch)
		}
	}
	if pm.swapCompletion != nil {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetSwapCompletionFeed(pm.swapCompletion)
		}
	}
	if pm.usageStore != nil {
		AttachUsageStore(entry.Chatter, pm.usageStore)
	}
}

// chatOptionsFrom materializes the request's chat options (session scope,
// model override channels) through the standard option-application path.
// Nil only when opts carries nothing usable; the probe itself is never
// shared.
func chatOptionsFrom(opts []ChatOption) *chatOptions {
	probe := &chatOptions{}
	for _, opt := range opts {
		if opt != nil {
			opt(probe)
		}
	}
	return probe
}

// forgetSessionEndpoint is the failure-side twin of reportSessionEndpoint
// (session-affinity integration fix): when an attempt against a provider
// FAILS, the session's sticky preference must drop — but ONLY when the
// failed entry IS the remembered endpoint. An unconditional forget wiped
// the preference whenever ANY rotated-to provider died, erasing the
// healthy endpoint's stickiness mid-failover. The resolver-side
// compare-and-forget (ForgetSessionEndpointIf) keeps this atomic with the
// map read; the resolver-side gate (quota/timeout/alias blocks) remains
// the second line of defense. Scoped sessions only; best-effort, never
// blocks the failure path.
func (pm *ProviderManager) forgetSessionEndpoint(entry *ProviderEntry, opts []ChatOption) {
	if entry == nil || entry.Config == nil {
		return
	}
	pm.mu.RLock()
	resolver := pm.stickyResolver
	pm.mu.RUnlock()
	if resolver == nil {
		return
	}
	failedKey := EndpointKey(entry.Config)
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		probe := &chatOptions{}
		opt(probe)
		if probe.sessionID == "" {
			continue
		}
		resolver.ForgetSessionEndpointIf(probe.sessionID, failedKey)
		return
	}
}

// SetQuotaMaxWait caps how far into the future a provider credential stays
// quota-blocked after a QuotaResetError (block horizon =
// min(ResetAt, now+d)). Zero or negative restores DefaultQuotaMaxWait.
// No-op on a nil receiver to honor the typed-nil setter rule (AGENTS.md).
func (pm *ProviderManager) SetQuotaMaxWait(d time.Duration) {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.quotaMaxWait = d
}

// SetSwapDispatchFeed wires the client-level llama-swap dispatch feed
// (llama-swap-runtime 03-verification/01): every chat request this client
// builds fires callback with (providerID, sessionID, modelID) BEFORE the
// wire call, success or failure. This is the layer the SINGLE-provider
// daemon wiring dispatches through (no ProviderManager), so it is the only
// choke point that sees every turn in that topology. Nil-safe both sides.
func (c *Client) SetSwapDispatchFeed(callback func(providerID, sessionID, taskID, modelID, baseURL string)) {
	if c == nil || callback == nil {
		return
	}
	c.configMu.Lock()
	c.swapDispatch = callback
	c.configMu.Unlock()
}

// SetFailurePolicyConfig propagates a failure-policy config onto every
// OpenAI-compatible Client chatter this manager owns (existing and future),
// mirroring Client.SetFailurePolicyConfig. Tests inject tiny throttle
// durations so in-loop retry waits are near-zero; production callers leave
// it unset and keep the client-level defaults (30s/1h/24h). Anthropic and
// Codex chatters are unaffected (their own policy seams are untouched).
// Nil-receiver and nil-config safe; a nil cfg restores the default.
func (pm *ProviderManager) SetFailurePolicyConfig(cfg *FailurePolicyConfig) {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.failurePolicy = cfg
	for _, entry := range pm.providers {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetFailurePolicyConfig(cfg)
		}
	}
}

// llmCallObserverSetter is the leaf-01 (llm-hop-tracing) observer seam
// implemented by every client class that records llm.call spans
// (*Client, *AnthropicClient, *CodexClient).
type llmCallObserverSetter interface {
	SetLLMCallObserver(fn func(appmetrics.LLMCallRecord))
}

// SetLLMCallObserver fans the llm-hop-tracing observer out onto every
// chatter this manager owns (existing and future via AddProvider),
// mirroring SetFailurePolicyConfig. Before this seam the daemon attached
// the observer ONLY to the primary OpenAI-compatible c.LLMClient, so
// Anthropic/Codex serving hops never produced llm.call spans even with
// otlp_traces enabled (bughunt 2026-11-06 llm-daemon F-1). A nil fn is
// ignored by the per-client setters (nil-guard contract), so this is an
// attach-only seam. Nil-receiver safe.
func (pm *ProviderManager) SetLLMCallObserver(fn func(appmetrics.LLMCallRecord)) {
	if pm == nil || fn == nil {
		return
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.llmCallObserverFn = fn
	for _, entry := range pm.providers {
		if s, ok := entry.Chatter.(llmCallObserverSetter); ok {
			s.SetLLMCallObserver(fn)
		}
	}
}

// SetSessionAffinityConfig propagates the resolved llm.session_affinity
// config onto every OpenAI-compatible Client chatter this manager owns
// (existing and future), mirroring SetFailurePolicyConfig. Anthropic
// chatters get the same config via the shared AffinityConfig shape (leaf
// 03: the client reads only Enabled+AnthropicHeader); Codex
// (wire-mandated header) chatters are unaffected.
// Nil-receiver and nil-config safe; a nil cfg disables the header.
func (pm *ProviderManager) SetSessionAffinityConfig(cfg *AffinityConfig) {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.sessionAffinity = cfg
	for _, entry := range pm.providers {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetSessionAffinityConfig(cfg)
		}
		if c, ok := entry.Chatter.(*AnthropicClient); ok {
			c.SetSessionAffinityConfig(cfg)
		}
	}
}

// SetAKVConfig propagates the resolved [llm.akv] config onto every
// OpenAI-compatible Client chatter this manager owns (existing and future),
// mirroring SetSessionAffinityConfig. Nil-receiver safe; zero value =
// disabled (fields never constructed).
func (pm *ProviderManager) SetAKVConfig(cfg AKVConfig) {
	if pm == nil {
		return
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.akvConfig = cfg
	for _, entry := range pm.providers {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetAKVConfig(cfg)
		}
	}
}

// effectiveQuotaMaxWait returns the configured block-horizon cap, falling
// back to DefaultQuotaMaxWait. Callers must hold at least pm.mu.RLock.
func (pm *ProviderManager) effectiveQuotaMaxWait() time.Duration {
	if pm.quotaMaxWait > 0 {
		return pm.quotaMaxWait
	}
	return DefaultQuotaMaxWait
}

// blockQuotaCredential persists a quota block for the credential serving
// entry until min(ResetAt, now+maxWait). A zero ResetAt blocks for maxWait.
// Callers must hold pm.mu (write lock).
func (pm *ProviderManager) blockQuotaCredential(entry *ProviderEntry, resetAt time.Time) {
	if pm.quotaBlocks == nil {
		pm.quotaBlocks = make(map[string]time.Time)
	}
	key := QuotaCredentialKey(entry.Config.ProviderID, entry.Config)
	maxWait := pm.effectiveQuotaMaxWait()
	until := time.Now().Add(maxWait)
	if !resetAt.IsZero() && resetAt.Before(until) {
		until = resetAt
	}
	pm.quotaBlocks[key] = until
}

// clearQuotaCredential drops the quota block for the credential serving
// entry, if any. Callers must hold pm.mu (write lock).
func (pm *ProviderManager) clearQuotaCredential(entry *ProviderEntry) {
	if pm.quotaBlocks == nil {
		return
	}
	delete(pm.quotaBlocks, QuotaCredentialKey(entry.Config.ProviderID, entry.Config))
}

// isAnthropic checks whether the given ModelConfig points to an Anthropic
// endpoint: provider id "anthropic", a models.json5 provider api of
// "anthropic_messages"/"anthropic" (ProviderAPI), or the legacy baseURL
// heuristic (kept for configs that predate the provider api field).
func isAnthropic(cfg *ModelConfig) bool {
	if cfg == nil {
		return false
	}
	if cfg.ProviderID == ProviderIDAnthropic {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(cfg.ProviderAPI)) {
	case "anthropic_messages", "anthropic":
		return true
	}
	return strings.Contains(strings.ToLower(cfg.BaseURL), ProviderIDAnthropic)
}

// ChatTransportFor reports the chat transport selected for cfg: "anthropic"
// when the Anthropic Messages client is used, else "openai". It is the
// exported seam for the models.json5 provider api -> client selection contract
// (setup diagnostics and e2e pins).
func ChatTransportFor(cfg *ModelConfig) string {
	if isAnthropic(cfg) {
		return "anthropic"
	}
	return "openai"
}

// createChatterFor creates a Chatter for a ModelConfig, selecting the right
// client implementation (Anthropic vs OpenAI-compatible) based on provider ID
// and base URL.
func createChatterFor(cfg *ModelConfig, budget *Budget, logger *slog.Logger, tr TokenResolver) Chatter {
	if cfg.ProviderID == "openai-codex" {
		opts := []CodexClientOption{WithCodexLogger(logger)}
		if budget != nil {
			opts = append(opts, WithCodexBudget(budget))
		}
		if cfg.Timeout > 0 {
			opts = append(opts, WithCodexTimeout(cfg.Timeout))
		}
		if tr != nil && cfg.OAuthProvider != "" {
			opts = append(opts, WithCodexTokenResolver(tr, cfg.OAuthProvider))
		}
		return NewCodexClient(cfg, opts...)
	}
	if isAnthropic(cfg) {
		opts := []AnthropicClientOption{
			WithAnthropicLogger(logger),
		}
		if budget != nil {
			opts = append(opts, WithAnthropicBudget(budget))
		}
		if tr != nil && cfg.OAuthProvider != "" {
			opts = append(opts, WithAnthropicTokenResolver(tr, cfg.OAuthProvider))
		}
		if cfg.Timeout > 0 {
			opts = append(opts, WithAnthropicTimeout(cfg.Timeout))
		}
		return NewAnthropicClient(cfg, opts...)
	}

	opts := []ClientOption{
		WithLogger(logger),
	}
	if budget != nil {
		opts = append(opts, WithBudget(budget))
	}
	if tr != nil && cfg.OAuthProvider != "" {
		opts = append(opts, WithTokenResolver(tr, cfg.OAuthProvider))
	}
	if len(cfg.ExtraHeaders) > 0 {
		opts = append(opts, WithExtraHeaders(cfg.ExtraHeaders))
	}
	if cfg.Timeout > 0 {
		opts = append(opts, WithTimeout(cfg.Timeout))
	}
	return NewClient(cfg, opts...)
}

// NewProviderManager creates a new provider manager.
func NewProviderManager(cfg ProviderManagerConfig) *ProviderManager {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.HealthCheckInterval == 0 {
		cfg.HealthCheckInterval = 5 * time.Minute
	}
	if cfg.FailureThreshold == 0 {
		cfg.FailureThreshold = 3
	}
	if cfg.RecoveryThreshold == 0 {
		cfg.RecoveryThreshold = 2
	}
	// FailoverTimeout of 0 means no timeout (use provider's HTTP client timeout only)

	pm := &ProviderManager{
		config:        cfg,
		logger:        cfg.Logger,
		stopChan:      make(chan struct{}),
		tokenResolver: cfg.TokenResolver,
	}

	// Initialize providers
	for i, providerCfg := range cfg.Providers {
		entry := &ProviderEntry{
			Config:   providerCfg,
			Chatter:  createChatterFor(providerCfg, cfg.Budget, cfg.Logger, cfg.TokenResolver),
			Priority: i,
			Health: &ProviderHealth{
				ProviderID: providerCfg.ProviderID,
				Status:     ProviderStatusHealthy,
			},
		}
		if cfg.failurePolicy != nil {
			if c, ok := entry.Chatter.(*Client); ok {
				c.SetFailurePolicyConfig(cfg.failurePolicy)
			}
		}
		pm.providers = append(pm.providers, entry)
	}

	pm.initialized = true
	return pm
}

// withAKVCallConfig prepends the per-call AKV config option (WithAKV)
// carrying the manager-resolved [llm.akv] config, so every request travels
// with its AKV payload config explicitly (contract C10's per-call surface).
// A caller's own WithAKV stamp, applied later in the option order, still
// wins over this default (mirrors request-scoped selection precedence).
// Disabled config = the option is not constructed (flag-off inert).
func (pm *ProviderManager) withAKVCallConfig(opts []ChatOption) []ChatOption {
	pm.mu.RLock()
	cfg := pm.akvConfig
	pm.mu.RUnlock()
	if !cfg.Enabled {
		return opts
	}
	return append([]ChatOption{WithAKV(cfg)}, opts...)
}

// Chat sends a chat completion request with automatic failover.
func (pm *ProviderManager) Chat(ctx context.Context, messages []ChatMessage, opts ...ChatOption) (*Response, error) {
	opts = pm.withAKVCallConfig(opts)
	pm.mu.RLock()
	if !pm.initialized || len(pm.providers) == 0 {
		pm.mu.RUnlock()
		return nil, errors.New("provider manager not initialized or no providers configured")
	}

	// Get providers in order of preference and snapshot health status while locked
	// Advisory-budget cheaper-alias steer (Contract C7, leaf 08): in steer
	// mode with a live breach the failover tail is reordered by ascending
	// cost so the cheaper candidate dispatches next. Enforce (the default)
	// returns the slice unchanged — byte-identical rotation.
	orderedProviders := pm.steerReorderedTail(pm.orderedProvidersForRequest(opts))
	healthSnapshot := make([]ProviderStatus, len(orderedProviders))
	for i, e := range orderedProviders {
		healthSnapshot[i] = e.Health.Status
	}
	pm.mu.RUnlock()

	// Tier gate (llm-serving-tiers leaf 01, T2): the per-call degradation
	// bound. Built from the PRIMARY candidate's capabilities (index 0 of
	// the ordered list is the member that would serve at depth 0). nil =
	// disabled: every gate call below is skipped and the loop runs
	// byte-identically to pre-leaf behavior. The gate lives on this
	// call's stack - per-turn counters are never shared across turns.
	var tier *tierGate
	if len(orderedProviders) > 0 {
		tier = pm.newTierGate(orderedProviders[0].Config.Capabilities)
	}

	// R2 admission estimate (Contract C3, sovereign-router-parity leaf
	// 02): computed ONCE per call over the request's messages + tools.
	// Zero when nothing is estimable — the gate allows (never guesses).
	admissionEst := admissionEstimateFor(messages, opts)
	// admissionVerdict holds the typed verdict from the FIRST candidate
	// the gate refused; if every candidate is refused the loop ends with
	// it (never a pool-exhaustion error shape — the caller must see the
	// binding limit, and NonRetryable bars retry/park).
	var admissionVerdict *ContextTooSmallError

	var lastErr error
	var attempts int

	for i, entry := range orderedProviders {
		if healthSnapshot[i] == ProviderStatusDisabled {
			continue
		}

		// Skip unhealthy providers unless it's the only option
		if healthSnapshot[i] == ProviderStatusUnhealthy && len(orderedProviders) > 1 {
			if attempts == 0 {
				// Only skip if we haven't tried anything yet
				pm.logger.Debug("Skipping unhealthy provider",
					"provider", entry.Config.ProviderID,
				)
				continue
			}
		}

		// Tier floor check BEFORE dispatch (T2/T4). attempts counts the
		// members already dispatched; the floor fires only on a hop that
		// would DISPATCH - skipped candidates (disabled, unhealthy at
		// start, quota-blocked via getOrderedProviders) consume no depth
		// because this line is never reached for them. The first hop
		// (attempts == 0) can never trip the floor (0 <= any limit).
		if floorErr := tier.nextHopBlocked(entry.Config.ProviderID, entry.Config.ModelID, attempts, lastErr); floorErr != nil {
			return nil, floorErr
		}

		// R2 admission gate (Contract C3, sovereign-router-parity leaf
		// 02): the request cannot fit this candidate's DECLARED context.
		// SKIP — never dispatch, never recordFailure (a size verdict is
		// not provider ill-health; the same body would overflow any
		// smaller-context candidate exactly as F-A1 argues for the
		// post-hoc classifier), never retried, never parked
		// (ContextTooSmallError.NonRetryable). The estimate is computed
		// once per call (admissionEst); skipped candidates cost one
		// integer compare. When the gate rejects EVERY candidate the
		// loop exits with the typed verdict from the PRIMARY (index 0 —
		// the member that would have served), not a pool-exhaustion
		// shape: the caller sees which limit was the binding one.
		if blocked, reserve, limit := admissionGateBlocked(entry.Config, admissionEst); blocked {
			pm.logger.Info("Context too small: skipping candidate pre-dispatch",
				"provider", entry.Config.ProviderID,
				"model", entry.Config.ModelID,
				"est_input", admissionEst,
				"reserve", reserve,
				"context_limit", limit,
			)
			if admissionVerdict == nil {
				admissionVerdict = &ContextTooSmallError{
					ProviderID:   entry.Config.ProviderID,
					ModelID:      entry.Config.ModelID,
					EstInput:     admissionEst,
					Reserve:      reserve,
					ContextLimit: limit,
				}
			}
			continue
		}

		attempts++
		start := time.Now()

		// Dispatch-time swap feed (llama-swap-runtime 03-verification/01):
		// the idle-TTL driver and the dispatch-fed teardown registry are
		// both keyed on DISPATCH (not success) so a failing proxy still
		// unloads on idle and still erases on archive. Callback nil = the
		// daemon never wired the feed: this is a no-op one-liner, the
		// byte-identical pre-wiring path. The resolved model id rides the
		// chatOptions override channels (user directive > alias), the same
		// precedence requestModelOverride applies on the wire.
		if fn := pm.swapDispatchFeed(); fn != nil {
			if probe := chatOptionsFrom(opts); probe != nil {
				modelID := ""
				if _, mid, _, ok := probe.requestModelOverride(entry.Config); ok {
					modelID = mid
				}
				fn(entry.Config.ProviderID, probe.sessionID, probe.taskID, modelID, entry.Config.BaseURL)
			}
		}

		// Create timeout context for this attempt (if FailoverTimeout is set)
		var attemptCtx context.Context
		var cancel context.CancelFunc
		if pm.config.FailoverTimeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, pm.config.FailoverTimeout)
		} else {
			attemptCtx, cancel = context.WithCancel(ctx)
		}
		resp, err := entry.Chatter.Chat(attemptCtx, messages, opts...)
		cancel()

		latency := time.Since(start)

		if err != nil {
			lastErr = err

			// Check if context was cancelled (user cancelled, not timeout)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}

			// Error-type-aware failover: differentiate error types for
			// smarter routing decisions. Quota is checked BEFORE rate
			// limit: QuotaResetError may wrap a 429 APIError, and
			// IsRateLimitError matches any 429 APIError, so the quota
			// (more specific, per-credential) classification must win.
			switch {
			case IsQuotaResetError(err):
				// Quota errors are per-credential; do NOT call recordFailure
				// (the alias health stays Healthy — quota is orthogonal).
				// Persist the block so subsequent Chat calls skip this
				// credential until min(ResetAt, now+quotaMaxWait).
				resetAt := time.Time{}
				if qe, ok := AsQuotaResetError(err); ok {
					resetAt = qe.ResetAt
				}
				pm.mu.Lock()
				pm.blockQuotaCredential(entry, resetAt)
				pm.mu.Unlock()
				pm.logger.Warn("Quota limit hit, blocking credential and rotating to next provider",
					"provider", entry.Config.ProviderID,
					"error", err,
					"latency", latency,
				)
				continue

			case isRefusalError(err):
				// Bughunt F13 (AGENTS.md invariant "refusal is not a
				// failure"): a *RefusalError is the provider's SAFETY layer
				// declining — the provider is HEALTHY. Do NOT recordFailure,
				// do NOT rotate to another provider (one hop only, owned by
				// the agent loop's refusal-fallback policy); return the
				// refusal so the loop can re-dispatch to its configured
				// refusal model.
				pm.logger.Info("Model refusal: returning to caller without health impact (no rotation)",
					"provider", entry.Config.ProviderID,
					"error", err,
					"latency", latency,
				)
				return nil, err

			case isContextOverflowError(err):
				// F-A1: a context overflow is a REQUEST-size verdict, not a
				// provider health problem — the same body would overflow any
				// candidate. No recordFailure, NO rotation: the agent loop
				// compacts context and retries ONCE. Placement before the
				// 5xx lanes keeps the llama.cpp HTTP-500 shape out of the
				// rotate-on-server-error path (2026-09-18 e2e: 10 hopeless
				// rotations per turn).
				pm.logger.Info("Context overflow: returning to caller without health impact (no rotation)",
					"provider", entry.Config.ProviderID,
					"error", err,
					"latency", latency,
				)
				return nil, err

			case IsRateLimitError(err):
				// Rate limit is provider-specific — rotate immediately.
				// Don't record as a health failure since rate limits are transient.
				pm.logger.Warn("Rate limit hit, rotating to next provider",
					"provider", entry.Config.ProviderID,
					"error", err,
					"latency", latency,
				)
				continue

			case isAuthError(err):
				// Auth errors mean the provider is misconfigured or the key is
				// bad — mark unhealthy so we skip it on future attempts.
				pm.recordFailure(entry, err, latency)
				pm.forgetSessionEndpoint(entry, opts)
				pm.logger.Warn("Auth error, marking provider unhealthy and rotating",
					"provider", entry.Config.ProviderID,
					"error", err,
					"latency", latency,
				)
				pm.mu.Lock()
				entry.Health.Status = ProviderStatusUnhealthy
				entry.Health.LastError = err.Error()
				pm.mu.Unlock()
				continue

			case isClientError(err):
				// Client errors (400) are request-level, not provider-specific.
				// Don't rotate — the same error will happen on any provider.
				pm.logger.Warn("Client error, not rotating (request-level issue)",
					"provider", entry.Config.ProviderID,
					"error", err,
					"latency", latency,
				)
				return nil, err

			default:
				pm.recordFailure(entry, err, latency)
				pm.forgetSessionEndpoint(entry, opts)
				pm.logger.Warn("Provider call failed, trying next",
					"provider", entry.Config.ProviderID,
					"error", err,
					"latency", latency,
				)
				continue
			}
		}

		// Success
		pm.recordSuccess(entry, resp, latency)

		// Tier signaling (llm-serving-tiers leaf 01, T3 / Contract C3):
		// stamp llm_tier / llm_tier_degraded / llm_tier_depth onto the
		// completed response when enabled. depth = attempts-1 (zero-based
		// degradations from the primary). No-op when the gate is nil
		// (disabled) or signal_degraded is off.
		tier.stampMetadata(resp, entry.Config.ProviderID, entry.Config.ModelID, attempts-1)

		// Session-endpoint preference reporting (leaf 04 reporting seam,
		// master Contract 4): a success that carries a session scope
		// (WithTaskScope) records the serving EndpointKey as that
		// session's preferred endpoint on the resolver — the resolve-time
		// hook then serves the session from the same endpoint while it
		// stays healthy. No-op unless SetStickyEndpointResolver wired.
		pm.reportSessionEndpoint(entry, opts)

		// A served request proves the credential's quota window has lifted:
		// clear any persisted quota block for it.
		pm.mu.Lock()
		pm.clearQuotaCredential(entry)
		pm.mu.Unlock()

		// S3-8 FIX: guard resp dereference in debug log.
		if resp != nil {
			pm.logger.Debug("Provider call succeeded",
				"provider", entry.Config.ProviderID,
				"latency", latency,
				"tokens", resp.Usage.TotalTokens,
			)
		} else {
			pm.logger.Debug("Provider call succeeded",
				"provider", entry.Config.ProviderID,
				"latency", latency,
			)
		}

		return resp, nil
	}

	if admissionVerdict != nil {
		// Every candidate the gate evaluated was refused pre-dispatch:
		// surface the typed verdict (NonRetryable — never retried, never
		// parked) instead of the pool-exhaustion shape. Zero upstream
		// requests were made for this call.
		return nil, admissionVerdict
	}
	if lastErr != nil {
		return nil, fmt.Errorf("all providers failed: %w", lastErr)
	}

	return nil, errors.New("no available providers")
}

// ChatWithProgress sends a chat completion request with progress reporting.
// Attempts each provider in order, calling progress callback on attempt starts and failures.
func (pm *ProviderManager) ChatWithProgress(ctx context.Context, messages []ChatMessage, progress ProgressCallback, opts ...ChatOption) (*Response, error) {
	opts = pm.withAKVCallConfig(opts)
	pm.mu.RLock()
	if !pm.initialized || len(pm.providers) == 0 {
		pm.mu.RUnlock()
		return nil, errors.New("provider manager not initialized or no providers configured")
	}

	orderedProviders := pm.steerReorderedTail(pm.orderedProvidersForRequest(opts))
	healthSnapshot := make([]ProviderStatus, len(orderedProviders))
	for i, e := range orderedProviders {
		healthSnapshot[i] = e.Health.Status
	}
	pm.mu.RUnlock()

	// Tier gate (llm-serving-tiers leaf 01, T2): per-call degradation
	// bound + signaling, identical to the Chat() twin. nil = disabled.
	var tier *tierGate
	if len(orderedProviders) > 0 {
		tier = pm.newTierGate(orderedProviders[0].Config.Capabilities)
	}

	// R2 admission estimate + verdict (Contract C3, leaf 02) — see the
	// Chat() twin for the full contract.
	admissionEst := admissionEstimateFor(messages, opts)
	var admissionVerdict *ContextTooSmallError

	var lastErr error
	var attempts int

	for i, entry := range orderedProviders {
		if healthSnapshot[i] == ProviderStatusDisabled {
			continue
		}
		if healthSnapshot[i] == ProviderStatusUnhealthy && len(orderedProviders) > 1 {
			if attempts == 0 {
				if progress != nil {
					progress(ProgressStageThinking, fmt.Sprintf("Skipping unhealthy provider %s", entry.Config.ProviderID))
				}
				continue
			}
		}

		// Tier floor check BEFORE dispatch (T2/T4) - see the Chat() twin.
		if floorErr := tier.nextHopBlocked(entry.Config.ProviderID, entry.Config.ModelID, attempts, lastErr); floorErr != nil {
			return nil, floorErr
		}

		// R2 admission gate (Contract C3, leaf 02) - see the Chat()
		// twin: skip pre-dispatch, no recordFailure, no depth consumed.
		if blocked, reserve, limit := admissionGateBlocked(entry.Config, admissionEst); blocked {
			pm.logger.Info("Context too small: skipping candidate pre-dispatch",
				"provider", entry.Config.ProviderID,
				"model", entry.Config.ModelID,
				"est_input", admissionEst,
				"reserve", reserve,
				"context_limit", limit,
			)
			if admissionVerdict == nil {
				admissionVerdict = &ContextTooSmallError{
					ProviderID:   entry.Config.ProviderID,
					ModelID:      entry.Config.ModelID,
					EstInput:     admissionEst,
					Reserve:      reserve,
					ContextLimit: limit,
				}
			}
			continue
		}

		attempts++
		if progress != nil {
			progress(ProgressStageStarting, fmt.Sprintf("Attempting provider %s (attempt %d)", entry.Config.ProviderID, attempts))
		}

		start := time.Now()

		// Create timeout context for this attempt, mirroring Chat() so a
		// stalled primary yields to failover under progress-based calls too.
		// Without this, a hung provider blocks all progress-based callers
		// indefinitely.
		var attemptCtx context.Context
		var cancel context.CancelFunc
		if pm.config.FailoverTimeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, pm.config.FailoverTimeout)
		} else {
			attemptCtx, cancel = context.WithCancel(ctx)
		}
		// B-04 FIX: Call ChatWithProgress so progress-capable providers
		// stream stage updates to the caller. Without this, the failover
		// path silently drops all progress reporting.
		resp, err := entry.Chatter.ChatWithProgress(attemptCtx, messages, func(stage ProgressStage, detail string) {
			if progress != nil {
				progress(stage, detail)
			}
		}, opts...)
		cancel()

		latency := time.Since(start)

		if err != nil {
			lastErr = err

			if ctx.Err() != nil {
				return nil, ctx.Err()
			}

			// Quota is checked BEFORE rate limit: QuotaResetError may wrap
			// a 429 APIError which IsRateLimitError also matches; the more
			// specific per-credential classification must win.
			switch {
			case IsQuotaResetError(err):
				// Quota errors are per-credential; do NOT call recordFailure.
				// Persist the block so subsequent calls skip this credential
				// until min(ResetAt, now+quotaMaxWait).
				resetAt := time.Time{}
				if qe, ok := AsQuotaResetError(err); ok {
					resetAt = qe.ResetAt
				}
				pm.mu.Lock()
				pm.blockQuotaCredential(entry, resetAt)
				pm.mu.Unlock()
				pm.logger.Warn("Quota limit hit on provider, blocking credential and trying next",
					"provider", entry.Config.ProviderID,
					"error", err,
				)
				if progress != nil {
					progress(ProgressStageDone, fmt.Sprintf("Provider %s quota limited, trying next", entry.Config.ProviderID))
				}
				continue

			case isRefusalError(err):
				// Bughunt F13 (AGENTS.md invariant): refusal is NOT a health
				// failure — no recordFailure, no rotation. Return so the
				// agent loop's one-hop fallback policy owns it.
				pm.logger.Info("Model refusal: returning to caller without health impact (no rotation)",
					"provider", entry.Config.ProviderID,
					"error", err,
				)
				if progress != nil {
					progress(ProgressStageDone, fmt.Sprintf("Provider %s refused by safety layer", entry.Config.ProviderID))
				}
				return nil, err

			case isContextOverflowError(err):
				// F-A1: request-size verdict, not provider health — no
				// recordFailure, NO rotation. The agent loop compacts and
				// retries once.
				pm.logger.Info("Context overflow: returning to caller without health impact (no rotation)",
					"provider", entry.Config.ProviderID,
					"error", err,
				)
				if progress != nil {
					progress(ProgressStageDone, fmt.Sprintf("Provider %s reported context overflow", entry.Config.ProviderID))
				}
				return nil, err

			case IsRateLimitError(err):
				if progress != nil {
					progress(ProgressStageDone, fmt.Sprintf("Provider %s rate limited, rotating (%s)", entry.Config.ProviderID, latency.Round(time.Millisecond)))
				}
				continue

			case isClientError(err):
				if progress != nil {
					progress(ProgressStageDone, fmt.Sprintf("Provider %s client error, not rotating (%s)", entry.Config.ProviderID, latency.Round(time.Millisecond)))
				}
				return nil, err

			default:
				pm.recordFailure(entry, err, latency)
				pm.forgetSessionEndpoint(entry, opts)
				if progress != nil {
					progress(ProgressStageDone, fmt.Sprintf("Provider %s failed: %v (%s)", entry.Config.ProviderID, err, latency.Round(time.Millisecond)))
				}
				continue
			}
		}

		if progress != nil {
			progress(ProgressStageStreaming, fmt.Sprintf("Provider %s responded (%s)", entry.Config.ProviderID, latency.Round(time.Millisecond)))
		}
		pm.recordSuccess(entry, resp, latency)

		// Tier signaling (llm-serving-tiers leaf 01, T3) - see Chat().
		tier.stampMetadata(resp, entry.Config.ProviderID, entry.Config.ModelID, attempts-1)

		// Session-endpoint preference reporting (leaf 04 reporting seam):
		// the progress path's own success site — Chat, ChatWithProgress,
		// and chatWithAttemptTaggedDeltas each report through this ONE
		// seam function (one writer: RememberSessionEndpoint).
		pm.reportSessionEndpoint(entry, opts)

		// A served request proves the credential's quota window has lifted:
		// clear any persisted quota block for it.
		pm.mu.Lock()
		pm.clearQuotaCredential(entry)
		pm.mu.Unlock()

		return resp, nil
	}

	// Contract C3 (leaf 02), same as the Chat() twin: every candidate
	// refused pre-dispatch surfaces the typed verdict, never the
	// pool-exhaustion shape (zero upstream requests were made).
	if admissionVerdict != nil {
		return nil, admissionVerdict
	}
	if lastErr != nil {
		return nil, fmt.Errorf("all %d provider(s) failed (last: %w)", len(orderedProviders), lastErr)
	}
	return nil, pm.poolExhaustedError()
}

// DeltaCallbackWithAttempt is the attempt-aware delta callback used by
// ProviderManager rotation (streaming failover, attempt-tagged deltas).
// attempt is a zero-based index of the provider attempt: 0 = the primary's
// first try, 1+ = each rotation to the next provider. When attempt increments,
// the deltas that follow belong to a FRESH stream from a different provider —
// consumers that accumulate text must RESET (replace, not append) their buffer
// at that point or the final text duplicates the abandoned attempt's partial
// content (option B "accumulate with attempt tagging" — task 01 leaf 01).
// deltaType identifies the chunk channel ("text" for output text; the plain
// DeltaCallback path only carries text today, but reasoning channels may
// piggyback here later without another signature break).
// Returning a non-nil error aborts the stream, mirroring DeltaCallback.
type DeltaCallbackWithAttempt func(delta string, deltaType string, attempt int) error

// deltaTypeText is the delta channel label for plain output-text chunks —
// the only channel the DeltaCallback path carries (see DeltaCallbackWithAttempt).
const deltaTypeText = "text"

// ChatWithDeltaCallback implements StreamingChatter for the manager: the
// same ordered-provider rotation as Chat, but each provider attempt goes
// through its Chatter's streaming path when supported (falling back to
// plain Chat for providers that are not StreamingChatters). Without this
// method the agent loop's AsStreamingChatter(pm) check fails and every
// streaming request bypasses rotation entirely — a failing primary then
// fails the turn even when healthy fallbacks are configured (observed:
// agnes 5xx rate-limit-check on the streaming path with the local 8B idle).
//
// Attempt-tagged deltas (option B "accumulate with attempt tagging"): each
// rotation gets a zero-based attempt index and the consumer's callback fires
// through onDeltaWithAttempt with that index, so consumers can RESET their
// accumulated text when the attempt increments — re-invoking a plain onDelta
// per attempt made attempt-1 partial text precede attempt-2 full text
// (duplicated content). Behavior without rotation is unchanged: attempt 0's
// deltas flow exactly as before.
//
// Plain-callback contract under rotation: onDelta receives attempt-0 deltas
// ONLY. The plain signature has no way to signal a reset, so forwarding the
// next attempt's deltas would re-introduce the duplication this seam fixes;
// callers streaming through a rotating manager should use
// ChatWithDeltaCallbackWithAttempt to receive every attempt's stream tagged.
func (pm *ProviderManager) ChatWithDeltaCallback(ctx context.Context, messages []ChatMessage, onDelta DeltaCallback, opts ...ChatOption) (*Response, error) {
	if onDelta == nil {
		return pm.Chat(ctx, messages, opts...)
	}
	// Adapt the plain callback to the attempt-aware one at attempt 0, so
	// existing single-provider (no-rotation) consumers keep byte-identical
	// behavior through the same delivery path. Rotated attempts (index > 0)
	// are suppressed: see the plain-callback contract above.
	onDeltaWithAttempt := DeltaCallbackWithAttempt(func(delta string, deltaType string, attempt int) error {
		if attempt != 0 {
			return nil
		}
		return onDelta(delta)
	})
	return pm.chatWithAttemptTaggedDeltas(ctx, messages, onDeltaWithAttempt, opts...)
}

// ChatWithDeltaCallbackWithAttempt is the rotation-aware streaming entry
// point: identical provider rotation to ChatWithDeltaCallback, but deltas
// arrive tagged with the zero-based provider-attempt index so the consumer
// can reset accumulation on rotation. onDeltaWithAttempt must be non-nil.
func (pm *ProviderManager) ChatWithDeltaCallbackWithAttempt(ctx context.Context, messages []ChatMessage, onDeltaWithAttempt DeltaCallbackWithAttempt, opts ...ChatOption) (*Response, error) {
	if onDeltaWithAttempt == nil {
		return pm.Chat(ctx, messages, opts...)
	}
	return pm.chatWithAttemptTaggedDeltas(ctx, messages, onDeltaWithAttempt, opts...)
}

// chatWithAttemptTaggedDeltas drives the ordered-provider rotation and
// delivers deltas through onDeltaWithAttempt tagged with the per-attempt
// index. The per-attempt adapter wraps the consumer callback so each
// underlying chatter keeps seeing a plain DeltaCallback whose invocations
// are stamped with the CURRENT attempt index at delivery time.
func (pm *ProviderManager) chatWithAttemptTaggedDeltas(ctx context.Context, messages []ChatMessage, onDeltaWithAttempt DeltaCallbackWithAttempt, opts ...ChatOption) (*Response, error) {
	opts = pm.withAKVCallConfig(opts)
	pm.mu.RLock()
	if !pm.initialized || len(pm.providers) == 0 {
		pm.mu.RUnlock()
		return nil, errors.New("provider manager not initialized or no providers configured")
	}
	orderedProviders := pm.steerReorderedTail(pm.orderedProvidersForRequest(opts))
	healthSnapshot := make([]ProviderStatus, len(orderedProviders))
	for i, e := range orderedProviders {
		healthSnapshot[i] = e.Health.Status
	}
	pm.mu.RUnlock()

	// Tier gate (llm-serving-tiers leaf 01, T2): per-call degradation
	// bound + signaling, identical to the Chat() twin. nil = disabled.
	var tier *tierGate
	if len(orderedProviders) > 0 {
		tier = pm.newTierGate(orderedProviders[0].Config.Capabilities)
	}

	// R2 admission estimate + verdict (Contract C3, leaf 02) — see the
	// Chat() twin for the full contract.
	admissionEst := admissionEstimateFor(messages, opts)
	var admissionVerdict *ContextTooSmallError

	var lastErr error
	var attempts int
	// attempt is the zero-based index of the provider attempt currently
	// being streamed. attemptAdapter closes over it, so every delta the
	// underlying chatter delivers is stamped with the right index without
	// the chatter knowing about rotation.
	attempt := 0
	attemptAdapter := func(delta string) error {
		return onDeltaWithAttempt(delta, deltaTypeText, attempt)
	}

	for i, entry := range orderedProviders {
		if healthSnapshot[i] == ProviderStatusDisabled {
			continue
		}
		if healthSnapshot[i] == ProviderStatusUnhealthy && len(orderedProviders) > 1 && attempts == 0 {
			pm.logger.Debug("Skipping unhealthy provider", "provider", entry.Config.ProviderID)
			continue
		}

		// Tier floor check BEFORE dispatch (T2/T4) - see the Chat() twin.
		if floorErr := tier.nextHopBlocked(entry.Config.ProviderID, entry.Config.ModelID, attempts, lastErr); floorErr != nil {
			return nil, floorErr
		}

		// R2 admission gate (Contract C3, leaf 02) - see the Chat()
		// twin: skip pre-dispatch, no recordFailure, no attempt index
		// consumed (consumers only reset on deltas they received).
		if blocked, reserve, limit := admissionGateBlocked(entry.Config, admissionEst); blocked {
			pm.logger.Info("Context too small: skipping candidate pre-dispatch",
				"provider", entry.Config.ProviderID,
				"model", entry.Config.ModelID,
				"est_input", admissionEst,
				"reserve", reserve,
				"context_limit", limit,
			)
			if admissionVerdict == nil {
				admissionVerdict = &ContextTooSmallError{
					ProviderID:   entry.Config.ProviderID,
					ModelID:      entry.Config.ModelID,
					EstInput:     admissionEst,
					Reserve:      reserve,
					ContextLimit: limit,
				}
			}
			continue
		}

		attempts++
		// attempt is the index of the provider ATTEMPT about to stream
		// (0 = primary's first try, 1+ = each rotation). Skipped candidates
		// do not consume an attempt index: consumers only reset on deltas
		// they actually received a stream for.
		attempt = attempts - 1
		start := time.Now()

		// Dispatch-time swap feed (llama-swap-runtime 03-verification/01):
		// the streaming rotation twin of the Chat() hook below.
		if fn := pm.swapDispatchFeed(); fn != nil {
			if probe := chatOptionsFrom(opts); probe != nil {
				modelID := ""
				if _, mid, _, ok := probe.requestModelOverride(entry.Config); ok {
					modelID = mid
				}
				fn(entry.Config.ProviderID, probe.sessionID, probe.taskID, modelID, entry.Config.BaseURL)
			}
		}

		var attemptCtx context.Context
		var cancel context.CancelFunc
		if pm.config.FailoverTimeout > 0 {
			attemptCtx, cancel = context.WithTimeout(ctx, pm.config.FailoverTimeout)
		} else {
			attemptCtx, cancel = context.WithCancel(ctx)
		}
		var resp *Response
		var err error
		if sc, ok := AsStreamingChatter(entry.Chatter); ok {
			resp, err = sc.ChatWithDeltaCallback(attemptCtx, messages, attemptAdapter, opts...)
		} else {
			resp, err = entry.Chatter.Chat(attemptCtx, messages, opts...)
		}
		cancel()

		latency := time.Since(start)

		if err != nil {
			lastErr = err

			if ctx.Err() != nil {
				return nil, ctx.Err()
			}

			// Quota checked BEFORE rate limit (per-credential beats
			// per-provider specificity) — mirrors Chat().
			switch {
			case IsQuotaResetError(err):
				resetAt := time.Time{}
				if qe, ok := AsQuotaResetError(err); ok {
					resetAt = qe.ResetAt
				}
				pm.mu.Lock()
				pm.blockQuotaCredential(entry, resetAt)
				pm.mu.Unlock()
				pm.logger.Warn("Quota limit hit on streaming call, blocking credential and trying next",
					"provider", entry.Config.ProviderID,
					"error", err,
				)
				continue

			case IsRateLimitError(err):
				pm.logger.Warn("Rate limit hit on streaming call, rotating to next provider",
					"provider", entry.Config.ProviderID,
					"error", err,
				)
				continue

			case isRefusalError(err):
				// Bughunt F13 (AGENTS.md invariant): refusal is NOT a health
				// failure — no recordFailure, no rotation. Return so the
				// agent loop's one-hop fallback policy owns it.
				pm.logger.Info("Model refusal on streaming call: returning to caller without health impact (no rotation)",
					"provider", entry.Config.ProviderID,
					"error", err,
				)
				return nil, err

			case isContextOverflowError(err):
				// F-A1: request-size verdict, not provider health — no
				// recordFailure, NO rotation. The agent loop compacts and
				// retries once.
				pm.logger.Info("Context overflow on streaming call: returning to caller without health impact (no rotation)",
					"provider", entry.Config.ProviderID,
					"error", err,
				)
				return nil, err

			case isClientError(err):
				pm.logger.Warn("Client error on streaming call, not rotating (request-level issue)",
					"provider", entry.Config.ProviderID,
					"error", err,
				)
				return nil, err

			default:
				pm.recordFailure(entry, err, latency)
				pm.forgetSessionEndpoint(entry, opts)
				pm.logger.Warn("Provider streaming call failed, trying next",
					"provider", entry.Config.ProviderID,
					"error", err,
				)
				continue
			}
		}

		pm.recordSuccess(entry, resp, latency)

		// Tier signaling (llm-serving-tiers leaf 01, T3) - see Chat().
		// attempt is the zero-based serving index (set above).
		tier.stampMetadata(resp, entry.Config.ProviderID, entry.Config.ModelID, attempt)

		// Session-endpoint preference reporting (leaf 04 reporting seam):
		// streaming twin of the non-streaming hook above — same ONE seam
		// function, same writer. All three manager entry points (Chat,
		// ChatWithProgress, chatWithAttemptTaggedDeltas) report on their
		// OWN success sites.
		pm.reportSessionEndpoint(entry, opts)

		pm.mu.Lock()
		pm.clearQuotaCredential(entry)
		pm.mu.Unlock()
		return resp, nil
	}

	if admissionVerdict != nil {
		// Every candidate refused pre-dispatch (Contract C3, leaf 02) —
		// typed verdict, zero upstream requests (see the Chat() twin).
		return nil, admissionVerdict
	}
	if lastErr != nil {
		return nil, fmt.Errorf("all %d provider(s) failed (last: %w)", len(orderedProviders), lastErr)
	}
	return nil, pm.poolExhaustedError()
}

// requestResolvedProviderID extracts the request-scoped model selection from
// a call's options, honoring the explicit precedence chain: a USER directive
// (WithModelOverride) beats an alias resolution (WithResolvedModel), which
// beats the manager's default ordering. Applying the functional options to a
// scratch struct is side-effect free: every ChatOption writes only to its
// receiver. The *ModelConfig return carries the selection's provider+model
// (nil when the caller made no per-request selection); the selection's
// provider id alone steers routing via preferRequestedProvider, so the model
// id rides along for observability without changing the routing contract.
// Callers that only need the provider id use the .ProviderID field.
func requestResolvedProviderID(opts []ChatOption) *ModelConfig {
	if len(opts) == 0 {
		return nil
	}
	probe := &chatOptions{}
	for _, opt := range opts {
		if opt != nil {
			opt(probe)
		}
	}
	if probe.overrideModelID != "" {
		return &ModelConfig{ProviderID: probe.overrideProviderID, ModelID: probe.overrideModelID}
	}
	if probe.resolvedModelID != "" {
		return &ModelConfig{ProviderID: probe.resolvedProviderID, ModelID: probe.resolvedModelID}
	}
	return nil
}

// preferRequestedProvider is a STABLE reorder that moves the provider named by
// a request-scoped selection to the front while preserving every other
// entry's relative order as the failover tail. It returns the input unchanged
// when no selection applies, when nothing matches, or when there is nothing to
// reorder — so health/cost/priority ordering is untouched for turns that do
// not resolve an alias. Failover is preserved: if the preferred provider is
// disabled, unhealthy, or errors, the loop still walks the remaining entries.
// This is per-CALL routing, never manager state: concurrent sessions using
// the same manager are unaffected (each call passes its own option).
//
// A named provider with NO matching entry logs ONE Warn per call: the
// resolver picked a provider that is not in the failover pool (dropped at
// boot registration, quota-blocked, or removed), and the selection is
// silently ignored without this line — the dead-reorder half of the
// 2026-10-23 outage (boot alias audit names the drop).
func (pm *ProviderManager) preferRequestedProvider(providers []*ProviderEntry, providerID string) []*ProviderEntry {
	if providerID == "" || len(providers) < 2 {
		return providers
	}
	preferred := make([]*ProviderEntry, 0, len(providers))
	rest := make([]*ProviderEntry, 0, len(providers))
	for _, e := range providers {
		if e != nil && e.Config != nil && e.Config.ProviderID == providerID {
			preferred = append(preferred, e)
		} else {
			rest = append(rest, e)
		}
	}
	if len(preferred) == 0 {
		if pm.logger != nil && len(rest) > 0 {
			pm.logger.Warn("resolved provider not in the failover pool; selection ignored",
				"provider", providerID,
				"pool_size", len(rest),
			)
		}
		return providers
	}
	if len(rest) == 0 {
		return providers
	}
	return append(preferred, rest...)
}

// steerReorderedTail applies the advisory-budget cheaper-alias steer
// (Contract C7, sovereign-router-parity leaf 08) to one call's candidate
// list. When the shared budget is configured in steer mode AND currently
// reports a breach (Advisory().OverTarget), the FAILOVER TAIL (index 1+)
// is stably reordered by ascending TotalCost() so the next rotation hop
// dispatches the cheaper member; the primary candidate is never moved, so
// tier-gate depth semantics and the primary's own precedence are untouched.
//
// Steering, never refusing: the reorder can only change WHICH healthy
// candidate serves next, never whether the turn dispatches. In enforce
// mode (the default), with no budget wired, or with no live breach the
// input slice is returned unchanged — byte-identical rotation.
// Advisory() takes b.mu only to READ counters (no mutation, no I/O), and
// this runs before the loop starts, so no lock is held across dispatch.
//
// Health filtering stays downstream exactly as before: candidates skipped
// pre-dispatch (disabled, unhealthy-at-start) consume no depth whether or
// not this reorder moved them (mirrors the admission-gate wiring, leaf 02).
func (pm *ProviderManager) steerReorderedTail(providers []*ProviderEntry) []*ProviderEntry {
	if len(providers) < 2 {
		return providers
	}
	budget := pm.config.Budget
	if budget == nil || budget.Mode() != BudgetModeSteer {
		return providers
	}
	if !budget.Advisory().OverTarget {
		return providers
	}
	tail := make([]*ProviderEntry, len(providers)-1)
	copy(tail, providers[1:])
	stableSortByTotalCost(tail)
	return append(providers[:1:1], tail...)
}

// stableSortByTotalCost sorts entries by ascending TotalCost() with
// sort.SliceStable, so candidates with equal cost keep their
// health/priority failover order exactly as the pre-steer rotation
// produced it (a tie never reorders anything).
func stableSortByTotalCost(entries []*ProviderEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].Config.TotalCost() < entries[j].Config.TotalCost()
	})
}

// orderedProvidersForRequest returns the health/cost/priority-ordered provider
// list with any request-scoped model selection (WithResolvedModel) moved to
// the front for THIS call only. Callers must hold at least pm.mu.RLock (it
// calls getOrderedProviders).
func (pm *ProviderManager) orderedProvidersForRequest(opts []ChatOption) []*ProviderEntry {
	selection := requestResolvedProviderID(opts)
	providerID := ""
	if selection != nil {
		providerID = selection.ProviderID
	}
	return pm.preferRequestedProvider(pm.getOrderedProviders(), providerID)
}

// admissionEstimateFor computes the R2 pre-dispatch input estimate for one
// call (Contract C3, sovereign-router-parity leaf 02): EstimateInputTokens
// over the request's messages plus the tools the call carries. The tools
// are read through a scratch chatOptions probe — the same side-effect-free
// pattern as requestResolvedProviderID (every ChatOption writes only to its
// receiver). Computed ONCE per call, before the rotation loop.
func admissionEstimateFor(messages []ChatMessage, opts []ChatOption) int {
	probe := &chatOptions{}
	for _, opt := range opts {
		if opt != nil {
			opt(probe)
		}
	}
	return EstimateInputTokens(messages, probe.tools)
}

// admissionGateBlocked applies the frozen R2 context-fit gate rule
// (master Contract C3, gateway.py:706) to one candidate:
//
//	estInput + reserve(cfg.MaxTokens) > cfg.ContextLimit
//
// Returns (blocked, reserve, limit). cfg.ContextLimit <= 0 (the config
// declares no context_limit — unknown limit) and estInput <= 0 (nothing
// to estimate) both ALLOW: the gate never fabricates a bound or an input
// size, so a config with no context_limit anywhere is byte-identical to
// pre-leaf (the opt-in default).
func admissionGateBlocked(cfg *ModelConfig, estInput int) (blocked bool, reserve, limit int) {
	if cfg == nil || cfg.ContextLimit <= 0 || estInput <= 0 {
		return false, 0, 0
	}
	reserve = outputReserve(cfg.MaxTokens)
	return estInput+reserve > cfg.ContextLimit, reserve, cfg.ContextLimit
}

// getOrderedProviders returns providers sorted by preference, with
// quota-blocked credentials (whose block has not expired) filtered out.
// Callers must hold at least pm.mu.RLock.
func (pm *ProviderManager) getOrderedProviders() []*ProviderEntry {
	now := time.Now()

	// Filter blocked credentials first so sorting below operates on the
	// eligible set only.
	var eligible []*ProviderEntry
	for _, e := range pm.providers {
		key := QuotaCredentialKey(e.Config.ProviderID, e.Config)
		if blockedUntil, ok := pm.quotaBlocks[key]; ok && now.Before(blockedUntil) {
			continue
		}
		eligible = append(eligible, e)
	}

	// Copy the slice for sorting
	ordered := make([]*ProviderEntry, len(eligible))
	copy(ordered, eligible)

	if pm.config.CostOptimized {
		// Sort by cost (cheapest first), then by priority
		sort.Slice(ordered, func(i, j int) bool {
			costI := ordered[i].Config.TotalCost()
			costJ := ordered[j].Config.TotalCost()

			// If costs are close (within 10%), prefer healthier provider
			if costI > 0 && costJ > 0 {
				ratio := costI / costJ
				if ratio > 0.9 && ratio < 1.1 {
					// Similar cost, prefer healthier
					if ordered[i].Health.Status != ordered[j].Health.Status {
						return ordered[i].Health.Status == ProviderStatusHealthy
					}
					return ordered[i].Priority < ordered[j].Priority
				}
			}

			return costI < costJ
		})
	} else {
		// Sort by health status, then by priority
		sort.Slice(ordered, func(i, j int) bool {
			// Healthy before degraded before unhealthy
			statusOrder := map[ProviderStatus]int{
				ProviderStatusHealthy:   0,
				ProviderStatusDegraded:  1,
				ProviderStatusUnhealthy: 2,
				ProviderStatusDisabled:  3,
			}

			si := statusOrder[ordered[i].Health.Status]
			sj := statusOrder[ordered[j].Health.Status]

			if si != sj {
				return si < sj
			}
			return ordered[i].Priority < ordered[j].Priority
		})
	}

	return ordered
}

// poolExhaustedError builds the actionable error for a rotation that never
// attempted a provider. Error-string contract (2026-10-23 outage): the bare
// "no providers available" is reserved for the genuinely-empty-registration
// case; when providers ARE registered but every credential is quota-blocked
// (getOrderedProviders filtered them all out), the error says so and points
// at the boot alias audit. Callers must NOT hold pm.mu.
func (pm *ProviderManager) poolExhaustedError() error {
	pm.mu.RLock()
	registered := len(pm.providers)
	now := time.Now()
	blocked := 0
	for _, e := range pm.providers {
		key := QuotaCredentialKey(e.Config.ProviderID, e.Config)
		if until, ok := pm.quotaBlocks[key]; ok && now.Before(until) {
			blocked++
		}
	}
	pm.mu.RUnlock()

	if registered > 0 && blocked == registered {
		return fmt.Errorf("all %d provider credentials quota-blocked (see boot alias audit)", blocked)
	}
	return errors.New("no providers available")
}

// recordSuccess updates health metrics after a successful call.
func (pm *ProviderManager) recordSuccess(entry *ProviderEntry, resp *Response, latency time.Duration) {
	// S3-8 FIX: guard against nil resp (callers may pass nil on edge cases).
	if resp == nil {
		return
	}

	pm.mu.Lock()
	defer pm.mu.Unlock()

	h := entry.Health
	h.SuccessCount++
	h.LastSuccess = time.Now()
	h.ConsecutiveFails = 0

	// Update average latency (exponential moving average)
	latencyMs := float64(latency.Milliseconds())
	if h.AvgLatencyMs == 0 {
		h.AvgLatencyMs = latencyMs
	} else {
		h.AvgLatencyMs = h.AvgLatencyMs*0.9 + latencyMs*0.1
	}

	// Track usage in the per-provider health ledger (telemetry surface).
	h.TotalTokens += int64(resp.Usage.TotalTokens)
	cost := float64(resp.Usage.PromptTokens) * entry.Config.CostPerMillionInput / 1_000_000
	cost += float64(resp.Usage.CompletionTokens) * entry.Config.CostPerMillionOutput / 1_000_000
	h.TotalCost += cost

	// Budget cost is NOT recorded here (bughunt 2026-09-05 double-count
	// fix): every underlying client (client.go, codex.go, anthropic.go)
	// already RecordCosts the same request through the budget handle that
	// createChatterFor threads via WithBudget/WithCodexBudget/
	// WithAnthropicBudget. Recording here too billed every PM-routed
	// request twice against budget enforcement. Cost ownership contract:
	// the CLIENT layer owns budget cost records; the PM owns only its
	// per-provider health ledger above.

	// Track recent success timestamp (for sliding window recovery)
	h.appendSuccessTimestamp()
	h.pruneOldEntries()

	// Update status
	if h.Status == ProviderStatusUnhealthy || h.Status == ProviderStatusDegraded {
		// Check if we should recover using sliding window rates
		rSuc := h.recentSuccessCount()
		rFail := h.recentFailureCount()
		totalRecent := rSuc + rFail
		if totalRecent > 0 {
			recentRate := float64(rSuc) / float64(totalRecent)
			if recentRate > 0.8 {
				h.Status = ProviderStatusHealthy
				h.LastError = ""
				pm.logger.Info("Provider recovered",
					"provider", entry.Config.ProviderID,
					"recent_successes", rSuc,
					"recent_failures", rFail,
					"success_rate", recentRate,
				)
			} else if h.Status == ProviderStatusUnhealthy && h.ConsecutiveFails == 0 {
				h.Status = ProviderStatusDegraded
			}
		}
	}
}

// recordFailure updates health metrics after a failed call.
func (pm *ProviderManager) recordFailure(entry *ProviderEntry, err error, latency time.Duration) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	h := entry.Health
	h.FailureCount++
	h.LastFailure = time.Now()
	h.ConsecutiveFails++
	h.LastError = err.Error()

	// Track recent failure timestamp (for sliding window recovery)
	h.appendFailureTimestamp()
	h.pruneOldEntries()

	// Update average latency
	latencyMs := float64(latency.Milliseconds())
	if h.AvgLatencyMs == 0 {
		h.AvgLatencyMs = latencyMs
	} else {
		h.AvgLatencyMs = h.AvgLatencyMs*0.9 + latencyMs*0.1
	}

	// Update status based on consecutive failures
	if h.ConsecutiveFails >= pm.config.FailureThreshold {
		if h.Status != ProviderStatusUnhealthy {
			h.Status = ProviderStatusUnhealthy
			pm.logger.Warn("Provider marked unhealthy",
				"provider", entry.Config.ProviderID,
				"consecutive_fails", h.ConsecutiveFails,
				"last_error", h.LastError,
			)
		}
	} else if h.ConsecutiveFails > 0 && h.Status == ProviderStatusHealthy {
		h.Status = ProviderStatusDegraded
	}
}

// recentSuccessCount returns the count of successes within the sliding 5-minute window.
func (h *ProviderHealth) recentSuccessCount() int {
	now := time.Now()
	count := 0
	for _, t := range h.successTimestamps {
		if now.Sub(t) <= 5*time.Minute {
			count++
		}
	}
	return count
}

// recentFailureCount returns the count of failures within the sliding 5-minute window.
func (h *ProviderHealth) recentFailureCount() int {
	now := time.Now()
	count := 0
	for _, t := range h.failureTimestamps {
		if now.Sub(t) <= 5*time.Minute {
			count++
		}
	}
	return count
}

// pruneOldEntries removes entries older than 5 minutes from the recent tracking slices.
// Must be called while holding the ProviderManager's lock.
func (h *ProviderHealth) pruneOldEntries() {
	now := time.Now()
	cutoff := now.Add(-5 * time.Minute)

	suc := h.successTimestamps[:0]
	for _, t := range h.successTimestamps {
		if t.After(cutoff) {
			suc = append(suc, t)
		}
	}
	h.successTimestamps = suc

	fail := h.failureTimestamps[:0]
	for _, t := range h.failureTimestamps {
		if t.After(cutoff) {
			fail = append(fail, t)
		}
	}
	h.failureTimestamps = fail
}

func (h *ProviderHealth) appendSuccessTimestamp() {
	h.successTimestamps = append(h.successTimestamps, time.Now())
}

func (h *ProviderHealth) appendFailureTimestamp() {
	h.failureTimestamps = append(h.failureTimestamps, time.Now())
}

// GetProviderHealth returns health information for all providers.
func (pm *ProviderManager) GetProviderHealth() []*ProviderHealth {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	health := make([]*ProviderHealth, len(pm.providers))
	for i, p := range pm.providers {
		// Return a copy
		h := *p.Health
		health[i] = &h
	}
	return health
}

// GetProviderStatus returns summary status.
func (pm *ProviderManager) GetProviderStatus() map[string]any {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	healthyCount := 0
	degradedCount := 0
	unhealthyCount := 0
	totalCost := 0.0
	totalTokens := int64(0)

	for _, p := range pm.providers {
		switch p.Health.Status {
		case ProviderStatusHealthy:
			healthyCount++
		case ProviderStatusDegraded:
			degradedCount++
		case ProviderStatusUnhealthy, ProviderStatusDisabled:
			unhealthyCount++
		}
		totalCost += p.Health.TotalCost
		totalTokens += p.Health.TotalTokens
	}

	return map[string]any{
		"total_providers":   len(pm.providers),
		"healthy_count":     healthyCount,
		"degraded_count":    degradedCount,
		"unhealthy_count":   unhealthyCount,
		"total_cost":        totalCost,
		"total_tokens":      totalTokens,
		"cost_optimized":    pm.config.CostOptimized,
		"last_health_check": pm.lastHealthCheck,
	}
}

// EnableProvider enables a disabled provider.
func (pm *ProviderManager) EnableProvider(providerID string) error {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	for _, p := range pm.providers {
		if p.Config.ProviderID == providerID {
			if p.Health.Status == ProviderStatusDisabled {
				p.Health.Status = ProviderStatusDegraded
				p.Health.ConsecutiveFails = 0
				pm.logger.Info("Provider enabled", "provider", providerID)
			}
			return nil
		}
	}

	return fmt.Errorf("provider not found: %s", providerID)
}

// DisableProvider temporarily disables a provider.
func (pm *ProviderManager) DisableProvider(providerID string) error {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	for _, p := range pm.providers {
		if p.Config.ProviderID == providerID {
			p.Health.Status = ProviderStatusDisabled
			pm.logger.Info("Provider disabled", "provider", providerID)
			return nil
		}
	}

	return fmt.Errorf("provider not found: %s", providerID)
}

// SetCostOptimized enables or disables cost-optimized routing.
func (pm *ProviderManager) SetCostOptimized(enabled bool) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.config.CostOptimized = enabled
}

// SetUsageStore attaches the app-level metrics store (metrics.db) to every
// managed chatter (and to future ones via AddProvider) for per-provider
// /per-agent token accounting. Nil-safe.
func (pm *ProviderManager) SetUsageStore(store *appmetrics.Store) {
	if pm == nil || store == nil {
		return
	}
	pm.mu.Lock()
	pm.usageStore = store
	for _, entry := range pm.providers {
		AttachUsageStore(entry.Chatter, store)
	}
	pm.mu.Unlock()
}

// DrainUsageStores fans the issue #226 shutdown drain out to every managed
// chatter: each OpenAI-compatible / Anthropic / Codex client waits for its
// in-flight recordUsageStore goroutines under the SAME caller-supplied
// ceiling, so the whole fan-out is bounded once, not per-chatter. Chatters
// that do not implement UsageStoreDrainer are skipped. Nil-safe; free when
// nothing is in flight.
func (pm *ProviderManager) DrainUsageStores(ctx context.Context) {
	if pm == nil {
		return
	}
	pm.mu.RLock()
	entries := make([]Chatter, len(pm.providers))
	for i, entry := range pm.providers {
		entries[i] = entry.Chatter
	}
	pm.mu.RUnlock()
	for _, chatter := range entries {
		if d, ok := chatter.(UsageStoreDrainer); ok {
			d.DrainUsageStores(ctx)
		}
	}
}

// AddProvider adds a new provider dynamically.
func (pm *ProviderManager) AddProvider(cfg *ModelConfig, priority int) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	entry := &ProviderEntry{
		Config:   cfg,
		Chatter:  createChatterFor(cfg, pm.config.Budget, pm.logger, pm.tokenResolver),
		Priority: priority,
		Health: &ProviderHealth{
			ProviderID: cfg.ProviderID,
			Status:     ProviderStatusHealthy,
		},
	}
	if pm.failurePolicy != nil {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetFailurePolicyConfig(pm.failurePolicy)
		}
	}
	if pm.sessionAffinity != nil {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetSessionAffinityConfig(pm.sessionAffinity)
		}
		if c, ok := entry.Chatter.(*AnthropicClient); ok {
			c.SetSessionAffinityConfig(pm.sessionAffinity)
		}
	}
	// AKV lane (context-engineering 06-03, C10): a provider added after
	// boot inherits the [llm.akv] config (SetAKVConfig fan-out twin).
	if pm.akvConfig.Enabled {
		if c, ok := entry.Chatter.(*Client); ok {
			c.SetAKVConfig(pm.akvConfig)
		}
	}
	// llm-hop-tracing fan-out: a provider added after boot inherits the
	// observer attached via SetLLMCallObserver (bughunt llm-daemon F-1).
	if pm.llmCallObserverFn != nil {
		if s, ok := entry.Chatter.(llmCallObserverSetter); ok {
			s.SetLLMCallObserver(pm.llmCallObserverFn)
		}
	}

	pm.providers = append(pm.providers, entry)
	pm.logger.Info("Provider added", "provider", cfg.ProviderID, "priority", priority)
}

// RemoveProvider removes a provider.
func (pm *ProviderManager) RemoveProvider(providerID string) error {
	// Find and remove the provider under lock, then close the client
	// outside the lock to avoid blocking other callers during HTTP
	// connection teardown (CLAUDE.md mutex scope rule).
	pm.mu.Lock()

	var removed *ProviderEntry
	for i, p := range pm.providers {
		if p.Config.ProviderID == providerID {
			removed = p
			pm.providers = append(pm.providers[:i], pm.providers[i+1:]...)
			break
		}
	}
	pm.mu.Unlock()

	if removed == nil {
		return fmt.Errorf("provider not found: %s", providerID)
	}

	// Close the chatter if it implements io.Closer.
	// Concrete Chatter implementations (Client, AnthropicClient) have
	// signature Close() error, so the assertion must match that.
	if closer, ok := removed.Chatter.(interface{ Close() error }); ok {
		if err := closer.Close(); err != nil {
			pm.logger.Warn("Error closing provider client", "provider", providerID, "error", err)
		}
	}

	pm.logger.Info("Provider removed", "provider", providerID)
	return nil
}

// GetPrimaryProvider returns the current primary provider.
func (pm *ProviderManager) GetPrimaryProvider() *ProviderEntry {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	providers := pm.getOrderedProviders()
	for _, p := range providers {
		if p.Health.Status != ProviderStatusDisabled && p.Health.Status != ProviderStatusUnhealthy {
			return p
		}
	}

	// Return first provider even if unhealthy
	if len(pm.providers) > 0 {
		return pm.providers[0]
	}

	return nil
}

// ResetProviderHealth resets health metrics for a provider.
func (pm *ProviderManager) ResetProviderHealth(providerID string) error {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	for _, p := range pm.providers {
		if p.Config.ProviderID == providerID {
			p.Health = &ProviderHealth{
				ProviderID: providerID,
				Status:     ProviderStatusHealthy,
			}
			pm.logger.Info("Provider health reset", "provider", providerID)
			return nil
		}
	}

	return fmt.Errorf("provider not found: %s", providerID)
}

// StartHealthChecks starts periodic health checks (optional).
func (pm *ProviderManager) StartHealthChecks(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(pm.config.HealthCheckInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-pm.stopChan:
				return
			case <-ticker.C:
				pm.runHealthCheck(ctx)
			}
		}
	}()
}

// runHealthCheck performs a health check on unhealthy providers by sending
// a minimal chat request ("test", 1 token) to elicit a response.
//
// Quota-aware probing: a still-blocked credential is skipped (its block has
// not expired); an EXPIRED block is probed — a probe that returns a
// QuotaResetError re-blocks the credential instead of marking the provider
// Unhealthy, and a successful probe clears the block along with the usual
// recovery transition.
//
// LLM-13: Health checks make live API calls and consume real budget
// (each check counts against the provider's token quota and cost tracking).
// Operators should set HealthCheckInterval high enough (default 5m) to
// avoid significant cumulative cost, especially with providers that have
// per-request minimum charges. For zero-cost providers (local models) this
// is not a concern.
func (pm *ProviderManager) runHealthCheck(ctx context.Context) {
	pm.mu.Lock()
	pm.lastHealthCheck = time.Now()

	// Snapshot providers while holding the lock.
	snapshots := make([]*ProviderEntry, len(pm.providers))
	copy(snapshots, pm.providers)
	pm.mu.Unlock()

	// Health check: try a minimal request on unhealthy providers only
	for _, entry := range snapshots {
		now := time.Now()

		// Collect probe state under lock, then release before I/O
		// (collect-under-lock / act-after-unlock, AGENTS.md mutex scope).
		pm.mu.RLock()
		status := entry.Health.Status
		blockedUntil, blocked := pm.quotaBlocks[QuotaCredentialKey(entry.Config.ProviderID, entry.Config)]
		pm.mu.RUnlock()

		if status != ProviderStatusUnhealthy {
			continue
		}
		// Still blocked and the block has not expired: do not probe.
		if blocked && now.Before(blockedUntil) {
			continue
		}

		// Try a minimal request
		checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)

		messages := []ChatMessage{
			{Role: RoleUser, Content: "test"},
		}

		start := time.Now()
		_, err := entry.Chatter.Chat(checkCtx, messages, WithMaxTokens(1))
		latency := time.Since(start)
		cancel()

		if err == nil {
			pm.logger.Info("Health check passed for unhealthy provider",
				"provider", entry.Config.ProviderID,
			)
			pm.mu.Lock()
			entry.Health.Status = ProviderStatusDegraded
			entry.Health.ConsecutiveFails = 0
			// A successful probe proves the quota window lifted.
			pm.clearQuotaCredential(entry)
			pm.mu.Unlock()
			continue
		}

		if qe, ok := AsQuotaResetError(err); ok {
			// Still in the quota window: re-block rather than penalize
			// health. The entry stays Unhealthy and gets re-probed after
			// the (recomputed) block expires.
			pm.mu.Lock()
			pm.blockQuotaCredential(entry, qe.ResetAt)
			pm.mu.Unlock()
			pm.logger.Info("Health probe hit quota window; re-blocking credential",
				"provider", entry.Config.ProviderID,
				"code", qe.Code,
			)
			continue
		}

		_ = latency // Could use for latency tracking
	}
}

// Stop stops the provider manager and closes all clients.
func (pm *ProviderManager) Stop() {
	// S3-5 FIX: guard against double-close of stopChan using select pattern.
	select {
	case <-pm.stopChan:
		return // already closed
	default:
		close(pm.stopChan)
	}

	pm.mu.Lock()
	defer pm.mu.Unlock()

	for _, p := range pm.providers {
		// Match Close() error signature (both Client and AnthropicClient).
		if closer, ok := p.Chatter.(interface{ Close() error }); ok {
			if err := closer.Close(); err != nil { //nolint:mutexio // one-time teardown guarded by stopChan select
				pm.logger.Warn("Error closing provider client", "error", err)
			}
		}
	}

	pm.initialized = false
}

// Config returns the model configuration of the primary provider.
func (pm *ProviderManager) Config() *ModelConfig {
	pp := pm.GetPrimaryProvider()
	if pp != nil {
		return pp.Config
	}
	return nil
}

// ProviderCount returns the number of configured providers.
func (pm *ProviderManager) ProviderCount() int {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return len(pm.providers)
}

// HealthyProviderCount returns the number of healthy providers.
func (pm *ProviderManager) HealthyProviderCount() int {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	count := 0
	for _, p := range pm.providers {
		if p.Health.Status == ProviderStatusHealthy {
			count++
		}
	}
	return count
}

// isAuthError returns true if err is (or wraps) an APIError with a 401 or 403 status.
func isAuthError(err error) bool {
	if err == nil {
		return false
	}
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		return apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden
	}
	return false
}

// isClientError returns true if err is (or wraps) an APIError with a 400-level status
// that is not 401, 403, or 429 (those are handled separately).
func isClientError(err error) bool {
	if err == nil {
		return false
	}
	if apiErr, ok := errors.AsType[*APIError](err); ok {
		status := apiErr.StatusCode
		return status >= 400 && status < 500 &&
			status != http.StatusUnauthorized &&
			status != http.StatusForbidden &&
			status != http.StatusTooManyRequests
	}
	return false
}

// GoalResolverSetter is implemented by LLM clients that accept the
// taskID -> goalID resolver seam (mission-control foundation leaf 02).
// Every client class records goal attribution through the same embedded
// goalResolverSeam (*Client, *AnthropicClient, *CodexClient).
type GoalResolverSetter interface {
	SetGoalResolver(fn func(taskID string) string)
}

// AttachGoalResolver attaches the taskID -> goalID resolver to a Chatter
// when the underlying client implements GoalResolverSetter. No-op
// otherwise (unknown Chatter implementations keep their current
// behavior). Nil-safe, mirroring AttachUsageStore.
func AttachGoalResolver(chatter Chatter, fn func(taskID string) string) {
	if chatter == nil || fn == nil {
		return
	}
	if gr, ok := chatter.(GoalResolverSetter); ok {
		gr.SetGoalResolver(fn)
	}
}

// UsageStoreAttacher is implemented by LLM clients that can record
// per-provider/per-agent token accounting into the app-level metrics
// store (metrics.db llm_calls).
type UsageStoreAttacher interface {
	SetUsageStore(store *appmetrics.Store)
}

// UsageStoreDrainer is implemented by LLM clients that can wait for
// in-flight llm_calls ledger writes to land (issue #226 shutdown drain).
// The daemon Stop path calls DrainUsageStores under a hard ceiling before
// the metrics store closes.
type UsageStoreDrainer interface {
	DrainUsageStores(ctx context.Context)
}

// AttachUsageStore attaches the store to a Chatter when the underlying
// client implements UsageStoreAttacher. No-op otherwise (unknown Chatter
// implementations keep their current behavior). Nil-safe.
func AttachUsageStore(chatter Chatter, store *appmetrics.Store) {
	if chatter == nil || store == nil {
		return
	}
	if sa, ok := chatter.(UsageStoreAttacher); ok {
		sa.SetUsageStore(store)
	}
}
