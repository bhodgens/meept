# Daemon Prewarm Dispatch - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf. The
> gate tests ALREADY EXIST and are committed
> (`internal/daemon/voice_prewarm_gate_test.go`). Your job: make them pass. Do
> NOT delete, skip, weaken, or rewrite any gate test. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use read_file on
> existing source files; explore with `search_files` or `grep`. After writing a
> file, do NOT read it back.

## Meta

- **Parent:** ../master.md (Contracts CP5, CP6, CP7, CP9)
- **Scope:** resolve opening lines, compose when configured, ship prewarm render frames, never block a dial
- **Dependencies:** 01, 02, 05, 06 (all REVIEWED)
- **Estimated Context:** ~70K
- **Concurrency Group:** D

## Goal

Give the daemon one place that turns "this call is about to happen" into
"these clips are in the store". It fires only after the gates that authorise
the call, runs in the background, and can never fail a dial.

## Context

- `internal/daemon/voice_clip_planner.go` - the existing planner: the
  diff-and-ship pass, `daemon.ResolveTTSIdentity`, and the R4 gate (live
  child, complete identity, voice employee). REUSE the identity helper; do not
  re-derive identity anywhere.
- `internal/daemon/voice_keys.go` - the keys line encoder (`keysWire`). It
  gains three omitempty fields.
- `internal/voice/clipstore` - `Has` is the daemon's read path.
- `internal/voice/opening` - `NormalizeLine`, `LLMComposer`, `Composer`.
- `docs/agents/voice-invariants.md:31-34` - one live call per employee;
  outbound dials gated by allowlist plus effects reservation plus
  audit-before-dial.

## Verified Anchors

- `internal/voice/AGENTS.md:1024-1044` - planner gate and identity resolution rule.
- `internal/daemon/voice_clip_planner.go` - `ResolveTTSIdentity` call site (verify the exact symbol before use).
- `internal/voice/AGENTS.md:1006-1023` - clip_render wire shape and the 32-entry cap.
- `internal/voice/clipstore/store.go:70` - `Has` is the only daemon-side read.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/daemon/voice_prewarm.go
type PrewarmRequest struct {
    EmployeeID string
    CallID     string // "" for a pre-dial request
    Lines      []string
    Class      string // CP1 class
}
func (w *VoiceWiring) PrewarmAsync(ctx context.Context, req PrewarmRequest)

// voice_keys.go: keysWire gains (omitempty)
//   ClipClass string `json:"clip_class,omitempty"`
//   ClipSweepMaxKeyed int `json:"clip_sweep_max_keyed,omitempty"`
//   ClipSweepTTLMin   int `json:"clip_sweep_ttl_min,omitempty"`
```

Behaviour:

- `PrewarmAsync` is fire-and-forget. It never returns an error to the dial
  path; failures are WARN.
- One lane per employee: a new request replaces a pending one (latest wins),
  and the lane releases when its ctx ends.
- Lines: the RENDER SET is every line in every resolved pool
  (`voice.opening.branches` values plus `voice.opening.lines`), deduplicated,
  because any class may match. When the render set is empty and `generate` is
  true, compose instead. EVERY line, hand-authored or composed, passes through
  `opening.NormalizeLine` exactly once before keying and before sending.
- Frames: keys line (with the selectors above) then `clip_render` sharded at
  32 entries, then wait for `clip_ready` only when `budget_ms > 0`.
- `budget_ms = 0`: send and return. The render lands when it lands.
- Store hits are skipped (the daemon checks `Has` and sends only misses).
- The reserved call id is `prewarm:<employee>` and never registers in the
  call registry, takes no employee slot, and touches no effects or audit.

### What This Leaf Consumes

- 01: `clipstore.ClipKey` (already frozen), `Store.Has`
- 02: `voice.opening.*`, `voice.clip_store.*`
- 05: `opening.NormalizeLine`, `opening.LLMComposer`
- 06: the child prewarm branch (frames are accepted there)
- [Gate tests] `internal/daemon/voice_prewarm_gate_test.go`

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Add the three omitempty selectors to `keysWire` with byte-exact tags. Absent keeps the existing line byte-identical. | Modify: internal/daemon/voice_keys.go | `go test ./internal/daemon/ -run TestPrewarm` | fields missing | GREEN |
| T2 | Create `voice_prewarm.go`: `PrewarmRequest`, the per-employee lane (latest wins), and `PrewarmAsync` skeleton resolving identity through the existing helper. | Create: internal/daemon/voice_prewarm.go | `go test ./internal/daemon/ -run TestPrewarm` | symbol missing | GREEN |
| T3 | Implement render-set resolution (every pool line, deduplicated; compose when empty) and the single normalize step, plus the store-hit skip. | Modify: internal/daemon/voice_prewarm.go | `go test ./internal/daemon/ -run 'TestPrewarm\|TestPrewarmNormalizeOnce'` | resolution missing | GREEN |
| T4 | Implement frame emission (keys then sharded clip_render) and the optional `clip_ready` wait bounded by `budget_ms`; `0` never waits. | Modify: internal/daemon/voice_prewarm.go | `go test ./internal/daemon/ -run 'TestPrewarmBudgetZeroNoWait\|TestPrewarm'` | emission missing | GREEN |
| T5 | Wire the OUTBOUND call site AFTER the allowlist, effects reservation, and audit gates, in parallel with the dial. A denied dial must emit zero frames. | Modify: internal/daemon/voice_prewarm.go (+ the existing dial call site file if the hook needs it) | `go test ./internal/daemon/ -run TestPrewarmAfterGates` | no call site | GREEN |
| T6 | Emit the CP9 `voice opening render` and `voice opening compose` INFO lines with counts only. | Modify: internal/daemon/voice_prewarm.go | `go test ./internal/daemon/ -run TestPrewarm` | n/a | GREEN |

## Self-Verification Checklist

- [ ] `go test ./internal/daemon/` GREEN
- [ ] Gate tests untouched
- [ ] `budget_ms = 0` cannot delay a dial by any measurable amount (asserted, not assumed)
- [ ] A denied dial produces zero `clip_render` frames (asserted on the fake socket)
- [ ] Identity comes from the shared helper, never re-derived
- [ ] Normalize runs once per line, on the same bytes that go into the frame
- [ ] No new goroutine leaks: the lane exits with its ctx
- [ ] gofmt clean; `go build ./...` GREEN; no TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** internal/daemon/{voice_prewarm.go,voice_keys.go,(dial site file)}
2. **Verify command + output:** the daemon run (last 20 lines)
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] CP7 behaviour exact, including the latest-wins lane and the zero-wait rule
- [ ] Gate ordering: no frame can be emitted for a dial the gates denied
- [ ] The reserved call id never enters the registry or the effects path
- [ ] `clip_render` sharding respects the 32-entry cap
- [ ] Failure paths are WARN only; the dial path has no new error return
- [ ] Gate tests untouched and GREEN

Output: APPROVED or specific gaps with file + line references.

## Notes

- Do NOT move the fire point before the audit gate for "more render time".
  Rendering for a denied dial spends money and is a correctness bug.
- Do NOT add a second identity resolver. Two resolvers drift, and the clip key
  then mismatches the say's clip_id.
- The daemon never writes the store; it reads `Has` and sends frames.

## Dispatch Addendum (2026-12-01, orchestrator)

Phase-0 gate tests landed first and pin more precisely than this leaf text.
These rulings are binding and supersede the text above where they conflict.

1. A9: the outbound dial call site is `internal/voice/dial.go`
   (`outboundPolicyGate`, then `tel.DialOut`), NOT a daemon file. dial.go is
   in your write scope. Fire after the gate allows and before DialOut.
2. A6: add `internal/voice/prewarm_id.go` (new file, one line plus comment)
   re-exporting `PrewarmCallIDPrefix = voiceframe.PrewarmCallIDPrefix` so the
   gate's `voice.PrewarmCallIDPrefix` resolves.
3. The gate pins `(*VoiceWiring).PrewarmAsync` and `PrewarmRequest{EmployeeID,
   CallID, Lines, Class}`. Keep those names.
4. External e2e cannot drive an unexported dial trigger; your verification is
   the gate test plus a manual `go test ./internal/voice/ -run TestDial` run.
