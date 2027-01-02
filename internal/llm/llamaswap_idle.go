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
//     re-arms the endpoint. The timer measures idle since the later of
//     DISPATCH and COMPLETION (completion fed by observeSwapCompletion,
//     the dispatch twin — llama-swap v277's own TTL goroutine never
//     unloads mid-request: it checks p.inflight and stamps lastUse at
//     ServeHTTP completion; this driver mirrors that completion-based
//     measurement for proxies that lack the inflight guard, so a request
//     outliving the TTL no longer gets its cache erased mid-flight by
//     MEEPT's own driver), padded by swapCompletionGrace.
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
//     snapshot misses. This fallback reference-counts the DISPATCH REGISTRY
//     only: the sticky-snapshot feed seam had no production caller and was
//     removed rather than left as a fake hook.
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

// swapCompletionGrace is the suppression window folded into the idle
// baseline: a completion that arrives just after the ticker fired must
// still push the next tick's baseline past the TTL (the already-fired
// episode is NOT undone — acceptable per design; the fresh baseline
// suppresses only the NEXT unload). Also re-arms a consumed episode: a
// completion landing after the batch deleted the state re-creates the
// entry so a still-loaded model is never treated as never-dispatched.
const swapCompletionGrace = 2 * time.Second

// swapDispatchRegistryCap bounds the dispatch registry (bughunt 2026-11-30
// H10): the map never held fewer than two rows per dispatch (session id +
// task id) and had NO eviction, so a long-lived daemon grew it without
// bound and every teardown refcount scanned all of it under
// swapDispatchMu. When an insert pushes the map past the cap, the rows
// with the OLDEST stamps are evicted (stamped rows from the current
// dispatch are never victims: they carry the newest stamps in the map).
const swapDispatchRegistryCap = 1024

// swapDispatchStaleSlack is the extra window added on top of
// (global_ttl + swapCompletionGrace) before a dispatch-registry binding
// stops counting as a live other-session in the teardown refcount
// (bughunt 2026-11-30 H10): a binding older than that bound cannot still
// be inside a served request, so refcounting over it vetoed erases
// forever after any second session ever dispatched.
const swapDispatchStaleSlack = 5 * time.Minute

// swapIdleState is the dispatch-observed idle state of one registered swap
// endpoint. modelIDs is the endpoint's full registered model-id set
// (sorted): the GLOBAL ttl unloads every one of them (llama-swap's global
// idle timer semantics). The idle baseline is max(lastRequest,
// lastCompletion) + swapCompletionGrace: the driver mirrors what the real
// llama-swap measures (idle since the last COMPLETED request — its TTL
// goroutine stamps lastUse at ServeHTTP completion and checks inflight
// before unloading), and the grace keeps a completion that lands between
// ticks from letting the following tick unload a just-used model.
type swapIdleState struct {
	modelIDs       []string
	lastRequest    time.Time
	lastCompletion time.Time
}

// idleBaselineLocked is the endpoint's idle-eligible instant: the later of
// dispatch and completion, padded by the completion grace. Caller holds
// m.mu. A zero completion (dispatch-only observations, legacy feeds) reads
// as dispatch-only: max() keeps lastRequest authoritative.
func (st *swapIdleState) idleBaseline() time.Time {
	baseline := st.lastRequest
	if st.lastCompletion.After(baseline) {
		baseline = st.lastCompletion
	}
	return baseline.Add(swapCompletionGrace)
}

// swapSessionBinding is one dispatch-time session→(endpoint, model)
// observation. The endpoint key is the RUNTIME shape (llama-cpp:<host>:<port>)
// the manager registers; erase resolution reuses TeardownBaseURL, which
// accepts both this and the resolver snapshot's host|credential shape.
// modelID is the llama-swap model key the dispatch carried (already the
// wire NAME→KEY-normalized shape the idle driver uses): teardown resolves
// the /upstream/ erase target from it (issue #202) before any
// first-registered fallback. Empty when the feed carried no model.
type swapSessionBinding struct {
	endpointKey string
	modelID     string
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
	m.swapEndpointsMu.RLock()
	_, isSwap := m.swapEndpoints[endpointKey]
	m.swapEndpointsMu.RUnlock()
	if !isSwap {
		return 0, false
	}
	// Deterministic over configs sharing the key: sorted provider ids.
	ids := make([]string, 0, len(m.configs))
	for id := range m.configs {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	ttl := time.Duration(0)
	for _, id := range ids {
		cfg := m.configs[id]
		if cfg == nil || cfg.EndpointKey != endpointKey {
			continue
		}
		if cfg.SwapGlobalTTL > 0 {
			ttl = time.Duration(cfg.SwapGlobalTTL) * time.Second
		}
		break
	}
	// Swap-ness is the registration fact (RegisterSwapEndpoint); the TTL
	// only arms the idle driver. A swap endpoint with no TTL (0 = never
	// unload) is still a live dispatch target — the issue-#202 session→
	// model teardown mapping must record against it too.
	return ttl, true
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
		// The registry has ONE mutex, swapDispatchMu, shared with both
		// readers. It is nested under m.mu here; no path ever takes
		// swapDispatchMu and then m.mu, so the order cannot invert.
		m.swapDispatchMu.Lock()
		if m.swapDispatchSess == nil {
			m.swapDispatchSess = make(map[string]swapSessionBinding)
		}
		// The dispatch feed carries the WIRE NAME (cfg.ModelID = the
		// models.json5 "name:" field, e.g. "LFM2.5-8B-A1B-Q4_K_M.gguf");
		// the registry, teardown targeting, and the idle driver all key on
		// the llama-swap KEY (e.g. "lfm-8b-q4"). Translate under m.mu via
		// the registered name->key identity map; an unknown name (no
		// mapping registered) is stored verbatim — pre-registration races
		// degrade to the legacy teardown order, never mis-target.
		if keyByID := m.swapModelNames[endpointKey]; keyByID != nil {
			if key, ok := keyByID[modelID]; ok && key != "" {
				modelID = key
			}
		}
		b := swapSessionBinding{endpointKey: endpointKey, modelID: modelID, at: now}
		if sessionID != "" {
			m.swapDispatchSess[sessionID] = b
		}
		if taskID != "" {
			m.swapDispatchSess[taskID] = b
		}
		// Bound the registry (bughunt 2026-11-30 H10): evict the oldest
		// rows when this insert pushed it past the cap. The current
		// dispatch's rows carry the newest stamps in the map, so they are
		// never eviction victims.
		if over := len(m.swapDispatchSess) - swapDispatchRegistryCap; over > 0 {
			m.evictOldestSwapDispatchLocked(over)
		}
		m.swapDispatchMu.Unlock()
	}
	m.mu.Unlock()
}

// observeSwapCompletion is the COMPLETION-time feed (the dispatch twin):
// called ONCE per chat request when the transport lane is done producing —
// success OR error — with the same identity the dispatch carried. Same
// baseURL resolution and name→key translation posture as
// observeSwapDispatch; the ONLY state it mutates is the idle driver's
// lastCompletion stamp (never the teardown registry — that is
// dispatch-fed by design). A completion arriving after the idle batch
// consumed the entry RE-CREATES it (lastCompletion=now, lastRequest kept
// zero because the episode was consumed): the max() baseline then reads
// the fresh completion, and a still-loaded model is never treated as
// never-dispatched. Best-effort like every feed in this file.
func (m *RuntimeManager) observeSwapCompletion(sessionID, taskID, _, baseURL string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return
	}
	// Endpoint resolution: byte-identical to the dispatch twin.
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
	if !isSwap || ttl <= 0 {
		m.mu.Unlock()
		return
	}
	now := time.Now()
	// The completion feed carries modelID (the WIRE NAME) but the idle
	// state is PER-ENDPOINT, not per-model — no name→key translation or
	// model tracking is needed here (unlike observeSwapDispatch, which
	// records session→model for teardown targeting). The parameter is
	// dropped in the signature accordingly.
	if m.swapIdle == nil {
		m.swapIdle = make(map[string]*swapIdleState)
	}
	if st, exists := m.swapIdle[endpointKey]; exists {
		st.lastCompletion = now
	} else {
		// Re-arm a consumed episode (or feed a completion with no prior
		// dispatch observation): lastRequest stays zero, the max() baseline
		// reads the completion alone.
		m.swapIdle[endpointKey] = &swapIdleState{lastCompletion: now}
	}
	m.armSwapIdleLocked()
	m.mu.Unlock()
}

// endpointByBaseURL resolves a provider-shaped base URL
// (http://host:port/v1) to the registered endpoint key whose base URL
// matches (bare proxy root accepted: compare host:port). Caller holds m.mu.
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
// Mid-flight races are resolved per POST (bughunt 2026-11-30 B12): between
// the claim (the delete below) and the actual unload POST, a NEW dispatch
// may have re-created the idle state with a fresh lastRequest - that
// request is in flight and its cache must NOT be erased; the unload is
// cancelled (DEBUG log) and the fresh episode re-arms normally.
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
		// claimedBaseline is the idle baseline the episode was claimed at:
		// the re-validation below compares fresh dispatch stamps against
		// it (a stamp after the baseline is a newer dispatch).
		claimedBaseline time.Time
	}
	var dueList []due
	for endpointKey, st := range m.swapIdle {
		ttl, isSwap := m.swapDispatchTTLLocked(endpointKey)
		if !isSwap || ttl <= 0 {
			continue
		}
		if now.Sub(st.idleBaseline()) >= ttl {
			dueList = append(dueList, due{
				endpointKey:     endpointKey,
				modelIDs:        st.modelIDs,
				claimedBaseline: st.idleBaseline(),
			})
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
			// B12 re-validation (bughunt 2026-11-30): re-check under m.mu
			// immediately before each unload POST. A dispatch that landed
			// after the claim re-created the idle state with a lastRequest
			// newer than the claimed baseline - that request is mid-flight,
			// so the remaining unloads are cancelled.
			m.mu.Lock()
			if st, ok := m.swapIdle[d.endpointKey]; ok && st.lastRequest.After(d.claimedBaseline) {
				m.mu.Unlock()
				m.logger.Debug("llama-swap idle unload cancelled, a newer dispatch re-armed the endpoint mid-sweep",
					"endpoint_key", d.endpointKey,
					"model_id", modelID)
				break
			}
			m.mu.Unlock()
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

// ObserveSwapCompletion is the exported COMPLETION feed (the dispatch
// twin): the daemon wires ProviderManager SetSwapCompletionFeed AND the
// single-client fallback to this so every finished chat request against a
// registered swap endpoint — success OR error — reaches
// observeSwapCompletion. Same baseURL resolution key as the dispatch feed.
func (m *RuntimeManager) ObserveSwapCompletion(sessionID, taskID, modelID, baseURL string) {
	m.observeSwapCompletion(sessionID, taskID, modelID, baseURL)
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

// swapDispatchModelForSession resolves the session's dispatch-time model id
// (issue #202): the erase target the session ACTUALLY served against, ""
// when the registry has no binding, the bound endpoint is no longer a live
// registered runtime, or the dispatch feed carried no model id. Same
// lock/live-gate posture as swapDispatchEndpoint: swapDispatchMu for the
// map read (released before m.mu), EndpointBaseURLForEndpoint for the
// live-endpoint gate (takes m.mu, never held under swapDispatchMu).
func (m *RuntimeManager) swapDispatchModelForSession(sessionID string) string {
	m.swapDispatchMu.Lock()
	b, ok := m.swapDispatchSess[sessionID]
	m.swapDispatchMu.Unlock()
	if !ok || b.modelID == "" {
		return ""
	}
	if _, ok := m.EndpointBaseURLForEndpoint(b.endpointKey); !ok {
		return ""
	}
	return b.modelID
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

// Teardown erases the bound endpoint when no OTHER dispatch-registered
// session is still bound to it. Reference-count semantics mirror
// LlamaServerTeardown.Teardown (registry-only: the sticky snapshot is not
// fed to this fallback adapter in production).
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
// live registered runtime (a stale binding claims nothing). The registry
// has ONE mutex, swapDispatchMu, shared with observeSwapDispatch's writer:
// a split-lock reader raced with map writes and could fatal the process with
// a concurrent-map error.
func (m *RuntimeManager) swapDispatchEndpoint(sessionID string) string {
	m.swapDispatchMu.Lock()
	b, ok := m.swapDispatchSess[sessionID]
	m.swapDispatchMu.Unlock()
	if !ok {
		return ""
	}
	// Live-endpoint gate: Handles must refuse endpoints that are no longer
	// registered runtimes. Called AFTER releasing the registry mutex —
	// EndpointBaseURLForEndpoint takes m.mu, and no path takes m.mu while
	// holding swapDispatchMu.
	if _, ok := m.EndpointBaseURLForEndpoint(b.endpointKey); !ok {
		return ""
	}
	return b.endpointKey
}

// swapDispatchOtherSessions counts sessions OTHER than sessionID still
// bound to endpointKey in the dispatch registry (the sticky session→endpoint
// snapshot is NOT fed to this adapter in production: its producer seam had
// no caller and was removed rather than left fake). The registry is guarded
// by swapDispatchMu, the same mutex as its writer. Staleness-aware
// (bughunt 2026-11-30 H10): a binding older than
// (swapGlobalTTL(endpointKey) + swapCompletionGrace + swapDispatchStaleSlack)
// cannot still be inside a served request - the idle driver would have
// unloaded the model long before - so it does NOT count as a live
// other-session. Without this bound, any second session ever dispatched
// vetoed every later erase forever (the stale binding is never removed:
// the registry is dispatch-fed, not end-fed).
func (m *RuntimeManager) swapDispatchOtherSessions(sessionID, endpointKey string) int {
	ttl, isSwap := m.SwapDispatchTTL(endpointKey)
	if !isSwap {
		// Not a registered swap endpoint: no erase is coming anyway.
		return 0
	}
	staleAfter := ttl + swapCompletionGrace + swapDispatchStaleSlack
	cutoff := time.Now().Add(-staleAfter)
	m.swapDispatchMu.Lock()
	defer m.swapDispatchMu.Unlock()
	n := 0
	for sid, b := range m.swapDispatchSess {
		if sid == sessionID || b.endpointKey != endpointKey {
			continue
		}
		if b.at.Before(cutoff) {
			continue // stale: cannot still be serving; not a live session
		}
		n++
	}
	return n
}

// evictOldestSwapDispatchLocked evicts count rows with the oldest stamps
// from the dispatch registry (bughunt 2026-11-30 H10). Caller holds
// swapDispatchMu.
func (m *RuntimeManager) evictOldestSwapDispatchLocked(count int) {
	for range count {
		oldestID := ""
		var oldest time.Time
		for sid, b := range m.swapDispatchSess {
			if oldestID == "" || b.at.Before(oldest) {
				oldestID = sid
				oldest = b.at
			}
		}
		if oldestID == "" {
			return
		}
		delete(m.swapDispatchSess, oldestID)
	}
}

// swapDispatchErase performs the /upstream/ erase for one dispatch-bound
// session: reference count over the dispatch registry, then the SAME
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
	// Reference count before erasing: another dispatch-bound session on
	// the endpoint skips the erase (C4 reference-count contract).
	if n := m.swapDispatchOtherSessions(sessionID, endpointKey); n > 0 {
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
