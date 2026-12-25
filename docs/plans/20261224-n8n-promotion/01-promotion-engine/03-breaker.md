# Fail-Open Breaker - Implementation Leaf

> **For the implementing agent:** Implement against the committed
> breaker_test.go gate. Do NOT commit.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** `internal/integrations/n8n/breaker.go` (+ wiring inside the
  package, contract C3).
- **Dependencies:** 01-client (merged)
- **Estimated Context:** 25K
- **Budget:** wall 20m | tool calls 50 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Wrap Client so every method short-circuits with
`APIError{Code:"breaker_open"}` while the breaker is open, per the C3
state machine and backoff series. Callers never block on a dead n8n
(R1). No package outside n8n implements retry math.

## Context

- C3: threshold 3 consecutive TRANSPORT errors (C7 class), states,
  30/60/300/900s probe series, halfOpen semantics.
- Probe uses Client.Health (GET /healthz), 5s timeout of its own.
- Reset rule: a successful PROBE does not close the breaker alone — it
  moves to halfOpen; the first successful real method call closes. Failed
  halfOpen probe re-opens with the NEXT backoff step.
- Episode log rule: exactly one Warn on closed->open and one Info on
  open->closed transitions, carrying outage duration.

## Verified Anchors

- ../../master.md C3 (fail-open matrix rows) — the sweeper/publish loops
  in leaves 06/07 rely on `IsTransient()==true` for breaker_open.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `func (c *Client) BreakerState() string` ("closed"|"open"|"halfOpen"),
  `func (c *Client) SetClock(now func() time.Time, sleep func(time.Duration))`
  test hooks, `func (c *Client) StartProbeLoop(ctx context.Context)`.
- Method wrapping is internal — C1 signatures unchanged.

### What This Leaf Consumes

- [C1] - Client internals; [C7] - IsTransient.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | State machine | Create: breaker.go | `go test ./internal/integrations/n8n/ -run Breaker -count=1` | gate compile fail | breaker_test green | per C3 matrix |
| T2 | Probe loop | Modify: breaker.go | same | missing | backoff series asserted with injected clock | Given open; When probes fail; Then sleep sequence exactly 30,60,300,900,900... |
| T3 | Call-count zero proof | Modify: breaker_test additions | `go test -race` | - | fake server request count == 0 across open window | Given open; When 5 method calls; Then zero network hits |
| T4 | Recovery path | Modify: breaker.go | Breaker tests | missing | halfOpen -> first success closes + resets series | per C3 |

## Self-Verification Checklist

- [ ] All gate breaker tests green; -race clean
- [ ] No goroutine without ctx cancellation exit
- [ ] Episode logs appear once (capture slog, assert counts)
**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] halfOpen admits exactly ONE probe call (no thundering herd)
- [ ] breaker_open classified transient (06/07 depend on it)
- [ ] clock injection never defaults to real sleeps in tests

## Notes

- Do NOT wrap agent-facing MCP traffic — that runs through the daemon's
  MCP manager with its own respawn caps (master C3 matrix row 1).
