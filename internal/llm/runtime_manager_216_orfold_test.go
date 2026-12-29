package llm_test

// Issue #216 pins (option a): StopAll shared-endpoint auto_stop_on_exit
// OR-fold + conflicting pid_file WARN upgrade. External-package pins that
// reuse the helpers from runtime_manager_test.go.

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/sysutil"
)

// TestRuntimeManager_StopAll_OrFoldAutoStop pins the OR-fold semantics:
// a shared endpoint stops at shutdown when ANY merged provider sets
// auto_stop_on_exit=true, even if the first registrant (whose cfg seeds the
// endpointProcess) set it false, and a conflicting policy logs one WARN
// naming the endpoint and both providers.
func TestRuntimeManager_StopAll_OrFoldAutoStop(t *testing.T) {
	tests := []struct {
		name          string
		firstAutoStop bool
		secondAutoSt  bool
		wantStopped   bool
		wantWarn      bool
	}{
		// (a) conflict: first false, second true → OR-fold stops + WARN.
		{"conflict_first_false_second_true", false, true, true, true},
		{"conflict_first_true_second_false", true, false, true, true},
		// (b) both false → not stopped, no conflict WARN.
		{"both_false", false, false, false, false},
		// Both true → stops, no conflict WARN.
		{"both_true", true, true, true, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()

			handler := &capturingHandler{}
			mgr := llm.NewRuntimeManager(slog.New(handler))
			pidFile := filepath.Join(t.TempDir(), "orfold.pid")

			baseCfg := llm.RuntimeConfig{
				Type:            llm.RuntimeLlamaCpp,
				ModelPath:       createTempModelFile(t),
				EndpointKey:     "llama-cpp:127.0.0.1:21760",
				PIDFile:         pidFile,
				AutoStart:       true,
				SpawnCommand:    []string{"sleep", "30"},
				SpawnTimeout:    fixtureSpawnTimeout,
				HealthEndpoint:  "/health",
				HealthInterval:  100 * time.Millisecond,
				HealthTimeout:   1 * time.Second,
				HealthThreshold: 1,
			}
			cfg1 := baseCfg
			cfg1.AutoStop = tt.firstAutoStop
			cfg1.ModelPaths = map[string]string{"alpha": createTempModelFile(t)}
			cfg2 := baseCfg
			cfg2.AutoStop = tt.secondAutoSt
			cfg2.ModelPaths = map[string]string{"beta": createTempModelFile(t)}

			// provider-a is the FIRST registrant (owns the endpoint spawn
			// config); provider-b merges in.
			if err := mgr.RegisterConfig("provider-a", &cfg1, server.URL); err != nil {
				t.Fatalf("RegisterConfig provider-a: %v", err)
			}
			if err := mgr.RegisterConfig("provider-b", &cfg2, server.URL); err != nil {
				t.Fatalf("RegisterConfig provider-b: %v", err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), fixtureStartCtx)
			defer cancel()
			if err := mgr.StartAll(ctx); err != nil {
				t.Fatalf("StartAll: %v", err)
			}

			s1, ok1 := mgr.StatusForProvider("provider-a")
			if !ok1 || s1.PID == 0 {
				// pid 0 here means the shared child is GONE (the exit path
				// zeroes pid), never that the orfold record is half-built.
				// Seen in full `-p 2` runs when another package's fixture
				// SIGKILLs every `sleep 30` on the host (the scheduler spill
				// pins' old machine-wide `pgrep -f` cleanup); that pin now
				// scopes its kill to the job's own process group. The
				// running/healthy fields are reported so a recurrence
				// self-identifies.
				t.Fatalf("expected running shared process; got ok=%v pid=%d running=%v healthy=%v; logs:\n%s",
					ok1, s1.PID, s1.Running, s1.Healthy, strings.Join(handler.dump(), "\n"))
			}
			sharedPID := s1.PID

			stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer stopCancel()
			if err := mgr.StopAll(stopCtx); err != nil {
				t.Fatalf("StopAll: %v", err)
			}

			// Stopped iff the shared PID is no longer alive (zombie-aware, issue
			// #267: Signal(0) also succeeds on the StopAll'd child's unreaped
			// zombie, which would mask a successful stop).
			stopped := true
			if proc, err := os.FindProcess(sharedPID); err == nil {
				if sigErr := proc.Signal(syscall.Signal(0)); sigErr != nil {
					stopped = true
				} else if sysutil.PIDAlive(sharedPID) {
					stopped = false
				} else {
					stopped = true
				}
			}
			if stopped != tt.wantStopped {
				t.Errorf("OR-fold stop decision = %v, want %v", stopped, tt.wantStopped)
			}

			gotWarn := handler.containsSubstring("Conflicting auto_stop_on_exit")
			if gotWarn != tt.wantWarn {
				t.Errorf("conflict WARN present = %v, want %v; logs:\n%s",
					gotWarn, tt.wantWarn, strings.Join(handler.dump(), "\n"))
			}
			if tt.wantWarn {
				for _, frag := range []string{"llama-cpp:127.0.0.1:21760", "provider-a", "provider-b"} {
					if !handler.containsSubstring(frag) {
						t.Errorf("conflict WARN missing %q in:\n%s", frag, strings.Join(handler.dump(), "\n"))
					}
				}
			}

			// Cleanup so nothing races the t.TempDir removal at test end
			// (issue #213 pattern): reap the surviving runtime through the
			// manager (synchronous stop + pid-file cleanup) before returning,
			// plus a direct kill for the stop-holdout case.
			t.Cleanup(func() {
				cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cleanCancel()
				_ = mgr.StopProvider(cleanCtx, "provider-a") // teardown best-effort
				if !stopped {
					if proc, err := os.FindProcess(sharedPID); err == nil {
						_ = proc.Kill()
					}
				}
			})
		})
	}
}

// TestRuntimeManager_ConflictingPIDFileWarnLevel pins (c): the losing
// provider's pid_file drop is a WARN (kept, never silently discarded), not a
// Debug-level message.
func TestRuntimeManager_ConflictingPIDFileWarnLevel(t *testing.T) {
	handler := &capturingHandler{}
	mgr := llm.NewRuntimeManager(slog.New(handler))

	cfg1 := &llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       createTempModelFile(t),
		ModelPaths:      map[string]string{"alpha": createTempModelFile(t)},
		EndpointKey:     "llama-cpp:127.0.0.1:21761",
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
		EndpointKey:     "llama-cpp:127.0.0.1:21761",
		PIDFile:         filepath.Join(t.TempDir(), "second.pid"), // Different: loses.
		AutoStart:       false,
		SpawnCommand:    []string{"sleep", "1"},
		SpawnTimeout:    fixtureSpawnTimeout,
		HealthEndpoint:  "/health",
		HealthInterval:  1 * time.Second,
		HealthTimeout:   1 * time.Second,
		HealthThreshold: 1,
	}

	if err := mgr.RegisterConfig("provider-a", cfg1, "http://127.0.0.1:21761"); err != nil {
		t.Fatalf("RegisterConfig provider-a: %v", err)
	}
	if err := mgr.RegisterConfig("provider-b", cfg2, "http://127.0.0.1:21761"); err != nil {
		t.Fatalf("RegisterConfig provider-b: %v", err)
	}

	found := false
	for _, r := range handler.dump() {
		if strings.Contains(r, "Conflicting pid_file") {
			found = true
			if !strings.HasPrefix(r, "WARN ") {
				t.Errorf("conflicting pid_file record is not WARN level: %q", r)
			}
			// The record must name the losing provider and both pid files.
			for _, frag := range []string{"provider-b", "first.pid", "second.pid"} {
				if !strings.Contains(r, frag) {
					t.Errorf("conflicting pid_file WARN missing %q: %q", frag, r)
				}
			}
		}
	}
	if !found {
		t.Errorf("expected 'Conflicting pid_file' WARN in logs; got:\n%s", strings.Join(handler.dump(), "\n"))
	}
}
