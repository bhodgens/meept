package llm_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

func makeValidConfig(t *testing.T) llm.RuntimeConfig {
	t.Helper()
	modelPath := createTempModelFile(t)
	return llm.RuntimeConfig{
		Type:            llm.RuntimeLlamaCpp,
		ModelPath:       modelPath,
		HealthEndpoint:  "/health",
		HealthInterval:  500 * time.Millisecond,
		HealthTimeout:   2 * time.Second,
		HealthThreshold: 3,
	}
}

func TestNewHealthChecker(t *testing.T) {
	config := makeValidConfig(t)
	hc := llm.NewHealthChecker(&config, "http://localhost:8080")

	if hc == nil {
		t.Fatal("expected health checker, got nil")
	}
	if config.HealthTimeout != 2*time.Second {
		t.Errorf("expected health timeout %v, got %v", 2*time.Second, config.HealthTimeout)
	}
}

func TestHealthChecker_IsHealthy_Initial(t *testing.T) {
	config := makeValidConfig(t)
	config.HealthInterval = 10 * time.Second // long enough that first check won't fire during test
	hc := llm.NewHealthChecker(&config, "http://localhost:8080")

	// Initially the checker should report unhealthy until the first check runs
	if hc.IsHealthy() {
		t.Error("expected initial health state to be false")
	}
}

func TestHealthChecker_IsHealthy_AfterSuccessfulCheck(t *testing.T) {
	mu := sync.Mutex{}
	healthy := false

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if healthy {
			w.WriteHeader(http.StatusOK)
		} else {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	config := makeValidConfig(t)
	config.HealthEndpoint = "/health"
	config.HealthInterval = 100 * time.Millisecond
	config.HealthThreshold = 1

	hc := llm.NewHealthChecker(&config, server.URL)
	hc.Start(context.Background())
	defer hc.Stop()

	// Initially unhealthy (server returns 500)
	if hc.IsHealthy() {
		t.Error("expected unhealthy before server is stable")
	}

	// Wait a couple of intervals for unhealthy counting
	time.Sleep(300 * time.Millisecond)

	// Still unhealthy (server still returning 500)
	if hc.IsHealthy() {
		t.Error("expected unhealthy while server returns 500")
	}

	// Make server healthy
	mu.Lock()
	healthy = true
	mu.Unlock()

	// Wait for check to see healthy response
	time.Sleep(300 * time.Millisecond)

	if !hc.IsHealthy() {
		t.Error("expected healthy after server returns 200 and threshold exceeded")
	}
}

func TestHealthChecker_Stop(t *testing.T) {
	config := makeValidConfig(t)
	config.HealthInterval = 50 * time.Millisecond

	hc := llm.NewHealthChecker(&config, "http://localhost:12345")
	hc.Start(context.Background())

	// Stop once should work
	hc.Stop()

	// Stop again should be safe (idempotent)
	hc.Stop()

	// Should not panic or block
}

func TestHealthChecker_StopBeforeStart(t *testing.T) {
	config := makeValidConfig(t)
	hc := llm.NewHealthChecker(&config, "http://localhost:12345")

	// Should not panic when stopping before start
	hc.Stop()
}

func TestHealthChecker_WaitForHealthy_Timeout(t *testing.T) {
	config := makeValidConfig(t)
	config.HealthInterval = 50 * time.Millisecond
	config.HealthThreshold = 1

	hc := llm.NewHealthChecker(&config, "http://localhost:12345")
	hc.Start(context.Background())
	defer hc.Stop()

	// No server on 12345, so this should timeout
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	err := hc.WaitForHealthy(ctx, 500*time.Millisecond)
	if err == nil {
		t.Fatal("expected timeout error, got nil")
	}
}

func TestHealthChecker_WaitForHealthy_Success(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	config := makeValidConfig(t)
	config.HealthEndpoint = "/health"
	config.HealthInterval = 50 * time.Millisecond
	config.HealthThreshold = 1

	hc := llm.NewHealthChecker(&config, server.URL)
	hc.Start(context.Background())
	defer hc.Stop()

	// Wait a couple intervals for the checker to see healthy
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err := hc.WaitForHealthy(ctx, 2*time.Second)
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}
}

// newDeadEndpointURL returns a URL on loopback whose port was just released, so
// every connection attempt is refused immediately — the shape of a runtime that
// is genuinely gone (the probe loop keeps its full cadence and earns no stall
// credit).
func newDeadEndpointURL(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	url := "http://" + ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("close listener: %v", err)
	}
	return url
}

// TestHealthChecker_WaitForHealthy_ToleratesStarvedProbeLoop pins the
// production-critical direction of the stall tolerance: a LIVE runtime must
// never be declared unhealthy because the host starved its probe loop. The
// fake server answers only after a stall LONGER than the whole budget, and
// every probe issued during the stall burns its client timeout and completes
// as a failure — exactly the measured -p 2 shape (a live runtime, a probe that
// lost its scheduling slice, a wall-clock budget exhausted).
//
// The wait must credit the stalled window and return nil once the runtime
// answers. Before the fix the wall-clock deadline expired with the runtime
// alive and answering, which is what failed StartAll, the F-D8 classifier boot
// gate and `meept runtime start` under load.
func TestHealthChecker_WaitForHealthy_ToleratesStarvedProbeLoop(t *testing.T) {
	const (
		budget = 1 * time.Second
		stall  = 1200 * time.Millisecond
	)
	started := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if elapsed := time.Since(started); elapsed < stall {
			time.Sleep(stall - elapsed)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	config := makeValidConfig(t)
	config.HealthInterval = 20 * time.Millisecond
	config.HealthTimeout = 100 * time.Millisecond
	config.HealthThreshold = 1

	hc := llm.NewHealthChecker(&config, srv.URL)
	hc.Start(context.Background())
	defer hc.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	begin := time.Now()
	if err := hc.WaitForHealthy(ctx, budget); err != nil {
		t.Fatalf("live runtime behind a starved probe loop was declared unhealthy: %v", err)
	}
	if elapsed := time.Since(begin); elapsed < budget {
		t.Fatalf("wait returned after %v, inside the %v budget: the fixture never reached the wall-clock deadline (stall %v), so it proves nothing", elapsed, budget, stall)
	}
}

// TestHealthChecker_WaitForHealthy_DeadEndpointStillFailsFast pins the other
// direction: a runtime that is truly gone must be declared unhealthy in
// roughly the same wall time as before. A refused connection completes every
// probe at the loop's full cadence, so no window is credited and the nominal
// budget decides.
func TestHealthChecker_WaitForHealthy_DeadEndpointStillFailsFast(t *testing.T) {
	config := makeValidConfig(t)
	config.HealthInterval = 20 * time.Millisecond
	config.HealthTimeout = 100 * time.Millisecond
	config.HealthThreshold = 1

	hc := llm.NewHealthChecker(&config, newDeadEndpointURL(t))
	hc.Start(context.Background())
	defer hc.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const budget = 1200 * time.Millisecond
	begin := time.Now()
	err := hc.WaitForHealthy(ctx, budget)
	elapsed := time.Since(begin)
	if err == nil {
		t.Fatal("a dead endpoint was declared healthy")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller ctx preempted the wait (%v); the budget must decide, not the test ctx", err)
	}
	if elapsed > 2*budget {
		t.Fatalf("dead endpoint took %v to be declared unhealthy, past twice the %v budget: fail-fast was lost", elapsed, budget)
	}
}

// TestHealthChecker_WaitForHealthy_StallCreditIsCapped pins the tolerance's
// upper bound. The endpoint accepts connections but never answers /health
// inside the client timeout, so EVERY probe completes slowly and fails: the
// probe loop is under-delivering, windows get credited, and a naive
// "never give up" fix would wait forever. The wait must still return an error,
// within the documented 2x cap (plus one poll of granularity).
func TestHealthChecker_WaitForHealthy_StallCreditIsCapped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(2 * time.Second)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	config := makeValidConfig(t)
	config.HealthInterval = 20 * time.Millisecond
	config.HealthTimeout = 100 * time.Millisecond
	config.HealthThreshold = 1

	hc := llm.NewHealthChecker(&config, srv.URL)
	hc.Start(context.Background())
	defer hc.Stop()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	const budget = 600 * time.Millisecond
	// 2x budget plus two polls (one to notice, one of slack).
	const bound = 2*budget + 2*500*time.Millisecond

	begin := time.Now()
	err := hc.WaitForHealthy(ctx, budget)
	elapsed := time.Since(begin)
	if err == nil {
		t.Fatal("an endpoint that never answers /health was declared healthy")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller ctx preempted the wait (%v); the stall cap must bound it", err)
	}
	if elapsed > bound {
		t.Fatalf("stall tolerance was not capped: waited %v, bound %v (2x budget %v + 2 polls)", elapsed, bound, 2*budget)
	}
}

func TestHealthChecker_Concurrent_Safety(t *testing.T) {
	config := makeValidConfig(t)
	config.HealthInterval = 100 * time.Millisecond
	config.HealthThreshold = 2

	hc := llm.NewHealthChecker(&config, "http://localhost:12345")
	hc.Start(context.Background())

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			_ = hc.IsHealthy()
		})
	}

	wg.Wait()
	hc.Stop()
}

// assertEventuallyHealthy polls the checker until it reports healthy.
func assertEventuallyHealthy(t *testing.T, hc *llm.HealthChecker, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if hc.IsHealthy() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never became healthy: %s", what)
}

// TestHealthChecker_DeadProcessIsUnhealthy pins the ownership rule for the
// health check: a 200 from the endpoint is not enough. A foreign listener on
// the same port answers /health for a child that died at bind time, so a dead
// process must read unhealthy no matter what the endpoint returns.
func TestHealthChecker_DeadProcessIsUnhealthy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	config := makeValidConfig(t)
	config.HealthInterval = 20 * time.Millisecond
	config.HealthThreshold = 1

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// Control: the same endpoint with a live process does become healthy.
	live := llm.NewHealthChecker(&config, srv.URL)
	live.SetProcessAliveProbe(func() bool { return true })
	live.Start(ctx)
	defer live.Stop()
	assertEventuallyHealthy(t, live, "live process behind a 200 endpoint")

	// Subject: endpoint still answers 200, the process probe says dead.
	dead := llm.NewHealthChecker(&config, srv.URL)
	dead.SetProcessAliveProbe(func() bool { return false })
	dead.Start(ctx)
	defer dead.Stop()

	// Several intervals must pass without the checker flipping to healthy.
	time.Sleep(150 * time.Millisecond)
	if dead.IsHealthy() {
		t.Error("a 200 endpoint with a dead process must not read as healthy")
	}
}

// TestHealthChecker_SurvivesCallerContextCancel pins where the run's lifetime
// comes from. Every caller passes a short-lived context — the daemon cancels its
// boot context the moment StartAll returns, the HTTP start path passes
// r.Context(), RPC a connection-scoped context — so a run bound to it ends
// seconds after it starts and the endpoint is never checked again. The run
// detaches from cancellation; only Stop ends it.
func TestHealthChecker_SurvivesCallerContextCancel(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	config := makeValidConfig(t)
	config.HealthInterval = 20 * time.Millisecond
	config.HealthThreshold = 1

	hc := llm.NewHealthChecker(&config, srv.URL)
	startCtx, cancelStart := context.WithCancel(context.Background())
	hc.Start(startCtx)
	defer hc.Stop()
	assertEventuallyHealthy(t, hc, "live endpoint before the caller's context died")

	// The caller's context dies (boot finished / the HTTP response was written).
	cancelStart()

	// The endpoint goes away: a checker that is still running must notice.
	srv.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !hc.IsHealthy() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("checker stopped when the caller's context was cancelled: health monitoring is dead")
}

// TestHealthChecker_RearmsAfterStop pins the restart contract. The manager stops
// the checker when a runtime stops and starts it again when the runtime is
// restarted (StopProvider then StartProvider, or an auto-restart). A checker
// that stayed dead after Stop would freeze its last verdict forever: the
// restarted runtime's health wait would either fail against a stale
// "unhealthy" (and Stop would then kill the fresh process) or succeed before it
// had bound.
func TestHealthChecker_RearmsAfterStop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	config := makeValidConfig(t)
	config.HealthInterval = 20 * time.Millisecond
	config.HealthThreshold = 1

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	hc := llm.NewHealthChecker(&config, srv.URL)
	hc.Start(ctx)
	assertEventuallyHealthy(t, hc, "live endpoint before the restart")

	// Simulate a runtime restart: stop the checker, take the endpoint away,
	// start the checker again.
	hc.Stop()
	srv.Close()
	hc.Start(ctx)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !hc.IsHealthy() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Error("checker kept its stale healthy verdict after Stop/Start: it never re-armed")
}
