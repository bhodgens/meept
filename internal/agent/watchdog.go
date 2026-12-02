package agent

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// WorkerStage represents the current stage of a monitored worker.
type WorkerStage string

const (
	StageThinking   WorkerStage = "thinking"
	StageExecuting  WorkerStage = "executing"
	StageValidating WorkerStage = "validating"
	StageReviewing  WorkerStage = "reviewing"
)

// WorkerState tracks the state of a single monitored worker/agent.
type WorkerState struct {
	WorkerID      string
	TaskID        string
	StepID        string
	StartTime     time.Time
	LastHeartbeat time.Time
	Iteration     int
	Stage         WorkerStage
	IsStuck       bool
	CancelFunc    context.CancelFunc

	// LLMCallStart is stamped when the loop enters an OPEN LLM call (the
	// iteration-top heartbeat) and re-armed on every streamed delta by
	// NoteLLMProgress. Stall detection measures silence from this clock, so
	// a thinking model still producing tokens is never killed, and a
	// provider stall with silent retry backoff is.
	LLMCallStart time.Time
	// StallWindow overrides the global no-progress window for this worker
	// (per-child delegate budget). Zero = use WatchdogConfig.LLMStallWindow.
	StallWindow time.Duration
	// DelegateArmed marks this worker as a budget-stamped delegate child:
	// exempt from the blind wall-clock timeout + max-iteration abort,
	// governed by the progress lanes instead. Set via SetWorkerBudget even
	// when both lanes are disabled (stall_seconds<0 with no tool_calls) —
	// an explicit per-child disable still opts out of the wall clock.
	DelegateArmed bool
	// ToolCalls counts tool calls executed by this worker; ToolBudget /
	// ToolHardCap are the per-child runaway guard (0 = disabled).
	ToolCalls   int
	ToolBudget  int
	ToolHardCap int
	// BudgetAlerted marks the ONE soft-crossing alert (never cancels).
	BudgetAlerted bool
}

// WatchdogAlertType identifies the kind of watchdog alert.
type WatchdogAlertType string

const (
	AlertTimeout   WatchdogAlertType = "timeout"
	AlertMaxIter   WatchdogAlertType = "max_iterations"
	AlertStuck     WatchdogAlertType = "stuck"
	AlertHeartbeat WatchdogAlertType = "heartbeat_missed"
	// AlertStall is the delegate stall-watchdog edge: an OPEN LLM call or a
	// running tool stage produced no progress (no iteration, no streamed
	// delta, no completed tool batch) for the configured stall window. The
	// worker is cancelled with a recorded reason so the delegation seam can
	// classify the settlement (stop_reason "stalled"). Replaces the old
	// blind elapsed-timeout cancel for live-but-slow workers.
	AlertStall WatchdogAlertType = "llm_stalled"
	// AlertBudget is the soft per-child tool-call budget crossing
	// (delegate runaway-loop guard). It NEVER cancels - it records
	// BudgetAlerted on the worker state so delegate.status and the
	// orchestrator audit surface see it. The hard cap (2x budget) cancels
	// with reason "budget_exceeded".
	AlertBudget WatchdogAlertType = "tool_call_budget"
)

// WatchdogAlert represents a watchdog alert for a stuck or timed-out worker.
type WatchdogAlert struct {
	Type      WatchdogAlertType
	WorkerID  string
	TaskID    string
	StepID    string
	Message   string
	Duration  time.Duration
	Iteration int
}

// ReportCapture captures partial work state on abort for recovery.
type ReportCapture struct {
	WorkerID      string        `json:"worker_id"`
	TaskID        string        `json:"task_id"`
	StepID        string        `json:"step_id"`
	Iterations    int           `json:"iterations"`
	Duration      time.Duration `json:"duration"`
	Stage         WorkerStage   `json:"stage"`
	CapturedAt    time.Time     `json:"captured_at"`
	PartialResult string        `json:"partial_result,omitempty"`
}

// Watchdog monitors agent workers for stuck conditions and aborts them after timeouts.
type Watchdog struct {
	mu      sync.RWMutex
	workers map[string]*WorkerState // workerID -> state
	config  config.WatchdogConfig
	logger  *slog.Logger

	// Alert channel for consumers to receive alerts
	alertCh chan WatchdogAlert

	// Report channel for capturing partial state on abort
	reportCh chan ReportCapture

	// Background monitoring
	cancelFunc context.CancelFunc
	wg         sync.WaitGroup

	// now is the injectable clock (tests advance time without sleeping);
	// production uses time.Now.
	now func() time.Time

	// lastAborts records WHY a worker was cancelled ("llm_stalled",
	// "tool_stalled", "budget_exceeded", "turn_timeout") keyed by workerID,
	// AFTER UnregisterWorker removes the live row. The delegation seam
	// reads it at settle time to classify the child's stop reason. Bounded
	// FIFO (abortReasonCacheCap) so a long-lived daemon cannot grow it.
	lastAborts map[string]string
	abortOrder []string
}

// abortReasonCacheCap bounds the recorded-abort cache (observation-only
// state; oldest entries evict first).
const abortReasonCacheCap = 256

// NewWatchdog creates a new Watchdog monitor with the given configuration.
func NewWatchdog(cfg config.WatchdogConfig, logger *slog.Logger) *Watchdog {
	if logger == nil {
		logger = slog.Default()
	}

	return &Watchdog{
		workers:    make(map[string]*WorkerState),
		config:     cfg,
		logger:     logger.With("component", "watchdog"),
		alertCh:    make(chan WatchdogAlert, 64),
		reportCh:   make(chan ReportCapture, 16),
		now:        time.Now,
		lastAborts: make(map[string]string),
	}
}

// Start begins the background monitoring goroutine.
func (w *Watchdog) Start(ctx context.Context) {
	if !w.config.Enabled {
		w.logger.Debug("Watchdog disabled, not starting background monitor")
		return
	}

	ctx, cancel := context.WithCancel(ctx)
	w.cancelFunc = cancel

	heartbeatInterval := time.Duration(w.config.HeartbeatIntervalSec) * time.Second
	if heartbeatInterval <= 0 {
		heartbeatInterval = 30 * time.Second
	}

	w.wg.Go(func() {
		w.logger.Info("Watchdog monitor started",
			"timeout_min", w.config.TimeoutMinutes,
			"heartbeat_interval", heartbeatInterval,
			"max_iterations", w.config.MaxIterations,
			"stuck_iteration_count", w.config.StuckIterationCount,
		)

		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				w.logger.Info("Watchdog monitor stopped")
				return
			case <-ticker.C:
				w.checkWorkers()
			}
		}
	})
}

// Stop gracefully stops the watchdog monitor.
func (w *Watchdog) Stop() {
	if w.cancelFunc != nil {
		w.cancelFunc()
	}
	w.wg.Wait()
}

// RegisterWorker registers a worker for monitoring.
// The cancel function is used to abort the worker if it becomes stuck.
func (w *Watchdog) RegisterWorker(workerID, taskID, stepID string, cancelFunc context.CancelFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()

	now := w.now()
	w.workers[workerID] = &WorkerState{
		WorkerID:      workerID,
		TaskID:        taskID,
		StepID:        stepID,
		StartTime:     now,
		LastHeartbeat: now,
		Iteration:     0,
		Stage:         StageThinking,
		IsStuck:       false,
		CancelFunc:    cancelFunc,
	}

	w.logger.Debug("Worker registered",
		"worker_id", workerID,
		"task_id", taskID,
		"step_id", stepID,
	)
}

// SetWorkerBudget arms the per-worker delegate guards (stall-watchdog
// lane + tool-call runaway budget). stall <= 0 means "use the global
// window"; toolBudget <= 0 disables the budget lanes for this worker
// (every non-delegate loop runs this way = byte-identical legacy
// behavior). Called by the agent loop when the turn is a delegate child
// carrying a budget stamp. Missing worker = no-op.
func (w *Watchdog) SetWorkerBudget(workerID string, stall time.Duration, toolBudget int) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	state, ok := w.workers[workerID]
	if !ok {
		return
	}
	// stall == 0 falls through to the global default window (config
	// llm_stall_seconds); stall < 0 is the child's explicit DISABLE (the
	// lane stays off even when a global default exists).
	switch {
	case stall < 0:
		stall = 0
	case stall == 0 && w.config.LLMStallSeconds > 0:
		stall = time.Duration(w.config.LLMStallSeconds) * time.Second
	}
	state.StallWindow = stall
	state.DelegateArmed = true
	if toolBudget > 0 {
		state.ToolBudget = toolBudget
		state.ToolHardCap = 2 * toolBudget
	}
}

// NoteLLMProgress re-arms the stall clock mid-call: the loop invokes it on
// every streamed delta while an LLM call is open, so "no progress" means
// truly zero tokens moved (the provider-stall shape), not a long answer.
// Cheap: one map hit + one field write under the existing lock. Missing
// worker = no-op.
func (w *Watchdog) NoteLLMProgress(workerID string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	if state, ok := w.workers[workerID]; ok {
		state.LLMCallStart = w.now()
	}
	w.mu.Unlock()
}

// NoteToolBatch credits a completed tool batch: increments the worker's
// executed-call count (budget lanes) and marks forward progress so a
// long-but-advancing sweep (build/test) never trips the tool-stage stall.
func (w *Watchdog) NoteToolBatch(workerID string, n int) {
	if w == nil || n <= 0 {
		return
	}
	w.mu.Lock()
	state, ok := w.workers[workerID]
	if !ok {
		w.mu.Unlock()
		return
	}
	state.ToolCalls += n
	state.LastHeartbeat = w.now()
	w.mu.Unlock()
}

// LastAbortReason returns why a recently-cancelled worker was aborted
// ("llm_stalled", "tool_stalled", "budget_exceeded", "turn_timeout") —
// readable AFTER UnregisterWorker removed the live row, which is exactly
// the delegate settle ordering. ok=false when no abort was recorded.
func (w *Watchdog) LastAbortReason(workerID string) (string, bool) {
	if w == nil {
		return "", false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	r, ok := w.lastAborts[workerID]
	return r, ok
}

// WorkerProgress reports a LIVE worker's executed tool-call count and
// whether its soft budget alert fired (keyed by stepID == the loop's
// conversation id). ok=false for an unregistered conversation (child
// finished, never armed, or a non-delegate turn). Read-only; delegate
// observability (delegate.status) — the point is auditing budget burn on
// RUNNING children, where a runaway loop is still stoppable.
func (w *Watchdog) WorkerProgress(stepID string) (toolCalls int, budgetAlerted bool, ok bool) {
	if w == nil || stepID == "" {
		return 0, false, false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	for _, state := range w.workers {
		if state.StepID == stepID {
			return state.ToolCalls, state.BudgetAlerted, true
		}
	}
	return 0, false, false
}

// recordAbortLocked stores an abort reason (w.mu write lock held) under
// BOTH the worker key and the step key (the delegate seam knows the child
// by its conversation id = the loop's stepID), evicting the oldest
// entries past the cap.
func (w *Watchdog) recordAbortLocked(workerID, reason string) {
	keys := []string{workerID}
	if st, ok := w.workers[workerID]; ok && st.StepID != "" && st.StepID != workerID {
		keys = append(keys, st.StepID)
	}
	for _, k := range keys {
		if _, exists := w.lastAborts[k]; !exists {
			for len(w.abortOrder) >= abortReasonCacheCap {
				oldest := w.abortOrder[0]
				w.abortOrder = w.abortOrder[1:]
				delete(w.lastAborts, oldest)
			}
			w.abortOrder = append(w.abortOrder, k)
		}
		w.lastAborts[k] = reason
	}
}

// UpdateHeartbeat updates the heartbeat for a worker, indicating it is still alive.
// Also updates the iteration count and stage. The StageThinking stamp marks
// the start of an OPEN LLM call (the stall clock arms here); streamed deltas
// re-arm it via NoteLLMProgress.
func (w *Watchdog) UpdateHeartbeat(workerID string, iteration int, stage WorkerStage) {
	w.mu.Lock()
	defer w.mu.Unlock()

	state, ok := w.workers[workerID]
	if !ok {
		return
	}

	now := w.now()
	state.LastHeartbeat = now
	state.Iteration = iteration
	state.Stage = stage
	state.IsStuck = false
	if stage == StageThinking {
		state.LLMCallStart = now
	}
}

// UnregisterWorker removes a worker from monitoring.
// Should be called when a worker completes or is cleaned up.
func (w *Watchdog) UnregisterWorker(workerID string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	delete(w.workers, workerID)
	w.logger.Debug("Worker unregistered", "worker_id", workerID)
}

// Alerts returns a read-only channel for receiving watchdog alerts.
func (w *Watchdog) Alerts() <-chan WatchdogAlert {
	return w.alertCh
}

// Reports returns a read-only channel for receiving report captures.
func (w *Watchdog) Reports() <-chan ReportCapture {
	return w.reportCh
}

// GetWorkerState returns the current state of a worker (for inspection).
func (w *Watchdog) GetWorkerState(workerID string) (*WorkerState, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	state, ok := w.workers[workerID]
	if !ok {
		return nil, false
	}
	// Return a copy
	stateCopy := *state
	return &stateCopy, true
}

// ActiveWorkerCount returns the number of currently monitored workers.
func (w *Watchdog) ActiveWorkerCount() int {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return len(w.workers)
}

// CaptureReport captures the partial state of a worker (used on abort).
// This method is safe to call while holding the write lock (does not re-acquire it).
// When called from checkWorkers (which holds w.mu), use captureReportUnsafe instead.
func (w *Watchdog) CaptureReport(workerID, partialResult string) *ReportCapture {
	w.mu.Lock()
	state, ok := w.workers[workerID]
	if !ok {
		w.mu.Unlock()
		return nil
	}

	report := ReportCapture{
		WorkerID:      workerID,
		TaskID:        state.TaskID,
		StepID:        state.StepID,
		Iterations:    state.Iteration,
		Duration:      time.Since(state.StartTime),
		Stage:         state.Stage,
		CapturedAt:    time.Now(),
		PartialResult: partialResult,
	}
	w.mu.Unlock()

	// Non-blocking send to report channel
	select {
	case w.reportCh <- report:
	default:
		w.logger.Warn("Report channel full, dropping capture",
			"worker_id", workerID,
		)
	}

	return &report
}

// captureReportUnsafe captures a report without acquiring the lock.
// Must only be called when w.mu is already held (e.g., from checkWorkers).
func (w *Watchdog) captureReportUnsafe(state *WorkerState, partialResult string) {
	report := ReportCapture{
		WorkerID:      state.WorkerID,
		TaskID:        state.TaskID,
		StepID:        state.StepID,
		Iterations:    state.Iteration,
		Duration:      time.Since(state.StartTime),
		Stage:         state.Stage,
		CapturedAt:    time.Now(),
		PartialResult: partialResult,
	}

	// Non-blocking send to report channel
	select {
	case w.reportCh <- report:
	default:
		w.logger.Warn("Report channel full, dropping capture",
			"worker_id", state.WorkerID,
		)
	}

}

// checkWorkers is the main monitoring loop body that checks all registered workers.
//
// Lane order per worker: elapsed hard timeout -> max-iteration cap ->
// OPEN-LLM-call stall (delegate watchdog) -> tool-stage stall -> budget
// soft/hard -> legacy heartbeat/stuck observation. The two stall lanes are
// PROGRESS-based: they measure silence inside the current LLM call or the
// current tool batch, never total turn duration, so a long live sweep or a
// token-streaming answer cannot trip them. Non-delegate workers have both
// lanes disarmed (StallWindow unset + global window negative/zero is not
// the arm condition — arming requires the delegate budget stamp; see
// checkStall).
func (w *Watchdog) checkWorkers() {
	w.mu.Lock()
	defer w.mu.Unlock()

	timeout := time.Duration(w.config.TimeoutMinutes) * time.Minute
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}

	maxIter := w.config.MaxIterations
	if maxIter <= 0 {
		maxIter = 50
	}

	stuckCount := w.config.StuckIterationCount
	if stuckCount <= 0 {
		stuckCount = 5
	}

	now := w.now()

	for workerID, state := range w.workers {
		// Check timeout. EXEMPTION: a delegate-armed worker (SetWorkerBudget
		// called by its loop) is governed by the PROGRESS lanes below,
		// never by the blind elapsed wall — plan leaves legitimately run
		// 25+ minutes (2026-12-02 timing audit: a wall cap kills live
		// work; silence is the failure signal). Non-delegate workers keep
		// byte-identical legacy behavior.
		elapsed := now.Sub(state.StartTime)
		armed := state.DelegateArmed
		if elapsed > timeout && !armed {
			w.logger.Warn("Worker timed out, aborting",
				"worker_id", workerID,
				"task_id", state.TaskID,
				"elapsed", elapsed,
				"timeout", timeout,
			)

			w.fireAlert(WatchdogAlert{
				Type:      AlertTimeout,
				WorkerID:  workerID,
				TaskID:    state.TaskID,
				StepID:    state.StepID,
				Message:   fmt.Sprintf("worker timed out after %v", elapsed.Round(time.Second)),
				Duration:  elapsed,
				Iteration: state.Iteration,
			})

			// Capture partial state before abort
			w.captureReportUnsafe(state, "")
			w.recordAbortLocked(workerID, "turn_timeout")

			// Cancel the worker
			if state.CancelFunc != nil {
				state.CancelFunc()
			}
			delete(w.workers, workerID)
			continue
		}

		// Check max iterations. Armed delegate workers skip the cancel:
		// their ceiling is the progress lanes + tool-call budget below
		// (delegate children legitimately run far more iterations than an
		// interactive turn). Non-delegate workers keep legacy behavior.
		if state.Iteration >= maxIter && !armed {
			w.logger.Warn("Worker exceeded max iterations, aborting",
				"worker_id", workerID,
				"task_id", state.TaskID,
				"iterations", state.Iteration,
				"max", maxIter,
			)

			w.fireAlert(WatchdogAlert{
				Type:      AlertMaxIter,
				WorkerID:  workerID,
				TaskID:    state.TaskID,
				StepID:    state.StepID,
				Message:   fmt.Sprintf("worker exceeded max iterations (%d)", maxIter),
				Duration:  elapsed,
				Iteration: state.Iteration,
			})

			w.captureReportUnsafe(state, "")
			w.recordAbortLocked(workerID, "max_iterations")
			if state.CancelFunc != nil {
				state.CancelFunc()
			}
			delete(w.workers, workerID)
			continue
		}

		// Delegate stall lane (2026-12-02, no-progress watchdog). Armed only
		// for workers whose loop stamped a per-child budget. Two clocks:
		//  - OPEN LLM call: silent since LLMCallStart for the stall window
		//    -> provider stalled mid-answer (the silent-retry-backoff shape
		//    that burned 36% of subagent wall in the timing audit).
		//  - tool stage: no completed batch (LastHeartbeat) for 2x the stall
		//    window while StageExecuting -> a wedged subprocess. 2x because
		//    a sweep's stdout is silent by design; a batch completion
		//    (NoteToolBatch) re-arms this clock.
		// A trip cancels the worker's ctx (the loop unwinds through its
		// normal error path), records the reason for settle-time stop-reason
		// classification, and drops the registry row. The delegation seam
		// reaps the child as failed/stalled instead of hanging on Join.
		if state.StallWindow > 0 {
			silent := now.Sub(state.LLMCallStart)
			if state.Stage == StageThinking && !state.LLMCallStart.IsZero() && silent > state.StallWindow {
				w.logger.Warn("Delegate child LLM call stalled, aborting",
					"worker_id", workerID,
					"task_id", state.TaskID,
					"silent_for", silent.Round(time.Second),
					"stall_window", state.StallWindow,
				)
				w.fireAlert(WatchdogAlert{
					Type:      AlertStall,
					WorkerID:  workerID,
					TaskID:    state.TaskID,
					StepID:    state.StepID,
					Message:   fmt.Sprintf("LLM call produced no progress for %v", silent.Round(time.Second)),
					Duration:  elapsed,
					Iteration: state.Iteration,
				})
				w.captureReportUnsafe(state, "")
				w.recordAbortLocked(workerID, "llm_stalled")
				if state.CancelFunc != nil {
					state.CancelFunc()
				}
				delete(w.workers, workerID)
				continue
			}
			toolSilent := now.Sub(state.LastHeartbeat)
			if state.Stage == StageExecuting && toolSilent > 2*state.StallWindow {
				w.logger.Warn("Delegate child tool stage produced no batch, aborting",
					"worker_id", workerID,
					"task_id", state.TaskID,
					"silent_for", toolSilent.Round(time.Second),
				)
				w.fireAlert(WatchdogAlert{
					Type:      AlertStall,
					WorkerID:  workerID,
					TaskID:    state.TaskID,
					StepID:    state.StepID,
					Message:   fmt.Sprintf("tool stage produced no completed batch for %v", toolSilent.Round(time.Second)),
					Duration:  elapsed,
					Iteration: state.Iteration,
				})
				w.captureReportUnsafe(state, "")
				w.recordAbortLocked(workerID, "tool_stalled")
				if state.CancelFunc != nil {
					state.CancelFunc()
				}
				delete(w.workers, workerID)
				continue
			}
		}

		// Delegate tool-call budget lanes (runaway-loop guard). Soft
		// crossing fires ONE observation alert and NEVER cancels (a live
		// sweep near its declared budget must finish). Hard cap (2x budget)
		// cancels with a recorded reason.
		if state.ToolBudget > 0 && state.ToolCalls >= state.ToolBudget && !state.BudgetAlerted {
			state.BudgetAlerted = true
			w.logger.Warn("Delegate child crossed tool-call budget (observation only)",
				"worker_id", workerID,
				"task_id", state.TaskID,
				"tool_calls", state.ToolCalls,
				"budget", state.ToolBudget,
			)
			w.fireAlert(WatchdogAlert{
				Type:      AlertBudget,
				WorkerID:  workerID,
				TaskID:    state.TaskID,
				StepID:    state.StepID,
				Message:   fmt.Sprintf("tool-call budget crossed: %d/%d (hard cap %d)", state.ToolCalls, state.ToolBudget, state.ToolHardCap),
				Duration:  elapsed,
				Iteration: state.Iteration,
			})
		}
		if state.ToolHardCap > 0 && state.ToolCalls >= state.ToolHardCap {
			w.logger.Warn("Delegate child exceeded tool-call hard cap, aborting",
				"worker_id", workerID,
				"task_id", state.TaskID,
				"tool_calls", state.ToolCalls,
				"hard_cap", state.ToolHardCap,
			)
			w.fireAlert(WatchdogAlert{
				Type:      AlertBudget,
				WorkerID:  workerID,
				TaskID:    state.TaskID,
				StepID:    state.StepID,
				Message:   fmt.Sprintf("tool-call hard cap exceeded: %d/%d", state.ToolCalls, state.ToolHardCap),
				Duration:  elapsed,
				Iteration: state.Iteration,
			})
			w.captureReportUnsafe(state, "")
			w.recordAbortLocked(workerID, "budget_exceeded")
			if state.CancelFunc != nil {
				state.CancelFunc()
			}
			delete(w.workers, workerID)
			continue
		}

		// Check heartbeat staleness (stuck detection)
		heartbeatAge := now.Sub(state.LastHeartbeat)
		if heartbeatAge > time.Duration(w.config.HeartbeatIntervalSec*2)*time.Second {
			w.logger.Warn("Worker heartbeat missed",
				"worker_id", workerID,
				"task_id", state.TaskID,
				"heartbeat_age", heartbeatAge.Round(time.Second),
			)

			w.fireAlert(WatchdogAlert{
				Type:      AlertHeartbeat,
				WorkerID:  workerID,
				TaskID:    state.TaskID,
				StepID:    state.StepID,
				Message:   fmt.Sprintf("heartbeat missed for %v", heartbeatAge.Round(time.Second)),
				Duration:  elapsed,
				Iteration: state.Iteration,
			})
		}

		// Check for stuck state: same stage for too many iterations AND the
		// worker's heartbeat is stale (worker is not making forward progress).
		// The original condition `state.LastHeartbeat.Sub(state.StartTime) < time.Second`
		// was always false for workers with stuckCount+ iterations (they've
		// been alive longer than 1 second by definition), making this dead code.
		// Compare heartbeat staleness against `now` instead.
		if state.Iteration >= stuckCount && now.Sub(state.LastHeartbeat) > time.Duration(w.config.HeartbeatIntervalSec*2)*time.Second {
			state.IsStuck = true
			w.logger.Warn("Worker appears stuck",
				"worker_id", workerID,
				"task_id", state.TaskID,
				"iterations", state.Iteration,
				"stage", state.Stage,
			)

			w.fireAlert(WatchdogAlert{
				Type:      AlertStuck,
				WorkerID:  workerID,
				TaskID:    state.TaskID,
				StepID:    state.StepID,
				Message:   fmt.Sprintf("worker stuck at stage %s for %d iterations", state.Stage, state.Iteration),
				Duration:  elapsed,
				Iteration: state.Iteration,
			})
		}
	}
}

// fireAlert sends an alert to the alert channel (non-blocking).
func (w *Watchdog) fireAlert(alert WatchdogAlert) {
	select {
	case w.alertCh <- alert:
	default:
		w.logger.Warn("Alert channel full, dropping alert",
			"alert_type", alert.Type,
			"worker_id", alert.WorkerID,
		)
	}
}
