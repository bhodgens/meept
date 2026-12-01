package daemon

// Sweep-before-spawn ordering pin for the hybrid direct endpoints (bughunt
// 2026-11-30 B7). At HEAD registerDirectUnroutableRuntimes spawned its
// endpoints on context.Background() DURING NewComponents - before
// StartupOrphanSweep ran in daemon.Run - so a stale orphan pid-file could
// hold the endpoint port while the duplicate-spawn guard refused the spawn.
// The decided fix defers the spawn: registration only REGISTERS, and
// daemon.Run arms the spawn AFTER StartupOrphanSweep. The pins:
//
//  1. TestHybridRegistrationDoesNotSpawnImmediately: after the REAL
//     registerDirectUnroutableRuntimes, the endpoints are registered and
//     pending - not spawning (no spawn attempt recorded).
//  2. TestArmDirectUnroutableSpawnSpawnsAfterRegister: the arm is what
//     spawns (StartProvider actually attempts the runtime), proving the
//     deferred lane is live, not dead code.
//  3. TestHybridPendingClearedByArm: the arm consumes the pending set
//     exactly once - a double-arm cannot double-spawn.

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// b7Provider returns one unroutable (no --port) lifecycle provider wired to
// an httptest stub port so its health is satisfiable.
func b7Provider(t *testing.T, stubURL string) (string, llm.ProviderConfig) {
	t.Helper()
	modelFile := filepath.Join(t.TempDir(), "sidecar.gguf")
	if err := os.WriteFile(modelFile, []byte("gguf-placeholder"), 0o644); err != nil {
		t.Fatalf("write placeholder model: %v", err)
	}
	return "router-sidecar", llm.ProviderConfig{
		API:     "openai",
		Options: llm.ProviderOptionsConfig{BaseURL: stubURL + "/v1", NoAuth: true},
		// No --port token: the unroutable sidecar shape. The spawn keeps a
		// live process so the process-alive probe stays true.
		Lifecycle: &llm.RuntimeLifecycleConfig{
			Runtime:      "llama-cpp",
			ModelPath:    modelFile,
			AutoStart:    true,
			SpawnCommand: []string{"/bin/sleep", "120"},
			SpawnTimeout: 2,
			HealthCheck:  llm.HealthCheckConfig{IntervalSeconds: 1, UnhealthyThreshold: 2},
		},
		Models: map[string]llm.ModelDef{"prompt-router": {Name: "prompt-router"}},
	}
}

// TestHybridRegistrationDoesNotSpawnImmediately pins the registration half of
// sweep-before-spawn: registerDirectUnroutableRuntimes leaves the direct
// endpoints PENDING - nothing may attempt a spawn during NewComponents.
func TestHybridRegistrationDoesNotSpawnImmediately(t *testing.T) {
	base := newGateSwapStub(t, http.StatusOK)
	providerID, provider := b7Provider(t, base)

	mgr := llm.NewRuntimeManager(nil)
	c := &Components{ContainerManager: mgr}
	registerDirectUnroutableRuntimes(c, &llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{providerID: provider},
	}, gateLog())

	if _, ok := mgr.EndpointBaseURL(providerID); !ok {
		t.Fatal("direct endpoint not registered")
	}
	if got := pendingDirectCountForTest(); got != 1 {
		t.Fatalf("pending direct endpoints = %d, want 1 (the spawn must be deferred to ArmDirectUnroutableSpawn, not fired during registration)", got)
	}
	// No spawn attempt: give any buggy immediate goroutine time to show up,
	// then assert the runtime never tried to start (no pid recorded).
	time.Sleep(300 * time.Millisecond)
	if st, ok := mgr.StatusForProvider(providerID); ok && (st.Running || st.PID != 0) {
		t.Fatalf("direct endpoint spawned during registration (running=%v pid=%d); the spawn must wait for the orphan sweep", st.Running, st.PID)
	}
}

// TestArmDirectUnroutableSpawnSpawnsAfterRegister pins the arm half: the
// deferred spawn lane is live - ArmDirectUnroutableSpawn consumes the
// pending set and actually attempts the runtime start.
func TestArmDirectUnroutableSpawnSpawnsAfterRegister(t *testing.T) {
	base := newGateSwapStub(t, http.StatusOK)
	providerID, provider := b7Provider(t, base)

	mgr := llm.NewRuntimeManager(nil)
	c := &Components{ContainerManager: mgr}
	registerDirectUnroutableRuntimes(c, &llm.ProvidersConfig{
		Providers: map[string]llm.ProviderConfig{providerID: provider},
	}, gateLog())
	if got := pendingDirectCountForTest(); got != 1 {
		t.Fatalf("pending = %d, want 1 after registration", got)
	}

	armed := ArmDirectUnroutableSpawn(mgr, gateLog())
	if armed != 1 {
		t.Fatalf("ArmDirectUnroutableSpawn = %d, want 1 (the deferred lane must be armed)", armed)
	}
	if got := pendingDirectCountForTest(); got != 0 {
		t.Fatalf("pending = %d after arm, want 0 (the arm consumes the set)", got)
	}

	// The spawn attempt is real: the sleep-120 sidecar process starts and
	// its pid is recorded (StartProvider waits the spawn window for health;
	// the stub answers /health 200, so the runtime goes healthy).
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if st, ok := mgr.StatusForProvider(providerID); ok && st.PID != 0 {
			return // spawn happened post-arm
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("no spawn attempt recorded after ArmDirectUnroutableSpawn; the deferred lane is dead code")
}

// TestHybridPendingClearedByArm pins the once-only semantics: a second arm
// finds nothing pending and arms zero - the deferred set cannot double-spawn.
func TestHybridPendingClearedByArm(t *testing.T) {
	mgr := llm.NewRuntimeManager(nil)
	setPendingDirectRuntimes(nil)
	if armed := ArmDirectUnroutableSpawn(mgr, gateLog()); armed != 0 {
		t.Fatalf("arm with nothing pending = %d, want 0", armed)
	}
	setPendingDirectRuntimes([]string{"a", "b"})
	if armed := ArmDirectUnroutableSpawn(mgr, gateLog()); armed != 2 {
		t.Fatalf("arm = %d, want 2", armed)
	}
	if armed := ArmDirectUnroutableSpawn(mgr, gateLog()); armed != 0 {
		t.Fatalf("second arm = %d, want 0 (the pending set is consumed once)", armed)
	}
	// Give any stray goroutine time to show a double-spawn.
	time.Sleep(200 * time.Millisecond)
}

// keep io import honest (gateLog helpers live in other test files).
var _ = io.Discard
