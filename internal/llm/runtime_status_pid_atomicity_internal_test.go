package llm

// Pins for the status surface's pid/running atomicity: the manager must never
// report a RUNNING runtime with pid 0. The exit path (the wait goroutine)
// zeroes RuntimeProcess.pid the moment the child is reaped, so a status build
// that reads IsRunning() and PID() as two independent snapshots can pair a
// live verdict taken BEFORE the reap with the zeroed pid read AFTER it — the
// `expected running shared process; got ok=true pid=0` shape a shared-endpoint
// pin asserts against. Both status builders now take ONE snapshot.

import (
	"log/slog"
	"testing"
)

// runningWithoutPIDEndpoint builds a manager holding one provider whose
// endpoint process reports pid from one lock window and liveness from a probe
// that runs AFTER that window — exactly the interleaving the exit path
// produces when it zeroes the pid mid-observation.
//
// The probe zeroes the pid (the wait goroutine's exit write) exactly once, on
// its first call, and answers "alive" for the pid it was handed: the child WAS
// alive when the status build observed it, and is gone by the time the caller
// sees the status. A two-read status build then reports running=true, pid=0.
func runningWithoutPIDEndpoint(t *testing.T, pid int) (*RuntimeManager, string) {
	t.Helper()
	const endpointKey = "llama-cpp:127.0.0.1:21990"
	cfg := &RuntimeConfig{
		Type:        RuntimeLlamaCpp,
		EndpointKey: endpointKey,
	}
	proc := NewRuntimeProcess(cfg)
	proc.pid = pid
	proc.aliveProbe = func(probed int) bool {
		if probed != pid {
			t.Errorf("liveness probed pid %d, want the snapshotted %d", probed, pid)
		}
		// The child is reaped here: the exit path zeroes the pid.
		proc.mu.Lock()
		proc.pid = 0
		proc.mu.Unlock()
		return true // the pid we were handed was alive
	}

	mgr := NewRuntimeManager(slog.New(slog.DiscardHandler))
	mgr.configs["shared-a"] = cfg
	mgr.providerEndpoint["shared-a"] = endpointKey
	mgr.endpoints[endpointKey] = &endpointProcess{
		cfg:       cfg,
		proc:      proc,
		providers: map[string]map[string]struct{}{"shared-a": {}},
	}
	return mgr, endpointKey
}

// TestStatusForProvider_NeverReportsRunningWithoutPID pins StatusForProvider.
// RED-PROOF: restore the two-step write (`status.Running = ep.proc.IsRunning()`
// then `status.PID = ep.proc.PID()`) and this pin fails with the exact
// production shape — running=true, pid=0.
func TestStatusForProvider_NeverReportsRunningWithoutPID(t *testing.T) {
	const pid = 424242
	mgr, _ := runningWithoutPIDEndpoint(t, pid)

	status, ok := mgr.StatusForProvider("shared-a")
	if !ok {
		t.Fatal("StatusForProvider missed the registered provider")
	}
	if status.Running && status.PID == 0 {
		t.Fatalf("expected running shared process; got running=%v pid=%d (pid and running must come from one snapshot)",
			status.Running, status.PID)
	}
	// The coherent observation: the pid the probe validated, still reported.
	if !status.Running || status.PID != pid {
		t.Fatalf("status = {pid=%d running=%v}, want {pid=%d running=true} (the snapshot the probe validated)",
			status.PID, status.Running, pid)
	}
}

// TestStatus_NeverReportsRunningWithoutPID is the Status() twin (the daemon
// status / HTTP surface path).
func TestStatus_NeverReportsRunningWithoutPID(t *testing.T) {
	const pid = 434343
	mgr, endpointKey := runningWithoutPIDEndpoint(t, pid)

	var found bool
	for _, status := range mgr.Status() {
		if status.ProcessGroup != endpointKey {
			continue
		}
		found = true
		if status.Running && status.PID == 0 {
			t.Fatalf("expected running shared process; got running=%v pid=%d (pid and running must come from one snapshot)",
				status.Running, status.PID)
		}
		if !status.Running || status.PID != pid {
			t.Fatalf("status = {pid=%d running=%v}, want {pid=%d running=true}",
				status.PID, status.Running, pid)
		}
	}
	if !found {
		t.Fatalf("Status() reported no row for endpoint %s", endpointKey)
	}
}

// TestRuntimeProcess_SnapshotIsAtomic pins the RuntimeProcess primitive the
// status builders rely on: one call returns the pid and the liveness of THAT
// pid, even when the exit path zeroes the field after the snapshot is taken.
func TestRuntimeProcess_SnapshotIsAtomic(t *testing.T) {
	const pid = 444444
	proc := NewRuntimeProcess(&RuntimeConfig{EndpointKey: "llama-cpp:127.0.0.1:21991"})
	proc.pid = pid
	proc.aliveProbe = func(probed int) bool {
		if probed != pid {
			t.Errorf("liveness probed pid %d, want %d", probed, pid)
		}
		proc.mu.Lock()
		proc.pid = 0
		proc.mu.Unlock()
		return true
	}

	gotPID, running := proc.Snapshot()
	if !running || gotPID != pid {
		t.Fatalf("Snapshot() = (pid=%d, running=%v), want (pid=%d, running=true)", gotPID, running, pid)
	}
	// A later observation after the reap is the coherent dead pair.
	if again, running := proc.Snapshot(); again != 0 || running {
		t.Fatalf("post-exit Snapshot() = (pid=%d, running=%v), want (pid=0, running=false)", again, running)
	}
}

// TestRuntimeProcess_SnapshotDeadPIDHasNoRunningFlag pins the zero-pid half:
// no pid means no running verdict, and the liveness probe is not consulted.
func TestRuntimeProcess_SnapshotDeadPIDHasNoRunningFlag(t *testing.T) {
	proc := NewRuntimeProcess(&RuntimeConfig{EndpointKey: "llama-cpp:127.0.0.1:21992"})
	probed := false
	proc.aliveProbe = func(int) bool { probed = true; return true }

	if pid, running := proc.Snapshot(); pid != 0 || running {
		t.Fatalf("Snapshot() = (pid=%d, running=%v), want (pid=0, running=false)", pid, running)
	}
	if probed {
		t.Error("liveness probe consulted for pid 0")
	}
}
