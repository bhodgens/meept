# Wave 2 fix B — daemon/llm LOWs (2026-12-04)

Fixer W2-B. Anchor: audit `2026-12-04-wave2-B-daemon-voice-residuals.md`,
re-verified at HEAD `0f56fbaa1` before any edit. Commit:
**`cef6cb017`** (explicit-path: `internal/llm/anthropic.go`,
`internal/llm/codex.go`, `internal/daemon/voice_employee.go`,
`internal/llm/runtime_manager_b04_restartfold_test.go`). All 23 pre-commit
gates PASS. Sibling-dirty files (`config/meept.json5`,
`internal/config/schema.go`, docs/*, internal/agent/*, internal/tui/* WIP from
parallel fixers) untouched.

## W2-B-1 — FIXED (comment-only)

- Sites re-verified first: `usageWaitMu` existed ONLY in the two stale
  comments (anthropic.go:201, codex.go:245); no such field anywhere in the
  package; **client.go had NO twin** — `Client.waitForUsageRecords`
  (client.go:529-536) already documents the gated single-wait shape.
- Rewrote both `DrainUsageStores` doc comments to the CURRENT usage_gate
  contract: recordUsageStore arms usageGate via trackUsageRecord
  (usage_gate.go); the drain only waits it down; the gate has no Add/Wait
  ordering constraint so mid-wait records extend the wait (never orphaned);
  the second wait is a belt-and-braces re-check after a ctx-canceled first
  pass, not a two-phase barrier.

## W2-B-2 — FIXED (documented invariant, root-cause shape = same goroutine)

- Re-verified the data flow before choosing the shape; the evidence says
  write and read are the SAME goroutine, so the root fix is pinning that
  invariant, not adding an atomic:
  - The only sink writer path is `AgentLoop.invokeVoiceDeltaSink`
    (voice_spoken_guard.go:30, panic-contained, synchronous) at loop.go
    3161/3188/3215/3297/3317/3408/3449 — all on the reasoning-cycle stack
    inside RunOnce (none of the 7 sites sits inside a `go func`).
  - The H14c early-flush forwarder runs inside the client's streaming delta
    callback, and every client invokes that callback INLINE in its SSE scan
    loop on the caller's goroutine: client.go:3910 (`if err := onDelta(delta)`,
    no goroutine wrap), codex_sse.go:255 (same shape). The only `go func`s in
    client.go are legacy provider_requests metrics writers (:2559, 2783,
    3405, 3680, 3983) and the gated usage-record goroutine (:2931) — none
    invoke onDelta.
  - `RunOnce` (voice_employee.go:1013) returns only after the stream
    completes, so every `:1003` write happens-before the `:1024` latch read.
- Fix: a GOROUTINE INVARIANT comment block at the `adapterRetracted`
  declaration carrying this full proof chain, with an explicit tripwire: any
  future async/deferred sink flush or goroutine-fed sink must convert the
  flag to atomic.Bool first. Behavior byte-identical; no atomic needed.
- Verification: `go test -race -count=1 ./internal/daemon/` — **ok, 194.6s,
  zero race reports**.

## W2-B-3 — FIXED (test-only, assertion set byte-identical)

- Site re-verified: runtime_manager_b04_restartfold_test.go:204-209, fixed
  `time.Sleep(300 * time.Millisecond)`.
- Replaced with the package's bounded-poll `waitFor` helper (warm_test.go:126,
  10ms poll). Settle predicate: the restart's fresh `sleep 30` spawn is
  actually RUNNING — `ep.proc != nil && ep.proc.PID() > 0` under `mgr.mu`.
- Non-vacuity PROVEN two ways:
  - Registration runs `AutoStart=false` and `NewRuntimeProcess` leaves pid=0,
    so the predicate cannot pass before the restart goroutine's StartProvider
    lands the child — it genuinely waits on the settle event.
  - Timing evidence: with the poll, the three restart cases settle in
    40-60ms (the poll exits the instant the spawn lands; the old fixed 300ms
    was strictly slower); the `both_false` case (0.02s) SKIPS the poll
    entirely (`tt.wantRestart` guard) because no restart can ever arm — the
    Logf-only conditional branch is dead for it by construction.
- Pin assertion set (fold verdict, WARN payload fragments, restartState arm)
  untouched — only the wait mechanism changed. `TestSharedEndpointRestartOrFold`
  PASS verbose (all 4 cases), also PASS under `-race`, and full
  `go test -count=1 ./internal/llm/` green (89.2s; none of the 4 known
  -p 2 sweep-interference flakes fired).

## Gates

- `go test -count=1 ./internal/llm/ ./internal/daemon/` — both ok.
- `go test -race -count=1 ./internal/daemon/` — ok, no races.
- `go test -count=1 -run TestSharedEndpointRestartOrFold -v/-race` — ok.
- gofmt clean on all four owned files; go vet, gosec, deadcode, agents-check
  all green via the pre-commit hook (no --no-verify used).

## Files modified

- internal/llm/anthropic.go (drain doc comment only)
- internal/llm/codex.go (drain doc comment only)
- internal/daemon/voice_employee.go (invariant comment block above
  adapterRetracted only)
- internal/llm/runtime_manager_b04_restartfold_test.go (sleep → waitFor poll)

## Notes

- One intermediate predicate draft (`ep.proc != nil` only) would have been
  VACUOUS — RegisterConfig pre-arms `ep.proc` at registration; caught by
  reading RegisterConfig before finalizing and strengthened to the PID>0
  check documented above.
- client.go was verified to need NO edit (no stale twin comment exists there);
  it is untouched.
