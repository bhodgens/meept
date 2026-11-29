// llamaswap_idle.go is the llama-swap runtime-driver half of the
// verification branch (llama-swap-runtime 03-verification/01). Branch 02
// landed the passive seams (StopProvider's unload mapping, the /upstream/
// erase route, RegisterSwapEndpoint); what was missing is the DRIVING:
//
//  1. Idle TTL unload (llama-swap-5 / F12): nothing tracked per-endpoint
//     last-request time, so the daemon never POSTed
//     /api/models/unload/<model_id> after the configured
//     llama_swap.global_ttl_seconds of idle. The real llama-swap owns its
//     own TTL timer; this driver mirrors the documented behavior so the
//     operator-configured TTL is honored even behind a proxy that does not
//     self-unload (and so runtime.stop-style unload records are
//     observable). Fed by the dispatch observer below; the shared ticker
//     fires exactly one unload per idle episode and the NEXT dispatch
//     re-arms the endpoint.
//
//  2. Dispatch-fed teardown registry (llama-swap-4 / F13): the
//     TeardownCoordinator resolves the erase endpoint from the resolver's
//     sticky session→endpoint snapshot, which is written on SUCCESS only.
//     A proxy that answers 4xx/5xx (a down upstream, an unprovisioned
//     model, a fake fixture) leaves the snapshot empty and every teardown
//     dispatch logs "session has no remembered endpoint". Chat DISPATCH
//     itself is the durable evidence that a session is bound to an
//     endpoint — the request was built and sent there. This file adds a
//     dispatch-time registry inside the RuntimeManager (the ONE component
//     that already knows swap endpoints, their base URLs and their model
//     keys) and a fallback TeardownAdapter that consults it when the
//     snapshot misses.
//
// Everything here stays best-effort like the rest of the teardown path: no
// error in this file can fail a turn, an archive, or a shutdown.
package llm

import (
	"context"
	"log/slog"
	"sort"
	"time"
)

// swapIdleScanInterval is the shared idle ticker's cadence. The e2e suite's
// TTL is 2s (hermetic idle window): the tick must be well under it so the
// unload lands inside the test's 30s record wait, while a production scan
// every few seconds costs one map iteration.
const swapIdleScanInterval = 1 * time.Second

// swapIdleState is the dispatch-observed idle state of one registered swap
// endpoint. modelIDs is the endpoint's full registered model-id set
// (sorted): the GLOBAL ttl unloads every one of them (llama-swap's global
// idle timer semantics).
type swapIdleState struct {
	modelIDs    []string
	lastRequest time.Time
}

// swapSessionBinding is one dispatch-time session→endpoint observation.
// The endpoint key is the RUNTIME shape (llama-cpp:<host>:<port>) the
// manager registers; erase resolution reuses TeardownBaseURL, which
// accepts both this and the resolver snapshot's host|credential shape.
type swapSessionBinding struct {
	endpointKey string
	at          time.Time
}

// SwapDispatchTTL returns the idle TTL the driver honors for endpointKey:
// the value an armed registration recorded at RegisterConfig time.
// (ok=false, 0) when the key is not a registered swap endpoint.
func (m *RuntimeManager) SwapDispatchTTL(endpointKey string) (time.Duration, bool) {
	if m == nil || endpointKey == "" {
		return 0, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.swapDispatchTTLLocked(endpointKey)
}

// swapDispatchTTLLocked resolves the endpoint's armed TTL, under m.mu.
// The TTL rides the FIRST registered config that named this endpoint key
// (the swap endpoint registration is written once per endpoint key; a
// later local-model merge copies the same value).
func (m *RuntimeManager) swapDispatchTTLLocked(endpointKey string) (time.Duration, bool) {
	swapEndpointsMu.RLock()
	_, isSwap := swapEndpoints[endpointKey]
	swapEndpointsMu.RUnlock()
	if !isSwap {
		return 0, false
	}
	// Deterministic over configs sharing the key: sorted provider ids.
	ids := make([]string, 0, len(m.configs))
	for id := range m.configs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		cfg := m.configs[id]
		if cfg == nil || cfg.EndpointKey != endpointKey {
			continue
		}
		if cfg.SwapGlobalTTL > 0 {
			return time.Duration(cfg.SwapGlobalTTL) * time.Second, true
		}
		break
	}
	return 0, false
}

// observeSwapDispatch is the dispatch-time feed for BOTH consumers. Called
// on every chat dispatch (the daemon wires ProviderManager
// SetSwapDispatchFeed AND the single-client fallback to this closure).
// baseURL is the resolution key: the provider's loopback base URL - the
// endpoint whose registered base URL matches is the swap endpoint serving
// it. The providerID argument is intentionally ABSENT from the signature:
// under swap mode the config provider id ("local-swap") is never a
// RuntimeManager registration (the manager holds only the synthetic
// "llama-swap" provider), so id-based resolution would always miss.
// Best-effort: any internal condition is swallowed — a dispatch observation
// must never perturb the turn.
func (m *RuntimeManager) observeSwapDispatch(sessionID, taskID, modelID, baseURL string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return
	}
	// Resolve the serving endpoint: exact registered base URL first, then
	// host:port equivalence (providers carry a /v1 version suffix; the
	// runtime registration is the bare proxy root).
	endpointKey := ""
	if baseURL != "" {
		if ep, ok := m.endpointByBaseURL(baseURL); ok {
			endpointKey = ep
		}
	}
	if endpointKey == "" {
		m.mu.Unlock()
		return
	}
	ttl, isSwap := m.swapDispatchTTLLocked(endpointKey)
	if !isSwap {
		m.mu.Unlock()
		return
	}
	now := time.Now()
	// Model targets: the GLOBAL ttl (config: global_ttl_seconds, the
	// llama-swap global idle timer) unloads EVERY registered model key of
	// the endpoint, the same set `runtime stop` per model would (C7 key
	// space). The test-visible record is one unload POST per model id.
	ids := m.swapModelIDsLockedUnsorted(endpointKey)
	if len(ids) == 0 {
		m.mu.Unlock()
		return
	}
	sort.Strings(ids)
	// Idle bookkeeping: request dispatched NOW (exactly once per dispatch).
	if m.swapIdle == nil {
		m.swapIdle = make(map[string]*swapIdleState)
	}
	if ttl > 0 {
		if st, exists := m.swapIdle[endpointKey]; exists {
			st.lastRequest = now
			st.modelIDs = ids
		} else {
			m.swapIdle[endpointKey] = &swapIdleState{modelIDs: ids, lastRequest: now}
		}
		m.armSwapIdleLocked()
	}
	// Teardown registry: remember the binding under EVERY scope identity
	// the dispatch carried — the session/conversation scope AND the task
	// id (planner/step dispatches run under plan-*/step-* conversation
	// ids; the TASK id is the durable lineage the teardown coordinator can
	// resolve back to the origin session via the task-store links).
	if sessionID != "" || taskID != "" {
		if m.swapDispatchSess == nil {
			m.swapDispatchSess = make(map[string]swapSessionBinding)
		}
		b := swapSessionBinding{endpointKey: endpointKey, at: now}
		if sessionID != "" {
			m.swapDispatchSess[sessionID] = b
		}
		if taskID != "" {
			m.swapDispatchSess[taskID] = b
		}
	}
	m.mu.Unlock()
}

// endpointByBaseURL resolves a provider-shaped base URL
// (http://host:port/v1) to the registered endpoint key whose base URL
// matches (bare proxy root accepted: compare host:port). Caller holds no
// lock (takes m.mu internally or expects it held — this variant expects
// m.mu HELD).
func (m *RuntimeManager) endpointByBaseURL(baseURL string) (string, bool) {
	host, port := hostPortFromBaseURL(baseURL)
	if host == "" {
		return "", false
	}
	for endpointKey, ep := range m.endpoints {
		if ep == nil || ep.hc == nil || ep.hc.baseURL == "" {
			continue
		}
		eHost, ePort := hostPortFromBaseURL(ep.hc.baseURL)
		if eHost == host && ePort == port {
			return endpointKey, true
		}
	}
	return "", false
}

// swapModelIDsLockedUnsorted collects the endpoint's registered model ids
// (union of its configs' ModelKeys, deduplicated, unsorted). Caller holds
// m.mu. Mirrors LlamaSwapModelIDs minus the swap re-check and the sort.
func (m *RuntimeManager) swapModelIDsLockedUnsorted(endpointKey string) []string {
	seen := make(map[string]struct{})
	var ids []string
	for _, cfg := range m.configs {
		if cfg == nil || cfg.EndpointKey != endpointKey {
			continue
		}
		for _, k := range cfg.ModelKeys {
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			ids = append(ids, k)
		}
	}
	return ids
}

// armSwapIdleLocked starts the shared idle ticker exactly once for the
// manager's lifetime (armed by the FIRST observed dispatch on a TTL-armed
// swap endpoint, mirroring the hang watchdog's idempotent arming). Caller
// holds m.mu. One goroutine scans every tracked endpoint on each tick.
func (m *RuntimeManager) armSwapIdleLocked() {
	if m.swapIdleStop != nil {
		return
	}
	stop := make(chan struct{})
	m.swapIdleStop = stop
	go func() {
		ticker := time.NewTicker(swapIdleScanInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				m.scanSwapIdle()
			}
		}
	}()
}

// scanSwapIdle fires the unload call for every endpoint whose dispatch
// idle window elapsed. One unload per episode: the tracking state is
// removed BEFORE the POST; the NEXT dispatch re-arms the endpoint.
// Shutdown races are resolved at entry (attemptAutoRestart's rule).
func (m *RuntimeManager) scanSwapIdle() {
	m.mu.Lock()
	if m.shutdown || len(m.swapIdle) == 0 {
		m.mu.Unlock()
		return
	}
	now := time.Now()
	type due struct {
		endpointKey string
		modelIDs    []string
	}
	var dueList []due
	for endpointKey, st := range m.swapIdle {
		ttl, isSwap := m.swapDispatchTTLLocked(endpointKey)
		if !isSwap || ttl <= 0 {
			continue
		}
		if now.Sub(st.lastRequest) >= ttl {
			dueList = append(dueList, due{endpointKey: endpointKey, modelIDs: st.modelIDs})
		}
	}
	// Claim the episodes before releasing the lock: one unload batch per
	// idle episode even if a POST below fails (the next dispatch re-arms).
	for _, d := range dueList {
		delete(m.swapIdle, d.endpointKey)
	}
	m.mu.Unlock()

	for _, d := range dueList {
		for _, modelID := range d.modelIDs {
			ctx, cancel := context.WithTimeout(context.Background(), swapRunningTimeout)
			err := m.unloadSwapModel(ctx, d.endpointKey, modelID)
			cancel()
			if err != nil {
				m.logger.Debug("llama-swap idle unload failed; the next request re-arms the idle window",
					"endpoint_key", d.endpointKey,
					"model_id", modelID,
					"error", err)
			}
		}
	}
}

// SetSwapDispatchObserver wires the dispatch-time feed: on every scoped
// chat dispatch to a registered swap endpoint the manager records (a) the
// endpoint's idle window and (b) the session/task→endpoint teardown
// binding. snapshotFn additionally feeds the erase reference count with
// the resolver's sticky session→endpoint snapshot (nil = registry-only
// refcount, the unit-rig posture). Nil-safe on receiver and callbacks per
// the AGENTS.md typed-nil rule.
func (m *RuntimeManager) SetSwapDispatchObserver(feedback func(providerID, sessionID, taskID, modelID, baseURL string), snapshotFn func() map[string]string) {
	if m == nil || feedback == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.swapFeedback = feedback
	m.swapEndpointsFn = snapshotFn
}

// ObserveSwapDispatch is the exported dispatch feed: the daemon wires the
// ProviderManager's dispatch seam to this so every chat dispatch attempt
// against a registered swap endpoint reaches observeSwapDispatch. baseURL
// is the dispatching provider's base URL (the /v1-suffixed proxy address)
// and is the sole resolution key; providerID is deliberately not carried -
// the config provider id never matches the manager's synthetic registration
// under swap mode, so id-based resolution would always miss.
func (m *RuntimeManager) ObserveSwapDispatch(sessionID, taskID, modelID, baseURL string) {
	m.observeSwapDispatch(sessionID, taskID, modelID, baseURL)
}

// SetSwapModelNames records the endpoint's wire-model-NAME → llama-swap-KEY
// identity map (from the generator's ModelNames). The dispatch feed carries
// the NAME; the idle driver unloads the KEY. Idempotent per endpoint.
func (m *RuntimeManager) SetSwapModelNames(endpointKey string, names map[string]string) {
	if m == nil || endpointKey == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.swapModelNames == nil {
		m.swapModelNames = make(map[string]map[string]string)
	}
	m.swapModelNames[endpointKey] = names
}

// stopSwapIdleGoroutine closes the idle ticker's stop channel (idempotent
// via swapIdleOnce). Callers: StopAll (holding m.mu, via the Locked twin).
func (m *RuntimeManager) stopSwapIdleGoroutineLocked() {
	m.swapIdleOnce.Do(func() {
		if m.swapIdleStop != nil {
			close(m.swapIdleStop)
		}
	})
}

// SwapDispatchEndpointForSession is the exported dispatch-registry lookup
// the TeardownCoordinator's fallback seam consumes: the session's (or
// conversation id's) dispatch-time swap endpoint key, ok=false when the
// registry has no binding or the endpoint is no longer a live runtime.
func (m *RuntimeManager) SwapDispatchEndpointForSession(sessionID string) (string, bool) {
	if m == nil {
		return "", false
	}
	if key := m.swapDispatchEndpoint(sessionID); key != "" {
		return key, true
	}
	return "", false
}

// swapDispatchAdapter is the fallback TeardownAdapter consulted when the
// resolver's sticky snapshot has no row for the ending session (the
// success-only sticky seam vs. a failing proxy). It answers only for
// sessions the DISPATCH registry observed on a REGISTERED, currently-live
// swap endpoint: erase resolution reuses TeardownBaseURL — an unknown or
// down endpoint claims nothing.
type swapDispatchAdapter struct {
	manager *RuntimeManager
	logger  *slog.Logger
}

// SwapDispatchTeardownAdapter builds the dispatch-registry fallback
// adapter over the runtime manager.
func SwapDispatchTeardownAdapter(m *RuntimeManager, logger *slog.Logger) TeardownAdapter {
	if logger == nil {
		logger = slog.Default()
	}
	return &swapDispatchAdapter{manager: m, logger: logger}
}

// Handles reports whether sessionID has a DISPATCH-time binding to a
// registered, currently-live swap endpoint. The registry is the ONLY
// source this adapter consults — the coordinator already resolved (and
// missed on) the sticky snapshot before dispatching here.
func (a *swapDispatchAdapter) Handles(sessionID string) bool {
	if a == nil || a.manager == nil {
		return false
	}
	return a.manager.swapDispatchEndpoint(sessionID) != ""
}

// Teardown erases the bound endpoint when no OTHER session (sticky
// snapshot UNION dispatch registry) is still bound to it. Reference-count
// semantics identical to LlamaServerTeardown.Teardown.
func (a *swapDispatchAdapter) Teardown(ctx context.Context, sessionID, _ string) error {
	if a == nil || a.manager == nil {
		return nil
	}
	return a.manager.swapDispatchErase(ctx, sessionID)
}

// SweepTeardown is the shutdown path: no reference count (all sessions end
// together), identical to LlamaServerTeardown.SweepTeardown's contract.
func (a *swapDispatchAdapter) SweepTeardown(ctx context.Context, sessionID, _ string) error {
	if a == nil || a.manager == nil {
		return nil
	}
	return a.manager.swapDispatchErase(ctx, sessionID)
}

// swapDispatchEndpoint resolves the session's dispatch-time endpoint key,
// "" when the registry has no binding or the bound endpoint is no longer a
// live registered runtime (a stale binding claims nothing).
func (m *RuntimeManager) swapDispatchEndpoint(sessionID string) string {
	m.swapDispatchMu.Lock()
	b, ok := m.swapDispatchSess[sessionID]
	m.swapDispatchMu.Unlock()
	if !ok {
		return ""
	}
	// Live-endpoint gate: Handles must refuse endpoints that are no longer
	// registered runtimes; the erase path re-resolves the base URL anyway.
	if _, ok := m.EndpointBaseURLForEndpoint(b.endpointKey); !ok {
		return ""
	}
	return b.endpointKey
}

// swapDispatchOtherSessions counts sessions OTHER than sessionID still
// bound to endpointKey across BOTH sources: the sticky snapshot (live
// successes) and the dispatch registry. Either source vetoing the erase
// keeps the C4 reference-count contract intact.
func (m *RuntimeManager) swapDispatchOtherSessions(sessionID, endpointKey string, snapshot map[string]string) int {
	n := 0
	for sid, key := range snapshot {
		if sid != sessionID && key == endpointKey {
			n++
		}
	}
	m.swapDispatchMu.Lock()
	defer m.swapDispatchMu.Unlock()
	for sid, b := range m.swapDispatchSess {
		if sid != sessionID && b.endpointKey == endpointKey {
			n++
		}
	}
	return n
}

// swapDispatchErase performs the /upstream/ erase for one dispatch-bound
// session: reference count (snapshot UNION registry), then the SAME
// route/target resolution the llama adapter's swap branch uses (the
// endpoint key here is the manager's runtime shape, which
// swapModelTargetLocked already accepts).
func (m *RuntimeManager) swapDispatchErase(ctx context.Context, sessionID string) error {
	endpointKey := m.swapDispatchEndpoint(sessionID)
	if endpointKey == "" {
		return nil
	}
	baseURL, ok := m.EndpointBaseURLForEndpoint(endpointKey)
	if !ok || baseURL == "" {
		return nil
	}
	// Reference count before erasing: another live session (sticky or
	// dispatch-bound) on the endpoint skips the erase (C4).
	var snapshot map[string]string
	m.mu.Lock()
	snapshotFn := m.swapEndpointsFn
	m.mu.Unlock()
	if snapshotFn != nil {
		snapshot = snapshotFn()
	}
	if n := m.swapDispatchOtherSessions(sessionID, endpointKey, snapshot); n > 0 {
		m.logger.Debug("teardown: skipping dispatch-registry swap erase, endpoint still in use",
			"session_id", sessionID,
			"endpoint_key", endpointKey,
			"other_sessions", n)
		return nil
	}
	// Delegate the erase itself to the llama adapter's swap branch: one
	// route template, one target resolution, one 404-fallback posture.
	lt := NewLlamaServerTeardown(m, nil, swapRunningTimeout, m.logger)
	return lt.eraseSwap(ctx, sessionID, endpointKey, baseURL)
}
