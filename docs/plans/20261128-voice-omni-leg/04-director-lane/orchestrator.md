# Director Lane: Existing Employee Loop Drives the Omni Leg — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit. Do NOT implement. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 5 leaves (00T, 01, 02, 03, 05 — 03-router added by amendment A3)
- **Scope:** Daemon side: prompt frames from the omni leg dispatch through
  binding.Run/loopTurnRunner EXACTLY as the cascade leg does today (R2 —
  no new director model); the loop's reply routes to the C-O3 inject frame
  instead of say-TTS frames; voice config gains mode defaults + per-turn
  override; greeting/filler/silence scripted lanes work on the omni leg.

## Goal

Prove R2: the omni leg is a transport swap, not a brain swap. Tools,
sessions, memory, transcripts, reflection keep running untouched; only
the audio-out decision changes at the TalkLoop's say chokepoint
(internal/voice/talkloop.go:799/841).

## Architecture

Call-leg state (omni vs cascade) is known daemon-side from the keys
resolution (branch 01 leaf 02 owns emit); the TalkLoop consults a per-call
`leg` flag resolved the same way ResolveProfile resolves tts_voice
(employee_leg row > global). Omni flag ⇒ `say` emission site routes to an
`inject` frame (C-O3) with the per-turn mode; everything else (draft
pipeline, denial checks, transcript rows via RecordSpokenLine/
AppendTranscript) is reused verbatim. Scripted lanes (greeting/filler/
farewell/silence lines) ride the same router.

## Interface Contracts

Consumes: C-O3 (inject frame — owner here), C-O2 mode default, C-O5
(hybrid affects 04/05 only). Exposes: TalkLoop routing decision + the
config schema additions other branches read (06 asserts names).

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-tests.md | leaf (test gate) | 03 branch's C-O3 frame kind committed | 60K | C |
| 01 | 01-dispatch-to-loop.md | leaf | 00T VALIDATED + turn-streaming rebase (talkloop.go hot) | 70K | C-seq |
| 02 | 02-injection-mode-config.md | leaf | 00T VALIDATED | 60K | C (schema.go — file-disjoint from 01) |
| 03 | 03-router.md | leaf (A3, 2026-11-28) | 01 (dispatch only on DIRECTOR) | 80K | C-seq (after 01) |
| 05 | 05-farewell-silence-lane.md | leaf | 01 + 03/03 (duck seam if hybrid) | 75K | C-seq (last) |

## Dispatch Protocol

### Phase 0: Test Gate

Prereq: voiceframe EventInject/Mode committed (03/02 dispatch order may
bring it; root verifies — if not yet, the gate leaf adds the frame-kind
const itself as a test-only pin, delta protocol). Tests only, RED (the
gate ALSO carries the A3 router rows T6-series per its Notes); validate;
commit; TESTS_VALIDATED.

### Phase 1: Implementation

01 and 02 parallel (disjoint files: talkloop/binding vs config schema).
03 (the C-O7 router, A3) after 01 (its dispatch fork + shared wiring
file; schema.go touches coordinated with 02 — root serializes if both
land unlanded). 05 after 01/03 (same talkloop.go).

### Phase 2: Review and Commit Each Child

`go test ./internal/voice/ ./internal/config/ -run 'Inject|Omni|Mode' -count=1`
after each; cascade talkloop tests untouched-green is blocking.

### Phase 3: Integration Review

Omni call: heard→dispatch→loopTurnRunner.Run→inject frame (mode from
config, per-turn override honored); farewell line on omni leg lands via
the same router; transcripts correct for scripted lines (85bf112bb seam).
Report COMPLETE.

## Review Checklist

- [ ] NO new director path: prompt handling still reaches the SAME TurnRunner (R2) — reviewer greps dispatch chain
- [ ] say-vs-inject decided at the ONE chokepoint; denial/pacing/draft logic shared
- [ ] Config additive-only (zero values ⇒ today's behavior)
- [ ] employee_leg override mirrors tts_voice precedent (profile.go:85 chain)
- [ ] Gate diff empty; ≤3 files/leaf; no artifacts

## Coding Conventions

Master conventions; plus: config JSON5 keys snake_case with field
comments at declaration (VoiceConfig style); nil-guard optional seams
(TalkDeps pattern); lowercase UI/doc text.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R2 | existing loop = director; same turn runner/tools/transcripts | 04/01 (DIRECTOR verdicts only, A3) | 00T asserts binding.Run path + transcript rows |
| R3 | per-turn configurable modes, default from config | C-O3 + 04/02 | 00T mode-resolution table; 06 both modes |
| R5 | silence/filler machinery keeps working against new audio-out | 04/05 | 00T scripted-lane cases |
| R8 | (A3) C-O7 router: native default / director / auto classifier fail-open; ToolCall vendor-native route | 04/03 | 00T T6 router table (fail-open on timeout+error, one loop per DIRECTOR) |
| R10 | (A5) DIRECTOR model selection applies the posture chain; leg-selection clearance owned by 01/02 | 04/03 note | 01/00T leg gate (no per-turn gate by design) |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | COMPLETE | 2 | @ 8c5b4ae80; reopened by 2026-12-11 omni audit (H26 — the omni_director_pending tags made the layer invisible to make/CI; lift + repair) |
| 01-dispatch-to-loop | COMPLETE | 2 | @ 16a9cdd5c (say-vs-inject routing; T1 routing audit-verified landed) |
| 02-injection-mode-config | COMPLETE | 2 | @ a455c6357 (gains A6 retention config fields); reopened by 2026-12-11 omni audit (M20 system_instruction config field, M21 ResolveOmniMode seam, L23) |
| 03-router | COMPLETE | 2 | @ 9e5c9a4e7 (new leaf A3; T3 safe-by-construction); reopened by 2026-12-11 omni audit (H8 tool-gate bypass, M9 context detach, M10 silent downgrades — voice_omni_wiring.go) |
| 05-farewell-silence-lane | COMPLETE | 2 | @ f82edf68f (farewell drain 2s timer/ctx; DISCOVERED-06: configurable drain window if e2e needs it) |

## Integration Test Plan

Daemon-side unit matrix (04/00T) + 06 e2e: config default mode flows to
frame; per-turn override (test injects via the loop seam); farewell on an
omni call produces an inject frame + correct transcript; cascade call
produces say frames byte-identically to today.

## Test Gate

Test leaf: 00T-gate-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F9 | loop dispatch + inject routing | 04/01 | say-vs-inject router table, mode carry, legacy say untouched | 06 | COMPLETE (@ 16a9cdd5c) |
| F10 | config fields + precedence | 04/02 | schema round-trip, employee_leg override, defaults | 06 config case | COMPLETE (@ a455c6357; reopened by 2026-12-11 omni audit M20/M21/L23) |
| F11 | scripted lanes on omni leg | 04/05 | greeting/filler/silence/farewell router cases | 06 farewell | COMPLETE (@ f82edf68f) |
| F15 | C-O7 router (A3) | 04/03 | router table: native/director/auto, fail-open timeout+error, ToolCall route, zero loop calls on NATIVE | 06 fail-open + native rows | COMPLETE (@ 9e5c9a4e7; reopened by 2026-12-11 omni audit H8/M9/M10) |

## Frozen Documents

Leaves freeze at dispatch; corrections as dated addenda.

## Open Questions

- Per-turn override shape (reply-prefix marker vs TalkDeps param) — 04/00T notes, 04/02 decides least-invasive.
- Farewell drain-window ms (frozen doc teardown guidance; 04/05 pins).

## Notes

- If C-O5 = hybrid, 04/05 verbatim scripted lines route through the
  03/03 splice; paraphrase lines always route append-text. The router
  branch reads mode + call leg, nothing else.
