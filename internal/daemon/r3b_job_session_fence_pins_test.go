package daemon

// Owner ruling 3b integration pins (2026-11-27, the F15 handoff closure):
// the execution-time session fence for scheduler-fired shell jobs must deny
// an out-of-root command at FIRE TIME through the REAL daemon boot wiring —
// NewComponents (which builds jobDeps and chains the FenceFactory closure at
// components.go's scheduler block) → the scheduler's own store round-trip →
// RunNow → ShellJob.Execute's phase-3 fence judgment.
//
// Non-vacuity: both pins drive the job through the REAL production path.
// On a tree without the FenceFactory chain, the out-of-root job executes and
// writes its output (pin 1 fails on the absent settled result); on a tree
// that arms on an EMPTY SessionRoot, the legacy control's in-CWD write is
// denied and the caller-CWD record never appears (pin 2 fails both ways).

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/scheduler"
)

// bootWithSchedulerFence builds the daemon the way boot does with the
// scheduler enabled and the fence ON, then extracts the production
// scheduler wired with jobDeps (FenceFactory included).
func bootWithSchedulerFence(t *testing.T) (*Components, *scheduler.Scheduler) {
	t.Helper()
	logger := testLogger(t)
	msgBus := bus.New(nil, logger)
	tmpDir := t.TempDir()

	cfg := config.DefaultConfig()
	cfg.Daemon.DataDir = tmpDir
	cfg.Scheduler.Enabled = true
	cfg.Security.FenceEnabled = true
	cfg.Security.AllowedPaths = []string{tmpDir}

	comps, err := NewComponents(context.Background(), cfg, msgBus, logger)
	if err != nil {
		t.Fatalf("NewComponents: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = comps.Stop(ctx)
	})
	if comps.Scheduler == nil {
		t.Fatal("precondition: Scheduler is nil with cfg.Scheduler.Enabled=true")
	}
	// Components.Start is the REAL production start path (scheduler.Start
	// → loadPersistedJobs → createJob → CreateJobWithDeps → factory
	// consult). Start runs on a LIVE context: RunNow derives its
	// shutdown-aware run-now context from the scheduler's start context
	// (S6-17), so a canceled one would cancel every fired job mid-run. The
	// context-bound handlers started here are torn down by the Cleanup
	// Stop above.
	startCtx, cancelStart := context.WithCancel(context.Background())
	t.Cleanup(cancelStart)
	go func() { _ = comps.Start(startCtx) }()
	// Wait for the synchronous start blocks (scheduler.Start included) to
	// complete: the scheduler reports running.
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if comps.Scheduler != nil && func() bool {
			row, err := schedRunning(comps.Scheduler)
			_ = row
			return err == nil
		}() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	return comps, comps.Scheduler
}

// schedRunning probes whether the scheduler accepts manual runs (the
// observable "started" state). RunNow on a stopped scheduler errors
// immediately, so a cheap probe is a no-op trigger on a throwaway id.
func schedRunning(s *scheduler.Scheduler) (string, error) {
	err := s.RunNow("r3b-probe-nonexistent")
	if err != nil && strings.Contains(err.Error(), "not found") {
		return "", nil // running: the job lookup happened past the running gate
	}
	return "", err // "scheduler not running" or another pre-gate error
}

// schedulerRow shaped for the store: the row schedule_create persists.
func r3bRow(id, command, sessionRoot string) scheduler.JobConfig {
	return scheduler.JobConfig{
		ID: id, Name: id, Type: scheduler.JobTypeShell, Schedule: "@yearly",
		ShellConfig: &scheduler.ShellJobConfig{
			Command:     "/bin/sh",
			Args:        []string{"-c", command},
			CaptureOut:  true,
			SessionRoot: sessionRoot,
		},
	}
}

// TestDaemonFenceFactoryDeniesOutOfRootAtFireTime (F15's daemon-lane pin):
// a shell job whose persisted SessionRoot is DIR, fired through the REAL
// scheduler (RunNow) on the REAL boot wiring, targeting a path outside DIR,
// must settle FAILED with "session fence" in the error and spawn nothing.
func TestDaemonFenceFactoryDeniesOutOfRootAtFireTime(t *testing.T) {
	_, sched := bootWithSchedulerFence(t)
	root := t.TempDir()

	// Persist through the scheduler's OWN store exactly as the creation
	// tool does, then reload — the recovery shape (loadPersistedJobs →
	// CreateJobWithDeps → NewShellJobWithDeps → factory consult).
	// ScheduleConfig is the REAL creation path (tool parity): createJob →
	// CreateJobWithDeps → NewShellJobWithDeps factory consult on the LIVE
	// scheduler, persisted for the recovery lane too. The canceled
	// Components.Start already started the scheduler, so the job is live
	// immediately — no extra Start call.
	row := r3bRow("r3b-daemon-deny", "cat /etc/hosts > /tmp/r3b-must-not-exist.txt", root)
	if _, err := sched.ScheduleConfig(row); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	t.Cleanup(func() { _ = sched.Stop(context.Background()) })

	if err := sched.RunNow(row.ID); err != nil {
		t.Fatalf("RunNow: %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	var got scheduler.JobExecutionResult
	var found bool
	for time.Now().Before(deadline) {
		if r, ok := sched.GetJobResult(row.ID); ok && r.Status != "" {
			got, found = r, true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !found {
		t.Fatal("no settled result within 10s — the job never ran through the wired fence")
	}
	if got.Status != scheduler.JobStatusFailed {
		t.Fatalf("R3b: out-of-root job settled %q; want failed (the execution-time fence must DENY it)", got.Status)
	}
	if !strings.Contains(got.Error, "session fence") {
		t.Fatalf("R3b: denial error %q; want the session-fence identity", got.Error)
	}
	if _, err := os.Stat("/tmp/r3b-must-not-exist.txt"); err == nil {
		_ = os.Remove("/tmp/r3b-must-not-exist.txt")
		t.Fatal("R3b: the denied command's output file EXISTS — the child was spawned")
	}
}

// TestDaemonFenceFactoryLegacyRowUnfenced: a pre-existing row (empty
// SessionRoot, the pre-ruling store shape) keeps the legacy posture through
// the REAL boot: it executes (fence never armed) in the test process's CWD.
func TestDaemonFenceFactoryLegacyRowUnfenced(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	outFile := filepath.Join(cwd, "meept-r3b-daemon-legacy-probe.txt")
	t.Cleanup(func() { _ = os.Remove(outFile) })
	_ = os.Remove(outFile)

	_, sched := bootWithSchedulerFence(t)

	// Empty SessionRoot = the legacy row shape. ScheduleConfig goes through
	// the same live armed scheduler.
	row := r3bRow("r3b-daemon-legacy", "pwd > "+outFile, "")
	if _, err := sched.ScheduleConfig(row); err != nil {
		t.Fatalf("ScheduleConfig: %v", err)
	}
	t.Cleanup(func() { _ = sched.Stop(context.Background()) })

	if err := sched.RunNow(row.ID); err != nil {
		t.Fatalf("RunNow: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var got scheduler.JobExecutionResult
	var found bool
	for time.Now().Before(deadline) {
		if r, ok := sched.GetJobResult(row.ID); ok && r.Status != "" {
			got, found = r, true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !found {
		t.Fatal("no settled result within 10s for the legacy control")
	}
	if got.Status != scheduler.JobStatusSucceeded {
		t.Fatalf("R3b legacy: unfenced row settled %q (%s); want succeeded — an empty SessionRoot must arm NOTHING", got.Status, got.Error)
	}
	rec, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("legacy run produced no output: %v", err)
	}
	if strings.TrimSpace(string(rec)) != cwd {
		t.Fatalf("R3b legacy: child ran in %q; want the caller CWD %q (legacy posture regressed)", strings.TrimSpace(string(rec)), cwd)
	}
}
