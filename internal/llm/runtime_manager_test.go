package llm_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/sysutil"
)

// testPidAlive reports whether the pid is a live (non-zombie) process
// (issue #267): Signal(0)/kill(0) also succeed on an unreaped zombie child
// of this test process, which would mask a StopAll that actually worked.
// Delegates to the shared zombie-aware probe.
func testPidAlive(pid int) bool {
	return sysutil.PIDAlive(pid)
}

// waitForSharedProviderPID polls mgr.Status() until EVERY provider reports the
// same non-zero PID, or the deadline elapses. Returns (sharedPID, true) on
// convergence; (0, false) if it never converges. Used by the shared-process
// pins to observe the shared pid deterministically instead of sampling Status
// once (a single read races the point at which the shared pid is reflected on a
// loaded run). It does not weaken the assertion — a process that never reports a
// pid never converges and the caller still fails.
func waitForSharedProviderPID(mgr *llm.RuntimeManager, timeout time.Duration) (int, bool) {
	deadline := time.Now().Add(timeout)
	for {
		statuses := mgr.Status()
		if len(statuses) > 0 {
			shared := 0
			allSame := true
			for _, s := range statuses {
				if s.PID == 0 || (shared != 0 && s.PID != shared) {
					allSame = false
					break
				}
				shared = s.PID
			}
			if allSame && shared != 0 {
				return shared, true
			}
		}
		if !time.Now().Before(deadline) {
			return 0, false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRuntimeManager_New(t *testing.T) {
	mgr := llm.NewRuntimeManager(slog.Default())
	if mgr == nil {
		t.Fatal("expected non-nil RuntimeManager")
	}

	// A freshly created manager should return false for any provider lookup.
	_, ok := mgr.GetHealthChecker("nonexistent")
	if ok {
		t.Error("expected no health checker in fresh manager")
	}
}

func TestRuntimeManager_RegisterAndGetHealthChecker(t *testing.T) {
	mgr := llm.NewRuntimeManager(slog.Default())

	pidFile := filepath.Join(t.TempDir(), "test.pid")
	cfg := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		PIDFile:         pidFile,
		AutoStart:       false,
		AutoStop:        true,
		SpawnCommand:    []string{"sleep", "1"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   2 * time.Second,
		HealthThreshold: 1,
	}

	err := mgr.RegisterConfig("test-provider", cfg, "http://localhost:8080")
	if err != nil {
		t.Fatalf("RegisterConfig returned error: %v", err)
	}

	hc, ok := mgr.GetHealthChecker("test-provider")
	if !ok {
		t.Fatal("expected health checker to be found after registration")
	}
	if hc == nil {
		t.Fatal("expected non-nil health checker")
	}
}

func TestRuntimeManager_GetHealthChecker_NotFound(t *testing.T) {
	mgr := llm.NewRuntimeManager(slog.Default())

	hc, ok := mgr.GetHealthChecker("unknown-provider")
	if ok {
		t.Error("expected ok=false for unknown provider")
	}
	if hc != nil {
		t.Error("expected nil health checker for unknown provider")
	}
}

func TestRuntimeManager_StartStop_ShortLivedProcess(t *testing.T) {
	// Set up a fake health endpoint via httptest.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	mgr := llm.NewRuntimeManager(slog.Default())

	pidFile := filepath.Join(t.TempDir(), "shortlived.pid")
	cfg := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		PIDFile:         pidFile,
		AutoStart:       true,
		AutoStop:        true,
		SpawnCommand:    []string{"sleep", "30"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  100 * time.Millisecond,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}

	err := mgr.RegisterConfig("shortlived-provider", cfg, server.URL)
	if err != nil {
		t.Fatalf("RegisterConfig returned error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), fixtureStartCtx)
	defer cancel()

	err = mgr.StartAll(ctx)
	if err != nil {
		t.Fatalf("StartAll returned error: %v", err)
	}

	// Verify the PID file was created (process was started).
	if _, statErr := os.Stat(pidFile); statErr != nil {
		t.Errorf("expected PID file at %s after StartAll: %v", pidFile, statErr)
	}

	// Stop all runtimes.
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()

	if err := mgr.StopAll(stopCtx); err != nil {
		t.Fatalf("StopAll returned error: %v", err)
	}
}

func TestRuntimeManager_Status(t *testing.T) {
	mgr := llm.NewRuntimeManager(slog.Default())

	pidFile := filepath.Join(t.TempDir(), "status.pid")
	cfg := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		PIDFile:         pidFile,
		AutoStart:       false,
		AutoStop:        true,
		SpawnCommand:    []string{"sleep", "1"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   2 * time.Second,
		HealthThreshold: 1,
	}

	err := mgr.RegisterConfig("test-status", cfg, "http://localhost:8080")
	if err != nil {
		t.Fatalf("RegisterConfig error: %v", err)
	}

	statuses := mgr.Status()
	if len(statuses) != 1 {
		t.Fatalf("expected 1 status, got %d", len(statuses))
	}
	if statuses[0].ProviderID != "test-status" {
		t.Errorf("expected provider test-status, got %s", statuses[0].ProviderID)
	}
	if statuses[0].Runtime != "llama-cpp" {
		t.Errorf("expected runtime llama-cpp, got %s", statuses[0].Runtime)
	}

	// Test single provider lookup
	status, ok := mgr.StatusForProvider("test-status")
	if !ok {
		t.Fatal("expected to find provider test-status")
	}
	if status.ProviderID != "test-status" {
		t.Errorf("expected provider test-status, got %s", status.ProviderID)
	}

	// Test nonexistent provider
	_, ok = mgr.StatusForProvider("nonexistent")
	if ok {
		t.Error("expected not found for nonexistent provider")
	}
}

func TestRuntimeManager_StopAll_RespectsAutoStop(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	mgr := llm.NewRuntimeManager(slog.Default())

	// Each provider gets a pinned, DISTINCT explicit EndpointKey, so the two
	// runtimes can never merge into one shared endpointProcess regardless of
	// how key derivation evolves: each provider's own auto_stop_on_exit
	// unambiguously governs its own process and PID file. Registration runs
	// through an explicit ordered slice — no map iteration order (Go
	// randomizes it) may influence which provider "wins" anything (issue #213).
	pidDir := t.TempDir()
	pidFile1 := filepath.Join(pidDir, "autostop.pid")
	pidFile2 := filepath.Join(pidDir, "noautostop.pid")

	// Provider with AutoStop=true
	cfg1 := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		EndpointKey:     "llama-cpp:127.0.0.1:7791",
		PIDFile:         pidFile1,
		AutoStart:       true,
		AutoStop:        true,
		SpawnCommand:    []string{"sleep", "30"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  100 * time.Millisecond,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}

	// Provider with AutoStop=false
	cfg2 := &llm.RuntimeConfig{
		Type:            llm.RuntimeMLX,
		ModelPath:       createTempModelFile(t),
		EndpointKey:     "mlx:127.0.0.1:7792",
		PIDFile:         pidFile2,
		AutoStart:       true,
		AutoStop:        false,
		SpawnCommand:    []string{"sleep", "30"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  100 * time.Millisecond,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}

	// Explicit registration order; errors are surfaced, not discarded — a
	// silently failed registration would otherwise show up as the
	// "PID file should still exist" assertion below (issue #213).
	for _, reg := range []struct {
		id  string
		cfg *llm.RuntimeConfig
	}{
		{"stop-me", cfg1},
		{"keep-me", cfg2},
	} {
		if err := mgr.RegisterConfig(reg.id, reg.cfg, server.URL); err != nil {
			t.Fatalf("RegisterConfig(%s): %v", reg.id, err)
		}
	}

	// Fixture guard: the manager must see two distinct endpoints. If the two
	// providers ever collapsed onto one shared endpoint, one pid_file would be
	// adopted-and-dropped and the assertions below would be order-dependent —
	// fail loudly here instead.
	s1, ok := mgr.StatusForProvider("stop-me")
	if !ok {
		t.Fatal("stop-me not registered")
	}
	s2, ok := mgr.StatusForProvider("keep-me")
	if !ok {
		t.Fatal("keep-me not registered")
	}
	if s1.ProcessGroup == s2.ProcessGroup {
		t.Fatalf("fixture error: providers share endpoint %q (issue #213 adoption path)", s1.ProcessGroup)
	}

	ctx, cancel := context.WithTimeout(context.Background(), fixtureStartCtx)
	defer cancel()

	if err := mgr.StartAll(ctx); err != nil {
		t.Fatalf("StartAll error: %v", err)
	}

	// Snapshot each endpoint's owner PID and confirm both actually spawned:
	// a missing pre-Stop file means "never started", which is a different
	// failure than "StopAll ignored auto_stop_on_exit". Query the manager
	// for the processes it actually adopted (issue #213).
	ps1, _ := mgr.StatusForProvider("stop-me")
	ps2, _ := mgr.StatusForProvider("keep-me")
	pid1 := ps1.PID
	pid2 := ps2.PID
	if pid1 == 0 || pid2 == 0 {
		t.Fatalf("expected both runtimes running after StartAll, got stop-me pid=%d keep-me pid=%d", pid1, pid2)
	}
	for _, pf := range []string{pidFile1, pidFile2} {
		if _, err := os.Stat(pf); err != nil {
			t.Fatalf("expected PID file %s after StartAll: %v", pf, err)
		}
	}

	// Teardown: the auto_stop_on_exit=false runtime intentionally survives
	// StopAll; reap it through the manager (synchronous kill + pid-file
	// cleanup) so no leftover sleep process or lock file races the
	// t.TempDir removal at test end.
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_ = mgr.StopProvider(cleanCtx, "keep-me") // teardown best-effort
		killIfAlive(pid2)
		killIfAlive(pid1)
	})

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()

	if err := mgr.StopAll(stopCtx); err != nil {
		t.Fatalf("StopAll error: %v", err)
	}

	// autostop endpoint: its runtime must be dead and its PID file removed
	// (zombie-aware, issue #267).
	if pid1 > 0 && testPidAlive(pid1) {
		t.Errorf("stop-me runtime pid %d still alive after StopAll despite auto_stop_on_exit=true", pid1)
	}
	if _, err := os.Stat(pidFile1); !os.IsNotExist(err) {
		t.Error("autostop PID file should be removed")
	}

	// noautostop endpoint: its runtime must still be alive (the owner's
	// auto_stop_on_exit=false is honored — not just the file left behind by
	// accident, the process must not have been touched) and its PID file
	// must still exist.
	if pid2 > 0 && !testPidAlive(pid2) {
		t.Errorf("keep-me runtime pid %d was stopped by StopAll despite auto_stop_on_exit=false", pid2)
	}
	if _, err := os.Stat(pidFile2); os.IsNotExist(err) {
		t.Error("noautostop PID file should still exist")
	}
}

// killIfAlive best-effort SIGTERMs a runtime pid the test spawned directly
// (SIGTERM to the group when the pid leads one, mirroring
// killProcessGroupPID); a gone pid is not an error.
func killIfAlive(pid int) {
	if pid <= 0 {
		return
	}
	// Zombie-aware (issue #267).
	if !testPidAlive(pid) {
		return
	}
	if pgid, err := syscall.Getpgid(pid); err == nil && pgid == pid {
		_ = syscall.Kill(-pgid, syscall.SIGTERM)
		return
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
}

func TestRuntimeManager_StartStopProvider(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	mgr := llm.NewRuntimeManager(slog.Default())

	pidFile := filepath.Join(t.TempDir(), "individual.pid")
	cfg := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		PIDFile:         pidFile,
		AutoStart:       false,
		AutoStop:        true,
		SpawnCommand:    []string{"sleep", "30"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  100 * time.Millisecond,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}

	_ = mgr.RegisterConfig("individual", cfg, server.URL) // fixture setup

	// The start ctx must exceed the fixture's spawn/health budget
	// (fixtureSpawnTimeout); a 5s ctx would decide the outcome instead and
	// report "context deadline exceeded" for a merely slow slice.
	ctx, cancel := context.WithTimeout(context.Background(), fixtureStartCtx)
	defer cancel()

	// Start individual provider
	if err := mgr.StartProvider(ctx, "individual"); err != nil {
		t.Fatalf("StartProvider error: %v", err)
	}

	status, _ := mgr.StatusForProvider("individual")
	if !status.Running {
		t.Error("expected running after StartProvider")
	}

	// Stop individual provider
	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()

	if err := mgr.StopProvider(stopCtx, "individual"); err != nil {
		t.Fatalf("StopProvider error: %v", err)
	}

	status, _ = mgr.StatusForProvider("individual")
	if status.Running {
		t.Error("expected not running after StopProvider")
	}

	// Test nonexistent provider
	err := mgr.StartProvider(ctx, "nonexistent")
	if err == nil {
		t.Error("expected error for nonexistent provider")
	}
}

func TestRuntimeManager_StartAll_SkipNonAutoStart(t *testing.T) {
	mgr := llm.NewRuntimeManager(slog.Default())

	pidFile := filepath.Join(t.TempDir(), "noautostart.pid")
	cfg := &llm.RuntimeConfig{
		Type:            llm.RuntimeMLX,
		ModelPath:       createTempModelFile(t),
		PIDFile:         pidFile,
		AutoStart:       false,
		AutoStop:        false,
		SpawnCommand:    []string{"sleep", "10"},
		SpawnTimeout:    5 * time.Second,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   2 * time.Second,
		HealthThreshold: 1,
	}

	err := mgr.RegisterConfig("noautostart-provider", cfg, "http://localhost:8080")
	if err != nil {
		t.Fatalf("RegisterConfig returned error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err = mgr.StartAll(ctx)
	if err != nil {
		t.Fatalf("StartAll returned error: %v", err)
	}

	// PID file should NOT exist since AutoStart is false.
	if _, statErr := os.Stat(pidFile); statErr == nil {
		t.Error("expected no PID file for non-auto-start provider")
	}
}

// TestRuntimeManager_SharedProcess_Merge verifies that two providers targeting
// the same (runtime, host, port) share one subprocess.
func TestRuntimeManager_SharedProcess_Merge(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	mgr := llm.NewRuntimeManager(slog.Default())
	pidDir := t.TempDir()
	pidFile := filepath.Join(pidDir, "shared.pid")

	cfg1 := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		ModelPaths:      map[string]string{"alpha": createTempModelFile(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:9999",
		PIDFile:         pidFile,
		AutoStart:       true,
		AutoStop:        true,
		SpawnCommand:    []string{"sleep", "30"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  100 * time.Millisecond,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}
	cfg2 := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		ModelPaths:      map[string]string{"beta": createTempModelFile(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:9999", // Same endpoint.
		PIDFile:         pidFile,
		AutoStart:       true,
		AutoStop:        true,
		SpawnCommand:    []string{"sleep", "30"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  100 * time.Millisecond,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}

	// Both providers point at the same httptest URL but EndpointKey
	// is explicitly set to force the shared endpoint.
	if err := mgr.RegisterConfig("provider-a", cfg1, server.URL); err != nil {
		t.Fatalf("RegisterConfig provider-a: %v", err)
	}
	if err := mgr.RegisterConfig("provider-b", cfg2, server.URL); err != nil {
		t.Fatalf("RegisterConfig provider-b: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), fixtureStartCtx)
	defer cancel()

	if err := mgr.StartAll(ctx); err != nil {
		t.Fatalf("StartAll: %v", err)
	}

	// Status reports both providers but they share the same PID via the endpoint.
	//
	// BOUNDED POLL, NOT A SINGLE READ. The shared PID surfaces through
	// ep.proc.PID(); reading Status() exactly once right after StartAll used to
	// make this pin fail under a loaded full sweep with "no PID reported" while
	// the process was in fact starting — the read raced the point at which the
	// shared pid is reflected rather than the property (two providers, one
	// subprocess) being wrong. Poll until BOTH providers report the SAME
	// non-zero pid, up to a generous ceiling, then assert. The assertions are
	// unchanged: two status rows, both naming one shared non-zero PID. A process
	// that genuinely never comes up never reports the pid and still fails — only
	// the observation becomes deterministic instead of a race against a single
	// sample.
	statuses := mgr.Status()
	if len(statuses) != 2 {
		t.Fatalf("expected 2 status entries, got %d", len(statuses))
	}

	sharedPID, converged := waitForSharedProviderPID(mgr, 10*time.Second)
	if !converged {
		var rows []string
		for _, s := range mgr.Status() {
			rows = append(rows, fmt.Sprintf("%s{pid=%d running=%v healthy=%v}", s.ProviderID, s.PID, s.Running, s.Healthy))
		}
		t.Fatalf("no shared PID reported by BOTH providers within 10s "+
			"(two providers must share one subprocess): %v", rows)
	}

	// Both providers must name the one shared PID.
	for _, s := range mgr.Status() {
		if s.PID != sharedPID {
			t.Errorf("provider %s reports pid %d, want the shared %d", s.ProviderID, s.PID, sharedPID)
		}
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()
	if err := mgr.StopAll(stopCtx); err != nil {
		t.Fatalf("StopAll: %v", err)
	}
}

// TestRuntimeManager_InUseGate verifies that StartAll skips endpoints with no
// model in the in-use set.
func TestRuntimeManager_InUseGate(t *testing.T) {
	mgr := llm.NewRuntimeManager(slog.Default())
	pidFile := filepath.Join(t.TempDir(), "gated.pid")
	cfg := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		ModelPaths:      map[string]string{"unused": createTempModelFile(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:8765",
		PIDFile:         pidFile,
		AutoStart:       true,
		AutoStop:        true,
		SpawnCommand:    []string{"sleep", "10"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   2 * time.Second,
		HealthThreshold: 1,
	}
	if err := mgr.RegisterConfig("gated-provider", cfg, "http://127.0.0.1:8765"); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}

	// Set an in-use set that does NOT include our provider/model.
	mgr.SetModelsInUse(map[string]struct{}{"other/model": {}})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := mgr.StartAll(ctx); err != nil {
		t.Fatalf("StartAll: %v", err)
	}

	// PID file should NOT exist because the endpoint was gated.
	if _, err := os.Stat(pidFile); err == nil {
		t.Error("PID file should not exist; provider was not in in-use set")
	}

	// Status should reflect WouldStart=false and InUseModels empty.
	status, ok := mgr.StatusForProvider("gated-provider")
	if !ok {
		t.Fatal("provider not found in status")
	}
	if status.WouldStart {
		t.Error("expected WouldStart=false for gated provider")
	}
	if len(status.InUseModels) != 0 {
		t.Errorf("expected no InUseModels, got %v", status.InUseModels)
	}
	if status.ProcessGroup == "" {
		t.Error("expected non-empty ProcessGroup")
	}
}

// TestRuntimeManager_InUseGate_IncludesModel verifies that when the in-use set
// includes the provider's model, StartAll spawns.
func TestRuntimeManager_InUseGate_IncludesModel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	mgr := llm.NewRuntimeManager(slog.Default())
	pidFile := filepath.Join(t.TempDir(), "included.pid")
	cfg := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		ModelPaths:      map[string]string{"alpha": createTempModelFile(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:8766",
		PIDFile:         pidFile,
		AutoStart:       true,
		AutoStop:        true,
		SpawnCommand:    []string{"sleep", "30"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  100 * time.Millisecond,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}
	if err := mgr.RegisterConfig("included-provider", cfg, server.URL); err != nil {
		t.Fatalf("RegisterConfig: %v", err)
	}

	mgr.SetModelsInUse(map[string]struct{}{"included-provider/alpha": {}})

	ctx, cancel := context.WithTimeout(context.Background(), fixtureStartCtx)
	defer cancel()
	if err := mgr.StartAll(ctx); err != nil {
		t.Fatalf("StartAll: %v", err)
	}

	if _, err := os.Stat(pidFile); err != nil {
		t.Errorf("expected PID file after gated start: %v", err)
	}

	status, _ := mgr.StatusForProvider("included-provider")
	if !status.WouldStart {
		t.Error("expected WouldStart=true for in-use provider")
	}
	if len(status.InUseModels) != 1 || status.InUseModels[0] != "alpha" {
		t.Errorf("expected InUseModels=['alpha'], got %v", status.InUseModels)
	}

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()
	_ = mgr.StopAll(stopCtx) // teardown best-effort
}

// capturingHandler is a minimal slog.Handler that records log messages and
// attributes for inspection in tests.
type capturingHandler struct {
	records []string
	mu      sync.Mutex
}

func (h *capturingHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (h *capturingHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	var sb strings.Builder
	sb.WriteString(r.Level.String())
	sb.WriteString(" ")
	sb.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		sb.WriteString(" ")
		sb.WriteString(a.Key)
		sb.WriteString("=")
		sb.WriteString(a.Value.String())
		return true
	})
	h.records = append(h.records, sb.String())
	return nil
}

func (h *capturingHandler) WithAttrs(_ []slog.Attr) slog.Handler { return h }
func (h *capturingHandler) WithGroup(_ string) slog.Handler      { return h }

func (h *capturingHandler) dump() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.records))
	copy(out, h.records)
	return out
}

// containsSubstring reports whether any captured record contains substr.
func (h *capturingHandler) containsSubstring(substr string) bool {
	for _, r := range h.dump() {
		if strings.Contains(r, substr) {
			return true
		}
	}
	return false
}

// TestRuntimeManager_ConflictingSpawnCommand verifies that registering a second
// provider against an existing endpoint with a DIFFERENT spawn_command logs a
// warning and keeps the first command. Satisfies spec §4 test requirement:
// "Conflicting spawn_command on shared port: warning logged, first wins."
func TestRuntimeManager_ConflictingSpawnCommand(t *testing.T) {
	handler := &capturingHandler{}
	logger := slog.New(handler)
	mgr := llm.NewRuntimeManager(logger)

	cfg1 := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		ModelPaths:      map[string]string{"alpha": createTempModelFile(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:7771",
		PIDFile:         filepath.Join(t.TempDir(), "a.pid"),
		AutoStart:       false,
		SpawnCommand:    []string{"llama-server", "--port", "7771"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}
	cfg2 := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		ModelPaths:      map[string]string{"beta": createTempModelFile(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:7771", // Same endpoint.
		PIDFile:         filepath.Join(t.TempDir(), "b.pid"),
		AutoStart:       false,
		SpawnCommand:    []string{"mlx_server", "--port", "7771"}, // Different.
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}

	if err := mgr.RegisterConfig("provider-a", cfg1, "http://127.0.0.1:7771"); err != nil {
		t.Fatalf("RegisterConfig provider-a: %v", err)
	}
	if err := mgr.RegisterConfig("provider-b", cfg2, "http://127.0.0.1:7771"); err != nil {
		t.Fatalf("RegisterConfig provider-b: %v", err)
	}

	if !handler.containsSubstring("Conflicting spawn_command") {
		t.Errorf("expected 'Conflicting spawn_command' warning in logs; got:\n%s",
			strings.Join(handler.dump(), "\n"))
	}
}

// TestRuntimeManager_ConflictingPIDFile verifies the S4-Bug2 fix: when a
// second provider registers against an existing endpoint with a different
// pid_file, a debug log is emitted (first wins). Satisfies spec §4:
// "subsequent providers' pid_file values are ignored (with a debug log if
// they differ)."
func TestRuntimeManager_ConflictingPIDFile(t *testing.T) {
	handler := &capturingHandler{}
	logger := slog.New(handler)
	mgr := llm.NewRuntimeManager(logger)

	cfg1 := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		ModelPaths:      map[string]string{"alpha": createTempModelFile(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:7772",
		PIDFile:         filepath.Join(t.TempDir(), "first.pid"),
		AutoStart:       false,
		SpawnCommand:    []string{"sleep", "1"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}
	cfg2 := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		ModelPaths:      map[string]string{"beta": createTempModelFile(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:7772",
		PIDFile:         filepath.Join(t.TempDir(), "second.pid"), // Different.
		AutoStart:       false,
		SpawnCommand:    []string{"sleep", "1"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}

	if err := mgr.RegisterConfig("provider-a", cfg1, "http://127.0.0.1:7772"); err != nil {
		t.Fatalf("RegisterConfig provider-a: %v", err)
	}
	if err := mgr.RegisterConfig("provider-b", cfg2, "http://127.0.0.1:7772"); err != nil {
		t.Fatalf("RegisterConfig provider-b: %v", err)
	}

	if !handler.containsSubstring("Conflicting pid_file") {
		t.Errorf("expected 'Conflicting pid_file' debug log; got:\n%s",
			strings.Join(handler.dump(), "\n"))
	}
}

// TestRuntimeManager_StopAll_OneSIGTERMPerEndpoint verifies that StopAll sends
// exactly one SIGTERM per shared endpoint, not one per provider. Satisfies
// spec §4 test requirement: "StopAll sends exactly one SIGTERM per endpoint."
//
// We verify this indirectly: a merged endpoint has one RuntimeProcess, and
// StopAll iterates m.endpoints (not m.configs). After StopAll, the single
// subprocess must be dead and the single PID file removed. If StopAll had
// sent multiple SIGTERMs, the second would target a dead/reused PID — but
// the observable guarantee is that exactly one subprocess was managed and
// it is no longer running.
func TestRuntimeManager_StopAll_OneSIGTERMPerEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	mgr := llm.NewRuntimeManager(slog.Default())
	pidFile := filepath.Join(t.TempDir(), "shared-stop.pid")
	baseCfg := llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		ModelPaths:      map[string]string{"alpha": createTempModelFile(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:7780",
		PIDFile:         pidFile,
		AutoStart:       true,
		AutoStop:        true,
		SpawnCommand:    []string{"sleep", "30"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  100 * time.Millisecond,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}
	cfg1 := baseCfg
	cfg2 := baseCfg
	cfg2.ModelPaths = map[string]string{"beta": createTempModelFile(t)}

	if err := mgr.RegisterConfig("provider-a", &cfg1, server.URL); err != nil {
		t.Fatalf("RegisterConfig a: %v", err)
	}
	if err := mgr.RegisterConfig("provider-b", &cfg2, server.URL); err != nil {
		t.Fatalf("RegisterConfig b: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), fixtureStartCtx)
	defer cancel()
	if err := mgr.StartAll(ctx); err != nil {
		t.Fatalf("StartAll: %v", err)
	}

	// Both providers report the same non-zero PID (shared subprocess).
	s1, _ := mgr.StatusForProvider("provider-a")
	s2, _ := mgr.StatusForProvider("provider-b")
	if s1.PID == 0 || s2.PID == 0 {
		t.Fatalf("expected non-zero PIDs; got a=%d b=%d", s1.PID, s2.PID)
	}
	if s1.PID != s2.PID {
		t.Fatalf("expected shared PID; got a=%d b=%d", s1.PID, s2.PID)
	}
	sharedPID := s1.PID

	stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer stopCancel()
	if err := mgr.StopAll(stopCtx); err != nil {
		t.Fatalf("StopAll: %v", err)
	}

	// After StopAll: the shared PID must no longer be alive, and the PID file
	// must be removed (exactly once). If StopAll had iterated per provider,
	// the second stop would attempt to clean up an already-removed PID file.
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Errorf("expected PID file removed after StopAll; stat err=%v", err)
	}
	proc, err := os.FindProcess(sharedPID)
	if err != nil {
		t.Logf("FindProcess(%d) err=%v (acceptable after stop)", sharedPID, err)
	} else if err := proc.Signal(syscall.Signal(0)); err == nil && testPidAlive(sharedPID) {
		t.Errorf("shared subprocess PID %d still alive after StopAll", sharedPID)
	}
}
