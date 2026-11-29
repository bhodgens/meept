# C-O1: omni.Session Interface, Events, Adapter Registry — Implementation Leaf

> **For the implementing agent:** Implement ALL tasks below using TDD —
> the gate tests from 00T already exist and are committed; make them pass.
> Do NOT delete, skip, weaken, or rewrite any gate test. Do NOT commit —
> the orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files — explore with search_files or
> terminal cat. After writing a file, do NOT read it back — write once
> and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Create `internal/voice/omni` exactly as master C-O1: types,
  event kinds, InjectMode, Session/Adapter interfaces, Register/Lookup.
- **Dependencies:** 00T-gate-tests.md TESTS_VALIDATED
- **Estimated Context:** 45K
- **Concurrency Group:** A

## Goal

The vendor-free seam R1 demands (amended by A1 — TWO co-target vendors
now): any realtime-omni provider (Gemini Live, DashScope Qwen-Omni
realtime, later OpenAI Realtime) implements `Session` + registers an
`Adapter`; the child pipeline consumes only this package. The event set
is SEMANTIC (TurnFinal / InterimTranscript / AssistantTranscript /
Interrupted / ToolCall / ToolCallCancelled / GoAway / Error per the
amended master C-O1) — it must NOT presume Gemini's JSON message names;
each adapter maps its vendor protocol onto the events (the vendor mapping
tables are frozen in each research doc). One interface leaf, zero vendor
imports (gate T2 enforces).

## Context

- The repo has no comparable seam yet; closest precedents to mirror in
  doc comments: `internal/voicechild/providers/providers.go:50` (vendor
  consts + factory error vars), `internal/voiceframe` (stdlib-only shared
  package discipline, AGENTS import pin pattern).
- The C-O1 type block is verbatim in ../master.md §C-O1 (AMENDED
  2026-11-28) — copy it, add doc comments; do not redesign it mid-leaf
  (deviations need orchestrator sign-off before writing).
- ADAPTER LOCATION (amendment A2 pin): this leaf also FINALIZES the
  placement statement — `internal/voice/omni` holds SHARED interface
  types only (importable by child AND daemon, stdlib-only, the
  internal/voiceframe posture); adapter IMPLEMENTATIONS live CHILD-SIDE
  (the PCM lanes + resampler seam + clear/gen playback machinery are in
  the child; a daemon-side adapter would need a new audio IPC lane —
  master §Architecture ADAPTER LOCATION PIN). Candidate homes:
  `internal/voicechild/providers/` (STT/TTS factory precedent,
  providers/stt_deepgram.go:13; import rule: providers imports
  voicechild, never the reverse — internal/voice/AGENTS.md) vs
  `cmd/meept-voice` construction closures (main.go:91-103 precedent).
  THIS leaf states the final choice in the package doc comment with an
  IMPORT-CYCLE CHECK: `internal/voice/omni` imports nothing outside
  stdlib; providers/ may import it; cmd/meept-voice may import both. The
  registry Register/Lookup stays in the core so either home works.

## Verified Anchors

- [docs/plans/20261128-voice-omni-leg/master.md §C-O1] - the frozen type block
- [internal/voiceframe/frame.go:1-10] - stdlib-only package preamble style to imitate

## Interface Contracts (From Parent)

### What This Leaf Exposes

Everything in C-O1: `omni.InjectMode/InjectParaphrase/InjectVerbatim`,
`omni.EventKind` + 8 consts, `omni.Event`, `omni.SessionConfig`,
`omni.Session`, `omni.Adapter`, `omni.Register`, `omni.Lookup`.
Path: `internal/voice/omni/omni.go` (+ `registry.go` if you split — max
2 source files).

### What This Leaf Consumes

- Nothing outside stdlib (hard rule).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Create package with the AMENDED C-O1 block verbatim (semantic event set incl. EventTurnFinal/EventAssistantTranscript/EventToolCall/EventToolCallCancelled/EventGoAway, VADMode, ErrUnsupported) + doc comments citing master contract IDs and owner decisions (R1-R5, R6-R10) | Create: internal/voice/omni/omni.go | `go build ./internal/voice/omni/` | package does not exist | builds | Given master C-O1; When compiling; Then every exported symbol present with the exact signature |
| T2 | Registry: map[string]Adapter guarded by a mutex, Register panics on dup (init-time), Lookup returns (Adapter, bool); no goroutines | Create: internal/voice/omni/registry.go | `go test ./internal/voice/omni/ -run TestRegistry -count=1` | undefined Register | PASS | Given two adapters named "a","b"; When Lookup("a"); Then only "a" returned |
| T3 | Confirm gate tests green incl. import whitelist + conformance pin | Test: (existing 00T files) | `go test ./internal/voice/omni/ -count=1` | — | all PASS | Given committed gate suite; When run; Then GREEN with zero gate-test diffs |

## Self-Verification Checklist

- [ ] `git diff --stat` shows ONLY internal/voice/omni/** (+ no gate-test edits)
- [ ] `go vet ./internal/voice/omni/` clean; gofmt clean
- [ ] Doc comments state: SendAudio takes 16k s16le 640B chunks (C-O6),
      Event.Audio is at NegotiatedOutputRate, adapters own reconnects
- [ ] No TODOs, no placeholder bodies (interfaces have no bodies by design;
      registry is fully implemented)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched; 2. `go test ./internal/voice/omni/ -count=1` output;
3. Deviations: [none expected].

## Review Checklist (For Review Agent)

- [ ] Signatures character-match master C-O1 (diff them)
- [ ] Import whitelist test genuinely passes (not skipped)
- [ ] Doc comments carry Req IDs (a reader can trace R1/R3/R5 from the code)

## Notes

- The Gemini adapter (branch 02) and the Qwen adapter (branch 05, A1)
  each report their own native output rate via `NegotiatedOutputRate`
  (Gemini 24k doc-confirmed; qwen rate frozen by 00b Q-O3); the
  `NegotiatedOutputRate` exists so the child resamples by fact, never by
  assumption — keep the doc comment that says so. SendAudio takes the
  child's native 16k framing and the ADAPTER resamples vendor-side (A1).
- The placement decision (A2) is part of this leaf's deliverable doc
  comment: name the chosen adapter home and the import-cycle check.
