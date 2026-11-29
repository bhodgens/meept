# Caller-Hot Gate Tests - Test-Gate Leaf (01-turn-boundary)

> **For the implementing agent:** You are the TEST-ONLY implementer for this
> gate leaf. Write tests ONLY — no implementation changes. Tests must fail
> RED for missing-behavior reasons (missing config field / missing hold
> semantics), never syntax errors. Run them once to confirm the RED reason.
> **Do NOT commit. Do NOT run git add.** The orchestrator validates against
> the branch Test Gate matrix and commits. Report files touched + RED output.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** Child-side unit + fake-harness gate tests for the caller-hot
  evidence gate (features F1–F5 of the branch matrix).
- **Dependencies:** none (dispatched first, Phase 0)
- **Estimated Context:** ~60K
- **Concurrency Group:** A

## Goal

Freeze the caller-hot hold behavior as executable tests BEFORE any
implementation lands: a barge-in/live-playback final whose mic evidence
shows the caller was hot within the hold window must NOT dispatch
immediately (it merges into the pending buffer and flows on the existing
confirm timer / quiet edge); a cold-mic final must dispatch immediately,
byte-identical to today; exempt phrases and the hold cap keep the fast
path; `caller_hot_hold_ms=0` disables the gate entirely.

## Context

- internal/voicechild/pipeline.go — C1 aggregation block ~1495-1530
  (`if speaking || interruptedLatched { mergeAndTakeFinal; dispatchAggregated(...,"barge-in-final") }` at :1514); age cap in accumulateFinal ~1050-1111; noteMicEnergy :1325 stamps lastMicLoudAt :210 (playMu) when a chunk clears bargeInRms/4.
- internal/voicechild/bargein_rms_test.go — THE harness precedent: fake PCM
  chunks fed through noteMicEnergy + fake STT final frames; TestRMSChunk /
  TestRMSBargeIn show the frame-injection and dispatch-capture fakes.
- The new behavior keys: `p.callerHotMs` (resolved from keys frame),
  `p.callerHotLocked(now)` reading `lastMicLoudAt` under playMu, hold
  reasons "barge-in-final-held" (new) vs "barge-in-final" (dispatched).

## Verified Anchors

- internal/voicechild/pipeline.go:1495-1530 — barge-in-final immediate dispatch branch
- internal/voicechild/pipeline.go:1325 — noteMicEnergy(chunk []byte)
- internal/voicechild/pipeline.go:1061-1111 — accumulateFinal / 8 s age cap / mergeAndTakeFinal
- internal/voicechild/bargein_rms_test.go:204,272 — TestRMSChunk / TestRMSBargeIn fake-audio harness
- internal/voicechild/keys.go:31 — KeysFrame (new field CallerHotMs lands here via 02 leaf)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Test file names + test function names the implementation leaves must turn
GREEN (orchestrator maps these to matrix rows F1–F5):

```
internal/voicechild/callerhot_gate_test.go:
  TestCallerHotHoldsFinal, TestCallerHotMergesIntoPending,
  TestCallerColdDispatchUnchanged, TestCallerHotHoldOffByteIdentical,
  TestCallerHotExemptPhrase, TestCallerHotCapForcesDispatch,
  TestCallerHotClearRaceKeepsBuffer, TestCallerHotInfoLog
```

### What This Leaf Consumes

- CT1 C1 rule — `if speaking || interruptedLatched { agg, parts := p.mergeAndTakeFinal(trimmed); p.dispatchAggregated(p.ctx, agg, parts, "barge-in-final") }`
- CT2 signal — `func (p *pipeline) noteMicEnergy(chunk []byte)` (:1325), `lastMicLoudAt time.Time` (:210, playMu)
- CT3 keys — `KeysFrame.CallerHotMs` (absent = 0 = off)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Scaffold fake-harness tests reusing bargein_rms_test.go patterns | Test: Create internal/voicechild/callerhot_gate_test.go | `go test ./internal/voicechild/ -run CallerHot -count=1` | compile RED: p.callerHotMs/callerHotLocked undefined | all GREEN after 01+02 | Given the fake pipeline harness; When finals are injected with/without prior loud chunks; Then dispatch behavior differs per CT1+hold |
| T2 | Hot-hold + merge + quiet-edge dispatch rows (F1) | Test: callerhot_gate_test.go | same | behavior RED / compile RED | PASS | Given rms energy chunk <300 ms before a final with playback live; When the final arrives; Then NO immediate prompt; the fragment sits in pending; the confirm timer dispatches the merged text |
| T3 | Cold-dispatch + off-switch rows (F2, F3-off) | Test: callerhot_gate_test.go | same | PASS today is NOT acceptable for the off row: assert reason=="barge-in-final" exactly as today | PASS | Given no loud chunk within the window (or CallerHotMs=0); When the same final arrives; Then dispatchAggregated fires immediately, reason byte-identical |
| T4 | Exempt phrase + cap + clear-race + INFO rows (F4, F5) | Test: callerhot_gate_test.go | same | RED | PASS | Given hot mic but whole residue == an exempt phrase (or 3rd consecutive hold); When final arrives; Then immediate dispatch (cap: after 2 holds the 3rd forces dispatch); Given held buffer + daemon clear frame; Then the merged utterance survives (no lost caller text); INFO line carries fragment preview (≤80 runes) + age_ms |

**Canonical row expansion (T2):**

1. Write the failing test:

```go
func TestCallerHotHoldsFinal(t *testing.T) {
    p, captured := newCallerHotHarness(t) // bargein_rms_test.go-style fake child+transport
    p.applyKeysForTest(KeysFrame{CallerHotMs: 300, TurnConfirmMs: 900, BargeInRms: 3000})
    p.feedLoudPCM(time.Now().Add(-150 * time.Millisecond)) // hot: loud 150ms ago
    p.setPlaybackLive(true)
    p.injectFinal("Hey, I")
    if got := captured.prompts(); len(got) != 0 {
        t.Fatalf("hot final dispatched immediately: %v", got)
    }
    p.advanceConfirmTimer() // quiet edge
    waitForPrompt(t, captured, "Hey, I") // merged dispatch on the timer
}
```

2. Verify RED: `go test ./internal/voicechild/ -run TestCallerHotHoldsFinal -count=1`
   Expected: compile failure (`CallerHotMs` undefined) until 02 lands; then
   behavior failure until 01 lands. Both are the designed RED progression.
3. No implementation — STOP. Report RED output.

## Self-Verification Checklist

- [ ] Tests only; zero non-test files touched
- [ ] Every branch-matrix row F1–F5 has ≥1 named test
- [ ] RED for missing-symbol/behavior only; `gofmt -l` clean on the new file
- [ ] No tautologies; assertions on dispatch capture + pending state, not internals
- [ ] No secrets/masked literals in fixtures (grep `\*{4}` = 0)

**DO NOT COMMIT.** The orchestrator validates and commits the gate.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + RED output:** last 20 lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Each test maps to a matrix row; names match the exposed list
- [ ] Harness reuses bargein_rms_test.go fakes (no parallel universe)
- [ ] Off-switch row asserts TODAY's exact reason string
- [ ] Clear-race row encodes root master Open Question 1

## Notes

Timing tests use an injectable clock or generous margins (300 ms window,
±50 ms) — no real-time sleeps >100 ms; macOS CI flake budget is tight.
