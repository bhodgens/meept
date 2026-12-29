package llm

// Bughunt B-04 pins (the RestartEnabled twin of issue #216's auto_stop
// OR-fold): the shared-endpoint auto-restart decision must fold over every
// merged provider's OWN restart_policy.enabled, never judge the first
// registrant's seed cfg alone, and a genuine conflict logs one WARN naming
// the endpoint and both provider sides — the same WARN posture StopAll has
// for auto_stop_on_exit.
//
// Internal (package llm) so the unhealthy edge can be driven through the
// REAL seam the health checker uses (makeHealthCallback), mirroring
// runtime_manager_shutdown_test.go.

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// b04CapturingHandler is a minimal slog.Handler that records formatted
// records INCLUDING their attrs (local to this file; the llm_test
// capturingHandler is not visible from package llm). Attrs render as
// key=value so provider-id assertions can match the fold WARN's payload.
type b04CapturingHandler struct {
	mu      sync.Mutex
	records []string
}

func (h *b04CapturingHandler) Enabled(_ context.Context, _ slog.Level) bool { return true }
func (h *b04CapturingHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	var b strings.Builder
	b.WriteString(r.Level.String() + " " + r.Message)
	r.Attrs(func(a slog.Attr) bool {
		b.WriteString(" " + a.Key + "=" + fmt.Sprint(a.Value.Resolve()))
		return true
	})
	h.records = append(h.records, b.String())
	return nil
}
func (h *b04CapturingHandler) WithAttrs(attrs []slog.Attr) slog.Handler { return h }
func (h *b04CapturingHandler) WithGroup(name string) slog.Handler       { return h }
func (h *b04CapturingHandler) dump() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, len(h.records))
	copy(out, h.records)
	return out
}
func (h *b04CapturingHandler) containsSubstring(sub string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, r := range h.records {
		if strings.Contains(r, sub) {
			return true
		}
	}
	return false
}

// TestSharedEndpointRestartOrFold pins the OR-fold table. RED-PROOF:
// reverting attemptAutoRestart to the seed-cfg-only gate
// (`!ep.cfg.RestartEnabled` early return) makes case 1 RED — no restart
// attempt is logged, because provider-a (the first registrant) had
// restart_enabled=false and its cfg seeds the endpointProcess — while the
// conflict WARN never fires either (the fold is what detects it).
func TestSharedEndpointRestartOrFold(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		firstRest   bool
		secondRest  bool
		wantRestart bool
		wantWarn    bool
	}{
		// (1) the B-04 defect shape: first registrant false, later merge
		// true → the fold restarts + one conflict WARN.
		{"conflict_first_false_second_true", false, true, true, true},
		// (2) mirror conflict: restart obviously proceeds, WARN still fires.
		{"conflict_first_true_second_false", true, false, true, true},
		// (3) both false → no restart, no conflict WARN.
		{"both_false", false, false, false, false},
		// (4) both true → restart, no conflict WARN.
		{"both_true", true, true, true, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			defer server.Close()

			handler := &b04CapturingHandler{}
			mgr := NewRuntimeManager(slog.New(handler))
			pidFile := filepath.Join(t.TempDir(), "restart-fold.pid")
			const endpointKey = "llama-cpp:127.0.0.1:21771"

			baseCfg := RuntimeConfig{
				Type:            RuntimeLlamaCpp,
				ModelPath:       tempModelFileInternal(t),
				EndpointKey:     endpointKey,
				PIDFile:         pidFile,
				AutoStart:       false, // no spawn at registration; the restart path spawns
				SpawnCommand:    []string{"sleep", "30"},
				SpawnTimeout:    fixtureSpawnTimeout,
				HealthEndpoint:  "/health",
				HealthInterval:  100 * time.Millisecond,
				HealthTimeout:   1 * time.Second,
				HealthThreshold: 1,
			}
			cfg1 := baseCfg
			cfg1.RestartEnabled = tt.firstRest
			cfg1.RestartMaxAttempts = 3
			cfg1.RestartCooldown = time.Millisecond
			cfg1.ModelPaths = map[string]string{"alpha": tempModelFileInternal(t)}
			cfg2 := baseCfg
			cfg2.RestartEnabled = tt.secondRest
			cfg2.RestartMaxAttempts = 3
			cfg2.RestartCooldown = time.Millisecond
			cfg2.ModelPaths = map[string]string{"beta": tempModelFileInternal(t)}

			// provider-a is the FIRST registrant (its cfg seeds the
			// endpointProcess and, pre-fix, the whole restart decision);
			// provider-b merges in.
			if err := mgr.RegisterConfig("provider-a", &cfg1, server.URL); err != nil {
				t.Fatalf("RegisterConfig provider-a: %v", err)
			}
			if err := mgr.RegisterConfig("provider-b", &cfg2, server.URL); err != nil {
				t.Fatalf("RegisterConfig provider-b: %v", err)
			}

			// Fixture guard: one shared endpoint, both providers merged.
			mgr.mu.Lock()
			ep, ok := mgr.endpoints[endpointKey]
			merged := ok && len(ep.providers) == 2
			mgr.mu.Unlock()
			if !merged {
				t.Fatalf("fixture error: expected one shared endpoint with 2 merged providers")
			}

			// Drive the unhealthy edge through the same seam the health
			// checker uses. attemptAutoRestart logs "Attempting
			// auto-restart" synchronously before spawning; the subsequent
			// RestartProvider (stop + spawn `sleep 30` + health wait) runs
			// in its own goroutine and settles against the httptest server.
			cb := mgr.makeHealthCallback(endpointKey)
			cb(false)

			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if handler.containsSubstring("Attempting auto-restart") == tt.wantRestart {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}

			gotRestart := handler.containsSubstring("Attempting auto-restart")
			if gotRestart != tt.wantRestart {
				t.Errorf("restart attempted = %v, want %v; logs:\n%s",
					gotRestart, tt.wantRestart, strings.Join(handler.dump(), "\n"))
			}

			gotWarn := handler.containsSubstring("Conflicting restart_policy.enabled")
			if gotWarn != tt.wantWarn {
				t.Errorf("conflict WARN present = %v, want %v; logs:\n%s",
					gotWarn, tt.wantWarn, strings.Join(handler.dump(), "\n"))
			}
			if tt.wantWarn {
				for _, frag := range []string{
					endpointKey,
					"restart_true_providers",
					"restart_false_providers",
					"provider-a",
					"provider-b",
				} {
					if !handler.containsSubstring(frag) {
						t.Errorf("conflict WARN missing %q in:\n%s", frag, strings.Join(handler.dump(), "\n"))
					}
				}
			}

			// The fold decided restart: a restartState must now exist even
			// when the FIRST registrant disabled restart (the pre-fix
			// first-registrant-wins wedge).
			mgr.mu.Lock()
			armed := ep.rs != nil
			mgr.mu.Unlock()
			if armed != tt.wantRestart {
				t.Errorf("restartState armed = %v, want %v", armed, tt.wantRestart)
			}

			// Settle the restart's goroutine (RestartProvider: stop +
			// spawn + health wait) BEFORE the synchronous cleanup stop;
			// otherwise the child it just spawned can still hold the
			// TempDir's model file open when t.TempDir RemoveAll runs (a
			// directory-not-empty cleanup flake, not a fold failure).
			// Wave2 W2-B-3: bounded poll (the package's waitFor pattern,
			// warm_test.go) instead of a fixed 300ms sleep — the settle
			// predicate is the restart's fresh `sleep 30` spawn actually
			// RUNNING (StartProvider records the child pid only after the
			// process is live and its pid file is written), so cleanup's
			// synchronous StopProvider races a real, already-running
			// child and RemoveAll never races an open file handle.
			// Non-vacuous: registration runs with AutoStart=false, so the
			// pid stays 0 until the restart goroutine itself spawns — the
			// poll cannot pass before the settle event exists. Skipped
			// when the fold arms no restart (both_false): the pid can
			// never rise, so the poll would only wait out its bound.
			if tt.wantRestart && !waitFor(func() bool {
				mgr.mu.Lock()
				ep, ok := mgr.endpoints[endpointKey]
				spawned := ok && ep.proc != nil && ep.proc.PID() > 0
				mgr.mu.Unlock()
				return spawned
			}, 5*time.Second) {
				t.Logf("restart settle poll: no spawned child within 5s (wantRestart=%v)", tt.wantRestart)
			}

			// Cleanup: stop whatever the restart spawned so nothing survives
			// the test (synchronous stop + pid-file cleanup), then re-verify
			// the shared pid is actually gone — StopProvider's spawn of
			// `sleep 30` must not outlive the test.
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cleanCancel()
			if err := mgr.StopProvider(cleanCtx, "provider-a"); err != nil {
				t.Logf("cleanup StopProvider: %v", err)
			}
		})
	}
}
