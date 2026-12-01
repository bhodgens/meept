# Inbound Answer Hold - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf. The
> gate tests ALREADY EXIST and are committed
> (`internal/voice/inbound_hold_gate_test.go`). Your job: make them pass. Do
> NOT delete, skip, weaken, or rewrite any gate test. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use read_file on
> existing source files; explore with `search_files` or `grep`. After writing a
> file, do NOT read it back.

## Meta

- **Parent:** ../master.md (Contracts CP8, CP7, CP2, CP9)
- **Scope:** bounded answer delay for inbound calls, tier-1 and tier-2 line selection
- **Dependencies:** 02 (config), 03 (TalkDeps seam), 04 (Classify), 07 (PrewarmAsync)
- **Estimated Context:** ~55K
- **Concurrency Group:** E

## Goal

Inbound calls answer immediately today (`internal/voice/manager.go:405-418`).
Give a deployment the option to hold the answer for a bounded number of
milliseconds while the pickup clip is confirmed and the personalized line
renders, then answer. The hold must never be able to strand a caller: every
failure path answers immediately.

## Context

- `internal/voice/manager.go` - `HandleCallEvent`, the `call.initiated`
  branch at 405-418, `m.tel.AnswerCall`, the spawn seam, `failUntracked`, and
  the release funnel. Do not change the ordering of the spawn and the
  registered `done` channel.
- `internal/voice/telnyx/client.go:127-131` - `AnswerCall` is inbound-only.
- `VoiceConfig.GreetingLine` (config `voice.greeting`) is the pickup phrase.
  It is already filler-class and already clip-eligible.

## Verified Anchors

- `internal/voice/manager.go:405-418` - the answer path to wrap.
- `internal/voice/manager.go:410-415` - the no-StreamURL refusal must stay first.
- `internal/voice/telnyx/client.go:127-131` - AnswerCall contract.
- `internal/voice/AGENTS.md:1006-1023` - greeting lane and clip behaviour.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/voice/manager.go
// AnswerHoldHook is optional; nil (the default) answers immediately, exactly
// as today. It returns the delay to apply BEFORE AnswerCall. The manager
// clamps it to its own ceiling and honours ctx cancellation.
func (m *Manager) SetAnswerHoldHook(fn func(ctx context.Context, ev telnyx.CallEvent) time.Duration)

// internal/daemon/voice_answer_hold.go
func (w *VoiceWiring) answerHold(ctx context.Context, ev telnyx.CallEvent) time.Duration
// plus the talk-loop construction wiring (same leaf):
//   TalkLoopConfig.OpeningLines = opening.OpeningLanes(cfg, employeeID)
//   TalkDeps.ClassifyAnswer     = voice.Classify
// Both are nil/empty when voice.opening.enabled is false: the legacy path.
// Returns min(voice.inbound.answer_hold_ms, time until tier 1 is ready).
// Tier 1 ready = the pickup clip for this employee is present in the store.
// Side effect: fire PrewarmAsync for (a) the pickup line as ClassPersistent
// when it is missing and (b) the personalized line as ClassKeyed when
// voice.inbound.personalized_greeting is on.
```

Rules, in order:

1. `answer_hold_ms == 0` -> return 0; behaviour identical to today.
2. No `StreamURL` -> the existing refusal path runs; the hook must not delay it.
3. Tier 1 present -> return 0. The pickup is already cached; there is nothing to wait for.
4. Tier 1 missing -> return the configured hold, capped so the caller is never
   held past it. Tier 2 never extends the hold.
5. Any error, panic risk, or ctx cancellation -> return 0.

### What This Leaf Consumes

- 02: `voice.inbound.*`
- 07: `PrewarmAsync`, `PrewarmRequest`
- [Gate tests] `internal/voice/inbound_hold_gate_test.go`

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Add `SetAnswerHoldHook` to `Manager` with nil-guard and a documented ceiling (the manager clamps to the configured value it receives; it never invents one). | Modify: internal/voice/manager.go | `go test ./internal/voice/ -run TestInboundHold` | setter missing | GREEN |
| T2 | In the `call.initiated` branch, consult the hook AFTER the StreamURL check and BEFORE `AnswerCall`; wait with a ctx-aware timer; a hangup during the hold aborts it and skips the answer. Spawn ordering unchanged. | Modify: internal/voice/manager.go | `go test ./internal/voice/ -run 'TestInboundHoldBudget\|TestInboundHoldFailOpen'` | no wait | GREEN |
| T3 | Add `internal/daemon/voice_answer_hold.go` implementing the rules above and wiring the hook at construction. | Create: internal/daemon/voice_answer_hold.go | `go test ./internal/daemon/ -run TestInboundHold` | symbol missing | GREEN |
| T4 | Tier-2 selection: when the personalized line's clip is ready at answer time it plays as line 2 (a queued say after the pickup); when it is not ready it is dropped with no error and no retry. | Modify: internal/daemon/voice_answer_hold.go | `go test ./internal/daemon/ -run TestInboundTierTwoDropped` | no tier-2 path | GREEN |
| T5 | Emit the CP9 `voice inbound hold ms=<n> reason=budget` line (reasons: off / ready / budget). | Modify: internal/daemon/voice_answer_hold.go | `go test ./internal/daemon/ -run TestInboundHold` | n/a | GREEN |
| T6 | Wire the talk loop: set `OpeningLines` from `opening.OpeningLanes` and `ClassifyAnswer` to `voice.Classify` at the talk-loop construction site. Disabled config must pass nil and empty, reproducing the legacy loop exactly. | Modify: internal/daemon/voice_answer_hold.go (plus the talk-loop construction site if it lives in another file) | `go test ./internal/daemon/ ./internal/voice/ -run 'TestOpening\|TestInbound'` | not wired | GREEN |

## Self-Verification Checklist

- [ ] `go test ./internal/voice/ ./internal/daemon/` GREEN
- [ ] Gate tests untouched
- [ ] Hold 0 path is byte-identical to today (asserted, including the no-StreamURL refusal)
- [ ] A hangup during the hold never calls AnswerCall
- [ ] The spawn ordering and the `done`-channel registration order are unchanged
- [ ] No timer leaks: every wait is ctx-aware and stopped
- [ ] Tier 2 can never extend the hold
- [ ] gofmt clean; `go build ./...` GREEN; no TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** internal/voice/manager.go, internal/daemon/voice_answer_hold.go
2. **Verify command + output:** both package runs (last 20 lines each)
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] CP8 rules 1-5 implemented in order, with rule 2 preserved as the first check
- [ ] The manager still calls `AnswerCall` on every non-held path, exactly once
- [ ] Pairing/one-live-call invariants untouched (`docs/agents/voice-invariants.md:31-34`)
- [ ] Tier 1 is never gated on the LLM
- [ ] Gate tests untouched and GREEN

Output: APPROVED or specific gaps with file + line references.

## Notes

- The caller hears ringback during the hold (`call.initiated` fires at the
  first ring). That is the intended UX and the reason the default stays 0:
  a deployment must opt in.
- Do NOT hold for a call the registry would refuse. The refusal path must run
  unchanged, and a held-then-refused call is the worst outcome here.
- Do NOT add retries on a tier-2 miss. A miss is normal on a first call from a
  new name.

## Dispatch Addendum (2026-12-01, orchestrator)

Phase-0 gate tests landed first and pin more precisely than this leaf text.
These rulings are binding and supersede the text above where they conflict.

1. A5 (supersedes CP8's hook-only shape): `ManagerConfig` gains
   `AnswerHoldMs int`, `Personalized bool`, `KnownLines []string`, plumbed from
   `VoiceConfig.Inbound` by the daemon. The readiness seam
   `SetAnswerHoldHook(func(ctx, ev) time.Duration)` stays optional for tier-1
   readiness and the tier-2 prewarm fire.
2. A7: tier 1 is the EXISTING `voice.greeting` line rendered with class
   `persistent`. Do not add a pickup config key.
3. The gate pins `ManagerConfig` field names exactly; `AnswerCall` timing is
   the observable.
4. A10 (phase-1 ruling): `VoiceOpeningLanes(cfg *config.Config, employeeID)`
   is PURE - it returns pools even when `voice.opening.enabled` is false. Your
   wiring is the one place that combines the resolved enabled flag with the
   pools. If enabled is false (or the row's tri-state is false), pass a nil
   `OpeningLines` so the talk loop stays legacy.
5. T7 (orchestrator, after a leaf-07 discovered issue): `voice.opening.generate`
   composes nothing today because no composer is ever supplied. Wire
   `SetOpeningComposer` with a composer over an existing employee chatter,
   mirroring `internal/daemon/voice_wiring_contextwarm.go:406`
   (`if chatter := loop.Chatter(); chatter != nil`). No new config model key.
   If no chatter is reachable in scope, report it instead of inventing one.

