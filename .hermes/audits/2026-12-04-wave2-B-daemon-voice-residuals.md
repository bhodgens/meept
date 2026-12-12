# Wave 2 B — daemon/llm/voice residuals (double bughunt 2026-12-04)

Read-only audit at HEAD `0f56fbaa1` (the wave-2 anchor; wave 1's last fix commit).
Scope: the R2 daemon/llm/voice residuals from
`2026-12-04-regression-R2-daemon-llm-voice.md`, re-verified at current HEAD,
plus two fresh sweeps (usageGate consumers; the wave-1 SendSay wiring).
Sibling-dirty uncommitted hunks (`config/meept.json5`, `internal/config/schema.go`,
`docs/generated/*`) are excluded per instructions.

## Findings

### W2-1 — LOW — stale drain doc still cites the removed `usageWaitMu` two-pass contract (R2-3, re-verified, UNCHANGED at HEAD)
- Files: `internal/llm/anthropic.go:198-201`, `internal/llm/codex.go:242-245` vs `internal/llm/client.go:529-536`
- Both twin comments say:
  ```go
  // DrainUsageStores waits for in-flight recordUsageStore goroutines to
  // finish their llm_calls ledger writes, bounded by ctx (issue #226).
  // Nil-safe and cheap when nothing is in flight. The two-pass +
  // usageWaitMu contract is documented on Client.waitForUsageRecords (B-06).
  ```
  (`internal/llm/anthropic.go:200-201`, identical bytes at `codex.go:244-245`.)
- At HEAD that contract does not exist: `grep -rn usageWaitMu internal/llm/` hits
  ONLY these two comments — there is no `usageWaitMu` field anywhere in the
  package. `Client.waitForUsageRecords` (`client.go:529-536`) is a single gated
  call with no two-pass shape:
  ```go
  // usageGate has no Add/Wait ordering constraint: a record created DURING
  // the wait increments the same counter, so the wait extends and the
  // record is captured — never orphaned (see usage_gate.go).
  func (c *Client) waitForUsageRecords(ctx context.Context) {
      c.usageGateFor().waitBounded(ctx)
  }
  ```
  The only "two-pass" that survives is the Anthropic/Codex callers'
  `waitForUsageRecordsLocked` + ctx-recheck, which these comments do not
  describe (they point at the Client twin). Doc drift from the
  WaitGroup→usageGate rewrite; misleading for the next agent touching the
  drain. Test-only impact: none — comment-only fix.

### W2-2 — LOW — `adapterRetracted` is a plain bool across the sink-callback boundary (R2-4, re-verified, UNCHANGED at HEAD)
- File: `internal/daemon/voice_employee.go:950, 1003, 1024`
  ```go
  adapterRetracted := false          // :950
  ...
  loop.SetVoiceDeltaSink(func(delta string) {
      if strings.HasPrefix(delta, agent.VoiceDeltaRetractMarker) {
          ...
          adapterRetracted = true    // :1003
          return
      }
      streamSink.OnDelta(delta)
  })
  ...
  if adapterRetracted {              // :1024
      pendingClear.Latch()
  }
  ```
- Accessor sites at HEAD: the write is inside the per-turn sink closure
  (`:1000-1008`); the read is the single `:1024` check after `loop.RunOnce(...)`
  returns (`:1021`). The sink is invoked only from `internal/agent/loop.go` via
  `invokeVoiceDeltaSink` (`voice_spoken_guard.go:30-40`, synchronous, panic-
  contained) at loop.go:3161, 3188, 3215, 3297, 3317, 3408, 3449 — every call
  is on the reasoning-cycle stack inside the turn, plus the H14c early-flush
  forwarder closure (`voiceDeltaForwarder`, loop.go:3381+) which runs inside
  the client's streaming delta callback (`wrappedOnDelta` →
  `ChatWithDeltaCallback`, loop.go:8551-8553) — still causally before the
  stream (and therefore `RunOnce`) returns. Today: one write lane, one read
  after a happens-before edge (stream completion → RunOnce return), so
  `-race` is clean and the pattern is safe. But nothing in the type system
  pins it: any future async/deferred sink flush (a tail flush after return,
  a goroutine-fed sink) becomes an unsynchronized read of a bool written on
  another goroutine. `sync/atomic.Bool` (or latching `pendingClear` directly
  inside the callback) removes the caveat. Observation-grade: no current bug,
  behavior identical to the R2 finding (the 54c10931e wiring did not touch
  this region — it only added `SendSay: deps.SendSay` at `:1222`).

### W2-3 — LOW — B-04 pin still leans on a fixed 300 ms settle sleep; bounded-poll helpers exist in the same package (R2-5, re-verified, UNCHANGED at HEAD)
- File: `internal/llm/runtime_manager_b04_restartfold_test.go:207-209`
  ```go
  // Give the restart's goroutine (RestartProvider: stop + spawn +
  // health wait) time to settle BEFORE the synchronous cleanup stop
  time.Sleep(300 * time.Millisecond)
  ```
- The failure mode the sleep papers over (the restart goroutine's fresh
  `sleep 30` child still holding the TempDir model file open when
  `t.Cleanup` RemoveAll runs) is timing; 300 ms is a band, not a barrier — a
  loaded CI host can exceed it and the "directory not empty" flake returns.
- The same package already ships the deterministic pattern twice:
  - `internal/llm/warm_test.go:126` — `waitFor(cond func() bool, timeout time.Duration) bool` (10 ms poll);
  - `internal/llm/runtime_process_supervise_internal_test.go:71` —
    `waitForProcessGone(t, pid, within)` (25 ms poll until
    `!processAlive(pid)`), exactly the predicate this pin wants
    (poll-until-pid-gone before cleanup instead of a fixed sleep).
  Test-only, pragmatic, paired with the deterministic synchronous
  `StopProvider` swap below it (`:211-224`), so LOW.

### W2-4 — RESOLVED-NEGATIVE — targeted `-race` over the new usage-gate tests is GREEN (R2-6)
- Command run once at HEAD:
  `go test -race -count=1 -run 'TestDrainUsage|TestShutdown_Drain' ./internal/llm/ ./internal/daemon/`
- Result: **ok / ok, no race reports** (llm 2.627s, daemon 2.782s; verbose
  pass: all 6 tests PASS — `TestDrainUsageStores_{LandsInFlightRow,
  RespectsCeiling,NilAndEmptyAreCheap,UsageStoreDrainerInterface}` in llm,
  `TestShutdown_DrainRunsBeforeMetricsStoreClose` +
  `TestDrainUsageRecords_NoLateAddOrphan` in daemon).
- The one uncaptured transient FAIL from the R2 review did not reproduce under
  the targeted gate; the new sync primitive shows no race. Downgraded from
  observation to no finding; the residual flake (if real) lives elsewhere in
  the full `internal/llm` suite, not in the usage-gate tests.

### W2-5 — SWEEP-NEGATIVE (no bypass found) — every recordUsageStore path is gate-tracked; no fire-and-forget bypass of the drain
- `internal/llm/usage_gate.go` API consumers at HEAD, per client:
  - **Client (openai-compatible)**: `usageGate`/`usageGateMu`
    (`client.go:124-125`), `trackUsageRecord` (`:2967`, `usageGateFor().add()`
    at `:2971`), `waitForUsageRecords`/`DrainUsageStores` (`:534-560`). Every
    one of the 12 `recordUsageStore` call sites (`client.go:1208, 1258, 1365,
    1378, 1524, 1564, 1681, 1691, 3425, 3450, 3501, 3586` — covering refusal,
    empty, success, all-failed, and the streaming lanes including
    stream-death and stream transport-death) funnels through the single body
    at `:2911`, whose only goroutine launch is gated:
    ```go
    done := c.trackUsageRecord()
    //nolint:gosec // goroutine outlives request context
    go func() {
        defer done()
        ...
        c.usageStore.RecordLLMCall(record)
    ```
    (`client.go:2929-2931`, `RecordLLMCall` at `:2954`).
  - **AnthropicClient**: same quartet (`anthropic.go:64-65, 216-222, 226-229,
    235-239`). All 8 call sites (`:507, 548, 627, 661, 786, 824, 905, 943`)
    funnel through `recordUsageStore` (`:332`), gated at `:346-348`
    (`RecordLLMCall` at `:382`).
  - **CodexClient**: same quartet (`codex.go:178-179, 260-266, 273, 279-283`).
    All 4 call sites (`codex.go:464, 493`; `codex_sse.go:360, 382` — the SSE
    streaming twin included) funnel through `recordUsageStore` (`codex.go:367`),
    gated at `:388-390` (`RecordLLMCall` at `:413`). `codex_sse.go` contains
    zero raw `go func()` launches.
- Verdict: **no gate bypass**. No path in any client spawns an ungated
  goroutine that writes the `llm_calls` ledger — the old
  fire-and-forget-then-miss-the-drain shape (`go func(){...RecordLLMCall...}`
  without `trackUsageRecord`) does not exist at HEAD. Success, error,
  empty/refusal, and streaming-delta-path records are all captured by the
  shutdown drain.
- Observation (NOT the #226 shape, noted for completeness): `Client`
  (`client.go:2559, 2783, 3405, 3680, 3983`) and `AnthropicClient`
  (`anthropic.go:1538, 1685, 1713, 1794, 1903`) still fire-and-forget
  `go func(){...metricsStore.Record(...)}` writes to the LEGACY
  `provider_requests` store (`internal/llm/metrics/store.go:244` — a
  channel-queued store whose `Close()` (`:668-694`) drains `recordChan` and
  joins the worker before `pool.Close()`). That is a different table and a
  different loss-bounding mechanism; the usage gate deliberately does not
  cover it, and nothing in the issue-#226/B-06 contract says it should.
- The R2-2 hole is closed at HEAD: `drainLLMUsageStores`
  (`daemon.go:3160-3191`) now appends `voiceSupervisorClient(c)`
  (`daemon.go:3184`, resolver `:3198-3202` → `c.Voice.SupervisorClient`,
  retained at wire time at `voice_wiring.go:88-94, 951`); the pin
  `TestDrainLLMUsageStores_CoversVoiceSupervisorClient` PASSes.

### W2-6 — SWEEP-NEGATIVE — SendSay wiring (54c10931e) is correct at HEAD: right call_id shape, post-teardown clear degrades to an error, never a panic or a blocked write
- **Wiring chain**: `internal/daemon/voice_wiring.go:781-783` passes
  `SendSay: textFrameSender{srv: textServer}.Send` into
  `VoiceEmployeeDeps`; `voice_employee.go:1222` forwards it into
  `voice.BindingDeps.SendSay` (`voice_employee.go:113-119` documents the nil
  = log-only contract). Pin `TestVoiceEmployeeWiringPassesSendSay` PASSes at
  HEAD. R2-1 (the inert clear edge) is closed.
- **Drain site**: `internal/voice/binding.go:354-360` —
  ```go
  if clearFn := ClearFrameFrom(ctx); clearFn != nil && clearFn.TestAndClear() && b.deps.SendSay != nil {
      if err := b.deps.SendSay(Frame{CallID: ccid, Event: EventClear}); err != nil {
          b.logger.Warn("voice binding: adapter-guard clear send failed", "ccid", ccid, "error", err)
  ```
  `ccid` is `RunTurn`'s own parameter — the same call id the binding
  registered in `OnCallStart` (`binding.go:238-263`) and the talk loop keys
  its pipeline by, so the frame carries the exact `call_id` shape the child
  decodes: the child routes `voiceframe.EventClear` →
  `handleClear(frame)` (`internal/voicechild/child.go:658 → 788-795`), which
  looks up `getPipeline(frame.CallID)`; the JSON keys are the shared
  `voiceframe.Frame` codec (`EncodeFrame`), byte-identical to the talk loop's
  own clear sends (`talkloop.go:2429, 3316, 3332`). An unknown/late call_id
  is a DEBUG drop child-side (`child.go:791`), never an error.
- **Post-teardown degradation**: after the child is gone,
  `TextServer.Send` (`internal/voice/socket.go:345-357`) snapshots
  `s.child` under `s.mu`; a nil conn returns
  `errors.New("voice: no child connected on text socket")` — an error, never
  a panic. A wedged (not-gone) conn is bounded by `textWriteTimeout = 2s`
  (`socket.go:105-109`): the whole write runs under `writeMu`
  (`writeChild`, `:370-403`) with `SetWriteDeadline` before `conn.Write`;
  deadline expiry surfaces as a returned timeout error (Warn-logged). The
  binding consumes the error as a Warn-and-drop (`binding.go:356-358`), so a
  clear sent after teardown costs one bounded error, exactly the documented
  2s-deadline contract — no panic, no blocked write, no unbounded lock hold.

## Summary
- HIGH: 0. MED: 0. LOW: 3 (W2-1 stale doc, W2-2 un-atomic bool,
  W2-3 fixed sleep in a pin). W2-4/R2-6 downgraded to no finding (targeted
  `-race` green). Both fresh sweeps negative — the usage gate covers every
  record path in all three clients, and the SendSay wiring satisfies the
  EventClear shape and teardown contracts.
- R2-1 and R2-2 are confirmed FIXED at HEAD (pins green).

## Files read (evidence base)
- `.hermes/audits/2026-12-04-regression-R2-daemon-llm-voice.md` (full)
- `internal/llm/`: `client.go` (regions 106-125, 505-560, 2540-2800, 2898-2983, 3390-3600, 3670-3700, 3975-4000), `anthropic.go` (52-65, 195-240, 332-390, 507-943 record sites, 1515-1903 fire-and-forget sites), `codex.go` (175-185, 240-283, 367-413, 464, 493), `codex_sse.go` (330-382), `usage_gate.go` (grep + exports), `provider_manager.go` (1929-1944, 2256-2272), `runtime_manager_b04_restartfold_test.go` (160-225), `warm_test.go` (118-134), `runtime_process_supervise_internal_test.go` (65-83), `metrics/store.go` (230-300, 668-694), `AGENTS.md` (auto-loaded)
- `internal/daemon/`: `daemon.go` (3050-3070, 3140-3205), `voice_employee.go` (100-125, 940-1040, 1200-1235), `voice_wiring.go` (770-800, 925-960, 2982-3003), `memory_capture_test.go` (waitFor helper), `evolver_approval_wiring_test.go` (waitForCondition), `AGENTS.md` (auto-loaded)
- `internal/voice/`: `binding.go` (130-150, 290-370), `socket.go` (60-115, 330-420), `pending_clear.go` (41-44), `talkloop.go` (Send sites only), `AGENTS.md` (auto-loaded, sockets/frames sections)
- `internal/voicechild/`: `child.go` (630-712, 785-812)
- `internal/agent/`: `loop.go` (1090-1118, 3108-3460 sink region, 8285-8560 delta wiring, 4186-4217), `voice_spoken_guard.go` (15-50), `AGENTS.md` (auto-loaded)
- `internal/metrics/store.go` (116-175, 784-795, 905-934, 1555-1575)
- `git show` stat: 54c10931e, 0f56fbaa1

## What was NOT read
- Full bodies of `internal/voice/talkloop.go` (only the EventClear Send sites),
  `internal/voicechild/pipeline.go` (`p.clear()` body), `internal/voice/pending_clear.go`
  beyond the accessor, and `internal/llm/usage_gate.go` beyond the exports (already
  verdict-checked in R2's answer (a)).
- Full bodies of `internal/daemon/daemon_usage_drain_test.go` beyond the two targeted
  test functions, and `internal/llm/client_usage_drain_test.go` (presence verified via
  the green `-race -v` run).
- The e2e suites under `e2e/suites/` and `docs/workflows/voice-sidecar.md`.
- Sibling-dirty uncommitted files: `config/meept.json5`, `internal/config/schema.go`,
  `docs/generated/*` (excluded per instructions).
- The stale `.hermes/worktrees/` copy of the tree (excluded from all greps, as in R2).
- The other 2026-12-04 audit reports under `.hermes/audits/` (out of scope).
