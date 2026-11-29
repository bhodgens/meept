# Cancel + Guard Interplay - Implementation Leaf (02-sentence-streaming)

> **For the implementing agent:** You are the implementer for this leaf.
> The branch gate tests exist and are committed — make the F9 rows pass
> (guard stop-and-fallback, cancel drain, matrix inertness proofs). Do NOT
> delete, skip, weaken, or rewrite any gate test. Implement ALL tasks with
> TDD. **Do NOT commit** — the orchestrator handles git. Do NOT read_file
> existing source — search_files/cat. Write once, don't read back. Report
> files, verify output, deviations, discovered issues.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Pin CT7 P2/P3 behavior: guard-violation stops streaming and
  hands the remainder to the completion-then-guard path; turnCtx cancel
  (barge-in) stops new sentence emission; existing clear/gen machinery
  mutes queued says.
- **Dependencies:** 02-talkloop-stream-dispatch.md (talkloop.go owner
  before you — serial)
- **Estimated Context:** ~80K
- **Concurrency Group:** C' (after 02; internal/voice/talkloop.go +
  internal/daemon/voice_employee.go)

## Goal

1. **Guard pre-check hook (P2):** internal/voice cannot import
   internal/agent (import pin) and SpokenReplyViolation lives there
   (internal/agent/voice_spoken_guard.go, called from
   internal/daemon/voice_employee.go:873). Bridge: a new TalkLoop dep hook
   `CheckSpokenText func(text string) bool` (daemon installs
   `agent.SpokenReplyViolation(text)`-shaped wrapper at wiring,
   voice_wiring.go ~2332 bindingTurnRunner area), consulted per streamed
   sentence BEFORE say dispatch (cheap, pure). Tripping: stop the streamer
   (sink abandonment), let Turns.Run completion deliver the final reply to
   TODAY's guard/rewrite path (:873 area, unchanged), which already handles
   violation via RunVoiceSpokenRewriteRetry / fallback line. Risk pinned:
   a sentence spoken before the full-reply check trips cannot be un-spoken
   — accepted per root matrix; the rewrite/fallback line speaks the
   correction over the clear/gen machinery (no new revoke path).
2. **Cancel drain (P3):** streamer's NextSentence already takes turnCtx
   (01/02 code) — verify + test that on cancel (a) no further say frames,
   (b) no goroutine leak (sink drained/closed by the runner's defer), (c)
   queued-but-unplayed says die by the EXISTING clear-on-interrupt
   machinery child-side (assert in the barge-in stream e2e, leaf 04).
3. **Matrix inertness (P1 proofs):** with supervisor_enabled=true or
   stream_reply=false, no sink attaches (01 bridge gate) and CheckSpokenText
   is never consulted on the legacy path — golden tests stay byte-identical.

## Context

The streamed path bypasses the supervisor (P1: supervisor off ⇒
ConnectSentences branch, talkloop.go:1690-1760) — the guard hook is the
ONLY pre-speech check on the stream, so it must be fail-open on its own
error semantics: hook nil ⇒ no check (today's off-wiring shapes); hook
panic-safety: it is a pure function, but wrap defensively? NO — pure
predicate, document; if it errors never (signature returns bool), nothing
to wrap.

## Verified Anchors

- internal/daemon/voice_employee.go:873 — SpokenReplyViolation call + RunVoiceSpokenRewriteRetry (:873) in the completion path (untouched target for the fallback)
- internal/agent/voice_spoken_guard.go:109 — RunVoiceSpokenRewriteRetry / SpokenReplyViolation shape
- internal/voice/talkloop.go — 02 leaf's streamer loop (attach the check here)
- internal/voice/binding.go — TalkLoop deps/BindingDeps wiring surface
- internal/daemon/voice_wiring.go:~2332 — bindingTurnRunner construction (install hook)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/voice (deps struct field, name pinned):
CheckSpokenText func(text string) bool // true = violation; nil = disabled
```

### What This Leaf Consumes

- CT7 P1-P4 posture (root), 02 leaf's streamer loop, CT5 NextSentence(ctx)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Per-sentence guard pre-check + stop-and-fallback | Modify: internal/voice/talkloop.go (streamer loop), internal/daemon wiring install (voice_wiring.go / voice_employee.go) | `go test ./internal/voice/ ./internal/daemon/ -run TestGuardViolationStopsStream -count=1` | RED: hook absent | F9 GREEN | Given fake hook tripping on sentence 2; Then sentence 2 never spoken, no further streamed says, completion path produces today's guard/rewrite outcome, last=true still exactly once (fallback/final from legacy path) |
| T2 | Cancel drain proofs | Modify: talkloop.go if gaps; Test via existing test file | `-run TestCancelStopsStreamEmission -count=1` + `-race` | RED/partial | F9 GREEN | Given turnCtx cancel between sentences; Then zero says after cancel; goroutine count stable (-race, -count=5) |
| T3 | Matrix inertness | Test-side assertions only in existing gate file scope (no production diff if 02 already gates) | `-run 'SupervisorPathUnchanged|StreamOffLegacyShape' -count=1` | may already pass (pin) | PASS | Given supervisor on / stream off; Then hook never called, sink never attached, golden frames identical |
| T4 | Doc: streaming+guard posture paragraph | Modify: docs/workflows/voice-sidecar.md | `make agents-check` | n/a | PASS | P2 risk statement written |

## Self-Verification Checklist

- [ ] F9 rows GREEN; last=true exactly once across guard-stop path (the tricky one)
- [ ] Hook nil on non-voice TalkLoop users (phone-leg fakes keep compiling/behaving)
- [ ] No edits to RunVoiceSpokenRewriteRetry / rewrite budget logic
- [ ] -race clean; gofmt; no artifacts

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]
4. **Discovered issues:** [evidence]

## Review Checklist (For Review Agent)

- [ ] Guard-stop path cannot double-speak (streamed prefix + legacy fallback interplay proven by test T1's last=true + content assertions)
- [ ] Cancel leak check executed (goroutine delta over 5 runs)
- [ ] Posture doc matches root CT7 P2 wording (no silent scope change to the accepted risk)

## Notes

- Do NOT pre-buffer the whole first sentence against the guard (the
  alternative posture the owner declined — matrix is pinned in root
  master.md; changing it needs an owner ruling, escalate).
- If the rewrite-retry replays reasoning capture over a partially-spoken
  turn, verify the existing clear frame from the interrupt machinery is
  NOT required for correct audio ordering — this is the risk-accepted
  case; ensure no duplicate speech, garbled timing is out of scope.
