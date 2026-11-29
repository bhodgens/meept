# Director Lane: Greeting / Filler / Silence / Farewell Lanes on the Omni Leg — Implementation Leaf

> **For the implementing agent:** Make gate T4 pass. Do NOT weaken gate
> tests. Do NOT commit. Write once.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Scripted TalkLoop lanes (greeting, filler, silence prompts,
  farewell) emit inject frames instead of say frames on omni calls —
  paraphrase via append-text; verbatim via the 03/03 hybrid splice when
  C-O5 = hybrid — while RecordSpokenLine transcripts and the silence
  AudioActive seam stay correct.
- **Dependencies:** 04/01 REVIEWED; 03/03 REVIEWED (splice seam if hybrid)
- **Estimated Context:** 75K
- **Concurrency Group:** C-seq (last)

## Goal

The call still FEELS like a meept call (greeting, "still there?", clean
farewell) when the audio plane is a hosted model — owner shape item
04-05, R3/R5 interaction.

## Context

- [internal/voice/talkloop.go] - scripted lane emit sites (search EventSay callers: greeting/filler/farewell paths; the 163 whole-draft flag)
- [internal/voice/binding.go:351-370] - RecordSpokenLine scripted-line seam (commit 85bf112bb)
- [internal/voice/talkloop_silence_audio_test.go:11] - AudioActive seam behavior to preserve
- [internal/voicechild/omni_leg.go] - inject handler + (hybrid) splice entry from 03/03

## Verified Anchors

- [internal/voice/talkloop.go:809] - "successful send routes the text through the optional RecordSpokenLine"
- [internal/voice/AGENTS.md filler/farewell section ~:958] - lane contracts

## Interface Contracts (From Parent)

### What This Leaf Exposes

No new exported surface: behavior — every scripted text that would have
been a say frame on an omni call becomes an inject frame (mode: fillers/
greetings default to the call mode; farewell verbatim when mode=verbatim
and C-O5=hybrid uses the splice).

### What This Leaf Consumes

- [C-O3] inject; [C-O5] hybrid splice seam (03/03); [C-O4-adjacent] echo roster via 03/03

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Route greeting + filler + silence-prompt emits through the 04/01 router (they call say()/sayClip() today — the router already wraps those IF scripted lanes share the chokepoint; where a lane bypasses say() — e.g. clip-only filler — add the omni case there) | Modify: internal/voice/talkloop.go | `go test ./internal/voice/ -run TestOmniScriptedLanes -count=1` | lanes say-only | PASS | Given omni call open; Then greeting = inject, transcript row correct |
| T2 | Farewell on omni hangup: inject fires BEFORE close ordering guarantees the hosted model can speak it (append-text then a short drain window per frozen doc's teardown guidance); verbatim+hybrid ⇒ splice then wait for played edge | Modify: talkloop.go (+ child-side drain hook in omni_leg.go if needed — coordinate ≤1 file cross-package) | same | farewell lost | PASS | Given bye turn; Then host received farewell text AND call ended clean |
| T3 | Silence-timer interplay: AudioActive reflects omni output activity so silence prompts don't fire during hosted speech (03/03 feeds the same signal; assert no double-prompt with hosted VAD) | Modify: (existing seam) verify only | `go test ./internal/voice/ -run 'OmniScriptedLanes|Silence' -count=1` | — | PASS | Given hosted speaking; Then silence deferral event, no scripted inject |

## Self-Verification Checklist

- [ ] Cascade lanes byte-identical (existing lane tests unmodified-green)
- [ ] Every scripted line has EXACTLY one transcript row (no dup from inject path)
- [ ] Farewell race handled (no inject-after-close panic; nil-guarded)
- [ ] filler CLIP cache (clip_id) NOT attempted on omni leg (falls to text inject)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. outputs; 3. drain-window value + doc basis.

## Review Checklist (For Review Agent)

- [ ] R5: local silence/RMS machinery never double-fires against hosted VAD (cross-check 03/02/03)
- [ ] farewell inject respects the hangup timeout budget (no call-keeps-alive bug)
- [ ] RecordSpokenLine seam untouched semantics

## Notes

- Filler audio (hmm/uh-huh) in PARAPHRASE mode can alternatively be
  prompted as style instruction (doc Q) — if the research doc shows a
  cheaper native path, note it; don't expand scope here.
