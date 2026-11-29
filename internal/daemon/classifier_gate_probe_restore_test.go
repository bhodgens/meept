package daemon

// Regression pin for the llama-swap F-D8 gate's process-alive probe. The gate
// must NEVER leave the swap endpoint's REGISTERED HealthChecker permanently
// unbound from its process probe. A dead swap proxy with a foreign listener on
// its port must stay unhealthy for the daemon's lifetime, per the
// internal/daemon/AGENTS.md invariant "Health requires a live process".
//
// Non-vacuity: the probe installed below counts its own invocations. The
// registered checker calls it on every health tick; a gate that clears it
// (SetProcessAliveProbe(nil)) makes the counter stop. The pin asserts the
// counter keeps advancing AFTER the gate returns, on BOTH the success path and
// the wait-error path — so reintroducing the clearing makes these tests RED.

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// installCountingDeadProbe binds the registered swap checker to a probe that
// (a) reports the process dead and (b) counts each invocation. Returns the
// counter so the test can prove the probe is still installed after the gate.
func installCountingDeadProbe(t *testing.T, mgr *llm.RuntimeManager) *atomic.Int64 {
	t.Helper()
	hc, ok := mgr.GetHealthChecker(llamaSwapProviderID)
	if !ok || hc == nil {
		t.Fatalf("registered swap health checker not found")
	}
	calls := &atomic.Int64{}
	hc.SetProcessAliveProbe(func() bool {
		calls.Add(1)
		return false // dead proxy process
	})
	return calls
}

// assertProbeStillInstalled proves non-vacuously that the registered checker
// still CONSULTS the probe after the gate returned: the checker's run goroutine
// invokes it on every health tick, so its counter must keep advancing. A gate
// that cleared the probe leaves the counter frozen.
func assertProbeStillInstalled(t *testing.T, label string, calls *atomic.Int64) {
	t.Helper()
	// The fixture checker ticks once per second. Give it two full ticks after
	// the gate returns before sampling.
	before := calls.Load()
	deadline := time.Now().Add(3 * time.Second)
	for calls.Load() <= before && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	if calls.Load() <= before {
		t.Fatalf("%s: process-alive probe was NOT consulted after the gate returned "+
			"(counter frozen at %d): the gate cleared the registered checker's probe", label, before)
	}
}

// TestLlamaSwapGateSuccessPreservesProcessProbe drives the REAL gate against a
// warm swap endpoint and proves the registered checker's dead-process probe is
// still installed when the gate returns successfully.
func TestLlamaSwapGateSuccessPreservesProcessProbe(t *testing.T) {
	f := newGateSwapFixture(t, http.StatusOK)
	mgr := llm.NewRuntimeManager(nil)
	registerGateSwapEndpoint(t, mgr, "llama-cpp:127.0.0.1:"+itoa(f.swapPort), f.stubURL, f.swapCfg)
	calls := installCountingDeadProbe(t, mgr)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := gateClassifierRuntimeHealthLlamaSwap(ctx, gateLog(), f.models, f.providers, mgr, true); err != nil {
		t.Fatalf("warm swap endpoint must pass the gate: %v", err)
	}
	assertProbeStillInstalled(t, "success path", calls)
}

// TestLlamaSwapGateWaitErrorPreservesProcessProbe drives the REAL gate against
// a never-healthy endpoint so the wait errors out, and proves the registered
// checker's dead-process probe is still installed on that error path too.
func TestLlamaSwapGateWaitErrorPreservesProcessProbe(t *testing.T) {
	f := newGateSwapFixture(t, http.StatusServiceUnavailable)
	mgr := llm.NewRuntimeManager(nil)
	registerGateSwapEndpoint(t, mgr, "llama-cpp:127.0.0.1:"+itoa(f.swapPort), f.stubURL, f.swapCfg)
	calls := installCountingDeadProbe(t, mgr)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := gateClassifierRuntimeHealthLlamaSwap(ctx, gateLog(), f.models, f.providers, mgr, true); err == nil {
		t.Fatalf("never-healthy swap endpoint must fail the gate")
	}
	assertProbeStillInstalled(t, "wait-error path", calls)
}
