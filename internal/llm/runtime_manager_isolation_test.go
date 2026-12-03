package llm

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain_OrphanSweepLeavesSleep30ShapeAlone pins the runtime-manager sweep
// isolation behind the 2026-12-01 regression-close flake (open item O4). The
// failing sweep log carried the kill WARN ("orphan sweep: stopping runtime
// left behind by a previous meept process", endpoint llama-swap-upstream)
// INSIDE the internal/llm package sweep while
// TestRuntimeManager_StartStop_ShortLivedProcess failed "did not become
// healthy" under the same -p 2 full-suite load: the suite's runtime-manager
// fixtures are the exact shape a mis-aimed widened sweep targets — a
// ppid==1 short-lived process in its own process group, no port flag, seconds
// old (too young for every age bound).
//
// The pin drives the REAL fixture shape through the REAL detection path and
// asserts the things a test binary CAN guarantee about it:
//   - the fixture exists as a genuine ppid==1 `sleep 30` in the process
//     table (not a stubbed double),
//   - it IS reachable by bare detection (the candidate shape is real —
//     matched asserted positively, not assumed),
//   - the manager-level sweep over the live table signals NOTHING in a test
//     run (the llama-swap pid-file gate derives from the production home,
//     which carries no test-written pid file, so the widened arm stands
//     down — pinned, not assumed),
//   - the stale-record age bound cannot be beaten by fixture timescales.
//
// The red-proof of the pre-fix shape lives in the fixwave report
// (.hermes/audits/2026-12-03-o4-runtime-manager-sweep-isolation.md).
func TestMain_OrphanSweepLeavesSleep30ShapeAlone(t *testing.T) {
	// The fixture shape: a short-lived `sleep` re-parented to init via a
	// nohup-exec'd shell, command line a bare `sleep 30` with no port
	// anywhere in it — exactly what a dead runtime-manager test fixture
	// leaves behind.
	launch := exec.Command("/bin/sh", "-c", "nohup sleep 30 >/dev/null 2>&1 &")
	if err := launch.Run(); err != nil {
		t.Skipf("cannot launch re-parented sleep fixture: %v", err)
	}
	var sleepPID int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && sleepPID == 0 {
		procs, err := ListRuntimeProcesses()
		if err == nil {
			for _, p := range procs {
				if p.PPID == 1 && matchesSpawnCommand(p.Command, []string{"sleep", "30"}) {
					sleepPID = p.PID
					break
				}
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	if sleepPID == 0 {
		t.Skip("no re-parented sleep observed in this environment")
	}
	t.Cleanup(func() {
		_ = syscall.Kill(sleepPID, syscall.SIGKILL)
	})

	// The runtime-manager suite's endpoint shape: sweepable config (AutoStop
	// true, spawn command present), spawn command with NO port token — so the
	// duplicate-spawn probe never fires and argv equality is the only match
	// rule. The real ppid==1 fixture MUST be reported by bare detection: that
	// is the production contract for a genuinely dead daemon's leftover, and
	// asserting it positively keeps this pin from degenerating into a
	// detection-does-nothing tautology.
	cfgs := []*RuntimeConfig{{
		EndpointKey:  "llama-cpp:127.0.0.1:7791",
		AutoStop:     true,
		SpawnCommand: []string{"sleep", "30"},
	}}
	orphans, err := FindOrphanRuntimesWithRecords(cfgs, nil, ListRuntimeProcesses)
	if err != nil {
		t.Skipf("process scan unavailable: %v", err)
	}
	matched := false
	for _, o := range orphans {
		if o.PID == sleepPID {
			matched = true
		}
	}
	if !matched {
		t.Fatalf("detection lost the real ppid==1 sleep-30 fixture (pid %d); the candidate shape must stay reachable for production leftovers", sleepPID)
	}

	// The ACT half must stand down inside a test binary. A `go test` run arms
	// none of the daemon sweep's activation windows: no daemon boot, no
	// test-written spawn records at the production home, and the swap
	// pid-file gate resolves through the production home (quiet). Drive the
	// real manager over the real table and assert zero signals — this is the
	// row that goes RED the day the gates fuse to a test binary again.
	mgr := NewRuntimeManager(slog.New(slog.DiscardHandler))
	mgr.sweepLister = ListRuntimeProcesses
	var signalled []int
	mgr.sweepSignal = func(pid int, _ syscall.Signal) error {
		signalled = append(signalled, pid)
		return nil
	}
	if reaped := mgr.SweepOrphanRuntimes(0, nil); len(reaped) != 0 {
		t.Fatalf("a `go test` binary's manager reaped %v — the boot sweep must be activation-gated away from test runs", reaped)
	}
	if len(signalled) != 0 {
		t.Fatalf("signals reached %v inside a test run — sweep isolation broken", signalled)
	}

	// The swap-gate derivation is MEEPT_HOME-only (the one variable a leak
	// audit checks): point it at a fresh empty home and it must move there —
	// never silently fall back to a second source. t.Setenv restores the
	// entry value automatically at test end.
	tmpHome := t.TempDir()
	t.Setenv("MEEPT_HOME", tmpHome)
	if got := SwapOrphanSweepPIDFile(); got != filepath.Join(tmpHome, "run", "llama-swap.pid") {
		t.Fatalf("swap gate is not MEEPT_HOME-derived: got %q", got)
	}

	// The stale-record age bound cannot be beaten by fixture timescales:
	// ScratchRecordStaleAfter (30m) must exceed any plausible loaded-runner
	// package duration, so a seconds-old rig record is never actionable even
	// if a rig home were scanned.
	if ScratchRecordStaleAfter < 10*time.Minute {
		t.Fatalf("scratch stale bound %v is too tight for a loaded -p 2 package run", ScratchRecordStaleAfter)
	}
}

// TestMain_ScratchRigDiscoveryStaysTempScoped pins the scratch-rig discovery
// scope: every run dir the rig scan returns must live under an OS temp root —
// never under the production home, never under the repo. A discovery widening
// that swept production homes would convert every boot sweep into a
// production-runtime reaper. The positive half (a real rig dir IS discovered)
// lives in TestScratchRigDirs_MapsRigLayout; this test adds the
// temp-root-boundary assertion so a discovery widening cannot go unreviewed.
func TestMain_ScratchRigDiscoveryStaysTempScoped(t *testing.T) {
	for _, dir := range scratchRigDirs() {
		if !strings.HasPrefix(dir, "/tmp") && !strings.HasPrefix(dir, "/private/tmp") && !strings.HasPrefix(dir, os.TempDir()) {
			t.Errorf("scratch-rig discovery produced a non-temp dir: %q", dir)
		}
	}
}
