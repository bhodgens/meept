package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// MetricsRecorder records runtime-related metrics.
type MetricsRecorder interface {
	RecordRuntimeHealth(providerID string, healthy bool)
	RecordRuntimeSpawn(providerID string, duration time.Duration, success bool)
	RecordRuntimeRestart(providerID string, attempt int, success bool)
}

// restartState tracks auto-restart attempts for an endpoint.
type restartState struct {
	attempts    int
	lastRestart time.Time
	lastFailure time.Time
}

// watchdogInterval is the self-watchdog cadence (Contract 4): how often the
// manager samples every live checker's RunTicks counter to prove the health
// run goroutine is still advancing.
const watchdogInterval = 60 * time.Second

// watchdogSample is the last RunTicks observation for one endpoint, kept in a
// small map under m.mu. A stall is "no advance across 2 consecutive samples".
type watchdogSample struct {
	ticks uint64
	last  time.Time
}

// endpointProcess bundles together the shared process and associated state for
// a single (runtime, host, port) endpoint.
type endpointProcess struct {
	cfg        *RuntimeConfig
	proc       *RuntimeProcess
	hc         *HealthChecker
	rs         *restartState
	procLogger *ProcessLogger
	// providerID -> set of modelKeys registered against this endpoint.
	providers map[string]map[string]struct{}
	// ownerProvider is the first registrant that declared this endpoint's
	// spawn config (the provider whose cfg seeded the endpointProcess at
	// first registration, issue #216 attribution fix). Empty when unknown
	// (e.g. endpoints adopted without a registering provider).
	ownerProvider string
}

// RuntimeManager manages local LLM runtime lifecycle. Processes are shared by
// endpoint key (runtime:host:port); each registered provider contributes models
// and per-model loggers but the subprocess is spawned/stopped once per endpoint.
type RuntimeManager struct {
	mu               sync.Mutex
	configs          map[string]*RuntimeConfig
	endpoints        map[string]*endpointProcess
	providerEndpoint map[string]string                  // providerID -> endpointKey
	modelLoggers     map[string]map[string]*ModelLogger // endpointKey -> modelKey -> logger
	logger           *slog.Logger
	metrics          MetricsRecorder
	inUseModels      map[string]struct{}
	shutdown         bool
	// llama-swap runtime feeds (llama-swap-runtime 03-verification/01):
	// dispatch-observed idle state per registered swap endpoint key, the
	// idle ticker's primitives, and the dispatch-fed endpoint/session
	// registry the teardown coordinator consults when the sticky snapshot
	// has no row. All inert unless the daemon wires the dispatch observer.
	swapIdle         map[string]*swapIdleState
	swapIdleStop     chan struct{}
	swapIdleOnce     sync.Once
	swapModelNames   map[string]map[string]string
	swapDispatchMu   sync.Mutex
	swapDispatchBase map[string]string
	swapDispatchSess map[string]swapSessionBinding
	// swapEndpoints marks endpoint keys that are the llama-swap proxy
	// (llama-swap-runtime C7). Per-manager, not process-global: a
	// process-global marker let a test's ephemeral httptest host:port leak
	// into a later test whose server reused the same port, silently
	// routing its direct llama-server erase into the swap branch. The
	// daemon owns exactly one RuntimeManager, so per-manager is identical
	// to process-wide there. swapEndpointsMu is a separate mutex from m.mu
	// so the marker can be read while m.mu is held (IsSwapEndpoint call
	// sites); the only nesting order is m.mu -> swapEndpointsMu.
	swapEndpointsMu sync.RWMutex
	swapEndpoints   map[string]struct{}
	// sweepSignal sends a signal to a runtime pid during the startup orphan
	// sweep. Production sends to the process group; tests inject a recorder so
	// the sweep never signals a real pid.
	sweepSignal runtimeSignaler
	// kvRewind is the injected [llm.kv_rewind] config (context-engineering
	// branch 06 leaf 01, C9). Nil or disabled => RewindAndWarm is a no-op
	// with ZERO HTTP traffic. onRewind is the optional rewind callback,
	// fired on success AND error paths, read under m.mu, invoked outside it.
	kvRewind *KVRewindConfig
	onRewind func(endpointKey string, err error)
	// sweepLister lists the process table for the orphan sweep. Tests inject a
	// fake so no real process table is read.
	sweepLister RuntimeProcLister
	// healthPublish is the optional bus seam for Contract-2 runtime.health
	// events (llama-hang-watchdog tree). The manager has NO bus dependency of
	// its own; the daemon wires this setter to a raw bus Publish closure.
	// nil = publishing disabled (events are simply not emitted).
	healthPublish func(topic string, payload map[string]any)
	// hangCounts is the in-package hang-restart counter (Contract 3's
	// metrics surface, kept per endpoint under m.mu — smaller diff than a
	// new internal/metrics column; see plan Deviations). Plain uint64 under
	// the mutex (not atomic: mutexio flags atomic loads under a lock, and
	// every access is already serialized by m.mu).
	hangCounts map[string]uint64
	// hungEndpoints remembers which endpoints last published a hung verdict,
	// so the healthy recovery event is published only after a hang.
	hungEndpoints map[string]struct{}
	// watchdogSamples holds the self-watchdog's last RunTicks sample per
	// endpoint (Contract 4); watchdogStop/watchdogActive manage the single
	// watchdog goroutine started by StartAll and stopped by StopAll.
	watchdogSamples map[string]watchdogSample
	watchdogStop    chan struct{}
	watchdogActive  bool
	// pendingSwapLocal is the pulled-GGUF queue for llama-swap mode (F10):
	// records pulled while the swap proxy is active, folded into the next
	// Generate+Write cycle instead of spawning a direct llama-server.
	pendingSwapLocal []ModelRecord
}

// runtimeSignaler delivers a signal to a runtime process id.
type runtimeSignaler func(pid int, sig syscall.Signal) error

// NewRuntimeManager creates a new manager.
func NewRuntimeManager(logger *slog.Logger) *RuntimeManager {
	if logger == nil {
		logger = slog.Default()
	}
	return &RuntimeManager{
		configs:          make(map[string]*RuntimeConfig),
		endpoints:        make(map[string]*endpointProcess),
		providerEndpoint: make(map[string]string),
		modelLoggers:     make(map[string]map[string]*ModelLogger),
		logger:           logger,
		sweepSignal:      killProcessGroupPID,
		sweepLister:      ListRuntimeProcesses,
		hangCounts:       make(map[string]uint64),
		hungEndpoints:    make(map[string]struct{}),
		watchdogSamples:  make(map[string]watchdogSample),
		swapDispatchBase: make(map[string]string),
		swapDispatchSess: make(map[string]swapSessionBinding),
		swapModelNames:   make(map[string]map[string]string),
		swapEndpoints:    make(map[string]struct{}),
	}
}

// SetHealthEventPublisher wires the optional bus seam for Contract-2
// runtime.health events (llama-hang-watchdog tree). The daemon passes a
// closure around its raw bus Publish; the manager itself stays bus-free.
// Nil-safe: publishing stays disabled until a non-nil publisher is set, and
// every publish site no-ops while it is nil.
func (m *RuntimeManager) SetHealthEventPublisher(fn func(topic string, payload map[string]any)) {
	if fn == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.healthPublish = fn
}

// HangRestartCount returns the number of HUNG verdicts observed for an
// endpoint (Contract 3's hang counter; in-package atomic — see the
// hangCounts field comment).
func (m *RuntimeManager) HangRestartCount(endpointKey string) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hangCounts[endpointKey]
}

// SetMetricsRecorder sets the metrics recorder for runtime events.
func (m *RuntimeManager) SetMetricsRecorder(rec MetricsRecorder) {
	if rec == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.metrics = rec
}

// SetModelsInUse sets the in-use set used by StartAll to gate spawning.
func (m *RuntimeManager) SetModelsInUse(set map[string]struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inUseModels = set
}

// RegisterConfig registers a runtime configuration. If the endpoint key
// (cfg.EndpointKey or derived from baseURL) already exists, this provider's
// models are merged into the existing process; spawn_command on the first
// registration wins. Per-model loggers are opened and a `register` event is
// logged for each model key.
//
// Model identity resolution: the in-use gate and per-model loggers key on the
// provider's real model IDs (cfg.ModelKeys when populated by the caller).
// When cfg.ModelKeys is empty (legacy callers), it falls back to the
// cfg.ModelPaths map keys — for legacy single-model configs synthesized under
// the "default" key, this means the gate will look for "<provider>/default"
// unless the daemon pre-populates ModelKeys from the provider's models map.
func (m *RuntimeManager) RegisterConfig(providerID string, cfg *RuntimeConfig, baseURL string) error {
	if cfg == nil {
		return fmt.Errorf("nil runtime config for provider %s", providerID)
	}
	endpointKey := cfg.EndpointKey
	if endpointKey == "" {
		endpointKey = ComputeEndpointKey(string(cfg.Type), baseURL)
		cfg.EndpointKey = endpointKey
	}
	// Remember the resolved base URL: the duplicate-spawn pre-check in
	// RuntimeProcess.Start probes this address before spawning.
	cfg.BaseURL = baseURL

	// Canary default re-resolution (llama-hang-watchdog plan delta, leaf-01
	// review F1): ValidateAndNormalize only sees the lifecycle block, where
	// health_check.endpoint is typically the RELATIVE "/health" — the
	// loopback check resolves false there and the canary would default OFF
	// in real deployments. Here the absolute baseURL is known: for the
	// absent-enabled case only (never an explicit true/false), re-resolve
	// CanaryEnabled from it. Guarded on CanaryThreshold > 0 so hand-built
	// literal configs (tests, CLI paths) that never went through
	// ValidateAndNormalize keep canary disabled.
	if !cfg.CanaryEnabledExplicit && !cfg.CanaryEnabled && cfg.CanaryThreshold > 0 {
		cfg.CanaryEnabled = IsLoopbackBaseURL(baseURL)
	}

	// Resolve the authoritative model-key list. Prefer cfg.ModelKeys (set by
	// the daemon from the provider's models map). Fall back to ModelPaths keys
	// for legacy callers. Without this, a legacy single-model config (whose
	// ModelPaths only has the synthetic "default" key) would never match the
	// in-use set built from the real "provider/<model-id>" references.
	modelKeys := cfg.ModelKeys
	if len(modelKeys) == 0 {
		modelKeys = make([]string, 0, len(cfg.ModelPaths))
		for k := range cfg.ModelPaths {
			modelKeys = append(modelKeys, k)
		}
		sort.Strings(modelKeys)
	}
	cfg.ModelKeys = modelKeys

	m.mu.Lock()
	// Always store the per-provider config and endpoint mapping.
	m.configs[providerID] = cfg
	m.providerEndpoint[providerID] = endpointKey

	// Resolve host/port for process logger naming.
	host, port := hostPortFromBaseURL(baseURL)

	// Open per-model loggers for this provider's declared models.
	loggerMap, ok := m.modelLoggers[endpointKey]
	if !ok {
		loggerMap = make(map[string]*ModelLogger)
		m.modelLoggers[endpointKey] = loggerMap
	}
	m.mu.Unlock()

	for _, modelKey := range modelKeys {
		// Don't re-open an existing logger for the same endpoint+model.
		m.mu.Lock()
		_, exists := loggerMap[modelKey]
		m.mu.Unlock()
		if exists {
			continue
		}
		ml, mlErr := OpenModelLogger(providerID, modelKey)
		if mlErr != nil {
			m.logger.Warn("Failed to open per-model log; falling back to stderr",
				"provider", providerID, "model", modelKey, "error", mlErr)
		}
		ml.Log("register", slog.String("model_path", cfg.ModelPaths[modelKey]))
		m.mu.Lock()
		loggerMap[modelKey] = ml
		m.mu.Unlock()
	}

	m.mu.Lock()
	ep, exists := m.endpoints[endpointKey]
	if !exists {
		// First registration for this endpoint: create process + health checker.
		proc := NewRuntimeProcess(cfg)
		hc := NewHealthChecker(cfg, baseURL)
		// Bind the checker to the spawned process: an endpoint answered by a
		// foreign listener must not read as healthy for a dead child.
		hc.SetProcessAliveProbe(proc.IsRunning)
		ep = &endpointProcess{
			cfg:           cfg,
			proc:          proc,
			hc:            hc,
			providers:     map[string]map[string]struct{}{providerID: setOf(modelKeys)},
			ownerProvider: providerID,
		}
		m.endpoints[endpointKey] = ep
		if cfg.RestartEnabled {
			ep.rs = &restartState{}
		}
		// Wire health callback for auto-restart + per-model fan-out.
		hc.OnHealthChange(m.makeHealthCallback(endpointKey))
		// Verdict callback (Contract 3): bus events + hang counter. The
		// bool callback above remains the ONLY restart driver.
		hc.OnHealthVerdict(m.makeHealthVerdictCallback(endpointKey))

		m.logger.Info("Registered runtime config",
			"provider", providerID,
			"endpoint_key", endpointKey,
			"runtime", cfg.Type,
			"auto_restart", cfg.RestartEnabled)
		m.mu.Unlock()
		return nil
	}

	// Merge into existing endpoint.
	m.mergeProviderLocked(ep, providerID, cfg, modelKeys)
	needProcessLogger := ep.procLogger == nil
	m.mu.Unlock()

	// Open process logger outside the lock (file I/O).
	if needProcessLogger {
		pl, plErr := OpenProcessLogger(host, port)
		if plErr != nil {
			m.logger.Warn("Failed to open per-process log; falling back to stderr",
				"endpoint_key", endpointKey, "error", plErr)
		}
		if pl != nil {
			var dupLogger *ProcessLogger
			m.mu.Lock()
			if ep.procLogger == nil {
				ep.procLogger = pl
			} else {
				dupLogger = pl
			}
			m.mu.Unlock()
			if dupLogger != nil {
				_ = dupLogger.Close()
			}
		}
	}

	m.logger.Info("Merged runtime config into existing endpoint",
		"provider", providerID,
		"endpoint_key", endpointKey,
		"runtime", cfg.Type)
	return nil
}

func (m *RuntimeManager) mergeProviderLocked(ep *endpointProcess, providerID string, cfg *RuntimeConfig, modelKeys []string) {
	// Warn if spawn_command differs from the stored one (first wins).
	if len(ep.cfg.SpawnCommand) > 0 && len(cfg.SpawnCommand) > 0 && !sliceEqual(ep.cfg.SpawnCommand, cfg.SpawnCommand) {
		m.logger.Warn("Conflicting spawn_command for shared endpoint; keeping the first",
			"provider", providerID,
			"existing", ep.cfg.SpawnCommand,
			"new", cfg.SpawnCommand)
	}
	// Warn when a later provider's pid_file differs from the first
	// registration's (the first one wins; the record is kept for operator
	// diagnosis — never silently discarded, issue #216).
	if ep.cfg.PIDFile != "" && cfg.PIDFile != "" && ep.cfg.PIDFile != cfg.PIDFile {
		m.logger.Warn("Conflicting pid_file for shared endpoint; keeping the first",
			"provider", providerID,
			"existing", ep.cfg.PIDFile,
			"new", cfg.PIDFile)
	}

	if _, ok := ep.providers[providerID]; !ok {
		ep.providers[providerID] = make(map[string]struct{})
	}
	for _, k := range modelKeys {
		ep.providers[providerID][k] = struct{}{}
	}
}

// makeHealthCallback returns a HealthChangeCallback that fans out health
// transitions to per-model loggers on the endpoint and triggers auto-restart
// when enabled.
func (m *RuntimeManager) makeHealthCallback(endpointKey string) HealthChangeCallback {
	return func(healthy bool) {
		m.logToEndpoint(endpointKey, "health_transition", slog.Bool("healthy", healthy))
		if !healthy {
			go m.attemptAutoRestart(endpointKey)
			return
		}
		// Reset failure count after sustained healthy period.
		m.mu.Lock()
		defer m.mu.Unlock()
		ep, ok := m.endpoints[endpointKey]
		if !ok || ep.rs == nil || ep.cfg == nil {
			return
		}
		if !ep.rs.lastFailure.IsZero() && time.Since(ep.rs.lastFailure) > ep.cfg.RestartResetAfter {
			ep.rs.attempts = 0
		}
	}
}

// logToEndpoint fans out an event to every per-model logger on the endpoint.
func (m *RuntimeManager) logToEndpoint(endpointKey, event string, kv ...any) {
	m.mu.Lock()
	loggerMap, ok := m.modelLoggers[endpointKey]
	if !ok {
		m.mu.Unlock()
		return
	}
	loggers := make([]*ModelLogger, 0, len(loggerMap))
	for _, ml := range loggerMap {
		loggers = append(loggers, ml)
	}
	m.mu.Unlock()
	for _, ml := range loggers {
		ml.Log(event, kv...)
	}
}

// makeHealthVerdictCallback builds the Contract-3 verdict callback: on a HUNG
// verdict it increments the endpoint's hang counter and publishes a
// runtime.health bus event (verdict=hung); on the healthy recovery after a
// hang it publishes verdict=healthy. The restart path is NOT here — the bool
// callback (makeHealthCallback) keeps driving attemptAutoRestart unchanged.
func (m *RuntimeManager) makeHealthVerdictCallback(endpointKey string) HealthVerdictCallback {
	return func(v HealthVerdict, detail string) {
		switch v {
		case VerdictHealthHung:
			m.mu.Lock()
			m.hangCounts[endpointKey]++
			m.hungEndpoints[endpointKey] = struct{}{}
			m.mu.Unlock()
			m.logToEndpoint(endpointKey, "runtime_hung", slog.String("detail", detail))
			m.publishHealthEvent(endpointKey, "hung", detail)
		case VerdictHealthOK:
			m.mu.Lock()
			_, wasHung := m.hungEndpoints[endpointKey]
			if wasHung {
				delete(m.hungEndpoints, endpointKey)
			}
			m.mu.Unlock()
			if wasHung {
				m.logToEndpoint(endpointKey, "runtime_hung_recovered", slog.String("detail", detail))
				m.publishHealthEvent(endpointKey, "healthy", detail)
			}
		case VerdictHealthBad:
			// The bool callback already logs/fans out the unhealthy
			// transition; no extra bus event here keeps the crash path
			// byte-identical (the watchdog re-arm publishes its own).
		}
	}
}

// publishHealthEvent emits the Contract-2 runtime.health bus event (raw
// Publish via the optional SetHealthEventPublisher seam; payload keys exactly
// endpoint_key/verdict/model/detail/ts). Nil-safe: no publisher wired = no-op.
// No lock is held across the publish call itself.
func (m *RuntimeManager) publishHealthEvent(endpointKey, verdict, detail string) {
	m.mu.Lock()
	pub := m.healthPublish
	model := ""
	for pid, ek := range m.providerEndpoint {
		if ek == endpointKey {
			if cfg, ok := m.configs[pid]; ok && cfg.ModelPath != "" {
				model = cfg.ModelPath
			}
			break
		}
	}
	m.mu.Unlock()
	if pub == nil {
		return
	}
	pub("runtime.health", map[string]any{
		"endpoint_key": endpointKey,
		"verdict":      verdict,
		"model":        model,
		"detail":       detail,
		"ts":           time.Now().Unix(),
	})
}

// startWatchdogLocked arms the single self-watchdog goroutine (Contract 4).
// Caller holds m.mu. Idempotent: repeated StartAll calls keep one goroutine.
func (m *RuntimeManager) startWatchdogLocked() {
	if m.watchdogActive {
		return
	}
	stopCh := make(chan struct{})
	m.watchdogStop = stopCh
	m.watchdogActive = true
	go func() {
		ticker := time.NewTicker(watchdogInterval)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				m.watchdogTickOnce(time.Now())
			}
		}
	}()
}

// stopWatchdogLocked stops the self-watchdog goroutine. Caller holds m.mu.
func (m *RuntimeManager) stopWatchdogLocked() {
	if !m.watchdogActive {
		return
	}
	close(m.watchdogStop)
	m.watchdogStop = nil
	m.watchdogActive = false
}

// watchdogTickOnce runs ONE self-watchdog sample cycle (Contract 4; the gate
// test drives this seam directly instead of waiting on the 60s ticker). For
// every endpoint with a live registered checker: sample RunTicks(); when the
// counter has not advanced across 2 consecutive samples AND the checker's
// process-alive probe says the runtime is alive AND the checker should be
// running but is not ticking, log ERROR "health run stalled", re-arm via
// hc.Start(context.Background()) (its documented re-arm path), and publish a
// runtime.health verdict=unhealthy detail="watchdog re-arm" event.
//
// Locking: sample state lives in a map under m.mu, but every potentially
// blocking call (RunTicks is atomic; processAlive takes the RuntimeProcess
// mutex; Start spawns a goroutine; publish does I/O) runs with m.mu
// RELEASED — the snapshot/stall bookkeeping is the only locked section.
func (m *RuntimeManager) watchdogTickOnce(now time.Time) {
	type wdogItem struct {
		endpointKey string
		hc          *HealthChecker
	}
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return
	}
	items := make([]wdogItem, 0, len(m.endpoints))
	for endpointKey, ep := range m.endpoints {
		if ep.hc != nil {
			items = append(items, wdogItem{endpointKey: endpointKey, hc: ep.hc})
		}
	}
	// Phase 1 (locked): compute stalls against the previous samples and
	// record the new ones.
	type stalledItem struct {
		wdogItem
		prev watchdogSample
	}
	var stalled []stalledItem
	for _, it := range items {
		ticks := it.hc.RunTicks()
		prev, seen := m.watchdogSamples[it.endpointKey]
		m.watchdogSamples[it.endpointKey] = watchdogSample{ticks: ticks, last: now}
		if seen && ticks == prev.ticks {
			stalled = append(stalled, stalledItem{wdogItem: it, prev: prev})
		}
	}
	m.mu.Unlock()

	// Phase 2 (unlocked): verify the stall preconditions and re-arm.
	for _, it := range stalled {
		// The checker's own state decides whether a run SHOULD be ticking.
		it.hc.mu.RLock()
		running := it.hc.running
		it.hc.mu.RUnlock()
		if running {
			// A live run that still ticks is healthy; a live run whose
			// ticks froze is the silent-stall class — but its goroutine
			// may be mid-checkOnce (bounded by HealthTimeout), so only a
			// process-alive runtime with a NON-running checker is the
			// deterministic silent-death case the re-arm targets
			// (Contract 4: "process alive AND checker not Stopped").
			continue
		}
		if !it.hc.processAlive() {
			continue
		}
		secondsStalled := int64(0)
		if !it.prev.last.IsZero() {
			secondsStalled = int64(now.Sub(it.prev.last).Seconds())
		}
		m.logger.Error("health run stalled",
			"endpoint_key", it.endpointKey,
			"last_ticks", it.prev.ticks,
			"seconds_stalled", secondsStalled)
		// Documented re-arm path: Start is idempotent (running-flag gate),
		// so no second run goroutine can exist.
		it.hc.Start(context.Background())
		m.logToEndpoint(it.endpointKey, "watchdog_rearm", slog.Uint64("last_ticks", it.prev.ticks))
		m.publishHealthEvent(it.endpointKey, "unhealthy", "watchdog re-arm")
	}
}

// StartAll starts all registered runtimes with auto_start=true whose endpoint
// has at least one model in the in-use set.
func (m *RuntimeManager) StartAll(ctx context.Context) error {
	type startItem struct {
		endpointKey string
		cfg         *RuntimeConfig
		proc        *RuntimeProcess
		hc          *HealthChecker
		ep          *endpointProcess
	}

	m.mu.Lock()
	// The self-watchdog goroutine belongs to the manager's serving window
	// (Contract 4): started here, stopped in StopAll. RegisterConfig also
	// arms it lazily; startWatchdogLocked is idempotent, so exactly one
	// goroutine ever exists.
	m.startWatchdogLocked()
	var items []startItem
	for endpointKey, ep := range m.endpoints {
		cfg := ep.cfg
		if !cfg.AutoStart {
			continue
		}
		if !m.endpointHasInUseLocked(endpointKey) {
			m.logger.Debug("Skipping runtime start: no model in use", "endpoint_key", endpointKey)
			continue
		}
		items = append(items, startItem{
			endpointKey: endpointKey,
			cfg:         cfg,
			proc:        ep.proc,
			hc:          ep.hc,
			ep:          ep,
		})
	}
	m.mu.Unlock()

	var startErrs []error
	for _, item := range items {
		m.logger.Info("Starting runtime", "endpoint_key", item.endpointKey)
		m.logToEndpoint(item.endpointKey, "spawn_attempt")

		var stdout, stderr io.Writer = nil, nil
		m.mu.Lock()
		procLogger := item.ep.procLogger
		m.mu.Unlock()
		if procLogger == nil {
			host, port := hostPortFromBaseURL(item.hc.baseURL)
			pl, plErr := OpenProcessLogger(host, port)
			if plErr != nil {
				m.logger.Warn("Failed to open per-process log; falling back to stderr",
					"endpoint_key", item.endpointKey, "error", plErr)
			}
			if pl != nil {
				var dupLogger *ProcessLogger
				m.mu.Lock()
				if item.ep.procLogger == nil {
					item.ep.procLogger = pl
				} else {
					dupLogger = pl
				}
				procLogger = item.ep.procLogger
				m.mu.Unlock()
				if dupLogger != nil {
					_ = dupLogger.Close()
				}
			}
		}
		if procLogger != nil {
			// Truncate only when we are about to spawn a fresh subprocess.
			// If the process is already running (PID file present + alive),
			// Start will no-op; in that case preserve the existing log.
			if !item.proc.AlreadyRunning() {
				procLogger.Truncate()
			}
			stdout = procLogger.Stdout()
			stderr = procLogger.Stderr()
		}

		start := time.Now()
		if err := item.proc.Start(ctx, stdout, stderr); err != nil {
			m.logToEndpoint(item.endpointKey, "spawn_failure", slog.String("error", err.Error()))
			m.recordSpawn(item.endpointKey, time.Since(start), false)
			// Keep going: one refused or broken endpoint (a port a foreign
			// process holds, a missing binary) must not stop every later
			// endpoint from starting. The failures are joined into the return.
			startErrs = append(startErrs, fmt.Errorf("failed to start runtime %s: %w", item.endpointKey, err))
			continue
		}
		m.recordSpawn(item.endpointKey, time.Since(start), true)
		m.logToEndpoint(item.endpointKey, "spawn_success", slog.Int("pid", item.proc.PID()))

		// Start health checker.
		item.hc.Start(ctx)

		// Wait for healthy.
		if err := item.hc.WaitForHealthy(ctx, item.cfg.SpawnTimeout); err != nil {
			// Best-effort cleanup: the spawn already failed; a Stop error
			// would only mask the WaitForHealthy cause.
			if stopErr := item.proc.Stop(ctx); stopErr != nil {
				m.logger.Debug("runtime stop after failed health wait also failed",
					"endpoint_key", item.endpointKey, "error", stopErr)
			}
			m.logger.Error("Runtime did not become healthy", "endpoint_key", item.endpointKey, "error", err)
			startErrs = append(startErrs, fmt.Errorf("runtime %s did not become healthy: %w", item.endpointKey, err))
			continue
		}

		m.logger.Info("Runtime started and healthy", "endpoint_key", item.endpointKey)
	}

	return errors.Join(startErrs...)
}

// StopAll stops all running runtimes that have auto_stop_on_exit=true.
// Processes are keyed by endpoint so the shared subprocess is stopped once.
func (m *RuntimeManager) StopAll(ctx context.Context) error {
	type stopItem struct {
		endpointKey string
		autoStop    bool
		proc        *RuntimeProcess
		hc          *HealthChecker
		ep          *endpointProcess
	}

	m.mu.Lock()
	m.shutdown = true
	m.stopWatchdogLocked()
	m.stopSwapIdleGoroutineLocked()
	items := make([]stopItem, 0, len(m.endpoints))
	for endpointKey, ep := range m.endpoints {
		autoStop, warnProvs := m.foldAutoStopLocked(ep)
		if warnProvs != nil {
			m.logger.Warn("Conflicting auto_stop_on_exit for shared endpoint; stopping if ANY merged provider requests it",
				"endpoint_key", endpointKey,
				"auto_stop_true_providers", warnProvs,
				"auto_stop_false_providers", m.providersWithoutAutoStopLocked(ep))
		}
		items = append(items, stopItem{
			endpointKey: endpointKey,
			autoStop:    autoStop,
			proc:        ep.proc,
			hc:          ep.hc,
			ep:          ep,
		})
	}
	m.mu.Unlock()

	for _, item := range items {
		if !item.autoStop {
			m.logger.Debug("Skipping runtime stop (auto_stop disabled)", "endpoint_key", item.endpointKey)
			continue
		}
		m.logger.Info("Stopping runtime", "endpoint_key", item.endpointKey)
		if err := item.proc.Stop(ctx); err != nil {
			if errors.Is(err, ErrRuntimeNotOwned) {
				// Expected for a runtime another meept process owns (adopted
				// observed-not-owned): not ours to stop, and not a failure at
				// shutdown. Genuine leftovers are reaped by the startup sweep.
				m.logger.Debug("Runtime is owned by another instance; not stopped",
					"endpoint_key", item.endpointKey)
			} else {
				m.logger.Error("Failed to stop runtime", "endpoint_key", item.endpointKey, "error", err)
			}
		}
		m.logToEndpoint(item.endpointKey, "stop")
	}

	// Stop health checkers.
	for _, item := range items {
		if item.hc != nil {
			item.hc.Stop()
			m.logger.Debug("Health checker stopped", "endpoint_key", item.endpointKey)
		}
	}

	// Close per-endpoint process loggers and per-model loggers.
	// Collect under lock, close without the lock to satisfy the mutex-scope
	// rule (Close may perform I/O).
	m.mu.Lock()
	var procLoggers []*ProcessLogger
	for _, ep := range m.endpoints {
		if ep.procLogger != nil {
			procLoggers = append(procLoggers, ep.procLogger)
			ep.procLogger = nil
		}
	}
	modelLoggersToClose := m.modelLoggers
	m.modelLoggers = make(map[string]map[string]*ModelLogger)
	m.mu.Unlock()

	for _, pl := range procLoggers {
		_ = pl.Close()
	}
	for _, lm := range modelLoggersToClose {
		for _, ml := range lm {
			_ = ml.Close()
		}
	}

	return nil
}

// RuntimeStatus describes the current state of a managed runtime.
type RuntimeStatus struct {
	ProviderID   string   `json:"provider_id"`
	Runtime      string   `json:"runtime"`
	Healthy      bool     `json:"healthy"`
	Running      bool     `json:"running"`
	PID          int      `json:"pid,omitempty"`
	ModelPath    string   `json:"model_path"`
	ProcessGroup string   `json:"process_group,omitempty"`
	InUseModels  []string `json:"in_use_models,omitempty"`
	WouldStart   bool     `json:"would_start"`
	// RunningModels carries the model ids the llama-swap proxy currently
	// has running (GET /running), populated ONLY for the swap endpoint
	// (C4). Every other endpoint leaves it nil; a /running fetch error
	// degrades to an EMPTY list — status never fails.
	RunningModels []string `json:"running_models,omitempty"`
}

// swapStatusFetch records one pending GET /running for a swap endpoint's
// status entry: the statuses slice index and the base URL resolved while
// m.mu was held (the fetch itself runs after the unlock — no I/O under
// the mutex).
type swapStatusFetch struct {
	statusIdx   int
	endpointKey string
	baseURL     string
}

// Status returns the status of all registered runtimes.
func (m *RuntimeManager) Status() []RuntimeStatus {
	m.mu.Lock()

	var statuses []RuntimeStatus
	var swapFetches []swapStatusFetch
	for providerID, cfg := range m.configs {
		status := RuntimeStatus{
			ProviderID: providerID,
			Runtime:    string(cfg.Type),
			ModelPath:  cfg.ModelPath,
		}
		endpointKey := cfg.EndpointKey
		if endpointKey == "" {
			endpointKey = m.providerEndpoint[providerID]
		}
		status.ProcessGroup = endpointKey
		if ep, ok := m.endpoints[endpointKey]; ok {
			// ONE snapshot for both fields: "running" must never pair with a
			// pid from a different instant (the exit path zeroes pid, so two
			// reads can report running=true with pid=0 - the
			// `expected running shared process; got ok=true pid=0` shape).
			status.PID, status.Running = ep.proc.Snapshot()
			if ep.hc != nil {
				status.Healthy = ep.hc.IsHealthy()
			}
		}
		status.InUseModels = m.providerInUseModelsLocked(providerID, cfg)
		status.WouldStart = len(status.InUseModels) > 0 && cfg.AutoStart
		// Swap endpoint (C4): the status surface gains the proxy's live
		// model list from GET /running. The /running fetch does network
		// I/O and must NOT run under m.mu (mutex-scope rule) — record the
		// fetch (index + base URL resolved under this lock) and run it
		// after the unlock below.
		if m.IsSwapEndpoint(endpointKey) {
			f := swapStatusFetch{statusIdx: len(statuses), endpointKey: endpointKey}
			if ep, ok := m.endpoints[endpointKey]; ok && ep != nil && ep.hc != nil {
				f.baseURL = ep.hc.baseURL
			}
			swapFetches = append(swapFetches, f)
		}
		statuses = append(statuses, status)
	}
	m.mu.Unlock()
	for _, f := range swapFetches {
		statuses[f.statusIdx].RunningModels = m.swapRunningModelsFrom(f.endpointKey, f.baseURL)
	}
	return statuses
}

// StatusForProvider returns the status of a specific provider.
func (m *RuntimeManager) StatusForProvider(providerID string) (RuntimeStatus, bool) {
	m.mu.Lock()

	cfg, ok := m.configs[providerID]
	if !ok {
		m.mu.Unlock()
		return RuntimeStatus{}, false
	}

	status := RuntimeStatus{
		ProviderID: providerID,
		Runtime:    string(cfg.Type),
		ModelPath:  cfg.ModelPath,
	}
	endpointKey := cfg.EndpointKey
	if endpointKey == "" {
		endpointKey = m.providerEndpoint[providerID]
	}
	status.ProcessGroup = endpointKey
	if ep, ok := m.endpoints[endpointKey]; ok {
		// Same ONE-snapshot rule as Status(): running and pid must describe
		// the same instant, so a live verdict never carries pid 0.
		status.PID, status.Running = ep.proc.Snapshot()
		if ep.hc != nil {
			status.Healthy = ep.hc.IsHealthy()
		}
	}
	status.InUseModels = m.providerInUseModelsLocked(providerID, cfg)
	status.WouldStart = len(status.InUseModels) > 0 && cfg.AutoStart
	// Swap endpoint (C4): same /running population as Status(). The fetch
	// runs AFTER m.mu releases (network I/O must not hold the lock) —
	// resolve the base URL here, fetch below.
	swapBase := ""
	if m.IsSwapEndpoint(endpointKey) {
		if ep, ok := m.endpoints[endpointKey]; ok && ep != nil && ep.hc != nil {
			swapBase = ep.hc.baseURL
		}
	}
	m.mu.Unlock()
	if swapBase != "" {
		status.RunningModels = m.swapRunningModelsFrom(endpointKey, swapBase)
	}
	return status, true
}

// StartProvider starts a specific provider's runtime (and, since the process
// is shared, all models on the same endpoint).
func (m *RuntimeManager) StartProvider(ctx context.Context, providerID string) error {
	m.mu.Lock()
	cfg, ok := m.configs[providerID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("provider %s not registered", providerID)
	}
	endpointKey := cfg.EndpointKey
	if endpointKey == "" {
		endpointKey = m.providerEndpoint[providerID]
	}
	ep, ok := m.endpoints[endpointKey]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("no endpoint process for provider %s", providerID)
	}

	m.logger.Info("Starting runtime", "provider", providerID, "endpoint_key", endpointKey)
	m.logToEndpoint(endpointKey, "spawn_attempt", slog.String("provider", providerID))
	start := time.Now()

	var stdout, stderr io.Writer = nil, nil
	m.mu.Lock()
	procLogger := ep.procLogger
	m.mu.Unlock()
	if procLogger == nil {
		host, port := hostPortFromBaseURL(ep.hc.baseURL)
		pl, plErr := OpenProcessLogger(host, port)
		if plErr != nil {
			m.logger.Warn("Failed to open per-process log; falling back to stderr",
				"endpoint_key", endpointKey, "error", plErr)
		}
		if pl != nil {
			var dupLogger *ProcessLogger
			m.mu.Lock()
			if ep.procLogger == nil {
				ep.procLogger = pl
			} else {
				dupLogger = pl
			}
			procLogger = ep.procLogger
			m.mu.Unlock()
			if dupLogger != nil {
				_ = dupLogger.Close()
			}
		}
	}
	if procLogger != nil {
		// Truncate only when actually spawning a fresh subprocess; preserve
		// the log of an already-running process.
		if !ep.proc.AlreadyRunning() {
			procLogger.Truncate()
		}
		stdout = procLogger.Stdout()
		stderr = procLogger.Stderr()
	}

	// Re-check shutdown under the lock right before spawning. attemptAutoRestart
	// checks m.shutdown at its top, but releases m.mu before calling
	// RestartProvider → StartProvider → ep.proc.Start; if StopAll ran in that
	// window it would set m.shutdown=true and we must not spawn a subprocess
	// that survives shutdown (TOCTOU found by TestShutdownBlocksAutoRestart).
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		m.logger.Info("Skipping spawn; manager is shutting down",
			"provider", providerID, "endpoint_key", endpointKey)
		return fmt.Errorf("runtime manager is shutting down")
	}
	m.mu.Unlock()

	if err := ep.proc.Start(ctx, stdout, stderr); err != nil {
		m.logToEndpoint(endpointKey, "spawn_failure", slog.String("provider", providerID), slog.String("error", err.Error()))
		m.recordSpawn(providerID, time.Since(start), false)
		return fmt.Errorf("failed to start runtime %s: %w", providerID, err)
	}
	m.recordSpawn(providerID, time.Since(start), true)
	m.logToEndpoint(endpointKey, "spawn_success", slog.String("provider", providerID), slog.Int("pid", ep.proc.PID()))

	ep.hc.Start(ctx)

	if err := ep.hc.WaitForHealthy(ctx, cfg.SpawnTimeout); err != nil {
		// Best-effort cleanup: the spawn already failed; a Stop error would
		// only mask the WaitForHealthy cause.
		if stopErr := ep.proc.Stop(ctx); stopErr != nil {
			m.logger.Debug("runtime stop after failed health wait also failed",
				"provider", providerID, "error", stopErr)
		}
		return fmt.Errorf("runtime %s did not become healthy: %w", providerID, err)
	}

	m.logger.Info("Runtime started and healthy", "provider", providerID)
	return nil
}

// StopProvider stops a specific provider's runtime (and the shared subprocess).
//
// SWAP MAPPING (llama-swap-runtime C4): a provider served by the llama-swap
// proxy endpoint never gets a process stop — the swap child hosts EVERY
// registered model, so killing it would take the whole proxy down. Stopping
// such a provider maps to POST /api/models/unload/<model_id> against the
// proxy (model id = the first registered key), and the swap process itself
// keeps running.
func (m *RuntimeManager) StopProvider(ctx context.Context, providerID string) error {
	m.mu.Lock()
	cfg, ok := m.configs[providerID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("provider %s not registered", providerID)
	}
	endpointKey := cfg.EndpointKey
	if endpointKey == "" {
		endpointKey = m.providerEndpoint[providerID]
	}
	isSwap := m.IsSwapEndpoint(endpointKey)
	swapModel := ""
	if isSwap {
		swapModel = m.swapModelTargetLocked(endpointKey, "")
	}
	ep, ok := m.endpoints[endpointKey]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("no endpoint process for provider %s", providerID)
	}
	if isSwap {
		if swapModel == "" {
			m.logger.Warn("runtime stop on a swap provider found no registered model ids; leaving the proxy running",
				"provider", providerID, "endpoint_key", endpointKey)
			return nil
		}
		return m.unloadSwapModel(ctx, endpointKey, swapModel)
	}

	m.logger.Info("Stopping runtime", "provider", providerID, "endpoint_key", endpointKey)
	if err := ep.proc.Stop(ctx); err != nil {
		return fmt.Errorf("failed to stop runtime %s: %w", providerID, err)
	}
	m.logToEndpoint(endpointKey, "stop")

	if ep.hc != nil {
		ep.hc.Stop()
	}
	return nil
}

// unloadSwapModel POSTs the proxy's unload route for one model id
// (POST <proxy>/api/models/unload/<model_id>). The swap process keeps
// running; the model's upstream llama-server is what stops.
func (m *RuntimeManager) unloadSwapModel(ctx context.Context, endpointKey, modelID string) error {
	baseURL, ok := m.EndpointBaseURLForEndpoint(endpointKey)
	if !ok || baseURL == "" {
		return fmt.Errorf("llama-swap endpoint %s has no registered base URL", endpointKey)
	}
	url := strings.TrimRight(baseURL, "/") + "/api/models/unload/" + modelID
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return fmt.Errorf("build swap unload request: %w", err)
	}
	client := &http.Client{Timeout: swapRunningTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("swap unload %s: %w", modelID, err)
	}
	if cErr := resp.Body.Close(); cErr != nil {
		m.logger.Debug("llama-swap unload response close failed", "model_id", modelID, "error", cErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("swap unload %s: status %d", modelID, resp.StatusCode)
	}
	m.logger.Info("llama-swap model unloaded", "endpoint_key", endpointKey, "model_id", modelID)
	return nil
}

// RestartProvider restarts a specific provider's runtime.
func (m *RuntimeManager) RestartProvider(ctx context.Context, providerID string) error {
	if err := m.StopProvider(ctx, providerID); err != nil {
		m.logger.Warn("Stop failed during restart", "provider", providerID, "error", err)
	}
	return m.StartProvider(ctx, providerID)
}

// GetHealthChecker returns the health checker for a provider.
func (m *RuntimeManager) GetHealthChecker(providerID string) (*HealthChecker, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, ok := m.configs[providerID]
	if !ok {
		return nil, false
	}
	endpointKey := cfg.EndpointKey
	if endpointKey == "" {
		endpointKey = m.providerEndpoint[providerID]
	}
	ep, ok := m.endpoints[endpointKey]
	if !ok {
		return nil, false
	}
	return ep.hc, true
}

func (m *RuntimeManager) attemptAutoRestart(endpointKey string) {
	m.mu.Lock()
	if m.shutdown {
		m.mu.Unlock()
		return
	}
	ep, ok := m.endpoints[endpointKey]
	if !ok || ep.cfg == nil {
		m.mu.Unlock()
		return
	}
	// Shared-endpoint restart decision (bughunt B-04, the RestartEnabled
	// twin of issue #216's auto_stop OR-fold): judge by the fold over every
	// merged provider's OWN config, never the first registrant's seed cfg
	// alone. A provider that merged in later with restart_policy.enabled
	// must get recovery on the shared subprocess; on a genuine conflict the
	// same WARN posture as StopAll's auto_stop fold names both sides.
	restart, warnProvs := m.foldRestartLocked(ep)
	if warnProvs != nil {
		m.logger.Warn("Conflicting restart_policy.enabled for shared endpoint; restarting if ANY merged provider requests it",
			"endpoint_key", endpointKey,
			"restart_true_providers", warnProvs,
			"restart_false_providers", m.providersWithoutRestartLocked(ep))
	}
	if !restart {
		m.mu.Unlock()
		return
	}
	restartMax := m.foldedRestartMaxAttemptsLocked(ep)
	restartCooldown := m.foldedRestartCooldownLocked(ep)
	rs := ep.rs
	if rs == nil {
		// The fold said restart but the endpoint never armed a restartState
		// (the first registrant had restart_policy.enabled=false — the
		// first-registrant-wins wedge this fold removes): arm it now under
		// the same lock. Idempotent for subsequent unhealthy edges.
		rs = &restartState{}
		ep.rs = rs
	}
	if rs.attempts >= restartMax {
		m.logger.Error("Auto-restart max attempts reached, giving up",
			"endpoint_key", endpointKey, "attempts", rs.attempts)
		m.mu.Unlock()
		return
	}
	if !rs.lastRestart.IsZero() && time.Since(rs.lastRestart) < restartCooldown {
		m.mu.Unlock()
		return
	}
	rs.attempts++
	rs.lastRestart = time.Now()
	rs.lastFailure = time.Now()
	providerID := m.endpointProviderLocked(endpointKey)
	m.mu.Unlock()

	m.logger.Warn("Attempting auto-restart",
		"endpoint_key", endpointKey,
		"attempt", rs.attempts,
		"max", restartMax)
	m.logToEndpoint(endpointKey, "restart_attempt", slog.Int("attempt", rs.attempts))

	// The ctx must OUTLAST the health wait's own budget: WaitForHealthy may
	// extend to healthWaitStallFactor x SpawnTimeout when the probe loop was
	// visibly starved (stall tolerance), and a ctx pinned at exactly
	// SpawnTimeout would preempt that and report "context deadline exceeded"
	// for a live runtime on a loaded host — the exact false verdict the
	// tolerance exists to prevent. The wait's own error is also the better
	// diagnostic, so give it the room to produce it.
	ctx, cancel := context.WithTimeout(context.Background(), healthWaitStallFactor*ep.cfg.SpawnTimeout)
	defer cancel()

	if err := m.RestartProvider(ctx, providerID); err != nil {
		m.logger.Error("Auto-restart failed", "endpoint_key", endpointKey, "error", err)
		m.logToEndpoint(endpointKey, "restart_failed", slog.Int("attempt", rs.attempts), slog.String("error", err.Error()))
		m.recordRestart(providerID, rs.attempts, false)
		return
	}
	m.logger.Info("Auto-restart succeeded", "endpoint_key", endpointKey, "attempt", rs.attempts)
	m.logToEndpoint(endpointKey, "restart_success", slog.Int("attempt", rs.attempts))
	m.recordRestart(providerID, rs.attempts, true)
}

// EndpointBaseURL returns the resolved base URL for a provider's runtime
// endpoint (context-discovery leaf 01: the llama.cpp /props fetch needs
// the same base URL RuntimeManager resolved, not the provider config's).
// ok is false when the provider has no registered running endpoint.
func (m *RuntimeManager) EndpointBaseURL(providerID string) (string, bool) {
	if m == nil {
		return "", false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	endpointKey := m.providerEndpoint[providerID]
	if endpointKey == "" {
		return "", false
	}
	ep, ok := m.endpoints[endpointKey]
	if !ok || ep.hc == nil {
		return "", false
	}
	return ep.hc.baseURL, true
}

// ModelKeys returns the model keys registered for a provider's runtime
// endpoint (context-discovery leaf 01: the llama.cpp /props default is
// applied per registered model key). Keys are returned in sorted order.
func (m *RuntimeManager) ModelKeys(providerID string) []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cfg, ok := m.configs[providerID]
	if !ok || len(cfg.ModelKeys) == 0 {
		return nil
	}
	keys := make([]string, len(cfg.ModelKeys))
	copy(keys, cfg.ModelKeys)
	slices.Sort(keys)
	return keys
}

// endpointProviderLocked returns one providerID registered against endpointKey
// (for deterministic logging/metrics). Prefer the provider whose config OWNS
// the endpoint (the first registrant that declared the endpoint spawn config,
// issue #216 attribution fix — auto-restart should name the endpoint's owner,
// not whichever provider sorts first); fall back to sorted-id order only when
// no owner is determinable (adopted endpoints with an empty ownerProvider).
// Caller must hold m.mu.
func (m *RuntimeManager) endpointProviderLocked(endpointKey string) string {
	if ep, ok := m.endpoints[endpointKey]; ok && ep.ownerProvider != "" {
		return ep.ownerProvider
	}
	ids := make([]string, 0)
	for pid, ek := range m.providerEndpoint {
		if ek == endpointKey {
			ids = append(ids, pid)
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return endpointKey
	}
	return ids[0]
}

// foldAutoStopLocked applies the shared-endpoint auto_stop_on_exit OR-fold
// (issue #216, option a): the endpoint stops at shutdown if ANY provider
// merged into it has auto_stop_on_exit=true. Returns the folded decision and,
// when the merged providers genuinely conflict (some true, some false), the
// sorted list of true-side providers (non-nil) so the caller logs one WARN
// naming the endpoint and both sides. Caller must hold m.mu.
func (m *RuntimeManager) foldAutoStopLocked(ep *endpointProcess) (bool, []string) {
	trueProvs, falseProvs := m.partitionAutoStopLocked(ep)
	var warnProvs []string
	if len(trueProvs) > 0 && len(falseProvs) > 0 {
		warnProvs = trueProvs
	}
	return len(trueProvs) > 0, warnProvs
}

// providersWithoutAutoStopLocked lists the sorted provider ids whose config
// has auto_stop_on_exit=false for the endpoint (WARN detail). Caller must
// hold m.mu.
func (m *RuntimeManager) providersWithoutAutoStopLocked(ep *endpointProcess) []string {
	_, falseProvs := m.partitionAutoStopLocked(ep)
	return falseProvs
}

// foldRestartLocked applies the shared-endpoint auto-restart OR-fold — the
// RestartEnabled twin of the auto_stop_on_exit fold (issue #216; bughunt
// B-04): the endpoint auto-restarts if ANY provider merged into it has
// restart_policy.enabled=true. Before the fold, `attemptAutoRestart` judged
// only the first registrant's seed cfg, so a provider merging in later with
// restart enabled got no recovery on a shared subprocess. Returns the folded
// decision and, when the merged providers genuinely conflict (some true,
// some false), the sorted list of true-side providers (non-nil) so the
// caller logs one WARN naming the endpoint and both sides — the same WARN
// posture foldAutoStopLocked has. Caller must hold m.mu.
func (m *RuntimeManager) foldRestartLocked(ep *endpointProcess) (restart bool, warnProvs []string) {
	trueProvs, falseProvs := m.partitionRestartLocked(ep)
	if len(trueProvs) > 0 && len(falseProvs) > 0 {
		warnProvs = trueProvs
	}
	return len(trueProvs) > 0, warnProvs
}

// partitionRestartLocked splits the endpoint's merged providers into sorted
// restart_policy.enabled=true and =false lists, judging each provider by its
// OWN registered config (m.configs), not the first registrant's seed cfg —
// the exact shape partitionAutoStopLocked uses. Caller must hold m.mu.
func (m *RuntimeManager) partitionRestartLocked(ep *endpointProcess) (trueProvs, falseProvs []string) {
	trueProvs = make([]string, 0)
	falseProvs = make([]string, 0)
	for pid := range ep.providers {
		cfg, ok := m.configs[pid]
		if !ok || cfg == nil {
			continue
		}
		if cfg.RestartEnabled {
			trueProvs = append(trueProvs, pid)
		} else {
			falseProvs = append(falseProvs, pid)
		}
	}
	sort.Strings(trueProvs)
	sort.Strings(falseProvs)
	return trueProvs, falseProvs
}

// providersWithoutRestartLocked lists the sorted provider ids whose config
// has restart_policy.enabled=false for the endpoint (WARN detail). Caller
// must hold m.mu.
func (m *RuntimeManager) providersWithoutRestartLocked(ep *endpointProcess) []string {
	_, falseProvs := m.partitionRestartLocked(ep)
	return falseProvs
}

// foldedRestartMaxAttempts returns the smallest positive RestartMaxAttempts
// among the endpoint's restart-true providers (their budget, tightest bound
// wins); falls back to the seed cfg's value. Caller must hold m.mu.
// RestartMaxAttempts always resolves > 0 (ValidateAndNormalize defaults 3),
// and literal zero-config tests keep working via the seed fallback.
func (m *RuntimeManager) foldedRestartMaxAttemptsLocked(ep *endpointProcess) int {
	best := 0
	if ep.cfg != nil {
		best = ep.cfg.RestartMaxAttempts
	}
	for pid := range ep.providers {
		cfg, ok := m.configs[pid]
		if !ok || cfg == nil || !cfg.RestartEnabled || cfg.RestartMaxAttempts <= 0 {
			continue
		}
		if best <= 0 || cfg.RestartMaxAttempts < best {
			best = cfg.RestartMaxAttempts
		}
	}
	return best
}

// foldedRestartCooldown returns the smallest positive RestartCooldown among
// the endpoint's restart-true providers (so the most permissive provider's
// cadence is never starved by a stricter sibling); falls back to the seed
// cfg's value. Caller must hold m.mu.
func (m *RuntimeManager) foldedRestartCooldownLocked(ep *endpointProcess) time.Duration {
	var best time.Duration
	if ep.cfg != nil {
		best = ep.cfg.RestartCooldown
	}
	for pid := range ep.providers {
		cfg, ok := m.configs[pid]
		if !ok || cfg == nil || !cfg.RestartEnabled || cfg.RestartCooldown <= 0 {
			continue
		}
		if best <= 0 || cfg.RestartCooldown < best {
			best = cfg.RestartCooldown
		}
	}
	return best
}

// partitionAutoStopLocked splits the endpoint's merged providers into sorted
// auto_stop_on_exit=true and =false lists, judging each provider by its OWN
// registered config (m.configs), not the first registrant's seed cfg.
// Caller must hold m.mu.
func (m *RuntimeManager) partitionAutoStopLocked(ep *endpointProcess) (trueProvs, falseProvs []string) {
	trueProvs = make([]string, 0)
	falseProvs = make([]string, 0)
	for pid := range ep.providers {
		cfg, ok := m.configs[pid]
		if !ok || cfg == nil {
			continue
		}
		if cfg.AutoStop {
			trueProvs = append(trueProvs, pid)
		} else {
			falseProvs = append(falseProvs, pid)
		}
	}
	sort.Strings(trueProvs)
	sort.Strings(falseProvs)
	return trueProvs, falseProvs
}

// endpointHasInUseLocked reports whether any (providerID/modelKey) for the
// given endpoint appears in the in-use set. Caller must hold m.mu.
func (m *RuntimeManager) endpointHasInUseLocked(endpointKey string) bool {
	if len(m.inUseModels) == 0 {
		return true // No gate configured; start everything.
	}
	for providerID, ek := range m.providerEndpoint {
		if ek != endpointKey {
			continue
		}
		cfg, ok := m.configs[providerID]
		if !ok {
			continue
		}
		for _, modelKey := range cfg.ModelKeys {
			if _, isInUse := m.inUseModels[providerID+"/"+modelKey]; isInUse {
				return true
			}
		}
	}
	return false
}

// providerInUseModelsLocked returns the subset of the provider's model keys
// that appear in the in-use set. Caller must hold m.mu.
func (m *RuntimeManager) providerInUseModelsLocked(providerID string, cfg *RuntimeConfig) []string {
	if len(m.inUseModels) == 0 || len(cfg.ModelKeys) == 0 {
		return nil
	}
	out := make([]string, 0, len(cfg.ModelKeys))
	// cfg.ModelKeys is already sorted by RegisterConfig.
	for _, k := range cfg.ModelKeys {
		if _, isInUse := m.inUseModels[providerID+"/"+k]; isInUse {
			out = append(out, k)
		}
	}
	return out
}

// recordSpawn records a spawn metric.
//
// Callers that already hold m.mu must use recordSpawnLocked instead to avoid
// a self-deadlock (Go's sync.Mutex is non-reentrant).
func (m *RuntimeManager) recordSpawn(providerID string, duration time.Duration, success bool) {
	m.mu.Lock()
	rec := m.metrics
	m.mu.Unlock()
	if rec != nil {
		rec.RecordRuntimeSpawn(providerID, duration, success)
	}
}

func (m *RuntimeManager) recordRestart(providerID string, attempt int, success bool) {
	m.mu.Lock()
	rec := m.metrics
	m.mu.Unlock()
	if rec != nil {
		rec.RecordRuntimeRestart(providerID, attempt, success)
	}
}

// hostPortFromBaseURL extracts host and port from baseURL; defaults to
// 127.0.0.1:8080 when missing.
func hostPortFromBaseURL(baseURL string) (string, string) {
	host := "127.0.0.1"
	port := "8080"
	if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
		if h := u.Hostname(); h != "" {
			host = h
		}
		if p := u.Port(); p != "" {
			port = p
		}
	}
	return host, port
}

func setOf(items []string) map[string]struct{} {
	out := make(map[string]struct{}, len(items))
	for _, i := range items {
		out[i] = struct{}{}
	}
	return out
}

func sliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
