# Director Lane: Prompt-Frame Dispatch to the Existing Loop + Inject Routing — Implementation Leaf

> **For the implementing agent:** Make gate T1/T3 pass. Do NOT weaken gate
> tests; do NOT touch loopTurnRunner semantics. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** TalkLoop: per-call leg flag; at the say chokepoint route to
  inject frames on omni calls (C-O3) with the mode from config/02; keep
  draft/denial/pacing shared; transcripts ride the existing rows.
- **Dependencies:** 00T VALIDATED; worktree rebased on turn-streaming (talkloop.go)
- **Estimated Context:** 70K
- **Concurrency Group:** C-seq (first)

## Goal

R2 proven mechanically: same prompt→dispatch→TurnRunner.Run path as the
cascade leg (zero loop changes), the ONLY fork is where the reply's audio
intent goes. AMENDED by A3 (2026-11-28): dispatch to the loop happens
ONLY on DIRECTOR router verdicts (C-O7) — NATIVE verdicts run NO loop and
emit NO say/inject (bookkeeping only; the hosted model keeps the floor,
R9). This leaf's router-at-say-chokepoint flow is the DIRECTOR branch.

## Flow (amended — file anchors stay)

1. Omni-leg last:true prompt frame arrives (C-O4 — hosted finals ride
   the existing frame so guards + transcripts + router all see them).
2. C-O7 ROUTER (leaf 04/03) decides outcome:
   - NATIVE (default/auto-fail-open): stop here. NO binding.Run.
     Bookkeeping only: user transcript row (existing prompt-frame→
     AppendTranscript path), event-ring lines, echo/AudioActive fed by
     the child's hosted-speech marker (03/03/R9). Audio release NEVER
     waits on a loop reply — there is none.
   - DIRECTOR: continue as briefed below — the existing dispatch path
     runs the loop with the hosted user text; the reply routes to the
     inject frame at the say chokepoint instead of say-TTS.
3. Config voice.omni_router="director" forces DIRECTOR every turn = the
   pre-amendment behavior of this leaf exactly (regression anchor).

## Context

- [internal/voice/talkloop.go:799,825,841] - say()/sayClip() emit sites (router wraps these)
- [internal/voice/binding.go:275-329] - RunTurn (:275 verified) + AppendTranscript (:313 user / :329 assistant rows; unchanged; assistant row = injected text, source="omni-injected" per C-O9)
- [internal/daemon/voice_employee.go:703] - loopTurnRunner.Run (DO NOT modify; reached ONLY on DIRECTOR verdicts, A3)
- Leg flag source: the same keys-resolution context the talk loop already
  holds per call (locate the call-leg state carrier at dispatch — search
  for how `local` flag reaches TalkDeps; mirror it for `omni`).

## Verified Anchors

- [internal/voice/talkloop.go:236-245] - RecordSpokenLine seam pattern to imitate for nil-guarding new deps
- [internal/voiceframe/frame.go:80-121] - event const block (EventInject added here: 1 added const + Mode field)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `voiceframe.EventInject = "inject"` + `Frame.Mode string json:"mode,omitempty"` + `Frame.TurnSeq int json:"turn_seq,omitempty"` (O3-compliant additive; TurnSeq = A8 stale-guard, below)
- TalkLoop routing decision: exported nothing new — behavior + doc'd flag name `omniLeg` on the per-call deps struct.
- STALE-INJECT GUARD (A8, per C-O3): each DIRECTOR dispatch stamps a monotonically increasing per-call `turn_seq`; if an `EventInterrupted`/clear latch or a newer turn-final supersedes the dispatch before the inject is sent, the TalkLoop DROPS the inject — assistant transcript row still appended (source "omni-injected"; the caller did not hear it, the transcript must reflect what was generated). Cascade say path unchanged (its clear-latch drop already covers this).

### What This Leaf Consumes

- [C-O3] frame shape; [C-O2/C-O1] mode strings; posture-gated keys (01/02)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | voiceframe: EventInject const + Mode field + parse/encode round-trip note (codec is struct-wide; assert old-child tolerance = unknown event ignored) | Modify: internal/voiceframe/frame.go | `go test ./internal/voiceframe/ -count=1` | const absent | PASS | Given {event:inject,mode:verbatim}; Then decodes; unknown events never fatal |
| T2 | TalkLoop leg flag + router at say chokepoints: omni ⇒ inject (one frame per sentence-or-whole draft following the SAME whole-draft flag talkloop.go:163 honors); cascade ⇒ byte-identical say path | Modify: internal/voice/talkloop.go | `go test ./internal/voice/ -run TestTalkLoopOmniRoute -count=1` | no inject frames | PASS | Given omni call draft; Then inject frames, zero say |
| T3 | Transcript rows for injected replies reuse the assistant-row write (gate T3) — inject path calls the same AppendTranscript that say path does | Modify: talkloop.go (same hunks) | `go test ./internal/voice/ -run TestOmniTranscripts -count=1` | row missing on inject | PASS | Given injected turn; Then assistant row == injected text |
| T4 | Stale-inject guard (A8/C-O3): interrupt (clear latch) or newer turn-final arriving between DIRECTOR dispatch and inject send ⇒ inject dropped, assistant row still appended (source omni-injected) | Modify: talkloop.go (same hunks) | `go test ./internal/voice/ -run TestOmniStaleInject -count=1` | guard absent | PASS | Given barge-in mid binding.Run; Then zero inject frames after the interrupt, one assistant row |

## Self-Verification Checklist

- [ ] ALL pre-existing talkloop/binding tests green, ZERO diffs to their files
- [ ] Draft/denial/pacing logic shared (router is ≤40 added lines, reviewer counts)
- [ ] Nil-guarded new seam deps (Set* pattern); no I/O under mutex
- [ ] whole-draft vs sentence mode respected on inject (no double-injection)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. outputs; 3. router diff summary.

## Review Checklist (For Review Agent)

- [ ] loopTurnRunner / binding.Run untouched (R2 litmus)
- [ ] inject frame keys byte-match C-O3
- [ ] say path regression-proofed by existing suite (green + unmodified)

## Notes

- The clip_id fast-path (filler clips) stays cascade-only: injected text
  has no pre-render meaning on the hosted leg; sayClip router case just
  falls to inject(Text).
