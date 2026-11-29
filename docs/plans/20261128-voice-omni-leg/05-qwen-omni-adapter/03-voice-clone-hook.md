# Qwen Adapter: Voice-Clone Hook (gated on Q-O1) — Implementation Leaf

> **For the implementing agent:** FIRST check master's Q-O1 verdict line
> (amendment A1, from docs/research/qwen-omni-realtime-wire.md ##
> Decisions). If Q-O1 = YES: make the clone-hook gate cases pass per this
> leaf. If Q-O1 = NO or PARTIAL: this leaf is BLOCKED — do NOT implement,
> do NOT improvise a substitute; report BLOCKED so the orchestrator parks
> it with the owner-decision note (preset voice vs hybrid-clone via the
> existing local qwen3-TTS vc_ce7d47c6 lane vs Gemini-only). **Do NOT
> commit.**

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Wire a DashScope-enrolled clone voice into the realtime
  session: `omni_voice` key value flows through SessionConfig.VoiceID
  into the frozen session.update `voice` field; enrollment reference
  (API/voice-id shape) per the 00b doc; behavior when the voice id is
  unenrolled/region-mismatched surfaces the vendor error as EventError.
- **Dependencies:** 05/02 REVIEWED; Q-O1 verdict YES (owner gate)
- **Estimated Context:** 60K
- **Concurrency Group:** A-seq (third)

## Goal

Deliver the owner's REASON for the qwen co-target: the employee's cloned
voice speaks the hosted omni conversation (R6's clone-retention clause).
If the vendor answer denies realtime cloning, this leaf's existence is
still the tree's record of the open owner decision (A1: BLOCKED-parked,
NOT deleted).

## Context

- Frozen clone sections INLINED: enrollment API + voice-id format, the
  realtime `voice` field's accepted values, whether clone voices are
  region/workspace-scoped (00b doc, Q-O1 evidence).
- Repo clone precedent for contrast (hybrid fallback if Q-O1 PARTIAL and
  owner picks option b): internal/voice/AGENTS.md:29 — qwen3-TTS
  pcm-stream route resolves the clone SERVER-SIDE by voice id
  `vc_ce7d47c6`, "no reference audio is ever sent in the request" — the
  same never-send-reference posture applies here; the enrolled id rides
  the keys line (`omni_voice`, C-O2, never logged).
- [internal/voice/omni/omni.go] - SessionConfig.VoiceID (amended contract).

## Verified Anchors

- [docs/research/qwen-omni-realtime-wire.md §Voice cloning (Q-O1)] - frozen enrollment + hookup quotes
- [internal/voicechild/keys.go:135] - String()/redact line — omni_voice is non-secret but omni_key is; existing redact posture unchanged

## Interface Contracts (From Parent)

### What This Leaf Exposes

Working clone path: `SessionConfig.VoiceID = "<enrolled clone id>"`
produces the frozen session.update shape; an `omni.CloneCapability`
optional interface (type-assert pattern like `omni.MuteController` in
02/03) `SupportsClonedVoice() bool` returning true for this adapter, so
branch 04's leg selection can prefer qwen when an employee's profile
requests a clone voice. Core package gains NOTHING unless master amended
C-O1 first (same rule as 02/03).

### What This Leaf Consumes

- [C-O1] SessionConfig.VoiceID; [C-O2] `omni_voice` keys value; [Q-O1] verdict

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | VoiceID passthrough: session.update carries the enrolled id verbatim (gate fixture asserts) | Modify: adapter file | `go test <pkg> -run TestQwenCloneVoice -count=1` | assert absent | PASS | Given VoiceID="enrolled-xyz"; Then fake sees frozen voice value |
| T2 | Failure surfacing: unenrolled/region-mismatched id ⇒ vendor error event ⇒ EventError with the vendor code in the wrapped text (no silent fallback to preset — the employee asked for a clone; loud degrade) | Modify: adapter file | same | — | PASS | Given fake rejects voice; Then EventError, session not silently revoiced |
| T3 | CloneCapability marker + doc comment citing owner decision A1 | Modify: adapter file | `go test <pkg> -run TestQwenCloneCapability -count=1` | — | PASS | Given type-assert; Then SupportsClonedVoice()==true |

## Self-Verification Checklist

- [ ] Gate diff empty except fixture-hook additions the orchestrator approved
- [ ] No reference-audio bytes ever placed on the wire (id-only, matching the qwen3-TTS posture)
- [ ] Voice id appears in logs at most verbatim-if-nonsecret per keys.go redact review; omni_key NEVER
- [ ] Q-O1 quote recorded in the completion report header (the leaf must show WHY it was dispatchable)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. test output; 3. the Q-O1 evidence quote block;
4. Discovered issues.

## Review Checklist (For Review Agent)

- [ ] Enrollment/hookup literals trace to the 00b doc
- [ ] Loud-degrade on rejected voice (no silent preset fallback)
- [ ] If BLOCKED: tracking table carries the owner-decision options verbatim from 00b; leaf NOT deleted

## Notes

- If the owner later picks the HYBRID fallback (option b), the splice
  machinery is C-O5 candidate B (02/03 + 03/03) reused, NOT a new
  qwen-side path; this leaf would then shrink to voice-presets and the
  clone audio comes from the local lane — root records the decision in
  the Amendment Changelog.
