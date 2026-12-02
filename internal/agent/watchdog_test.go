package agent

import (
	"context"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

func TestNewWatchdog(t *testing.T) {
	cfg := config.WatchdogConfig{
		Enabled:              true,
		TimeoutMinutes:       5,
		HeartbeatIntervalSec: 10,
		MaxIterations:        30,
		StuckIterationCount:  3,
	}

	w := NewWatchdog(cfg, nil)
	if w == nil {
		t.Fatal("expected non-nil watchdog")
	}
	if w.ActiveWorkerCount() != 0 {
		t.Errorf("expected 0 active workers, got %d", w.ActiveWorkerCount())
	}
}

func TestWatchdog_RegisterUnregisterWorker(t *testing.T) {
	cfg := config.WatchdogConfig{Enabled: true, TimeoutMinutes: 10}
	w := NewWatchdog(cfg, nil)

	_, cancel := context.WithCancel(context.Background())
	defer cancel()

	w.RegisterWorker("w1", "task1", "step1", cancel)
	if w.ActiveWorkerCount() != 1 {
		t.Errorf("expected 1 active worker, got %d", w.ActiveWorkerCount())
	}

	state, ok := w.GetWorkerState("w1")
	if !ok {
		t.Fatal("expected worker state to exist")
	}
	if state.WorkerID != "w1" {
		t.Errorf("expected worker ID w1, got %s", state.WorkerID)
	}
	if state.TaskID != "task1" {
		t.Errorf("expected task ID task1, got %s", state.TaskID)
	}
	if state.StepID != "step1" {
		t.Errorf("expected step ID step1, got %s", state.StepID)
	}

	w.UnregisterWorker("w1")
	if w.ActiveWorkerCount() != 0 {
		t.Errorf("expected 0 active workers after unregister, got %d", w.ActiveWorkerCount())
	}

	_, ok = w.GetWorkerState("w1")
	if ok {
		t.Error("expected worker state to be gone after unregister")
	}
}

func TestWatchdog_UpdateHeartbeat(t *testing.T) {
	cfg := config.WatchdogConfig{Enabled: true, TimeoutMinutes: 10}
	w := NewWatchdog(cfg, nil)

	_, cancel := context.WithCancel(context.Background())
	defer cancel()

	w.RegisterWorker("w1", "task1", "step1", cancel)

	// Update heartbeat
	w.UpdateHeartbeat("w1", 5, StageExecuting)

	state, ok := w.GetWorkerState("w1")
	if !ok {
		t.Fatal("expected worker state")
	}
	if state.Iteration != 5 {
		t.Errorf("expected iteration 5, got %d", state.Iteration)
	}
	if state.Stage != StageExecuting {
		t.Errorf("expected stage executing, got %s", state.Stage)
	}

	// Update non-existent worker should not panic
	w.UpdateHeartbeat("nonexistent", 1, StageThinking)
}

func TestWatchdog_TimeoutDetection(t *testing.T) {
	cfg := config.WatchdogConfig{
		Enabled:              true,
		TimeoutMinutes:       0, // Will use 1ns effectively via direct check
		HeartbeatIntervalSec: 1,
		MaxIterations:        50,
		StuckIterationCount:  5,
	}
	w := NewWatchdog(cfg, nil)

	_, cancel := context.WithCancel(context.Background())

	// Register a worker
	w.RegisterWorker("w1", "task1", "step1", cancel)

	// Manually set start time to past to simulate timeout
	w.mu.Lock()
	state := w.workers["w1"]
	state.StartTime = time.Now().Add(-11 * time.Minute) // Exceeds 10 min default
	w.mu.Unlock()

	// Run check
	w.checkWorkers()

	// Worker should be removed due to timeout
	if w.ActiveWorkerCount() != 0 {
		t.Errorf("expected 0 active workers after timeout, got %d", w.ActiveWorkerCount())
	}

	// Check alert was sent
	select {
	case alert := <-w.Alerts():
		if alert.Type != AlertTimeout {
			t.Errorf("expected timeout alert, got %s", alert.Type)
		}
		if alert.WorkerID != "w1" {
			t.Errorf("expected worker w1, got %s", alert.WorkerID)
		}
	case <-time.After(time.Second):
		t.Error("expected alert but none received")
	}
}

func TestWatchdog_MaxIterationsDetection(t *testing.T) {
	cfg := config.WatchdogConfig{
		Enabled:              true,
		TimeoutMinutes:       10,
		HeartbeatIntervalSec: 1,
		MaxIterations:        5,
		StuckIterationCount:  10,
	}
	w := NewWatchdog(cfg, nil)

	_, cancel := context.WithCancel(context.Background())

	w.RegisterWorker("w1", "task1", "step1", cancel)

	// Set iteration past max
	w.mu.Lock()
	state := w.workers["w1"]
	state.Iteration = 6 // Exceeds MaxIterations=5
	w.mu.Unlock()

	w.checkWorkers()

	if w.ActiveWorkerCount() != 0 {
		t.Errorf("expected 0 workers after max iterations, got %d", w.ActiveWorkerCount())
	}

	select {
	case alert := <-w.Alerts():
		if alert.Type != AlertMaxIter {
			t.Errorf("expected max iterations alert, got %s", alert.Type)
		}
	case <-time.After(time.Second):
		t.Error("expected alert")
	}
}

func TestWatchdog_CaptureReport(t *testing.T) {
	cfg := config.WatchdogConfig{Enabled: true}
	w := NewWatchdog(cfg, nil)

	_, cancel := context.WithCancel(context.Background())
	defer cancel()

	w.RegisterWorker("w1", "task1", "step1", cancel)
	w.UpdateHeartbeat("w1", 3, StageValidating)

	// CaptureReport called from outside checkWorkers uses its own locking
	report := w.CaptureReport("w1", "partial output here")
	if report == nil {
		t.Fatal("expected report")
	}
	if report.WorkerID != "w1" {
		t.Errorf("expected worker w1, got %s", report.WorkerID)
	}
	if report.TaskID != "task1" {
		t.Errorf("expected task task1, got %s", report.TaskID)
	}
	if report.Iterations != 3 {
		t.Errorf("expected 3 iterations, got %d", report.Iterations)
	}
	if report.Stage != StageValidating {
		t.Errorf("expected validating stage, got %s", report.Stage)
	}
	if report.PartialResult != "partial output here" {
		t.Errorf("expected partial result, got %s", report.PartialResult)
	}

	// Check report was sent to channel
	select {
	case r := <-w.Reports():
		if r.WorkerID != "w1" {
			t.Errorf("expected report for w1, got %s", r.WorkerID)
		}
	case <-time.After(time.Second):
		t.Error("expected report in channel")
	}

	// Capture for non-existent worker
	nonExistent := w.CaptureReport("nonexistent", "")
	if nonExistent != nil {
		t.Error("expected nil for non-existent worker")
	}
}

func TestWatchdog_StartStop(t *testing.T) {
	cfg := config.WatchdogConfig{
		Enabled:              true,
		TimeoutMinutes:       10,
		HeartbeatIntervalSec: 1,
	}
	w := NewWatchdog(cfg, nil)

	w.Start(context.Background())

	// Give it a moment to start
	time.Sleep(50 * time.Millisecond)

	w.Stop()

	if w.ActiveWorkerCount() != 0 {
		t.Errorf("expected 0 workers, got %d", w.ActiveWorkerCount())
	}
}

func TestWatchdog_Disabled(t *testing.T) {
	cfg := config.WatchdogConfig{Enabled: false}
	w := NewWatchdog(cfg, nil)

	// Start should be a no-op
	w.Start(context.Background())
	w.Stop()

	// No background goroutine should have started
	// This just verifies no panics or errors
}

// --- delegate stall watchdog + tool-call budget (2026-12-02) ----------

func newStallWatchdog() (*Watchdog, *func()) {
	cfg := config.WatchdogConfig{
		Enabled:              true,
		TimeoutMinutes:       10,
		HeartbeatIntervalSec: 30,
		MaxIterations:        50,
		StuckIterationCount:  5,
		LLMStallSeconds:      1800,
	}
	w := NewWatchdog(cfg, nil)
	return w, nil
}

func TestWatchdog_SetWorkerBudget_DefaultAndDisable(t *testing.T) {
	w, _ := newStallWatchdog()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	w.RegisterWorker("coder:c1", "", "c1", cancel)

	// stall==0 -> global default (1800s from config).
	w.SetWorkerBudget("coder:c1", 0, 100)
	st, ok := w.GetWorkerState("coder:c1")
	if !ok {
		t.Fatal("worker missing")
	}
	if st.StallWindow != 30*time.Minute {
		t.Errorf("StallWindow = %v, want 30m (global default)", st.StallWindow)
	}
	if st.ToolBudget != 100 || st.ToolHardCap != 200 {
		t.Errorf("budget = %d/%d, want 100/200", st.ToolBudget, st.ToolHardCap)
	}

	// stall<0 -> explicit disable for this child (tool budget still arms).
	w.SetWorkerBudget("coder:c1", -time.Second, 50)
	st, _ = w.GetWorkerState("coder:c1")
	if st.StallWindow != 0 {
		t.Errorf("StallWindow = %v, want 0 (explicit disable)", st.StallWindow)
	}
	if st.ToolBudget != 50 {
		t.Errorf("ToolBudget = %d, want 50", st.ToolBudget)
	}
}

func TestWatchdog_LLMStallAborts(t *testing.T) {
	w, _ := newStallWatchdog()
	canceled := false
	w.RegisterWorker("coder:c1", "", "conv-1", func() { canceled = true })
	w.SetWorkerBudget("coder:c1", 60*time.Second, 0)
	w.UpdateHeartbeat("coder:c1", 1, StageThinking)

	// Advance the clock past the stall window with zero deltas.
	w.mu.Lock()
	w.workers["coder:c1"].LLMCallStart = w.now().Add(-90 * time.Second)
	w.mu.Unlock()

	w.checkWorkers()

	if !canceled {
		t.Error("stalled worker must be cancelled")
	}
	if w.ActiveWorkerCount() != 0 {
		t.Errorf("stalled worker must be removed, count=%d", w.ActiveWorkerCount())
	}
	if reason, ok := w.LastAbortReason("coder:c1"); !ok || reason != "llm_stalled" {
		t.Errorf("LastAbortReason(worker) = %q,%v want llm_stalled,true", reason, ok)
	}
	// The step-key twin is what the delegate settle path reads.
	if reason, ok := w.LastAbortReason("conv-1"); !ok || reason != "llm_stalled" {
		t.Errorf("LastAbortReason(step) = %q,%v want llm_stalled,true", reason, ok)
	}
	select {
	case a := <-w.Alerts():
		if a.Type != AlertStall {
			t.Errorf("alert type = %s, want %s", a.Type, AlertStall)
		}
	default:
		t.Error("expected a stall alert")
	}
}

func TestWatchdog_DeltaReArmsStallClock(t *testing.T) {
	w, _ := newStallWatchdog()
	canceled := false
	w.RegisterWorker("coder:c1", "", "conv-1", func() { canceled = true })
	w.SetWorkerBudget("coder:c1", 60*time.Second, 0)
	w.UpdateHeartbeat("coder:c1", 1, StageThinking)

	// Silent for 45s, then a streamed delta arrives -> 15s of silence
	// remain: a long LIVE answer must never trip the stall lane.
	w.mu.Lock()
	w.workers["coder:c1"].LLMCallStart = w.now().Add(-45 * time.Second)
	w.mu.Unlock()
	w.NoteLLMProgress("coder:c1")

	w.checkWorkers()

	if canceled {
		t.Error("a streamed (progressing) call must not be aborted")
	}
	if w.ActiveWorkerCount() != 1 {
		t.Errorf("worker should stay registered, count=%d", w.ActiveWorkerCount())
	}
}

func TestWatchdog_ToolStageStallAborts(t *testing.T) {
	w, _ := newStallWatchdog()
	canceled := false
	w.RegisterWorker("coder:c1", "", "conv-1", func() { canceled = true })
	w.SetWorkerBudget("coder:c1", 60*time.Second, 0)
	w.UpdateHeartbeat("coder:c1", 1, StageExecuting)

	// Tool stage silent for 2.5x the window (a wedged subprocess).
	w.mu.Lock()
	w.workers["coder:c1"].LastHeartbeat = w.now().Add(-150 * time.Second)
	w.mu.Unlock()

	w.checkWorkers()

	if !canceled {
		t.Error("wedged tool stage must be cancelled")
	}
	if reason, ok := w.LastAbortReason("conv-1"); !ok || reason != "tool_stalled" {
		t.Errorf("abort reason = %q,%v want tool_stalled,true", reason, ok)
	}
}

func TestWatchdog_ArmedChildExemptFromWallTimeout(t *testing.T) {
	w, _ := newStallWatchdog()
	canceled := false
	w.RegisterWorker("coder:c1", "", "conv-1", func() { canceled = true })
	w.SetWorkerBudget("coder:c1", 30*time.Minute, 500)
	// Alive 11 minutes (past TimeoutMinutes) but progressing.
	w.mu.Lock()
	w.workers["coder:c1"].StartTime = w.now().Add(-11 * time.Minute)
	w.workers["coder:c1"].LastHeartbeat = w.now()
	w.workers["coder:c1"].LLMCallStart = w.now()
	w.mu.Unlock()

	w.checkWorkers()

	if canceled {
		t.Error("an armed, progressing child must NOT hit the blind wall timeout")
	}
	if w.ActiveWorkerCount() != 1 {
		t.Errorf("worker should stay registered, count=%d", w.ActiveWorkerCount())
	}
}

func TestWatchdog_UnarmedChildKeepsLegacyTimeout(t *testing.T) {
	w, _ := newStallWatchdog()
	canceled := false
	w.RegisterWorker("coder:c1", "", "conv-1", func() { canceled = true })
	w.mu.Lock()
	w.workers["coder:c1"].StartTime = w.now().Add(-11 * time.Minute)
	w.mu.Unlock()

	w.checkWorkers()

	if !canceled {
		t.Error("non-delegate workers keep the legacy elapsed timeout")
	}
	if reason, ok := w.LastAbortReason("conv-1"); !ok || reason != "turn_timeout" {
		t.Errorf("abort reason = %q,%v want turn_timeout,true", reason, ok)
	}
}

func TestWatchdog_ToolBudgetSoftAndHard(t *testing.T) {
	w, _ := newStallWatchdog()
	canceled := false
	w.RegisterWorker("coder:c1", "", "conv-1", func() { canceled = true })
	w.SetWorkerBudget("coder:c1", 60*time.Second, 10)

	// Soft crossing: 10 calls -> ONE observation alert, never cancels.
	w.NoteToolBatch("coder:c1", 10)
	w.checkWorkers()
	if canceled {
		t.Fatal("soft budget crossing must not cancel")
	}
	select {
	case a := <-w.Alerts():
		if a.Type != AlertBudget {
			t.Errorf("alert = %s, want %s", a.Type, AlertBudget)
		}
	default:
		t.Fatal("expected a budget observation alert")
	}
	st, _ := w.GetWorkerState("coder:c1")
	if !st.BudgetAlerted {
		t.Error("BudgetAlerted flag must be set")
	}
	if n, alerted, ok := w.WorkerProgress("conv-1"); !ok || n != 10 || !alerted {
		t.Errorf("WorkerProgress = %d,%v,%v want 10,true,true", n, alerted, ok)
	}

	// Second check pass must not double-alert.
	w.checkWorkers()
	select {
	case a := <-w.Alerts():
		t.Errorf("unexpected second alert: %s", a.Type)
	default:
	}

	// Hard cap (2x): 10 more calls -> cancel with budget_exceeded.
	w.NoteToolBatch("coder:c1", 10)
	w.checkWorkers()
	if !canceled {
		t.Error("hard cap must cancel")
	}
	if reason, ok := w.LastAbortReason("conv-1"); !ok || reason != "budget_exceeded" {
		t.Errorf("abort reason = %q,%v want budget_exceeded,true", reason, ok)
	}
}

func TestWatchdog_ArmedChildSkipsMaxIterAbort(t *testing.T) {
	w, _ := newStallWatchdog()
	canceled := false
	w.RegisterWorker("coder:c1", "", "conv-1", func() { canceled = true })
	w.SetWorkerBudget("coder:c1", 30*time.Minute, 500)
	w.UpdateHeartbeat("coder:c1", 999, StageThinking) // past MaxIterations=50
	w.mu.Lock()
	w.workers["coder:c1"].LLMCallStart = w.now()
	w.mu.Unlock()

	w.checkWorkers()

	if canceled {
		t.Error("armed child must not hit the legacy max-iteration abort")
	}
	if w.ActiveWorkerCount() != 1 {
		t.Errorf("worker should stay registered, count=%d", w.ActiveWorkerCount())
	}
}
