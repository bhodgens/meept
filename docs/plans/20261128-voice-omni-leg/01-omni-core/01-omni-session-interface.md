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

The vendor-free seam R1 demands: any realtime-omni provider (Gemini Live
now, OpenAI Realtime later) implements `Session` + registers an `Adapter`;
the child pipeline consumes only this package. One interface leaf, zero
vendor imports (gate T2 enforces).

## Context

- The repo has no comparable seam yet; closest precedents to mirror in
  doc comments: `internal/voicechild/providers/providers.go:50` (vendor
  consts + factory error vars), `internal/voiceframe` (stdlib-only shared
  package discipline, AGENTS import pin pattern).
- The C-O1 type block is verbatim in ../master.md §C-O1 — copy it, add
  doc comments; do not redesign it mid-leaf (deviations need orchestrator
  sign-off before writing).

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
| T1 | Create package with C-O1 block verbatim + doc comments citing master contract IDs and each field's owner decision (R1-R5) | Create: internal/voice/omni/omni.go | `go build ./internal/voice/omni/` | package does not exist | builds | Given master C-O1; When compiling; Then every exported symbol present with the exact signature |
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

- The Gemini adapter (branch 02) sends audio out at 24k by expectation;
  `NegotiatedOutputRate` exists so the child resamples by fact, never by
  assumption — keep the doc comment that says so.
