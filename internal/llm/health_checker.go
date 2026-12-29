package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// HealthChangeCallback is invoked when health state changes.
type HealthChangeCallback func(healthy bool)

// Verdict is the health checker's tri-state result (Contract 2 of the
// llama-hang-watchdog tree). It distinguishes a HUNG runtime (/health still
// answering but the inference canary failing) from the classic UNHEALTHY
// (process dead or /health failing) so operators can tell hang-restarts from
// crash-restarts.
type HealthVerdict int

const (
	VerdictHealthOK   HealthVerdict = iota // /health answering and no canary failure streak
	VerdictHealthBad                       // /health failing or process dead (existing semantics)
	VerdictHealthHung                      // /health answering but canary failing >= threshold
)

// String returns the Contract-2 wire spelling used in runtime.health bus
// payloads and log fields.
func (v HealthVerdict) String() string {
	switch v {
	case VerdictHealthOK:
		return "healthy"
	case VerdictHealthBad:
		return "unhealthy"
	case VerdictHealthHung:
		return "hung"
	default:
		return fmt.Sprintf("verdict(%d)", int(v))
	}
}

// hangRecoveryGuard is the minimum stability window after a HUNG recovery
// before a new HUNG can be declared (see hangSuppressUntil). A hung runtime
// that recovers and immediately re-hangs is re-declared after the guard plus
// a full fresh failure streak — never instantly.
const hangRecoveryGuard = 1 * time.Second

// HealthVerdictCallback is invoked on the SAME transition edges as
// HealthChangeCallback (plus the canary-driven HUNG entry / HUNG recovery
// edges), carrying the tri-state verdict and an operator-facing detail string
// (canary failure count, last canary error, endpoint key).
type HealthVerdictCallback func(v HealthVerdict, detail string)

// HealthChecker performs periodic HTTP health checks on a runtime.
type HealthChecker struct {
	config         *RuntimeConfig
	client         *http.Client
	baseURL        string
	healthy        bool
	unhealthyCount int
	// Canary lane (llama-hang-watchdog Contract 5). canaryClient is a PLAIN
	// http.Client by design: no Recorder, no Resolver, no slot gate — canary
	// probes are infrastructure, not turns, and must NEVER write an
	// llm_calls row in metrics.db (gate F9). canaryArmed is set on the first
	// /health 200 after Start (cold-load guard: no probing before the model
	// has answered healthy once). canaryFails counts CONSECUTIVE canary
	// failures and is separate from unhealthyCount (a canary failure must
	// not flip the /health verdict). canaryAccum accumulates HealthInterval
	// ticks in the single run goroutine until CanaryInterval is due.
	canaryClient *http.Client
	canaryArmed  bool
	canaryFails  int
	canaryAccum  time.Duration
	// verdict is the Contract-2 tri-state. HUNG is its own state: entering it
	// does NOT flip `healthy` (the /health lane keeps reporting truthfully);
	// the bool callback still receives exactly one false on the HUNG edge so
	// the auto-restart path fires unchanged (gate F6). lastCanaryErr carries
	// the most recent canary failure reason for the verdict detail string.
	verdict       HealthVerdict
	lastCanaryErr string
	// hangSuppressUntil is the post-recovery flap guard: after a HUNG→
	// healthy recovery, a NEW hung streak is only declared once this
	// instant has passed. Without it a flapping canary (recover, fail,
	// recover) re-declares HUNG — and re-fires the restart-driving bool
	// false — within milliseconds, producing a restart storm. Cleared by
	// Start (a fresh run re-proves everything anyway).
	hangSuppressUntil time.Time
	// runTicks is the Contract-4 liveness counter: incremented once per
	// checkOnce ENTRY. Atomic (not under mu) so RunTicks() is lock-free for
	// the manager's watchdog sampler.
	runTicks atomic.Uint64
	// probesCompleted counts COMPLETED probes (checkOnce returning, whichever
	// way it decided) for the life of the checker. RunTicks proves the run
	// goroutine is ALIVE; this counter proves it is doing WORK, which is what
	// WaitForHealthy charges its budget against: a window with fewer
	// completions than the probe cadence promised was a stalled window (the
	// host descheduled the loop), not evidence about the runtime. Atomic for
	// the same reason as runTicks.
	probesCompleted atomic.Uint64
	mu              sync.RWMutex
	stopCh          chan struct{}
	running         bool
	onHealthChange  HealthChangeCallback
	onHealthVerdict HealthVerdictCallback
	logger          *slog.Logger
	// procAlive reports whether the process this checker was created for is
	// still running. nil = the checker is not bound to a spawn (standalone CLI
	// health waits): only the endpoint is then consulted.
	procAlive func() bool
}

// NewHealthChecker creates a new health checker.
func NewHealthChecker(cfg *RuntimeConfig, baseURL string) *HealthChecker {
	return &HealthChecker{
		config: cfg,
		client: &http.Client{Timeout: cfg.HealthTimeout},
		// Plain client, deliberately NOT the daemon's LLM client: no
		// Recorder/Resolver/slot gate — see the canaryClient field comment
		// (gate F9, ledger bypass).
		canaryClient: &http.Client{Timeout: cfg.CanaryTimeout},
		baseURL:      baseURL,
		stopCh:       make(chan struct{}),
		// A checker that has not proven /health yet reports unhealthy,
		// matching the healthy=false zero state (Start re-arms to the same).
		verdict: VerdictHealthBad,
		logger:  slog.Default().With("component", "health-checker"),
	}
}

// Start begins periodic health checks in a background goroutine.
//
// The run belongs to the ENDPOINT, not to the caller's context. Every caller
// passes a short-lived context — the daemon cancels its boot context the moment
// StartAll returns (`defer cancelLlm`), the HTTP start path passes
// `r.Context()`, and RPC passes a connection-scoped context — so binding the
// run to it silently ended health monitoring seconds after boot. The run
// detaches from cancellation the same way RuntimeProcess.Start detaches the
// child; only Stop ends it (and StopAll calls Stop for every endpoint).
//
// Start is also the re-arm path. The manager stops the checker when a runtime
// stops and starts it again when the runtime restarts, and a run can end on its
// own (an older caller's context died). Any checker that is not running is
// armed fresh — verdict reset to unhealthy, failure count cleared — because
// serving the previous verdict would either fail a healthy restart (and Stop
// would then kill the process it just restarted) or report a runtime healthy
// before its socket exists. The manager's self-watchdog (Contract 4) uses this
// documented re-arm path to revive a silently stalled run.
func (h *HealthChecker) Start(ctx context.Context) {
	h.mu.Lock()
	if h.running {
		h.mu.Unlock()
		return
	}
	h.stopCh = make(chan struct{})
	h.running = true
	h.unhealthyCount = 0
	h.healthy = false
	// Canary re-arm: a (re-)started checker must re-prove /health before any
	// canary probe fires (cold-load guard across restarts).
	h.canaryArmed = false
	h.canaryFails = 0
	h.canaryAccum = 0
	h.lastCanaryErr = ""
	h.hangSuppressUntil = time.Time{}
	// Verdict re-arm: same rationale as healthy=false above — a fresh run
	// must re-prove itself before reporting anything but unhealthy.
	h.verdict = VerdictHealthBad
	stopCh := h.stopCh
	h.mu.Unlock()
	go h.run(context.WithoutCancel(ctx), stopCh)
}

func (h *HealthChecker) run(ctx context.Context, stopCh <-chan struct{}) {
	defer h.finishRun(stopCh)

	ticker := time.NewTicker(h.config.HealthInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-stopCh:
			return
		case <-ticker.C:
			h.checkOnce(stopCh)
			// Canary cadence rides the SAME run goroutine (no second
			// goroutine, so the generation guard and Stop semantics stay
			// intact): accumulate health ticks and fire when the canary
			// interval is due.
			if h.config.CanaryEnabled {
				h.mu.RLock()
				armed := h.canaryArmed
				h.mu.RUnlock()
				if armed {
					h.canaryAccum += h.config.HealthInterval
					if h.canaryAccum >= h.config.CanaryInterval {
						h.canaryAccum = 0
						h.runCanary(stopCh)
					}
				}
			}
		}
	}
}

// runCanary issues one Contract-5 inference canary probe against
// {server-root}/v1/chat/completions for the run identified by gen. Success =
// HTTP 200 AND a parseable response with a NON-EMPTY choices array; any
// transport error, timeout, non-200, unparseable body, or empty choices is
// one failure. Failures accumulate in canaryFails (SEPARATE from
// unhealthyCount — a canary failure never flips the /health verdict); a
// success resets the counter. All HTTP I/O and body parsing happen OUTSIDE
// h.mu (mutexio rule); only the counter update takes the lock, under the
// generation guard.
func (h *HealthChecker) runCanary(gen <-chan struct{}) {
	// Server-root derivation identical to checkOnce's healthURL logic.
	root := h.baseURL
	if parsed, err := url.Parse(h.baseURL); err == nil && parsed.Path != "" {
		root = fmt.Sprintf("%s://%s", parsed.Scheme, parsed.Host)
	}
	canaryURL := root + "/v1/chat/completions"

	// Model id: prefer the authoritative provider model IDs (ModelKeys,
	// populated by RegisterConfig — the same resolved ids the classifier
	// boot gate consults); fall back to the model path.
	model := h.config.ModelPath
	if len(h.config.ModelKeys) > 0 {
		model = h.config.ModelKeys[0]
	}
	body, err := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "user", "content": h.config.CanaryPrompt},
		},
		"max_tokens": 1,
		"stream":     false,
	})
	if err != nil {
		// Marshal of a static map cannot fail; treat defensively as a
		// failure without I/O.
		h.recordCanaryResult(gen, false, "canary request marshal failed")
		return
	}

	resp, err := h.canaryClient.Post(canaryURL, "application/json", bytes.NewReader(body))
	ok := false
	failDetail := ""
	if err == nil {
		var parsed struct {
			Choices []json.RawMessage `json:"choices"`
		}
		decErr := json.NewDecoder(resp.Body).Decode(&parsed)
		_ = resp.Body.Close()
		ok = resp.StatusCode == http.StatusOK && decErr == nil && len(parsed.Choices) > 0
		if !ok {
			switch {
			case resp.StatusCode != http.StatusOK:
				failDetail = fmt.Sprintf("canary http status %d", resp.StatusCode)
			case decErr != nil:
				failDetail = fmt.Sprintf("canary response unparseable: %v", decErr)
			default:
				failDetail = "canary returned empty choices"
			}
		}
		if !ok && decErr != nil {
			h.logger.Debug("canary response unparseable", "err", decErr)
		}
	} else {
		failDetail = fmt.Sprintf("canary transport error: %v", err)
		h.logger.Debug("canary probe transport error", "err", err)
	}
	h.recordCanaryResult(gen, ok, failDetail)
}

// recordCanaryResult updates the consecutive-failure counter under h.mu with
// the generation guard (a late canary from a superseded run must not write
// into the current generation). failDetail carries the failure reason for the
// verdict detail string ("" on success).
//
// HUNG transitions (Contract 2): reaching CanaryThreshold consecutive failures
// while /health still answers (h.healthy) enters VerdictHealthHung and fires the
// SAME callbacks as an unhealthy edge — the bool callback receives exactly one
// false so attemptAutoRestart runs unchanged (gate F6). A canary success
// resets the streak and, from HUNG, fires the healthy recovery edge. canaryFails
// is only ever cleared by a canary success (or Start's re-arm), never by the
// transition itself.
func (h *HealthChecker) recordCanaryResult(gen <-chan struct{}, ok bool, failDetail string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopCh != gen {
		return
	}
	if ok {
		h.canaryFails = 0
		h.lastCanaryErr = ""
		if h.healthy && h.verdict == VerdictHealthHung {
			// Recovery from HUNG: the canary streak is cleared and /health
			// has been answering all along (HUNG never flipped h.healthy),
			// so the runtime is healthy again. Fires the healthy verdict
			// edge; the bool callback already saw its single false on HUNG
			// entry and must not see a second, spurious true here (gate F6
			// pins the exact bool counts). Arm the post-recovery flap
			// guard: a fresh HUNG streak only re-declares after the window
			// (prevents restart storms on a flapping canary).
			h.verdict = VerdictHealthOK
			h.hangSuppressUntil = time.Now().Add(hangRecoveryGuard)
			h.logger.Info("Runtime recovered from hung state",
				"endpoint_key", h.config.EndpointKey)
			h.fireCallbacksLocked(false, VerdictHealthOK)
		}
		return
	}
	h.canaryFails++
	h.lastCanaryErr = failDetail
	if h.config.CanaryThreshold <= 0 || h.canaryFails < h.config.CanaryThreshold {
		return
	}
	if time.Now().Before(h.hangSuppressUntil) {
		// Post-recovery flap guard: the streak keeps counting (so HUNG
		// declares on the first failure after the window expires) but no
		// transition fires inside the window.
		return
	}
	h.logger.Warn("canary probe failing at threshold",
		"consecutive_failures", h.canaryFails,
		"threshold", h.config.CanaryThreshold)
	if h.healthy && h.verdict != VerdictHealthHung {
		// /health answering but inference dead: HUNG (Contract 2). h.healthy
		// is deliberately NOT flipped — HUNG is its own state, and the bool
		// false below is the single restart-driving edge (gate F6).
		h.verdict = VerdictHealthHung
		h.logger.Error("Runtime hung: /health answering but inference canary failing",
			"endpoint_key", h.config.EndpointKey,
			"consecutive_failures", h.canaryFails,
			"last_canary_error", h.lastCanaryErr)
		h.fireCallbacksLocked(true, VerdictHealthHung)
	}
}

// fireCallbacksLocked dispatches the bool + verdict callbacks for a
// canary-driven edge (HUNG entry / HUNG recovery) that does not go through
// notifyTransition's h.healthy flip. Caller holds h.mu; callbacks run in their
// own goroutines (the exact `go cb(...)` shape notifyTransition uses), so no
// callback code ever executes under the lock. fireBool=false suppresses the
// bool callback (recovery edge: h.healthy never changed, so the legacy
// callback must not see a transition it would have missed before this tree).
func (h *HealthChecker) fireCallbacksLocked(fireBool bool, v HealthVerdict) {
	detail := h.verdictDetailLocked()
	if fireBool && h.onHealthChange != nil {
		cb := h.onHealthChange
		go cb(false)
	}
	if h.onHealthVerdict != nil {
		vcb := h.onHealthVerdict
		go vcb(v, detail)
	}
}

// verdictDetailLocked builds the operator-facing detail string carried by the
// verdict callback (canary failure count, last canary error, endpoint key).
// Caller holds h.mu (at least for reading).
func (h *HealthChecker) verdictDetailLocked() string {
	return fmt.Sprintf("endpoint_key=%q canary_fails=%d last_canary_error=%q",
		h.config.EndpointKey, h.canaryFails, h.lastCanaryErr)
}

// finishRun is a run goroutine's exit path. It clears the running flag ONLY
// when the run it belongs to is still the active one — the generation guard,
// mirroring checkOnce. A SUPERSEDED goroutine (Stop→Start re-armed a new run
// before this one noticed) must not clear the active run's flag: doing so makes
// Stop a no-op for that run (so it can never be stopped, StopAll included) and
// lets further Starts arm concurrent, unstoppable runs (audit finding F60).
func (h *HealthChecker) finishRun(stopCh <-chan struct{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopCh == stopCh {
		h.running = false
	}
}

// SetProcessAliveProbe binds the checker to the process the endpoint belongs
// to. Without a probe, a foreign listener on the endpoint port answers /health
// with 200 and the runtime is reported healthy forever, even when the child we
// spawned died at bind time. With a probe, a dead child is unhealthy no matter
// what the endpoint says.
func (h *HealthChecker) SetProcessAliveProbe(fn func() bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.procAlive = fn
}

// processAlive reports the bound process-alive probe's answer — the manager
// watchdog's Contract-4 precondition (a stall only counts while the watched
// process is alive). A checker not bound to a spawn reports false: there is no
// process whose hung checker would be worth re-arming. The probe is invoked
// OUTSIDE h.mu because it takes the RuntimeProcess mutex (lock-order rule).
func (h *HealthChecker) processAlive() bool {
	h.mu.RLock()
	probe := h.procAlive
	h.mu.RUnlock()
	if probe == nil {
		return false
	}
	return probe()
}

// RunTicks returns the checker-liveness counter (Contract 4): incremented once
// per checkOnce entry, monotonic for the life of the checker. The manager's
// self-watchdog samples it to prove the run goroutine is still advancing.
func (h *HealthChecker) RunTicks() uint64 {
	return h.runTicks.Load()
}

// HealthVerdictNow returns the current tri-state verdict (Contract 2).
func (h *HealthChecker) HealthVerdictNow() HealthVerdict {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.verdict
}

// checkOnce performs one health check for the run identified by gen (its stop
// channel). A check that began before Stop or before a re-arm must not write its
// verdict into the current generation: the process it measured may already be
// gone, and a late "healthy" from the previous generation is exactly the
// false-healthy report the process probe exists to prevent.
func (h *HealthChecker) checkOnce(gen <-chan struct{}) {
	// Completion tick: the probe finished (whichever way it decided, and even
	// when the generation guard below discards its verdict). WaitForHealthy
	// measures probe-loop throughput with this, never with entry (a probe
	// blocked in I/O has entered but has not answered anything yet).
	defer h.probesCompleted.Add(1)

	// Liveness tick (Contract 4). Incremented at ENTRY — before the
	// generation guard below — because a superseded run's tick still proves
	// its goroutine is alive, which is exactly what the manager's watchdog
	// samples; gating the tick on the current generation would under-count
	// liveness during Stop→Start re-arms.
	h.runTicks.Add(1)

	h.mu.RLock()
	wasHealthy := h.healthy
	h.mu.RUnlock()

	// Perform HTTP check outside the lock to avoid blocking IsHealthy() calls.
	// Construct the health check URL from the server root, not the API base URL.
	// This handles cases where baseURL is "http://host:port/v1" but the health
	// endpoint is at "http://host:port/health".
	healthURL := h.baseURL + h.config.HealthEndpoint
	if parsed, err := url.Parse(h.baseURL); err == nil && parsed.Path != "" {
		// baseURL has a path component (e.g., /v1), strip it and use server root
		healthURL = fmt.Sprintf("%s://%s%s", parsed.Scheme, parsed.Host, h.config.HealthEndpoint)
	}
	resp, err := h.client.Get(healthURL)

	// Read status code and close the body before acquiring the lock so that
	// no I/O happens while the mutex is held (CLAUDE.md mutex-scope rule).
	statusOK := false
	if err == nil {
		statusOK = resp.StatusCode == http.StatusOK
		_ = resp.Body.Close()
	}

	// Snapshot the process probe under the read lock and run it OUTSIDE the
	// lock: the probe takes the RuntimeProcess mutex, so calling it under h.mu
	// would invert the lock order.
	h.mu.RLock()
	probe := h.procAlive
	h.mu.RUnlock()
	procDead := probe != nil && !probe()

	h.mu.Lock()
	defer h.mu.Unlock()

	// Generation guard: see checkOnce's doc comment.
	if h.stopCh != gen {
		return
	}

	if procDead {
		h.unhealthyCount++
		if h.unhealthyCount >= h.config.HealthThreshold {
			h.healthy = false
			h.verdict = VerdictHealthBad
		}
		h.notifyTransition(wasHealthy)
		return
	}

	if err != nil {
		h.unhealthyCount++
		if h.unhealthyCount >= h.config.HealthThreshold {
			h.healthy = false
			h.verdict = VerdictHealthBad
		}
		h.notifyTransition(wasHealthy)
		return
	}

	if statusOK {
		h.unhealthyCount = 0
		h.healthy = true
		// HUNG is owned by the canary lane: an answering /health must not
		// clear it (only a canary success can), otherwise the verdict would
		// oscillate on every health tick while inference stays dead.
		if h.verdict != VerdictHealthHung {
			h.verdict = VerdictHealthOK
		}
		// Cold-load guard release: the first /health 200 since (re-)arm
		// arms the canary lane. The existing /health verdict logic above is
		// unchanged; canary failures count separately (canaryFails).
		if h.config.CanaryEnabled {
			h.canaryArmed = true
		}
	} else {
		h.unhealthyCount++
		if h.unhealthyCount >= h.config.HealthThreshold {
			h.healthy = false
			h.verdict = VerdictHealthBad
		}
	}
	h.notifyTransition(wasHealthy)
}

func (h *HealthChecker) notifyTransition(wasHealthy bool) {
	if wasHealthy == h.healthy {
		return
	}
	if h.healthy {
		h.logger.Info("Runtime became healthy")
	} else {
		h.logger.Warn("Runtime became unhealthy", "consecutive_failures", h.unhealthyCount)
	}
	// The verdict callback fires on the SAME edges as the bool callback
	// (Contract 3), with the current verdict + detail snapshot taken under
	// the lock; both are dispatched as goroutines so no callback runs under
	// h.mu.
	verdict := h.verdict
	detail := h.verdictDetailLocked()
	if h.onHealthChange != nil {
		cb := h.onHealthChange
		go cb(h.healthy)
	}
	if h.onHealthVerdict != nil {
		vcb := h.onHealthVerdict
		go vcb(verdict, detail)
	}
}

// Stop stops the health checker. Idempotent, and safe against the run goroutine
// exiting on its own: it closes the channel of the run this checker believes is
// active.
//
// It gates on the CHANNEL, not on the running flag: a superseded goroutine can
// never leave a newer run's channel here (finishRun's generation guard), so
// whatever h.stopCh names is either the live run or an already-exited one, and
// closing it is safe either way — no run ever closes its own channel. Gating on
// the flag instead (the old behaviour) made Stop a no-op for a run whose flag a
// stale goroutine had cleared, leaving it live and unstoppable (finding F60).
func (h *HealthChecker) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.stopCh == nil {
		return
	}
	close(h.stopCh) //nolint:channil // nil is the idempotence sentinel; all mutation under h.mu
	// The nil above is deliberate: Stop is idempotent, every stopCh mutation
	// happens under h.mu, and no sender selects on a nil channel (Start
	// installs a fresh one).
	h.stopCh = nil
	h.running = false
}

// DisableCanary turns the inference canary off on this checker instance
// (bughunt 2026-11-30 H12 test seam). Test harnesses that stand in for a
// real model server answer /health but not chat completions, so the canary
// would drive the verdict to HUNG and mask the /health behavior under test.
// Production checkers are constructed by RegisterConfig/ValidateAndNormalize,
// which resolve the canary from config; they never call this.
func (h *HealthChecker) DisableCanary() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.config.CanaryEnabled = false
}

// OnHealthChange sets a callback invoked on health state transitions.
func (h *HealthChecker) OnHealthChange(cb HealthChangeCallback) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onHealthChange = cb
}

// OnHealthVerdict sets a callback invoked on the same transition edges as
// OnHealthChange (Contract 3), carrying the tri-state verdict and an
// operator-facing detail string. Nil-safe (a nil callback is simply never
// fired); callbacks run in their own goroutine, never under h.mu.
func (h *HealthChecker) OnHealthVerdict(cb HealthVerdictCallback) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onHealthVerdict = cb
}

// IsHealthy returns true if the runtime is considered healthy based on recent checks.
func (h *HealthChecker) IsHealthy() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.healthy
}

// Stall tolerance for WaitForHealthy (see the method doc).
const (
	// healthWaitPollInterval is how often the wait samples the verdict.
	healthWaitPollInterval = 500 * time.Millisecond
	// healthWaitStallFactor caps the DEADLINE's extension for a visibly
	// stalled probe loop. Without a cap, "credit stalled time" would be an
	// unbounded wait; with it, a runtime that never answers is still declared
	// unhealthy in bounded time (at most this multiple of the configured
	// window, plus whatever a frozen process needs to notice the cap).
	healthWaitStallFactor = 2
)

// WaitForHealthy blocks until the runtime becomes healthy or the budget is
// exhausted.
//
// The budget is charged against the checker's PROBE LOOP, not against raw
// wall time. A wall-clock deadline cannot tell a dead runtime from a live one
// whose probe loop the host descheduled: both just produce "no healthy
// verdict yet", and under load (a parallel test sweep, a busy daemon host)
// the wall clock declared LIVE runtimes unhealthy — StartAll, the F-D8
// classifier gate and `meept runtime start` all consume this wait, so the
// false verdict failed boot, and classifier_boot_fail_fast then exited the
// daemon.
//
// So each accounting window (>= 2 probe intervals) in which the run goroutine
// COMPLETED fewer probes than its cadence promised is credited back to the
// deadline: the gap between scheduled probes is stalled time, not evidence
// about the endpoint. One probe of slack absorbs ticker alignment, so a
// runtime whose loop runs at its nominal cadence is never credited. A
// genuinely dead endpoint keeps the loop running — a refused connection
// returns immediately, and a probe against a black-holed port completes on
// its own timeout — so a dead runtime earns no credit and the nominal budget
// still decides.
//
// The deadline itself is capped at healthWaitStallFactor x timeout: the
// tolerance buys a stalled host a second chance, it never turns the wait into
// an unbounded one. A budget shorter than two probe intervals earns no credit
// (there is no whole window to judge) and expires exactly as before.
func (h *HealthChecker) WaitForHealthy(ctx context.Context, timeout time.Duration) error {
	start := time.Now()
	deadline := start.Add(timeout)
	hardDeadline := start.Add(timeout * healthWaitStallFactor)

	interval := h.config.HealthInterval
	if interval <= 0 {
		interval = healthWaitPollInterval
	}
	stallWindow := 2 * interval
	if stallWindow < healthWaitPollInterval {
		stallWindow = healthWaitPollInterval
	}

	completedAtStart := h.probesCompleted.Load()
	accountedAt := start
	accountedProbes := completedAtStart

	for {
		// Ask the verdict FIRST: a probe that completed just before the
		// deadline is a success, never a timeout.
		if h.IsHealthy() {
			return nil
		}
		now := time.Now()
		if window := now.Sub(accountedAt); window >= stallWindow {
			// Charge the window only when the loop under-delivered. done+1
			// allows one completed probe of ticker-alignment slack, so a
			// dead endpoint's full-cadence completions are always charged.
			done := h.probesCompleted.Load() - accountedProbes
			if expected := uint64(window / interval); done+1 < expected {
				if deadline = deadline.Add(window); deadline.After(hardDeadline) {
					deadline = hardDeadline
				}
				h.logger.Debug("Health wait crediting a stalled probe window",
					"endpoint_key", h.config.EndpointKey,
					"window", window,
					"probes_completed", done,
					"probes_expected", expected,
					"deadline_in", time.Until(deadline).Round(time.Millisecond))
			}
			accountedAt = now
			accountedProbes = h.probesCompleted.Load()
		}
		if !now.Before(deadline) {
			return fmt.Errorf(
				"timeout waiting for runtime to become healthy (waited %v, budget %v, stall cap %v; %d probes completed since the wait began)",
				time.Since(start).Round(time.Millisecond), timeout, hardDeadline.Sub(start),
				h.probesCompleted.Load()-completedAtStart)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(healthWaitPollInterval):
		}
	}
}
