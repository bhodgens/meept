package llm

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// TestSweepActivationEnvIsolation pins the sweep-isolation disposition of the
// 2026-12-01 regression-close flake (runtime-manager sweep isolation,
// open item O4). The failing sweep log carried the kill WARN
// ("orphan sweep: stopping runtime left behind by a previous meept process",
// endpoint llama-swap-upstream) INSIDE the internal/llm package sweep while
// TestRuntimeManager_StartStop_ShortLivedProcess failed "did not become
// healthy" under the same -p 2 load. The suite's runtime-manager fixtures are
// the exact shape the widened boot sweep targets when its activation gates
// fire — a ppid==1 short-lived process (`sleep 30`, own process group, no
// port flag, seconds old, too young for every age bound) — so the isolation
// contract is pinned against the REAL detection paths:
//
//  1. The llama-swap pid-file gate derives from MEEPT_HOME ONLY (the one
//     variable a leak audit checks) and stands down without a pid file —
//     the production home's quiet state a test binary observes.
//  2. A REAL ppid==1 `sleep 30` (the fixture shape) is reachable by bare
//     detection (asserted positively — the candidate shape stays real for
//     production leftovers of genuinely dead daemons) while the manager
//     sweep over the live table signals NOTHING in a test run.
//  3. The stale-record age bound cannot be beaten by fixture timescales.
//  4. The swap pid-file polarity against the REAL liveness read: a live
//     proxy's pid file never arms the widened sweep.
//
// The red-proof of the pre-fix shape lives in the fixwave report
// (.hermes/audits/2026-12-03-o4-runtime-manager-sweep-isolation.md).
func TestSweepActivationEnvIsolation(t *testing.T) {
	if _, err := exec.LookPath("pgrep"); err != nil {
		t.Skip("pgrep unavailable; cannot observe the real sweep activation")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh unavailable")
	}
	prodHome := os.Getenv("MEEPT_HOME")
	prodGate := SwapOrphanSweepPIDFile()
	dead, reason := swapPIDFileDead(prodGate)
	t.Logf("production swap gate %s dead=%v reason=%q", prodGate, dead, reason)

	// Row 1 — the gate's derivation is MEEPT_HOME, unambiguously: setting it
	// must move the gate, unsetting it must fall to the home-dir default.
	// One variable, so "did a test leak MEEPT_HOME into the sweep?" stays a
	// one-line audit.
	tmpHome := t.TempDir()
	t.Setenv("MEEPT_HOME", tmpHome)
	if got := SwapOrphanSweepPIDFile(); got != filepath.Join(tmpHome, "run", "llama-swap.pid") {
		t.Fatalf("swap gate is not MEEPT_HOME-derived: got %q", got)
	}
	if d, _ := swapPIDFileDead(SwapOrphanSweepPIDFile()); d {
		t.Fatal("swap gate armed against an empty test home")
	}
	if prodHome == "" {
		os.Unsetenv("MEEPT_HOME")
		defer os.Setenv("MEEPT_HOME", prodHome)
		home, homeErr := os.UserHomeDir()
		if homeErr == nil {
			if got := SwapOrphanSweepPIDFile(); got != filepath.Join(home, ".meept", "run", "llama-swap.pid") {
				t.Fatalf("swap gate fallback is not the home-dir default: got %q", got)
			}
		}
	}
	t.Setenv("MEEPT_HOME", prodHome)
	if got := SwapOrphanSweepPIDFile(); got != prodGate {
		t.Fatalf("MEEPT_HOME restore failed: got %q, want %q", got, prodGate)
	}

	// Row 2 — REAL ppid==1 short-lived processes (the runtime-manager fixture
	// shape) exist on this host mid-package: launch one through the same
	// nohup-exec pattern the failing sweep's log proved live in that window.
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
	// rule. A real ppid==1 `sleep 30` on this host DOES match bare
	// FindOrphanRuntimesWithRecords: that is production's intended behavior
	// for a genuinely dead daemon's leftover, so the match is asserted
	// POSITIVELY (detection losing the shape would blind production too).
	// What a test binary must never do is ACT — the next row pins that.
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
	// real manager over the real table and assert zero reaped pids and zero
	// signals — this is the row that goes RED the day the gates fuse to a
	// test binary again.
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

	// Row 3 — the stale-record age bound cannot be beaten by fixture
	// timescales: ScratchRecordStaleAfter (30m) must exceed any plausible
	// loaded-runner package duration, so a seconds-old rig record is never
	// actionable even if a rig home were scanned.
	if ScratchRecordStaleAfter < 10*time.Minute {
		t.Fatalf("scratch stale bound %v is too tight for a loaded -p 2 package run", ScratchRecordStaleAfter)
	}

	// Row 4 — the swap-polarity pin against the REAL swapPIDFileDead liveness
	// read: a pid file naming THIS test process (guaranteed alive) must stand
	// the widened sweep down even with a live-looking candidate in range. No
	// stubbed liveness: this is the exact read production does.
	liveFile := filepath.Join(t.TempDir(), "llama-swap.pid")
	if err := os.WriteFile(liveFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		t.Fatalf("write live pid file: %v", err)
	}
	deadLive, reasonLive := swapPIDFileDead(liveFile)
	if deadLive {
		t.Fatalf("pid file naming a live pid must not arm the sweep (reason=%q)", reasonLive)
	}
}
