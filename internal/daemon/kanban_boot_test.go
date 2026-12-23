package daemon

// Tests for kanban-board leaf 04/04 (daemon-spawn-supervision): the
// [kanban].sidecar_enabled gate, the supervised spawn + crash-respawn loop
// with the restart budget, the graceful stop, and the ownership posture that
// keeps a live instance's sidecar alive (StartupOrphanSweep semantics are
// exercised by internal/daemon/orphan_test.go and internal/llm's sweep
// suites; here the supervisor must NEVER signal the foreign-token pid).
//
// The fake sidecar is a shell sleep script (the cheap scripted-helper
// precedent in this package: daemonpath_test.go plants #!/bin/sh stubs):
// it appends its pid to a marker file (the spawn evidence, read back from
// disk — never trusted from the process table alone) and traps TERM for a
// clean exit, mirroring cmd/meept-kanban's SIGTERM drain.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/sysutil"
)

// kanbanFakeSidecar is the scripted fake: one pid line per spawn into
// $KANBAN_FAKE_MARKER, SIGTERM-clean, SIGKILL-able for the crash test.
const kanbanFakeSidecar = `#!/bin/sh
echo $$ >> "$KANBAN_FAKE_MARKER"
trap 'exit 0' TERM
while :; do sleep 0.2; done
`

// newKanbanTestDaemon builds a Daemon whose kanban boot is fully exercisable
// without the component stack: the sidecar spawn path reads only
// config/logger/socket, and the fake binary arrives through the
// kanbanBinaryResolver seam.
func newKanbanTestDaemon(t *testing.T, sidecarEnabled, boardEnabled bool) *Daemon {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvMeeptHome, home)
	cfg := config.DefaultConfig()
	cfg.Kanban.Enabled = boardEnabled
	cfg.Kanban.SidecarEnabled = sidecarEnabled
	cfg.Transport.RPC.Enabled = true
	d := &Daemon{
		config:     &Config{SocketPath: filepath.Join(home, "meept.sock")},
		fullConfig: cfg,
		logger:     slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}
	t.Cleanup(func() { d.stopKanbanSidecar(context.Background()) })
	return d
}

// plantFakeSidecar writes the fake child script and points both the
// binary-resolution seam and the marker env at it; restores the seam.
func plantFakeSidecar(t *testing.T) (marker string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "meept-kanban")
	if err := os.WriteFile(bin, []byte(kanbanFakeSidecar), 0o755); err != nil { //nolint:gosec // G306: test-only fixture script
		t.Fatalf("write fake sidecar: %v", err)
	}
	marker = filepath.Join(dir, "pids")
	if err := os.WriteFile(marker, nil, 0o644); err != nil { //nolint:gosec // test fixture
		t.Fatalf("init marker: %v", err)
	}
	t.Setenv("KANBAN_FAKE_MARKER", marker)
	prev := kanbanBinaryResolver
	kanbanBinaryResolver = func(string) string { return bin }
	t.Cleanup(func() { kanbanBinaryResolver = prev })
	return marker
}

func readMarker(t *testing.T, marker string) []string {
	t.Helper()
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	line := strings.TrimSpace(string(data))
	if line == "" {
		return nil
	}
	return strings.Fields(line)
}

// waitForKanbanMarkerFrozen waits until the marker's spawn count has been
// stable for quietFor, then returns the frozen snapshot. Bounded by timeout.
func waitForKanbanMarkerFrozen(t *testing.T, marker string, quietFor, timeout time.Duration) []string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last := len(readMarker(t, marker))
	stableSince := time.Now()
	for time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
		n := len(readMarker(t, marker))
		if n != last {
			last, stableSince = n, time.Now()
			continue
		}
		if time.Since(stableSince) >= quietFor {
			return readMarker(t, marker)
		}
	}
	t.Fatalf("marker %s never froze within %v (last count %d)", marker, timeout, last)
	return nil
}

func waitForMarkerLines(t *testing.T, marker string, want int, timeout time.Duration) []string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		pids := readMarker(t, marker)
		if len(pids) >= want {
			return pids
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("marker %s never reached %d spawn lines (have %v)", marker, want, readMarker(t, marker))
	return nil
}

// pidAlive reports whether the pid runs as a live (non-zombie) process
// (issue #267): Signal(0)/kill(0) also succeed on an unreaped zombie child
// of this test process. Delegates to the shared zombie-aware probe.
func pidAlive(pid int) bool {
	return sysutil.PIDAlive(pid)
}

// waitPidGone blocks until pid stops answering signal 0.
func waitPidGone(t *testing.T, pid int, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !pidAlive(pid) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("pid %d still alive after %v", pid, timeout)
}

func TestKanbanSidecarDisabledIsByteIdentical(t *testing.T) {
	d := newKanbanTestDaemon(t, false, false)
	resolved := 0
	prev := kanbanBinaryResolver
	kanbanBinaryResolver = func(string) string { resolved++; return "/nonexistent" }
	t.Cleanup(func() { kanbanBinaryResolver = prev })

	if err := d.StartKanbanSidecar(context.Background()); err != nil {
		t.Fatalf("disabled boot must return nil, got %v", err)
	}
	if d.kanbanSidecar != nil {
		t.Fatal("disabled boot must not construct a supervisor")
	}
	if resolved != 0 {
		t.Fatal("disabled boot must not even resolve the child binary")
	}
	// Option B flipped the shipped default to enabled (board + sidecar).
	// This test keeps its opt-out coverage via the explicit cfg above; pin
	// the new default so a future flip back cannot silently disable the
	// board for every install.
	if !config.DefaultConfig().Kanban.SidecarEnabled {
		t.Fatal("[kanban].sidecar_enabled default must be true (option B)")
	}
}

func TestKanbanSidecarSpawnsAndRestartsAfterKill(t *testing.T) {
	marker := plantFakeSidecar(t)
	d := newKanbanTestDaemon(t, true, true)
	// Fast loop timings for the test budget.
	d.StartKanbanSidecarForTest(t, kanbanSidecarConfig{
		PollInterval:  50 * time.Millisecond,
		BackoffBase:   50 * time.Millisecond,
		RestartWindow: time.Minute,
		RestartMax:    5,
	})

	// 30s ceilings (#311): the marker is written by a freshly spawned
	// /bin/sh child; under -p 2 full-sweep load the spawn+exec can sit
	// behind go build work for well over 5s. The waits are already
	// polling loops, so a generous cap is purely load headroom.
	pids := waitForMarkerLines(t, marker, 1, 30*time.Second)
	firstPID := atoiPID(t, pids[0])

	// Crash it (SIGKILL: the unexpected-exit the supervisor must notice).
	if err := syscall.Kill(firstPID, syscall.SIGKILL); err != nil {
		t.Fatalf("kill child: %v", err)
	}
	pids = waitForMarkerLines(t, marker, 2, 30*time.Second)
	secondPID := atoiPID(t, pids[1])
	if secondPID == firstPID {
		t.Fatal("respawn reused the same pid — marker is stale")
	}

	// Graceful stop takes the current child down and stops the loop.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := d.kanbanSidecar.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	waitPidGone(t, secondPID, 8*time.Second)

	// After Stop the loop must not respawn: freeze the marker, wait out
	// several poll intervals.
	before := len(readMarker(t, marker))
	time.Sleep(400 * time.Millisecond)
	if after := len(readMarker(t, marker)); after != before {
		t.Fatalf("supervisor respawned after Stop: marker grew %d -> %d lines", before, after)
	}
}

func TestKanbanSidecarStopIsGracefulSIGTERM(t *testing.T) {
	marker := plantFakeSidecar(t)
	d := newKanbanTestDaemon(t, true, true)
	d.StartKanbanSidecarForTest(t, kanbanSidecarConfig{
		PollInterval: 50 * time.Millisecond,
		StopGrace:    5 * time.Second,
	})
	pids := waitForMarkerLines(t, marker, 1, 30*time.Second)
	pid := atoiPID(t, pids[0])

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := d.kanbanSidecar.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	// The fake exits 0 on TERM: the pid must vanish (a reaped direct child
	// leaves no zombie after waitPidGone; the wrapper-less test-binary
	// spawn goes through RuntimeProcess's wait goroutine).
	waitPidGone(t, pid, 8*time.Second)
	// Stop is idempotent.
	if err := d.kanbanSidecar.Stop(ctx); err != nil {
		t.Fatalf("second stop: %v", err)
	}
}

func TestKanbanSidecarRestartBudgetGivesUp(t *testing.T) {
	marker := plantFakeSidecar(t)
	d := newKanbanTestDaemon(t, true, true)
	d.StartKanbanSidecarForTest(t, kanbanSidecarConfig{
		PollInterval:  20 * time.Millisecond,
		BackoffBase:   10 * time.Millisecond,
		BackoffMax:    10 * time.Millisecond,
		RestartWindow: time.Hour, // freeze the window: budget = absolute cap
		RestartMax:    3,
	})
	// Kill each generation; after the 3rd respawn budget is exhausted the
	// loop logs ERROR and stops: the marker freezes at 4 lines (initial +
	// 3 restarts... the budget counts the initial attempt too).
	var last int
	for range 6 {
		pids := readMarker(t, marker)
		if len(pids) == 0 {
			pids = waitForMarkerLines(t, marker, 1, 30*time.Second)
		}
		last = atoiPID(t, pids[len(pids)-1])
		if !pidAlive(last) {
			break
		}
		if err := syscall.Kill(last, syscall.SIGKILL); err != nil && !strings.Contains(err.Error(), "no such process") {
			t.Fatalf("kill: %v", err)
		}
		time.Sleep(80 * time.Millisecond)
	}
	// The supervisor's give-up is ASYNCHRONOUS relative to this kill loop:
	// the final (4th) spawn can land just after the loop ends. Wait until
	// the marker has genuinely stopped growing before snapshotting the
	// count we assert stays frozen, otherwise a late 4th spawn reads as a
	// spurious "respawn past the budget" (3 -> 4).
	frozen := waitForKanbanMarkerFrozen(t, marker, 200*time.Millisecond, 30*time.Second)
	count := len(frozen)
	if count > 4 {
		t.Fatalf("restart budget not enforced: %d spawns (want <= 4 = initial + 3)", count)
	}
	// And it must STAY frozen once the give-up fired.
	time.Sleep(300 * time.Millisecond)
	if again := len(readMarker(t, marker)); again != count {
		t.Fatalf("loop kept respawning past the budget: %d -> %d", count, again)
	}
}

func TestKanbanSidecarSweepSkipsLiveForeignOwner(t *testing.T) {
	// The ownership posture the sweep depends on: a pid file carrying a
	// FOREIGN instance token names a sidecar a live daemon owns — this
	// boot adopts it observed-not-owned (no second spawn onto the bind)
	// and Stop refuses to signal it. The reap itself stays the exclusive
	// job of StartupOrphanSweep (internal/llm sweep, ppid==1 verified).
	home := t.TempDir()
	t.Setenv(config.EnvMeeptHome, home)
	plantFakeSidecar(t) // resolution seam only — the adoption branch never execs it

	// A live, unrelated long-running process stands in for the foreign
	// daemon's sidecar.
	live := exec.Command("sleep", "60") //nolint:gosec // test fixture
	if err := live.Start(); err != nil {
		t.Fatalf("start stand-in: %v", err)
	}
	t.Cleanup(func() {
		if live.Process != nil {
			_ = live.Process.Kill()
			_, _ = live.Process.Wait()
		}
	})

	pidFile := filepath.Join(home, "run", "meept-kanban.pid")
	if err := os.MkdirAll(filepath.Dir(pidFile), 0o700); err != nil {
		t.Fatalf("mkdir run: %v", err)
	}
	entry := map[string]any{"pid": live.Process.Pid, "token": "deadbeefdeadbeefdeadbeefdeadbeef"}
	data, err := json.Marshal(entry)
	if err != nil {
		t.Fatalf("marshal pidfile: %v", err)
	}
	if err := os.WriteFile(pidFile, data, 0o600); err != nil {
		t.Fatalf("write pidfile: %v", err)
	}

	sup := newKanbanSupervisor(kanbanSidecarConfig{
		PIDFile:      pidFile,
		SocketPath:   filepath.Join(home, "meept.sock"),
		Bind:         "127.0.0.1:0",
		PollInterval: 50 * time.Millisecond,
	}, slog.Default())
	t.Cleanup(func() { _ = sup.Stop(context.Background()) })

	if err := sup.spawnOnce(context.Background()); err != nil {
		t.Fatalf("adopting spawnOnce: %v", err)
	}
	// No second process: the live foreign pid is still the only one and
	// the supervisor recorded IT as its handle.
	if got := sup.childPID(); got != live.Process.Pid {
		t.Fatalf("supervisor pid = %d, want adopted %d", got, live.Process.Pid)
	}

	// Stop must refuse to kill it (ErrRuntimeNotOwned is swallowed into a
	// "not signalling" log by design — the observable contract is that the
	// process survives every automatic path).
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := sup.Stop(ctx); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if !pidAlive(live.Process.Pid) {
		t.Fatal("supervisor KILLED a foreign-owned live sidecar — sweep-only reaping violated")
	}
}

// StartKanbanSidecarForTest drives the production gate path
// (StartKanbanSidecar) with tightened supervisor timings via the
// kanbanTuning seam, so the tested behavior and the wired behavior cannot
// diverge.
func (d *Daemon) StartKanbanSidecarForTest(t *testing.T, tuning kanbanSidecarConfig) {
	t.Helper()
	d.kanbanTuning = &tuning
	if err := d.StartKanbanSidecar(context.Background()); err != nil {
		t.Fatalf("StartKanbanSidecar: %v", err)
	}
	if d.kanbanSidecar == nil {
		t.Fatal("StartKanbanSidecar enabled but no supervisor was built")
	}
}

// childPID reports the current child's pid under the mutex (test seam).
func (s *kanbanSupervisor) childPID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastPID
}

func atoiPID(t *testing.T, s string) int {
	t.Helper()
	var pid int
	if _, err := fmt.Sscanf(s, "%d", &pid); err != nil {
		t.Fatalf("marker pid %q not an int: %v", s, err)
	}
	return pid
}

func TestKanbanBindAllowLANTurn(t *testing.T) {
	// Pure predicate pinning (C7 posture): loopback/localhost never need
	// -allow-lan; a routable address does; garbage never does (the
	// sidecar's own validation reports it).
	for bind, want := range map[string]bool{
		"127.0.0.1:8790": false,
		"localhost:8790": false,
		"0.0.0.0:8790":   true,
		"192.168.1.5:80": true,
		"not-an-addr":    false,
	} {
		if got := kanbanBindNeedsAllowLAN(bind); got != want {
			t.Errorf("kanbanBindNeedsAllowLAN(%q) = %v, want %v", bind, got, want)
		}
	}
}

// TestBuildKanbanArgs pins the argv assembly, including the origin-flag
// plumbing ([kanban].allowed_origins → repeated -allow-origin) and the
// byte-identical posture with an empty list (the sidecar stays
// config-blind; flags are its only config channel).
func TestBuildKanbanArgs(t *testing.T) {
	base := []string{"/bin/meept-kanban", "-daemon-socket", "/home/.meept/meept.sock", "-bind", "127.0.0.1:8790"}

	got := buildKanbanArgs("/bin/meept-kanban", kanbanSidecarConfig{
		SocketPath: "/home/.meept/meept.sock",
		Bind:       "127.0.0.1:8790",
	})
	if len(got) != len(base) {
		t.Fatalf("empty AllowedOrigins must add NO flags: %v", got)
	}
	for i := range base {
		if got[i] != base[i] {
			t.Fatalf("args[%d] = %q, want %q (byte-identical spawn pre-knob)", i, got[i], base[i])
		}
	}

	got = buildKanbanArgs("/bin/meept-kanban", kanbanSidecarConfig{
		SocketPath:     "/s",
		Bind:           "127.0.0.1:8790",
		AllowedOrigins: []string{"https://board.example.com", " ", "https://second.example.com:8443"},
	})
	want := append(append([]string{}, base[0], "-daemon-socket", "/s", "-bind", "127.0.0.1:8790"),
		"-allow-origin", "https://board.example.com",
		"-allow-origin", "https://second.example.com:8443")
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("args = %v, want %v", got, want)
	}

	// LAN bind + origins + webdir together (order-stable).
	got = buildKanbanArgs("/b", kanbanSidecarConfig{
		SocketPath:     "/s",
		Bind:           "0.0.0.0:8790",
		Webdir:         "/w",
		AllowedOrigins: []string{"https://x.example"},
	})
	wantStr := "/b -daemon-socket /s -bind 0.0.0.0:8790 -webdir /w -allow-lan -allow-origin https://x.example"
	if strings.Join(got, " ") != wantStr {
		t.Fatalf("args = %q, want %q", strings.Join(got, " "), wantStr)
	}
}
