# Caller-Hot Evidence Gate on Barge-In-Final Dispatch - Implementation Leaf (01-turn-boundary)

> **For the implementing agent:** You are the implementer for this leaf.
> The branch gate tests already exist and are committed — your job is to
> make the F1/F2/F4/F5 rows pass. Do NOT delete, skip, weaken, or rewrite
> any gate test (report suspected-wrong gate tests to the orchestrator).
> Implement ALL tasks below using TDD. **Do NOT commit** — the orchestrator
> handles all git operations after review. Do NOT use read_file on existing
> source files — explore with search_files or terminal cat. After writing a
> file, do NOT read it back — write once and stop. Report what you built,
> files touched, and any deviations.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** The child-side hold: when the C1 immediate-dispatch condition
  would fire, consult the caller-hot evidence and either hold (merge into
  pending) or dispatch as today.
- **Dependencies:** 02-config-keys-wire.md (CallerHotMs resolved + applied);
  00T-gate-tests.md TESTS_VALIDATED
- **Estimated Context:** ~75K
- **Concurrency Group:** C (owns internal/voicechild/pipeline.go during its run —
  root serialization override: not concurrent with 02-sentence-streaming/04)

## Goal

Kill the fragment-answering bug with zero added turn-taking latency. In
the `if speaking || interruptedLatched` branch (pipeline.go:1514), before
dispatching "barge-in-final", check `p.callerHotLocked(now)`: lastMicLoudAt
within `p.callerHotMs` of now. Hot → do NOT dispatch: merge the trimmed
final into the pending buffer (mergeAndTakeFinal semantics WITHOUT the
immediate dispatch — feed it through accumulateFinal's buffer path) and let
the existing confirm timer / quiet edge dispatch; log INFO with fragment
preview + age. Cold (or gate off / cap tripped / exempt phrase) → dispatch
immediately, byte-identical to today. The interrupt emission ABOVE this
branch stays untouched (arrives on arrival).

## Context

Evidence: call local-9b2b7e4bdcf29778 — breath at 23:03:34.x, barge-in
latched 35.507, premature Rumble final "Hey, I" dispatched 35.839 while the
user was mid-sentence. The immediate dispatch exists so a caller
interrupting the ANSWER starts a new turn now and the daemon's
clear-for-barge-in doesn't drop their pending utterance — so a HOLD must
keep the text in the SAME pending buffer that survives clear (verify the
clear path's buffer retention near pipeline.go:1125 clearPendingFinalLocked
— the gate tests pin the required behavior; if clear drops pending today on
the latch path, the hold branch must park the fragment in the
barge-in-surviving structure the tests name, NOT invent a third buffer).
Bound: after 3 consecutive holds (p.hotHolds), force-dispatch (cap row).
Exempt whole-residue phrase → force-dispatch. Age cap 8 s
(accumulateFinal ~1050-1061) remains the backstop.

## Verified Anchors

- internal/voicechild/pipeline.go:1514 — `if speaking || interruptedLatched {`
- internal/voicechild/pipeline.go:1111 — mergeAndTakeFinal
- internal/voicechild/pipeline.go:1066 — accumulateFinal (age cap at ~1050 comment/flush)
- internal/voicechild/pipeline.go:210,1335 — lastMicLoudAt + stamp site
- internal/voicechild/pipeline.go:1125 — clearPendingFinalLocked (clear-race row)
- internal/voicechild/callerhot_gate_test.go — committed gate tests (make them pass)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/voicechild/pipeline.go
func (p *pipeline) callerHotLocked(now time.Time) bool // lastMicLoudAt within p.callerHotMs, playMu held; callerHotMs<=0 => false
// new dispatch reason string: "barge-in-final-held" on the INFO line only
// (the eventual timer dispatch keeps the existing timer reason)
```

### What This Leaf Consumes

- CT1 — `if speaking || interruptedLatched { mergeAndTakeFinal(trimmed); dispatchAggregated(ctx, agg, parts, "barge-in-final") }`
- CT2 — `lastMicLoudAt time.Time` (:210, playMu), noteMicEnergy stamp (:1335)
- CT3 — `p.callerHotMs` applied from KeysFrame.CallerHotMs (02 leaf)
- CT4 — resolved default 300 ms reaches the child via keys (02 leaf)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add callerHotMs/hotHolds fields + callerHotLocked reader | Modify: internal/voicechild/pipeline.go (struct ~179-210 area; apply site in keys handler — hook the assignment 02 added) | `go test ./internal/voicechild/ -run TestCallerHot -count=1` | F1 rows RED | GREEN | Given lastMicLoudAt 150 ms ago, callerHotMs 300; When callerHotLocked(now); Then true. CallerHotMs 0 → always false |
| T2 | Hold branch inside :1514 | Modify: internal/voicechild/pipeline.go:1514-1520 | `go test ./internal/voicechild/ -run 'TestCallerHotHoldsFinal|TestCallerColdDispatchUnchanged|TestCallerHotClearRaceKeepsBuffer' -count=1` | behavior RED | GREEN | Given hot; When live-playback final arrives; Then no immediate prompt, fragment merged in pending, timer dispatches merged text, pending survives a clear frame |
| T3 | Fast paths: exempt whole-residue phrase + 3-hold cap | Modify: internal/voicechild/pipeline.go (same block; reuse the existing exempt-phrase residue check from the short gate ~838-970) | `go test ./internal/voicechild/ -run 'ExemptPhrase|CapForces' -count=1` | RED | GREEN | Given hot but residue == exempt phrase (or 3rd consecutive hold); When final arrives; Then immediate dispatch "barge-in-final", hotHolds reset |
| T4 | INFO telemetry | Modify: internal/voicechild/pipeline.go (hold site) | `go test ./internal/voicechild/ -run TestCallerHotInfoLog -count=1` | RED | GREEN | Given a hold; Then one INFO: "voice child: caller_hot_hold" ccid, fragment ≤80 runes, age_ms |

Canonical expansion (T2 core edit):

```go
if speaking || interruptedLatched {
    if p.callerHotMs > 0 && p.callerHotLocked(time.Now()) &&
        p.hotHolds < maxCallerHotHolds && !p.exemptResidue(trimmed) {
        p.hotHolds++
        p.logger.Info("voice child: caller_hot_hold",
            "call_id", p.ccid, "fragment", previewRunes(trimmed, 80),
            "age_ms", p.micLoudAgeMs(time.Now()))
        agg, parts, flushed := p.accumulateFinal(trimmed) // rides the SAME pending buffer + timer, NOT the immediate dispatch
        if flushed {
            p.dispatchAggregated(p.ctx, agg, parts, "aggregation-cap")
        }
        continue
    }
    p.hotHolds = 0
    agg, parts := p.mergeAndTakeFinal(trimmed)
    p.dispatchAggregated(p.ctx, agg, parts, "barge-in-final")
}
```

(Shape guidance, not a mandate: the gate tests are the spec — if the clear-
retention row requires the fragment to live in a different existing
structure than the plain pending buffer, satisfy the TEST and report the
delta to the orchestrator.)

## Self-Verification Checklist

- [ ] All tasks implemented and CallerHot tests passing
- [ ] Interface contracts satisfied exactly (reason strings, field names)
- [ ] All files at exact specified paths (pipeline.go only + its apply hook)
- [ ] Cold path dispatch is UNTOUCHED code (byte-identical when gate off)
- [ ] Interrupt emission site above the branch not modified
- [ ] No deviations (or documented); no scope creep into say/talkloop code
- [ ] gofmt clean; go vet ./internal/voicechild/ clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list with rationale]
4. **Discovered issues:** [every NEW problem found, with evidence]

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; F1/F2/F4/F5 GREEN; gate diff empty
- [ ] Zero-latency claim: cold dispatch same tick, no new timer started
- [ ] hotHolds reset on every dispatch path
- [ ] Clear-race row genuinely proves no caller-text loss (root OQ1)
- [ ] No artifacts, no line-number corruption

## Notes

- micLoudAge / previewRunes helpers may already exist (localSttSplice age,
  talkloop preview) — reuse, don't duplicate.
- maxCallerHotHolds = 3 const next to the existing aggregation consts.
- Do not touch silenceCallerLookback (cfafe453e, already fixed).
