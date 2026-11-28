package llm

// Unit tests for the llama-swap orphan-sweep widening (llama-swap-runtime
// tree, 02-daemon-integration leaf 02, orchestrator Notes decision):
//
//	reap a ppid==1 llama-server/mlx_lm process on ports 5800-5899 ONLY
//	when the llama-swap pid file exists AND its pid is dead; NEVER when
//	alive; command-line match required; port range bounded.
//
// The frozen gate files do not cover the sweep; this file is the leaf's own
// BOTH-polarities pin (decision-table: dead pid -> reap candidate; alive pid
// -> never; no pid file -> never; out-of-range port -> never; wrong binary
// -> never).

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

// swapSweepFixture is a pid file + process-table double. signals records
// every pid the sweep tried to signal (the observable: a reaped candidate
// gets SIGTERM'd, a spared one never does).
type swapSweepFixture struct {
	pidFile string
	signals []int
}

func newSwapSweepFixture(t *testing.T, filePID int) *swapSweepFixture {
	t.Helper()
	f := &swapSweepFixture{pidFile: filepath.Join(t.TempDir(), "llama-swap.pid")}
	if filePID > 0 {
		if err := os.WriteFile(f.pidFile, []byte(strconv.Itoa(filePID)+"\n"), 0o644); err != nil {
			t.Fatalf("write pid file: %v", err)
		}
	}
	return f
}

// signaler records signals; every pid in the result was signalled.
func (f *swapSweepFixture) signaler() runtimeSignaler {
	return func(pid int, _ syscall.Signal) error {
		f.signals = append(f.signals, pid)
		return nil
	}
}

// TestSweepWidening_DeadSwapPID_Reaps is the POSITIVE polarity: the llama-swap
// pid file exists and names a verifiably dead pid -> the ppid==1 llama-server
// on port 5801 is a reap candidate.
//
// The pid-file gate reads REAL liveness via signal 0, so the fixture writes a
// pid that cannot exist (a pid space corner no live process holds on any
// platform under test) — dead-by-absence, the same verdict a hard-killed
// proxy leaves behind.
func TestSweepWidening_DeadSwapPID_Reaps(t *testing.T) {
	f := newSwapSweepFixture(t, deadTestPID())
	orphans, err := FindSwapOrphanRuntimes(f.pidFile, func() ([]RuntimeProcInfo, error) {
		return []RuntimeProcInfo{
			{PID: 4242, PPID: 1, Command: "llama-server --model m.gguf --port 5801"},
		}, nil
	})
	if err != nil {
		t.Fatalf("FindSwapOrphanRuntimes: %v", err)
	}
	if len(orphans) != 1 || orphans[0].PID != 4242 {
		t.Fatalf("dead-swap-pid sweep candidates = %+v, want exactly pid 4242", orphans)
	}
}

// TestSweepWidening_AliveSwapPID_NeverReaps is the decisive NEGATIVE polarity:
// the llama-swap pid file exists and names a LIVE pid -> NO candidate is
// returned even though a ppid==1 llama-server sits on a port in range. A live
// proxy owns its children; the sweep must stand down.
//
// processAlive(pid) is signal-0 against the real process table, so the "live"
// pid is THIS test process — guaranteed alive without stubbing.
func TestSweepWidening_AliveSwapPID_NeverReaps(t *testing.T) {
	f := newSwapSweepFixture(t, os.Getpid())
	orphans, err := FindSwapOrphanRuntimes(f.pidFile, func() ([]RuntimeProcInfo, error) {
		return []RuntimeProcInfo{
			{PID: 4242, PPID: 1, Command: "llama-server --model m.gguf --port 5801"},
		}, nil
	})
	if err != nil {
		t.Fatalf("FindSwapOrphanRuntimes: %v", err)
	}
	if len(orphans) != 0 {
		t.Fatalf("alive-swap-pid sweep must stand down, got candidates %+v", orphans)
	}
}

// TestSweepWidening_NoPIDFile_NeverReaps: without a llama-swap pid file there
// is no evidence the ports in range ever belonged to a swap proxy — the ports
// could be anybody's server. Stand down.
func TestSweepWidening_NoPIDFile_NeverReaps(t *testing.T) {
	orphans, err := FindSwapOrphanRuntimes(filepath.Join(t.TempDir(), "absent.pid"), func() ([]RuntimeProcInfo, error) {
		return []RuntimeProcInfo{
			{PID: 4242, PPID: 1, Command: "llama-server --model m.gguf --port 5801"},
		}, nil
	})
	if err != nil {
		t.Fatalf("FindSwapOrphanRuntimes: %v", err)
	}
	if len(orphans) != 0 {
		t.Fatalf("no-pid-file sweep must stand down, got candidates %+v", orphans)
	}
}

// TestSweepWidening_PortRangeBound: the widened predicate is bounded to
// 5800-5899. A ppid==1 llama-server on port 9090 (or 5799) is NOT ours to
// judge even with a dead proxy pid; one on 5800 and one on 5899 ARE.
func TestSweepWidening_PortRangeBound(t *testing.T) {
	f := newSwapSweepFixture(t, deadTestPID())
	orphans, err := FindSwapOrphanRuntimes(f.pidFile, func() ([]RuntimeProcInfo, error) {
		return []RuntimeProcInfo{
			{PID: 111, PPID: 1, Command: "llama-server --port 5799"}, // below range: never
			{PID: 222, PPID: 1, Command: "llama-server --port 5800"}, // min edge: candidate
			{PID: 333, PPID: 1, Command: "llama-server --port 5899"}, // max edge: candidate
			{PID: 444, PPID: 1, Command: "llama-server --port 9090"}, // above range: never
			{PID: 555, PPID: 1, Command: "llama-server --model m"},   // no port flag: never
		}, nil
	})
	if err != nil {
		t.Fatalf("FindSwapOrphanRuntimes: %v", err)
	}
	got := map[int]bool{}
	for _, o := range orphans {
		got[o.PID] = true
	}
	if !got[222] || !got[333] {
		t.Fatalf("in-range candidates missing: got %+v, want 222 and 333", orphans)
	}
	if got[111] || got[444] || got[555] {
		t.Fatalf("out-of-range/no-port processes must never be candidates: %+v", orphans)
	}
}

// TestSweepWidening_CommandLineMatchRequired: only llama-server / mlx_lm
// binaries inside the range are candidates — an unrelated process (a user's
// dev server) on port 5810 must never be swept.
func TestSweepWidening_CommandLineMatchRequired(t *testing.T) {
	f := newSwapSweepFixture(t, deadTestPID())
	orphans, err := FindSwapOrphanRuntimes(f.pidFile, func() ([]RuntimeProcInfo, error) {
		return []RuntimeProcInfo{
			{PID: 101, PPID: 1, Command: "llama-server --port 5810"},          // candidate
			{PID: 102, PPID: 1, Command: "mlx_lm.server --port 5811"},         // candidate
			{PID: 103, PPID: 1, Command: "/opt/bin/llama-server --port 5812"}, // path form: candidate
			{PID: 104, PPID: 1, Command: "python3 -m http.server 5810"},       // unrelated: never
			{PID: 105, PPID: 1, Command: "node server.js --port 5813"},        // unrelated: never
			{PID: 106, PPID: 2, Command: "llama-server --port 5814"},          // ppid!=1: never
		}, nil
	})
	if err != nil {
		t.Fatalf("FindSwapOrphanRuntimes: %v", err)
	}
	got := map[int]bool{}
	for _, o := range orphans {
		got[o.PID] = true
	}
	for _, want := range []int{101, 102, 103} {
		if !got[want] {
			t.Errorf("candidate %d missing from %+v", want, orphans)
		}
	}
	for _, never := range []int{104, 105, 106} {
		if got[never] {
			t.Errorf("process %d must never be a candidate: %+v", never, orphans)
		}
	}
}

// TestSweepWidening_ReapThroughSharedPath pins the reap half end to end: with
// a dead proxy pid, the in-range ppid==1 llama-server gets SIGTERM'd through
// the shared ReapRuntimeProcesses (re-validated, confirmed-gone reported).
func TestSweepWidening_ReapThroughSharedPath(t *testing.T) {
	f := newSwapSweepFixture(t, deadTestPID())
	procs := []RuntimeProcInfo{
		{PID: 4242, PPID: 1, Command: "llama-server --model m.gguf --port 5801"},
	}
	orphans, err := FindSwapOrphanRuntimes(f.pidFile, func() ([]RuntimeProcInfo, error) {
		return procs, nil
	})
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	scans := 0
	confirmed := ReapRuntimeProcesses(orphans, 0, func() ([]RuntimeProcInfo, error) {
		// First call (re-validation before signalling) still shows the pid;
		// later calls (post-SIGTERM scan + gone-poll) drop it — the process
		// "died on SIGTERM", so the shared path reports it confirmed.
		scans++
		if scans == 1 {
			return procs, nil
		}
		return nil, nil
	}, f.signaler(), slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if len(confirmed) != 1 || confirmed[0] != 4242 {
		t.Fatalf("confirmed = %v, want [4242]", confirmed)
	}
	if len(f.signals) == 0 || f.signals[0] != 4242 {
		t.Fatalf("signals = %v, want SIGTERM to 4242", f.signals)
	}
}

// TestSweepWidening_ScanErrorPropagatesAsNoCandidates: a failed process scan
// must read as "nothing detected", never a panic or a guessed reap.
func TestSweepWidening_ScanErrorPropagatesAsNoCandidates(t *testing.T) {
	f := newSwapSweepFixture(t, deadTestPID())
	orphans, err := FindSwapOrphanRuntimes(f.pidFile, func() ([]RuntimeProcInfo, error) {
		return nil, errors.New("ps unavailable")
	})
	if err == nil {
		t.Fatal("scan error must propagate, got nil")
	}
	if len(orphans) != 0 {
		t.Fatalf("scan error must yield no candidates, got %+v", orphans)
	}
}

// deadTestPID returns a pid that signal-0 (processAlive) can never find
// alive: the tests' "hard-killed proxy pid". Real pid spaces on darwin/linux
// stop far below this value; a stale pid is by definition not alive.
func deadTestPID() int {
	// Max pid on darwin is 99998; linux pid_max defaults below 4194304.
	// Use the extreme corner no allocator hands out.
	return 4194303
}
