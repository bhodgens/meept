# Director Lane: Existing Employee Loop Drives the Omni Leg — Branch Orchestrator

> **For the executing agent:** Branch orchestrator. Dispatch, review
> in-session, commit. Do NOT implement. Parent: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 4 leaves (00T, 01, 02, 05)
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
| 05 | 05-farewell-silence-lane.md | leaf | 01 + 03/03 (duck seam if hybrid) | 75K | C-seq |

## Dispatch Protocol

### Phase 0: Test Gate

Prereq: voiceframe EventInject/Mode committed (03/02 dispatch order may
bring it; root verifies — if not yet, the gate leaf adds the frame-kind
const itself as a test-only pin, delta protocol). Tests only, RED;
validate; commit; TESTS_VALIDATED.

### Phase 1: Implementation

01 and 02 parallel (disjoint files: talkloop/binding vs config schema).
05 after 01 (same talkloop.go).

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
| R2 | existing loop = director; same turn runner/tools/transcripts | 04/01 | 00T asserts binding.Run path + transcript rows |
| R3 | per-turn configurable modes, default from config | C-O3 + 04/02 | 00T mode-resolution table; 06 both modes |
| R5 | silence/filler machinery keeps working against new audio-out | 04/05 | 00T scripted-lane cases |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | PENDING | 0 | |
| 01-dispatch-to-loop | PENDING | 0 | talkloop.go rebase gate |
| 02-injection-mode-config | PENDING | 0 | |
| 05-farewell-silence-lane | PENDING | 0 | |

## Integration Test Plan

Daemon-side unit matrix (04/00T) + 06 e2e: config default mode flows to
frame; per-turn override (test injects via the loop seam); farewell on an
omni call produces an inject frame + correct transcript; cascade call
produces say frames byte-identically to today.

## Test Gate

Test leaf: 00T-gate-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F9 | loop dispatch + inject routing | 04/01 | say-vs-inject router table, mode carry, legacy say untouched | 06 | PENDING |
| F10 | config fields + precedence | 04/02 | schema round-trip, employee_leg override, defaults | 06 config case | PENDING |
| F11 | scripted lanes on omni leg | 04/05 | greeting/filler/silence/farewell router cases | 06 farewell | PENDING |

## Frozen Documents

Leaves freeze at dispatch; corrections as dated addenda.

## Open Questions

- Per-turn override shape (reply-prefix marker vs TalkDeps param) — 04/00T notes, 04/02 decides least-invasive.
- Farewell drain-window ms (frozen doc teardown guidance; 04/05 pins).

## Notes

- If C-O5 = hybrid, 04/05 verbatim scripted lines route through the
  03/03 splice; paraphrase lines always route append-text. The router
  branch reads mode + call leg, nothing else.
