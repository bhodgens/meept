package n8n

// breaker.go — fail-open breaker around every C1 MCP method (master.md C3,
// leaf 03-breaker). States closed/open/halfOpen per Client instance,
// mutex-guarded. Three consecutive TRANSPORT-class failures (C7 class)
// trip closed->open; while open every method returns
// &APIError{Code:"breaker_open"} WITHOUT a network call — the single
// exception is the StartProbeLoop goroutine, which probes via Health()
// (GET /healthz, never /mcp-server/http). Probe backoff on failure:
// 30s -> 60s -> 300s -> 900s cap; a successful probe moves to halfOpen;
// the first real method call then closes + resets the series (C3).
//
// Terminal errors (HTTP_4xx, validation, tool_error) do NOT count toward
// the threshold — a server answering 400 is a server that is up (C3:
// "consecutive transport failures"). A terminal error also breaks the
// consecutive run: the chain is literally not consecutive anymore.
// A halfOpen trial answered by a terminal error CLOSES the breaker for
// the same reason (instance proven reachable).
//
// Episode logs (C3 / leaf 03): exactly one slog.Warn on the closed->open
// transition (carrying the outage start) and one slog.Info when the
// episode ends open(via halfOpen)->closed (carrying the outage duration).
// halfOpen->open re-opens do NOT log a second Warn — same episode.
//
// Health() itself never feeds the consecutive-failure counter: it is the
// probe path, and a dead instance's probe failures advance the backoff
// step instead of re-tripping an already-open breaker.

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"sync"
	"time"
)

// breakerThreshold: master.md C3 frozen const — consecutive TRANSPORT
// failures required to trip closed->open.
const breakerThreshold = 3

// Breaker state names (BreakerState() strings, frozen by C3/leaf 03).
const (
	breakerClosed   = "closed"
	breakerOpen     = "open"
	breakerHalfOpen = "halfOpen"
)

// probeBackoff: C3 frozen probe series 30s -> 60s -> 300s -> 900s cap.
// Step index resets to 0 when the breaker closes; a halfOpen failure
// re-opens at the NEXT step (continuation of the same episode).
var probeBackoff = []time.Duration{
	30 * time.Second,
	60 * time.Second,
	300 * time.Second,
	900 * time.Second,
}

// breaker is the per-Client state machine. Zero value is not used;
// NewClient initializes it. All fields guarded by mu.
type breaker struct {
	mu sync.Mutex

	state       string
	consecutive int // consecutive TRANSPORT failures while closed
	stepIdx     int // current index into probeBackoff for the open episode
	outageStart time.Time
	episodeLog  bool // Warn already emitted for the current episode
	trial       bool // a halfOpen method call is in flight (one only, C3)

	wake chan struct{} // open-transition signal for the probe loop

	// onRecovery is the leaf-09 episode hook: invoked exactly once per
	// open(via halfOpen)->closed transition, OUTSIDE the mutex, with the
	// outage start stamped RFC3339 as the episode id (disk-stable across
	// daemon restarts — the promotion auto-retry bookkeeping keys on it).
	onRecovery func(episodeID string)

	now   func() time.Time
	sleep func(time.Duration)
}

func newBreaker() *breaker {
	return &breaker{
		state: breakerClosed,
		wake:  make(chan struct{}, 1),
		now:   time.Now,
		sleep: time.Sleep,
	}
}

// SetClock injects a deterministic clock + sleep seam (leaf 03 gate seam
// for breaker backoff tests; production never calls it). Nil args are
// ignored (defaults kept), per the repo nil-guard rule for Set* methods.
func (c *Client) SetClock(now func() time.Time, sleep func(time.Duration)) {
	if c.brk == nil {
		return
	}
	c.brk.mu.Lock()
	defer c.brk.mu.Unlock()
	if now != nil {
		c.brk.now = now
	}
	if sleep != nil {
		c.brk.sleep = sleep
	}
}

// BreakerState returns the current state: "closed", "open", or "halfOpen".
func (c *Client) BreakerState() string {
	c.brk.mu.Lock()
	defer c.brk.mu.Unlock()
	return c.brk.state
}

// OnRecovery registers a callback fired once per breaker recovery: the
// open(via halfOpen)->closed transition (leaf 09's retry-after-episode
// hook). episodeID is the outage start as RFC3339 — deterministic across
// daemon restarts, so consumers can persist "already retried this episode"
// state on disk. Pass nil to clear. The callback runs on the goroutine
// that closed the breaker, OUTSIDE the breaker mutex; it must not block.
// Set before any concurrent use of the client.
func (c *Client) OnRecovery(fn func(episodeID string)) {
	if c.brk == nil {
		return
	}
	c.brk.mu.Lock()
	defer c.brk.mu.Unlock()
	c.brk.onRecovery = fn
}

// callWithBreaker is the single seam every C1 method rides (hooked at
// client.go callToolDispatch). Gate first: while open (or while a halfOpen
// trial is already in flight) the call short-circuits with
// APIError{Code: "breaker_open"} and issues ZERO network traffic — the
// initialize handshake included, since the gate precedes callTool.
// The outcome then feeds the state machine via record.
func (c *Client) callWithBreaker(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	if err := c.breakerGate(tool); err != nil {
		return nil, err
	}
	raw, err := c.callTool(ctx, tool, args)
	c.breakerRecord(tool, err)
	return raw, err
}

// breakerGate decides whether a method call may hit the network.
func (c *Client) breakerGate(tool string) error {
	c.brk.mu.Lock()
	defer c.brk.mu.Unlock()
	switch c.brk.state {
	case breakerOpen:
		return &APIError{Tool: tool, Code: CodeBreakerOpen,
			Message: "n8n breaker open after " + strconv.Itoa(breakerThreshold) + " consecutive transport failures"}
	case breakerHalfOpen:
		if c.brk.trial {
			// Exactly ONE halfOpen probe call is admitted (leaf 03
			// review checklist: no thundering herd).
			return &APIError{Tool: tool, Code: CodeBreakerOpen,
				Message: "n8n breaker halfOpen, trial call in flight"}
		}
		c.brk.trial = true
	}
	return nil
}

// isTransportErr: C3 counts only connection-level TRANSPORT errors toward
// the threshold. HTTP_5xx stay transient-for-retry (C7) but do not trip
// the breaker — the instance answered, so it is up.
func isTransportErr(err error) bool {
	apiErr, ok := err.(*APIError)
	return ok && apiErr.Code == codeTransport
}

// breakerRecord updates the state machine from a call's outcome.
func (c *Client) breakerRecord(tool string, err error) {
	transport := isTransportErr(err)

	c.brk.mu.Lock()
	warn, info, outage := false, false, time.Duration(0)
	var recoveryFn func(string)
	switch c.brk.state {
	case breakerClosed:
		if transport {
			c.brk.consecutive++
			if c.brk.consecutive >= breakerThreshold {
				// closed -> open: fresh episode, backoff starts at 30s.
				c.brk.state = breakerOpen
				c.brk.stepIdx = 0
				if !c.brk.episodeLog {
					c.brk.outageStart = c.brk.now()
					c.brk.episodeLog = true
					warn = true
				}
				signalWake(c.brk.wake)
			}
		} else {
			// Success or a terminal error breaks the consecutive run (C3:
			// the failures were not consecutive transport failures).
			c.brk.consecutive = 0
		}
	case breakerHalfOpen:
		if transport {
			// Trial failed: re-open with the NEXT backoff step. Same
			// episode — no second Warn.
			c.brk.state = breakerOpen
			if c.brk.stepIdx < len(probeBackoff)-1 {
				c.brk.stepIdx++
			}
			c.brk.trial = false
			signalWake(c.brk.wake)
		} else {
			// Success closes (C3); a terminal answer also closes (server
			// is proven reachable — fail-open intent). Episode over.
			outage = c.brk.now().Sub(c.brk.outageStart)
			info = true
			c.brk.state = breakerClosed
			c.brk.consecutive = 0
			c.brk.stepIdx = 0
			c.brk.trial = false
			c.brk.episodeLog = false
			recoveryFn = c.brk.onRecovery
		}
	case breakerOpen:
		// Unreachable: breakerGate rejects calls while open; a halfOpen
		// trial that races into open just returns via its own record.
	}
	outageStart := c.brk.outageStart
	toolName := tool
	c.brk.mu.Unlock()

	// Episode logs outside the mutex (repo rule: no I/O under mutex).
	if warn {
		slog.Warn("n8n breaker opened", "tool", toolName, "outage_start", outageStart)
	}
	if info {
		slog.Info("n8n breaker closed", "outage_duration", outage)
	}
	// Recovery episode hook (leaf 09): outside the mutex, once per closed
	// transition; the episode id is the outage start as RFC3339 so it is
	// stable across daemon restarts (disk-state retry bookkeeping).
	if recoveryFn != nil {
		recoveryFn(outageStart.UTC().Format(time.RFC3339))
	}
}

// StartProbeLoop launches the C3 probe goroutine: idle while closed; on
// open it sleeps the backoff series, probes Health() (the ONLY network
// caller while open), and moves to halfOpen on the first successful
// probe. Exits cleanly on ctx cancellation. Production default sleep is
// time.Sleep; tests inject the seam via SetClock.
func (c *Client) StartProbeLoop(ctx context.Context) {
	go c.probeLoop(ctx)
}

func (c *Client) probeLoop(ctx context.Context) {
	for {
		// Idle until an open transition signals us.
		select {
		case <-ctx.Done():
			return
		case <-c.brk.wake:
		}
		for {
			c.brk.mu.Lock()
			if c.brk.state != breakerOpen {
				c.brk.mu.Unlock()
				break // another path moved the state; go back to idle
			}
			delay := probeBackoff[min(c.brk.stepIdx, len(probeBackoff)-1)]
			sleepFn := c.brk.sleep
			c.brk.mu.Unlock()

			if !sleepCtx(ctx, sleepFn, delay) {
				return
			}

			// Probe = Health() only (GET /healthz); never MCP traffic.
			probeErr := c.Health(ctx)

			c.brk.mu.Lock()
			if c.brk.state != breakerOpen {
				c.brk.mu.Unlock()
				break
			}
			if probeErr == nil {
				// Successful probe alone does NOT close (C3): halfOpen;
				// the next real method call closes + resets.
				c.brk.state = breakerHalfOpen
				c.brk.trial = false
				c.brk.mu.Unlock()
				break
			}
			if c.brk.stepIdx < len(probeBackoff)-1 {
				c.brk.stepIdx++
			}
			c.brk.mu.Unlock()
		}
	}
}

// sleepCtx runs the (possibly test-injected) sleep off the loop's
// goroutine so ctx cancellation is honored even while the seam blocks on
// a test-controlled release. Returns false if ctx ended first.
func sleepCtx(ctx context.Context, sleep func(time.Duration), d time.Duration) bool {
	done := make(chan struct{})
	go func() {
		sleep(d)
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// signalWake is a non-blocking single-slot wake (at most one pending
// token); the loop always re-reads state under the mutex after waking,
// so a coalesced token can never lose a transition.
func signalWake(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
