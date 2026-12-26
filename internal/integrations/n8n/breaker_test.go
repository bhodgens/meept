package n8n

// breaker_test.go — gate tests for master.md C3 (leaf 00T, T2).
// Frozen contract pins:
//   - states "closed"|"open"|"halfOpen" via (c *Client) BreakerState() string
//   - seam (c *Client) SetClock(now func() time.Time, sleep func(time.Duration))
//   - (c *Client) StartProbeLoop(ctx context.Context)
//   - threshold const breakerThreshold == 3 consecutive TRANSPORT failures
//   - while open: every Client method returns &APIError{Code:"breaker_open"}
//     WITHOUT a network call, except the probe goroutine calling Health()
//   - probe backoff series on failure: 30s -> 60s -> 300s -> 900s cap
//   - probe success -> halfOpen; next successful method call -> closed +
//     backoff reset
//
// NO real sleeping: the injected sleep channel drives the probe loop
// step-by-step. RED by design until leaf 03-breaker lands.

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakeClock implements the C3/leaf-03 SetClock seam deterministically.
// sleep(d) reports d on `slept` and blocks until the test releases it, so
// the probe loop advances only when the test says so.
type fakeClock struct {
	now     time.Time
	slept   chan time.Duration
	release chan struct{}
}

func newFakeClock() *fakeClock {
	return &fakeClock{
		now:     time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC),
		slept:   make(chan time.Duration, 16),
		release: make(chan struct{}),
	}
}

func (f *fakeClock) nowFn() time.Time { return f.now }

func (f *fakeClock) sleepFn(d time.Duration) {
	f.slept <- d
	<-f.release
	f.now = f.now.Add(d)
}

// expectSleep waits for the loop's next sleep request and checks the delay.
func (f *fakeClock) expectSleep(t *testing.T, want time.Duration) {
	t.Helper()
	select {
	case got := <-f.slept:
		if got != want {
			t.Fatalf("probe sleep = %v, want %v (C3 backoff series)", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("probe loop never requested sleep %v (C3 backoff series)", want)
	}
}

// releaseSleep lets the blocked sleep return so the loop performs its probe.
func (f *fakeClock) releaseSleep() { f.release <- struct{}{} }

// waitState polls (memory-only, in-process) until BreakerState matches or
// 100ms elapse — bounded, no real backoff waiting.
func waitState(t *testing.T, c *Client, want string) {
	t.Helper()
	deadline := time.Now().Add(100 * time.Millisecond)
	for {
		if got := c.BreakerState(); got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("BreakerState() = %q, want %q within 100ms", c.BreakerState(), want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// TestBreakerThresholdIsThree pins the frozen constant name + value (C3).
func TestBreakerThresholdIsThree(t *testing.T) {
	if breakerThreshold != 3 {
		t.Errorf("breakerThreshold = %d, want 3 (C3)", breakerThreshold)
	}
}

// TestBreakerOpensAfterThreeTransportFailures: 3 consecutive TRANSPORT
// failures -> open; while open, methods fail with breaker_open and issue
// ZERO MCP traffic (branch review checklist: httptest request count 0).
func TestBreakerOpensAfterThreeTransportFailures(t *testing.T) {
	e := newEchoMCP(t, testToken)
	e.respond("archive_workflow", `{"archived":true}`)
	c := newTestClient(t, e)
	fc := newFakeClock()
	c.SetClock(fc.nowFn, fc.sleepFn)

	if got := c.BreakerState(); got != "closed" {
		t.Fatalf("initial BreakerState() = %q, want closed", got)
	}

	e.bustTransport(true)
	for i := 1; i <= breakerThreshold; i++ {
		err := c.ArchiveWorkflow(context.Background(), "wf-1")
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("failure %d: err = %v (%T), want *APIError", i, err, err)
		}
		if apiErr.Code != "TRANSPORT" {
			t.Errorf("failure %d: Code = %q, want TRANSPORT", i, apiErr.Code)
		}
		want := "closed"
		if i == breakerThreshold {
			want = "open"
		}
		if got := c.BreakerState(); got != want {
			t.Fatalf("after %d failures BreakerState() = %q, want %q (C3)", i, got, want)
		}
	}

	// While open: breaker_open error, no new MCP traffic.
	toolsBefore, _ := e.counts()
	err := c.ArchiveWorkflow(context.Background(), "wf-2")
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("open-state err = %v (%T), want *APIError", err, err)
	}
	if apiErr.Code != "breaker_open" {
		t.Errorf("open-state Code = %q, want breaker_open (C3)", apiErr.Code)
	}
	if !apiErr.IsTransient() {
		t.Error("breaker_open must be transient (C7)")
	}
	toolsAfter, _ := e.counts()
	if toolsAfter != toolsBefore {
		t.Errorf("MCP tools/call count changed while open (%d -> %d): zero network calls required (C3)",
			toolsBefore, toolsAfter)
	}
	// Every method is gated, not just the one that opened it.
	if _, err := c.SearchWorkflows(context.Background(), SearchQuery{}); err == nil {
		t.Error("SearchWorkflows returned nil while breaker open")
	} else if !errors.As(err, &apiErr) || apiErr.Code != "breaker_open" {
		t.Errorf("SearchWorkflows while open: err = %v, want APIError{breaker_open}", err)
	}
}

// TestBreakerProbeBackoffSeriesAndRecovery drives StartProbeLoop with the
// fake clock: probe fails -> sleeps exactly 30/60/300/900/900s (cap),
// probe succeeds -> halfOpen -> next successful method call -> closed.
func TestBreakerProbeBackoffSeriesAndRecovery(t *testing.T) {
	e := newEchoMCP(t, testToken)
	e.respond("archive_workflow", `{"archived":true}`)
	c := newTestClient(t, e)
	fc := newFakeClock()
	c.SetClock(fc.nowFn, fc.sleepFn)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.StartProbeLoop(ctx)

	// Open the breaker with 3 transport failures (healthz stays healthy).
	e.bustTransport(true)
	for i := 0; i < breakerThreshold; i++ {
		_ = c.ArchiveWorkflow(context.Background(), "wf-x")
	}
	waitState(t, c, "open")

	// Probe backoff series on probe FAILURE. Fail the probe endpoint too.
	e.failHealthz(true)
	series := []time.Duration{30 * time.Second, 60 * time.Second, 300 * time.Second, 900 * time.Second, 900 * time.Second}
	for _, d := range series {
		fc.expectSleep(t, d)
		toolsBefore, _ := e.counts()
		fc.releaseSleep()
		// Probe must hit /healthz, never /mcp-server/http (C3 exception:
		// while open, only the probe goroutine makes network calls).
		toolsAfter, _ := e.counts()
		if toolsAfter != toolsBefore {
			t.Fatalf("probe issued MCP tools/call (%d -> %d); C3: probe = Health() only",
				toolsBefore, toolsAfter)
		}
	}

	// Recover: healthz goes back up; next probe succeeds -> halfOpen.
	// (The loop is blocked in the next 900s sleep; releasing it runs a probe.)
	fc.expectSleep(t, 900*time.Second)
	e.failHealthz(false)
	fc.releaseSleep()
	waitState(t, c, "halfOpen")

	// halfOpen -> closed on next successful method call; backoff resets.
	e.bustTransport(false)
	if err := c.ArchiveWorkflow(context.Background(), "wf-y"); err != nil {
		t.Fatalf("method call during halfOpen: %v", err)
	}
	waitState(t, c, "closed")

	// Backoff reset check: reopen with fresh failures must restart the
	// series at 30s, not continue at 900s.
	e.bustTransport(true)
	e.failHealthz(true)
	for i := 0; i < breakerThreshold; i++ {
		_ = c.ArchiveWorkflow(context.Background(), "wf-z")
	}
	waitState(t, c, "open")
	fc.expectSleep(t, 30*time.Second)
	fc.releaseSleep()
	cancel()
}

// TestBreakerNotTrippedByTerminalErrors pins that only consecutive
// TRANSPORT failures count (C3: "Consecutive transport failures >= 3"):
// a 4xx tool error must not open the breaker, and must reset any run.
func TestBreakerNotTrippedByTerminalErrors(t *testing.T) {
	e := newEchoMCP(t, testToken)
	e.respondError("publish_workflow", `{"success":false,"error":"bad","errorCode":"HTTP_400"}`)
	c := newTestClient(t, e)
	fc := newFakeClock()
	c.SetClock(fc.nowFn, fc.sleepFn)

	for i := 0; i < 5; i++ {
		_, err := c.PublishWorkflow(context.Background(), "wf-t", "v")
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("call %d: err = %v, want *APIError", i, err)
		}
		if apiErr.Code == "breaker_open" {
			t.Fatalf("breaker opened on terminal HTTP_400 errors (C3: transport failures only)")
		}
	}
	if got := c.BreakerState(); got != "closed" {
		t.Errorf("BreakerState() = %q after terminal errors, want closed", got)
	}

	// Mixed run: 2 transport failures + a terminal error must not be 3
	// consecutive transport failures... unless the terminal error doesn't
	// reset the counter. C3 says "consecutive transport failures"; a
	// successful-but-terminal call is ambiguous — pin the safe reading
	// explicitly: 2 transport + terminal + 2 transport is NOT 3 consecutive
	// only if terminal resets. To avoid over-pinning UNSTATED behavior,
	// this subtest only requires: 2 transport failures alone never open.
	e2 := newEchoMCP(t, testToken)
	e2.respond("archive_workflow", `{}`)
	c2 := newTestClient(t, e2)
	c2.SetClock(fc.nowFn, fc.sleepFn)
	e2.bustTransport(true)
	_ = c2.ArchiveWorkflow(context.Background(), "a")
	_ = c2.ArchiveWorkflow(context.Background(), "b")
	if got := c2.BreakerState(); got != "closed" {
		t.Errorf("breaker opened after only 2 transport failures: %q (threshold is 3)", got)
	}
}
