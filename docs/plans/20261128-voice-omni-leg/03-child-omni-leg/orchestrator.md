# Child Omni Leg Integration (internal/voicechild) — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit after review. Do NOT implement yourself. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 5 leaves (00T, 01, 02, 03, 04 — 04-retention-gate added by amendment A6)
- **Scope:** The big integration: the child process runs EITHER the
  cascade providers (today) OR one omni session per call, hosted finals
  become existing last:true prompt frames, and hosted interruption drives
  the existing clear/played-edge machinery with the local RMS gate
  demoted to fallback.

## Goal

Land R1's "without touching the child pipeline" promise in the ONLY place
the child pipeline must change: a NEW leg-strategy seam. Everything
downstream of it (C1 frames, daemon dispatch, transcripts, echo guards)
runs unchanged.

## Architecture

The keys line's `omni_vendor` (C-O2 — values now include `"qwen"` per
amendment A1; key material rides `omni_key` following the stt_key/tts_key
pattern, internal/daemon/voice_keys.go:43-44, plus `omni_voice` following
tts_voice naming, A2) selects an `audioLeg` strategy value at pipeline
construction (pipeline.go New path) — an interface/enum switch AT THE
SEAM, never `if omni` conditionals threaded through cascade code
(composition rule vs the sibling turn-streaming tree). New file
`internal/voicechild/omni_leg.go` owns the omni side (event pump →
existing emitPrompt; omni audio-out → existing splice via Resampler);
pipeline.go edits stay minimal (strategy construction + two hook calls).
Keys decoding (internal/voicechild/keys.go) gains the additive fields.
ADAPTER CONSTRUCTION IS CHILD-SIDE (amendment A2 pin): the omni session
factories live where the STT/TTS factories live — internal/voicechild/
providers + cmd/meept-voice construction (main.go:91-103 precedent) —
because the PCM lanes, resampler seam, and clear/gen playback machinery
are all in the child; the router/director stay daemon-side (branch 04).

## Interface Contracts

From master: C-O1 (consumed), C-O2 (child decoder side — owner here),
C-O4 (finals→prompt seam — owner here), C-O6 (transport invariants —
asserted here). Exposes to branch 04: the inject-frame handling entry
point `handleInject(frame)` lands on the omni leg; and (hybrid only) use
of the adapter's mute surface via type-assert.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | CONTRACT_FROZEN + 01&02 branches committed | 75K | A |
| 01 | 01-leg-strategy-switch.md | leaf | 00T VALIDATED + REBASED on turn-streaming | 80K | A-seq |
| 02 | 02-prompt-frame-from-hosted-vad.md | leaf | 01 | 70K | A-seq |
| 03 | 03-duck-interrupt-played-edge.md | leaf | 02 | 85K | A-seq |
| 04 | 04-retention-gate.md | leaf (A6, 2026-11-28) | 03 + 04/02 config fields | 60K | A-seq |

## Dispatch Protocol

### Phase 0: Test Gate

Prereqs: CONTRACT_FROZEN; branches 01/02 committed; AND the worktree
rebased onto the sibling turn-streaming tree's landed commits (root's
serialization override). Dispatch 00T (tests only, RED, fake Live server
reused or promoted per 02's note); validate; commit; TESTS_VALIDATED.
(The qwen co-target A1 does NOT gate this branch: the child consumes only
C-O1 semantics — branch 05 mounts by registry name; 06's dual-double row
covers the second vendor.)

### Phase 1: Implementation — STRICTLY SEQUENTIAL 01→02→03→04

All four (04 adds omni_leg.go + keys.go + callstore.go/voice.go touches)
edit internal/voicechild/pipeline.go / omni_leg.go / keys.go —
same-package serialization is mandatory (file-disjointness check at
dispatch: write-target sets intersect; groups encode ORDER not parallelism).

### Phase 2: Review and Commit Each Child

`go test ./internal/voicechild/... -count=1` after each; legacy goldens
(cascade behavior byte-identical without omni keys) are blocking.

### Phase 3: Integration Review

Cascade suites (voicechild tests) green untouched; omni leg runs against
the fake end-to-end IN-PROCESS (child pipeline + fake Live, no daemon);
log lines present (omni turn start/end, interrupt latency ms — O2);
report COMPLETE to root.

## Review Checklist

- [ ] Legacy path byte-identical (keys golden + existing pipeline tests unmodified)
- [ ] Leg seam is a strategy switch; grep finds no scattered `if omni` inside cascade functions
- [ ] C-O4: hosted finals go through dispatchAggregated/emitPrompt UNCHANGED (no second prompt emitter)
- [ ] RMS barge gate suppressed or fallback-only on omni leg (R5 — never double-fires)
- [ ] Echo roster RecordSpoken fed from hosted assistant transcripts (03/03)
- [ ] ≤3 files per leaf; gate diff empty; no artifacts; -race green

## Coding Conventions

Master conventions; plus: child hot-loop rules — never block the C1 frame
dispatch loop (pipeline.go:529 comment); playMu locks: no I/O under them;
chunk math stays 640B/20ms L16@16k on the splice (C-O6).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R1 | omni adapter slots in without touching the child pipeline (beyond the seam) | 03/01 strategy switch | grep-seam check + cascade regression goldens |
| R5 | hosted VAD authoritative; local RMS fallback only; echo/silence seams keep working | 03/02, 03/03 | 00T T3/T4/T5 |
| R9 | (A3) NATIVE turns: hosted speech rides the said-equivalent marker into echo_roster RecordSpoken + AudioActive (no daemon say follows; audio never waits on a loop reply) | 03/02 (prompt frame unchanged) + 03/03 (marker feed) | 00T T5 marker test + 06 native-turn row |
| O1 | additive keys selectors, byte-identical legacy (omni_key/omni_voice/omni_record_audio, A2/A6) | 03/01 | keys byte-golden |
| O2 | telemetry surfaces carry the leg | 03/02 INFO lines, 03/03 played edge | log-line assertions + 06 |
| R11 | (A6) transcript `source` stamping + hosted audio retention default OFF, local default ON preserved | 03/04 | 00T T7 retention/source rows |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | COMPLETE | 2 | @ 411f9f06d (rebase gate vs turn-streaming) |
| 01-leg-strategy-switch | COMPLETE | 2 | @ 52a3a5810 (legacy goldens byte-identical); reopened by 2026-12-11 omni audit (H1 fallback latch keeps omniVendor) |
| 02-prompt-frame-from-hosted-vad | COMPLETE | 2 | @ f8709d8aa |
| 03-duck-interrupt-played-edge | COMPLETE | 2 | @ 08d0bd4d6 (ALL 6 gate rows GREEN race-clean); reopened by 2026-12-11 omni audit (M2, M3, M4, L5, L6, L7) |
| 04-retention-gate | COMPLETE | 2 | @ 3be3d9bc4 (tee flag-gated default-off, CLI config gate, F17 rows); reopened by 2026-12-11 omni audit (M22 — keys-path ResolveAudioRetention call site) |

## Integration Test Plan

`go test ./internal/voicechild/ -count=1` (fake Live in-process);
cascade parity = the existing suite runs untouched green; 06/e2e drives
the same leg with a real daemon. Handoff probes for branch 04: inject
frame arrives → adapter InjectText called with the C-O3 mode; interrupt →
clear/gen/played-edge sequence observable in the fake daemon recorder.

## Test Gate

Test leaf: 00T-gate-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F6 | leg strategy switch + additive keys + byte-identity | 03/01 | keys golden, strategy construct, legacy untouched | cascade suites in 06 regression | COMPLETE (@ 52a3a5810; reopened by 2026-12-11 omni audit H1) |
| F7 | hosted finals → last:true prompt frames | 03/02 | fake vad_turn → one last:true frame; turn_confirm interaction pinned | 06 dispatch/transcript rows | COMPLETE (@ f8709d8aa) |
| F8 | duck/interrupt/played edge + RMS demotion + echo feed | 03/03 | interrupt frame/clear, played edge on flush, rms suppressed, RecordSpoken fed | 06 fake-VAD barge-in | COMPLETE (@ 08d0bd4d6; reopened by 2026-12-11 omni audit M2-M4, L5-L7) |
| F17 | audio-retention gate + transcript source stamping (A6) | 03/04 | keys decode, tee-gate on/off, source values, CLI record-dir precedence | 06 retention-off case | COMPLETE (@ 3be3d9bc4; reopened by 2026-12-11 omni audit M22) |

## Frozen Documents

Leaves freeze at dispatch; wire facts re-checked against the research doc
at review; conflicts STOP → root amends.

## Open Questions

- Does the short-final word gate apply to hosted finals (Q-V5 answer decides; 03/02 documents).
- Exact switch-site in pipeline.go post turn-streaming rebase (03/01 locates at dispatch; seam rule holds).

## Notes

- This is the tree's highest-risk branch (hot files shared with the
  sibling turn-streaming tree; the rebase gate is non-negotiable).
- Audio-out splice target: omni chunks are the SAME lane TTS pcm uses
  (open frame media socket), never a new socket (C-O6, AGENTS Sockets C2).
