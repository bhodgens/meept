# Turn-Boundary Fix (Caller-Hot Evidence Gate) - Branch Orchestrator

> **For the executing agent:** You are the branch orchestrator. Dispatch the
> test leaf first (Phase 0), validate in-session, then the impl chain,
> review in-session, commit. Do NOT implement code yourself. Root:
> ../master.md (contracts CT1–CT4, conventions, serialization rules).

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 leaves (00T gate, 01 child gate, 02 config+keys wire, 03 e2e fixtures)
- **Scope:** Stop the child's C1 immediate dispatch from firing on a
  mid-utterance breath fragment, using the child's own mic-energy evidence,
  with ZERO added turn-taking latency on true turn ends.

## Goal

Evidence from call local-9b2b7e4bdcf29778: the user said "Hey, I'm here…"
with a ~1 s mid-sentence breath; the Rumble STT server (self-segmenting on
a ~0.8–1 s decode cadence, "stable"-word finals — see docs/research and
/home/caimlas/rumble-server on socrates) emitted a premature FINAL for
"Hey, I"; the barge-in latch was tripped at 23:03:35.507, so the C1
rule (internal/voicechild/pipeline.go ~1500-1530) dispatched the 2-word
fragment as a full turn at 23:03:35.839 while the user was still speaking.

Fix: when the immediate-dispatch condition would fire, first consult a
caller-hot check — was above-floor mic energy seen within
`caller_hot_hold_ms` (default 300) BEFORE the final? Hot (mid-utterance
breath): do NOT dispatch; merge the fragment into the pending buffer and
let the existing confirm-window / quiet-edge machinery dispatch when the
user actually stops (the existing 8 s age cap in accumulateFinal still
flushes — pipeline.go ~1031-1061). Cold (mic quiet, true end-of-turn):
dispatch immediately, byte-identical to today. `caller_hot_hold_ms = 0` =
gate off = today, exactly.

## Architecture

The signal already exists child-side: noteMicEnergy (pipeline.go:1325,
floor = bargeInRms/4) stamps lastMicLoudAt (pipeline.go:210, playMu
guarded) — the same floor basis the daemon uses (callerFloor =
barge_in_rms/4; internal/voice/localsplice.go:1474 CallerSpeaking is the
design analogue, NOT the wire source). Using the child signal means NO
signal wire change; only one additive keys field (`caller_hot_ms`) carries
the config. The interrupt emission stays on arrival (unchanged); only the
prompt dispatch is held. exempt_phrases / energy_gate / min_turn_words
short-gate stages run BEFORE this decision and stay intact; two fast-path
exemptions inside the hold: (a) the fragment's whole residue matches an
exempt phrase, (b) a hold-count bound (silenceCallerDeferralCap-style,
talkloop.go:737 = 6; child-side bound pinned at 3 consecutive holds)
forces dispatch.

## Interface Contracts

Full definitions live once in ../master.md — this branch implements CT1,
CT2, CT3, CT4 (branch half) and the CT3 keys field name `caller_hot_ms`.

### Consumed

- CT1 C1 aggregation rule — `if speaking || interruptedLatched { mergeAndTakeFinal; dispatchAggregated(..., "barge-in-final") }` (pipeline.go ~1500-1530)
- CT2 caller-hot signal — `func (p *pipeline) noteMicEnergy(chunk []byte)` (:1325), `lastMicLoudAt time.Time` (:210, stamped :1335, playMu)
- CT3 keys wire — `CallerHotMs int` additive on keysWire (daemon/voice_keys.go ~40) + KeysFrame (voicechild/keys.go ~31)
- CT4 config schema — `VoiceConfig.CallerHotHoldMs int` json/toml `caller_hot_hold_ms` (schema.go ~5988 block; DefaultConfig default 300 at ~5446 block)

### Exposed by this branch

```go
// 01-child-caller-hot-hold.md adds to internal/voicechild/pipeline.go:
func (p *pipeline) callerHotLocked(now time.Time) bool // lastMicLoudAt within p.callerHotMs (playMu held)
// + p.callerHotMs int (applied from KeysFrame by 02's decode site) and
//   p.hotHolds int consecutive-hold counter (cap 3, reset on dispatch)
// telemetry INFO:
// "voice child: caller_hot_hold" ccid, fragment (<=80 runes), age_ms
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (tests) | none | ~60K | A |
| 02 | 02-config-keys-wire.md | leaf | 00T | ~65K | B (after gate) |
| 01 | 01-child-caller-hot-hold.md | leaf | 02 | ~75K | C (after 02; pipeline.go owner) |
| 03 | 03-e2e-hesitation-fixtures.md | leaf | 01 | ~70K | D (after 01) |

Serial chain within the branch (shared hot file
internal/voicechild/pipeline.go; plus 01 needs 02's resolved field to exist
before it reads it). Numbering matches the root master's expected shape;
dispatch ORDER is 00T → 02 → 01 → 03 with the stated reason (inert wire
lands before behavior).

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T-gate-tests.md alone (subagent): tests only, RED for missing
behavior (missing field/symbol/hold semantics), do NOT commit. Validate
in-session against the Test Gate matrix below; run the child package
tests; delta protocol (lesser→greater); commit
`test(voice): caller-hot hold gate tests (F1-F4)`; set TESTS_VALIDATED.

### Phase 1: Wire (02) then Behavior (01)

Dispatch 02-config-keys-wire.md: config field + keys round-trip, inert
default off at the child read site until 01 (wire first = 01's tests can
drive the resolved value). Then 01-child-caller-hot-hold.md: the gate
itself, making the 00T unit rows GREEN. Brief each: full leaf text +
consumed CT signatures + "gate tests committed at [paths]; make them
pass; do NOT delete/weaken/rewrite any gate test; Do NOT commit; Do NOT
git add; no read_file on source — search_files/cat; write once."

### Phase 2: Review and Commit Each Child

In-session review per root Review Checklist + `git diff` gate-test
purity. Commits: `feat(config): voice.caller_hot_hold_ms + keys wire` /
`fix(voicechild): caller-hot evidence gate on barge-in-final dispatch`.

### Phase 3: E2E fixtures (03) then Integration

Dispatch 03-e2e-hesitation-fixtures.md; review; then run the branch
Integration Test Plan; report COMPLETE to root with the matrix at VALIDATED.

## Review Checklist

Branch-level (root checklist applies to every child):

- [ ] Off-switch proof: caller_hot_hold_ms=0 tests assert byte-identical legacy dispatch
- [ ] ZERO latency claim: cold-mic final dispatches immediately in the same tick as today (no timer added)
- [ ] Interrupt-on-arrival unchanged (only prompt dispatch is held)
- [ ] exempt_phrases + energy_gate + min_turn_words stages untouched upstream of the gate
- [ ] hold bound: <=3 consecutive holds then forced dispatch (age cap 8 s backstop intact)
- [ ] No gate-test modifications by implementers; no artifacts; gofmt clean

Output: APPROVED or specific gaps with file:line.

## Coding Conventions

Per root master.md §Coding Conventions (Go, snake_case frozen wire keys,
pkg/id, atomics on hot path, hermetic e2e + bargein_rms_test.go-style
unit fakes, `-p 2` sweeps, gofmt).

## Requirement Traceability

R1, R2, R3, R4 (root table). Branch rows:

| Req | Leaf/task | Verified by |
|-----|-----------|-------------|
| R1 hot final held+merged | 01 T2 | TestCallerHotHoldsFinal |
| R2 zero latency cold path | 01 T1/T3 | TestCallerColdDispatchUnchanged |
| R3 config + wire + 0=off | 02 T1-T3 | TestCallerHotKeysRoundTrip, config default test |
| R4 exempt/cap fast paths | 01 T4 | TestCallerHotExemptPhrase, TestCallerHotCapForcesDispatch |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | PENDING | 0 | |
| 02-config-keys-wire | PENDING | 0 | |
| 01-child-caller-hot-hold | PENDING | 0 | |
| 03-e2e-hesitation-fixtures | PENDING | 0 | |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

## Integration Test Plan

```bash
go test ./internal/voicechild/ -run 'CallerHot' -count=1          # unit gate GREEN
go test ./internal/config/ ./internal/voicechild/ -run 'CallerHot|Keys' -count=1  # wire round-trip
go test -tags e2e -p 2 ./e2e/suites/voice-local/ -run 'Hesitation' -count=1  # paired fixtures
```

Expected: all pass; hesitation-mid-sentence fixture produces exactly ONE
prompt (the merged full utterance), true-stop fixture produces the
immediate dispatch as today.

## Test Gate

Test leaf: 00T-gate-tests.md (Phase 0, control agent validates in-session).

| # | Feature (from plan) | Source | Unit tests | E2E tests | Status |
|---|---------------------|--------|-----------|-----------|--------|
| F1 | hot final (loud within window) held, merged into pending, dispatched at quiet edge | 01 T2 | TestCallerHotHoldsFinal / TestCallerHotMergesIntoPending | 03 hesitation suite | PENDING |
| F2 | cold final dispatches immediately (barge-in-final reason unchanged) | 01 T1 | TestCallerColdDispatchUnchanged | 03 true-stop fixture | PENDING |
| F3 | caller_hot_hold_ms config default 300, 0=off=legacy; keys field absent=0 | 02 T1/T2 | TestCallerHotDefault / TestKeysCallerHotRoundTrip | n/a wire-only — exercised via F1/F2 e2e | PENDING |
| F4 | exempt whole-residue phrase + 2-hold cap still dispatch fast; 8 s age cap backstop | 01 T4 | TestCallerHotExemptPhrase / TestCallerHotCapForcesDispatch | 03 | PENDING |
| F5 | caller_hot_hold INFO telemetry line (fragment preview + age) | 01 T5 | log-capture assertion TestCallerHotInfoLog | 03 asserts presence in child/daemon log fixture | PENDING |

Delta log: (none yet).

## Frozen Documents

Leaf docs freeze at dispatch; corrections ride the dispatch brief as dated
addenda.

## Open Questions

1. Hold bound = 3 consecutive holds vs. total-held-seconds bound
   (silenceCallerDeferralCap = 6 is the daemon-side precedent,
   talkloop.go:737). Default: 3, escalate to root if live calls show
   three-breath utterances clipping.
2. Should the held fragment also re-arm the confirm timer? Default: yes —
   mergeAndTakeFinal into the pending buffer keeps the window timer the
   dispatcher; validate in 00T review.

## Notes

- Do NOT re-touch silenceCallerLookback (cfafe453e already fixed the
  daemon-side nudge collision).
- The original reason for immediate barge-in-final dispatch (losing the
  caller's utterance to the daemon's clear-for-barge-in) must be preserved:
  the held merge rides the SAME pending buffer that survives clear per
  CT1's existing merge semantics; 00T includes a clear-race regression row
  (root master Open Question 1).
