# Gemini Adapter: Injection Modes (Paraphrase Append + Verbatim per C-O5) — Implementation Leaf

> **For the implementing agent:** Make gate test T4 pass by implementing
> InjectText for both modes using the mechanism master's C-O5 amendment
> chose at CONTRACT_FROZEN. Do NOT commit; write once; no read_file of
> existing sources.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** `InjectText(text, mode)` on the gemini Session: PARAPHRASE =
  frozen mid-session text-turn append (Q-V4 mechanism); VERBATIM = the
  chosen mechanism (native forced function-call, or hybrid duck-control
  surface if verdict was hybrid).
- **Dependencies:** 02/02 REVIEWED; master C-O5 amendment present
- **Estimated Context:** 70K
- **Concurrency Group:** A-seq (third)

## Goal

Turn the director's words into hosted-conversation content without ever
spoiling the live session's turn-taking: appends must not create phantom
user turns (VAD stays authoritative, R5).

## Context

- Frozen sections INLINED: clientContent/text-turn shape (Q-V4),
  function-declaration + functionResponse round-trip shapes (Q-V1/V2),
  duck/mute control surface if hybrid (Q-V3).
- [internal/voice/omni/omni.go] - InjectMode consts wire-match C-O3.

## Verified Anchors

- [docs/research/gemini-live-wire.md §Function declarations, §Context/history, ## Decisions Q-V1..V3]
- [docs/plans/20261128-voice-omni-leg/master.md §C-O5] - the chosen mechanism

## Interface Contracts (From Parent)

### What This Leaf Exposes

Working InjectText for both modes; if hybrid-verbatim was chosen: an
extra adapter method surface (e.g.
`SetOutputMuted(bool) error` on a narrow interface `omni.MuteController`
defined in THIS leaf's file and asserted via type-assert in 03/03 — keep
C-O1 untouched).

### What This Leaf Consumes

- [C-O1] InjectParaphrase/InjectVerbatim; [C-O5] chosen mechanism

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | PARAPHRASE: append director text as the doc's user-turn (or system-reminder-style turn — follow doc, not habit) so the model revoices it; confirm no phantom EventTurnStart fires (fake script proves VAD untouched by text turns — add fixture scenario `text_turn_no_vad` ONLY if missing, additive) | Modify: internal/voice/omni/gemini/gemini.go (or inject.go split if >1 file grows) | `go test ./internal/voice/omni/gemini/ -run TestInjection -count=1` | stub | PASS | Given InjectText("say hi to Sam", paraphrase); Then fake sees frozen text turn, model can respond in audio |
| T2 | VERBATIM native path (IF Q-V1 YES): declare the read-verbatim function in setup (frozen shape), handle functionCall ⇒ respond functionResponse, model speaks argument exactly | Modify: gemini.go / setup builder | same | — | PASS | Given fake tool_call scenario; Then round-trip matches doc field-for-field |
| T2b | VERBATIM hybrid path (IF Q-V1 NO / Q-V3 YES): expose mute/duck control + document that actual qwen3 splice lives in 03/03; adapter only pauses/resumes emitting EventAudioChunk (never closes the session) | Create/Modify: gemini.go (+mute surface) | `go test ... -run TestInjection/verbatim_hybrid` | — | PASS | Given SetOutputMuted(true); Then no EventAudioChunk while hosted session keeps streaming input | 
| T3 | Mode routing + observation: InjectText logs INFO `omni inject mode=<m> chars=<n>` (no text content — privacy) | Modify | same | — | PASS | Given both modes; Then one log line each, never payload |

(Execute T2 OR T2b per the C-O5 amendment; leave the other unbuilt.)

## Self-Verification Checklist

- [ ] Gate T4 GREEN unmodified; full package suite + -race green
- [ ] Paraphrase append cannot double-dispatch a turn (T1 fixture proof)
- [ ] ≤3 files touched (if gemini.go balloons past ~600 lines, split inject.go now — same leaf budget)
- [ ] C-O5 mechanism implemented EXACTLY as amended (reviewer diffs)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. which C-O5 variant implemented; 3. test output;
4. Discovered issues.

## Review Checklist (For Review Agent)

- [ ] Function schema/round-trip literals trace to the research doc
- [ ] Hybrid surface type-asserts cleanly (omni.MuteController) and 01
      core package gained NO new interface unless master amended it
- [ ] No prompt-injection leak: injected text only in WS payloads, never in logs

## Notes

- If BOTH modes use the hosted session (native verdict), 04/05's
  scripted-line lane rides paraphrase appends; if hybrid, 04/05 needs the
  mute surface — cross-note to root so 03/03 and 04/05 briefs agree.
