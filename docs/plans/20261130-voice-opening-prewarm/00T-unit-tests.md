# Unit Test Gate - Implementation Leaf

> **For the implementing agent:** You are the test implementer for this leaf.
> Write tests ONLY. No implementation. Every test you write must fail RED for
> a missing-symbol or missing-behaviour reason, never for a compile error in
> your own test file. Do NOT commit - the orchestrator handles all git
> operations after review. Do NOT modify any non-test file. Report the RED
> reason per test in the completion report.

## Meta

- **Parent:** ../master.md (Contracts CP1-CP8, Test Gate matrix F1-F12)
- **Scope:** the complete unit suite for the whole tree, in nine packages
- **Dependencies:** none (dispatched before any implementation leaf)
- **Estimated Context:** ~50K
- **Concurrency Group:** A

## Goal

Author the unit tests that pin every contract this tree adds. The tests are
the executable form of CP1-CP8. They stay in the repo after the tree lands.

## Context

- Existing gate precedent: `internal/voice/talkloop_clips_lanes_test.go` and
  `internal/voice/clipstore/clipkey_contract_test.go`. Read both for fixture
  shape and naming. Run `grep`/`search_files`, never `read_file` on sources.
- Config tests live in `internal/config/`; one file per concern.
- The child package tests use `internal/voicechild/clips_test.go` and
  `internal/voicechild/clip_playback_test.go` as shape references.

## Verified Anchors

- `internal/voice/clipstore/key.go:51` - ClipKey must stay untouched; a test
  asserts the key for a fixed input is unchanged by this tree.
- `internal/voice/clipstore/store.go:70,87,150,223` - Has, Get, Put, ListKeys.
- `internal/voice/talkloop.go:1110` - `ClipID: clipID` on the say frame.
- `internal/voice/AGENTS.md:1006-1023` - talk-loop clip gating and miss fallback.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Committed test files only. They are the acceptance surface for leaves 01-08.

### What This Leaf Consumes

CP1-CP8 verbatim from the master. If a contract is ambiguous, report it; do
not invent a shape.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | F1/F2/F3: clip lifecycle classes and sweeper. Assert `Meta.EffectiveClass()` maps "" to ClassKeyed; persistent survives every policy; protected texts survive; keyed LRU keeps the newest N; ephemeral expires past TTL; `Touch` moves mtime; `ClipKey` output for a fixed input equals the pre-tree value (hardcoded hex). | Create: internal/voice/clipstore/sweeper_gate_test.go | `go test ./internal/voice/clipstore/ -run 'TestMetaClassDefault\|TestSweep\|TestStoreTouch\|TestClipKeyFrozen'` | symbols missing | all GREEN |
| T2 | F4: config defaults. Assert each new block decodes to zero value, that defaults materialize ONLY when enabled, that `variants` clamps 1..5, and that an absent block leaves `VoiceConfig` byte-identical after normalize. | Create: internal/config/voice_opening_gate_test.go | `go test ./internal/config/ -run TestVoiceOpening` | fields missing | GREEN |
| T3 | F5: opening lane ladder. Table over row list > row scalar > global list > global scalar > default, with the row-miss case falling through. | Create: internal/voice/lanes_opening_gate_test.go | `go test ./internal/voice/ -run TestVoiceLanesOpening` | lane missing | GREEN |
| T4 | F6/F7: talk loop opening clip. Assert the branch say carries `clip_id` and the right text; a supervisor denial falls through to the live turn; no turn starts for the branch final; transcript rows are one user plus one assistant. | Create: internal/voice/talkloop_opening_gate_test.go | `go test ./internal/voice/ -run 'TestTalkLoopOpening'` | seams missing | GREEN |
| T5 | F8: classification table. yes/no/who_is_this/voicemail/uncertain, plus empty and non-English noise resolving to AnswerUncertain. | Create: internal/voice/answer_class_gate_test.go | `go test ./internal/voice/ -run TestClassify` | package missing | GREEN |
| T6 | F9: compose. Variant count clamped to 5, MaxChars truncation at a word boundary, `NormalizeLine` idempotent, exactly ONE chatter call per Compose, tools list empty on that call, and the returned text equals what a following ClipKey hashes (same bytes). | Create: internal/voice/opening/compose_gate_test.go | `go test ./internal/voice/opening/ -run 'TestCompose\|TestNormalizeLine'` | package missing | GREEN |
| T7 | F10: child prewarm render. A `clip_render` with a `prewarm:` call id renders into a temp store with NO pipeline, answers one `clip_ready` with the same call id, and writes the class from CP1; a non-prewarm id with no live call stays on the existing queue path. | Create: internal/voicechild/prewarm_gate_test.go | `go test ./internal/voicechild/ -run TestPrewarm` | frame kind unsupported | GREEN |
| T8 | F11: daemon dispatch. A denied dial produces zero `clip_render` frames; an allowed dial produces frames after the gate; `budget_ms = 0` never blocks the dial. | Create: internal/daemon/voice_prewarm_gate_test.go | `go test ./internal/daemon/ -run TestPrewarm` | symbol missing | GREEN |
| T9 | F12: inbound hold. Hold 0 answers immediately (today's ordering); a positive hold waits at most that long; a ready tier 1 answers before the budget expires; any error path answers immediately; tier 2 not ready never blocks. | Create: internal/voice/inbound_hold_gate_test.go | `go test ./internal/voice/ -run TestInboundHold` | hold seam missing | GREEN |

## Self-Verification Checklist

- [ ] Every test fails RED for a missing symbol or missing behaviour, and the
  RED reason is named per test in the report
- [ ] No test file imports a package that does not exist yet in a way that
  breaks the whole package build; where a new package is required
  (`internal/voice/opening`), the test lives in that package directory and
  the RED reason is `no non-test Go files`
- [ ] `go vet ./internal/... ` reports only the expected missing-symbol errors
- [ ] No non-test file modified (`git status --short` shows only new `_test.go`)
- [ ] No TODOs, no skips (`t.Skip`), no debug artifacts
- [ ] Test names match the Test Gate matrix rows F1-F12 exactly

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files created:** list, with the F-row each one covers
2. **RED evidence:** the `go test` output per package (last 10 lines each)
3. **Contract ambiguities:** none / list

## Review Checklist (For Review Agent)

- [ ] Every Test Gate row F1-F12 has at least one test
- [ ] Each assertion traces to a CP number, not to a plausible guess
- [ ] No test weakens an existing pin in the same package
- [ ] `ClipKey` frozen-value test uses a hardcoded hex, not a recomputation
- [ ] No `t.Skip`, no conditional early return that hides a missing symbol

Output: APPROVED or specific gaps with file + line references.

## Notes

- The composer test must assert the CALL COUNT is one. A two-call composer
  doubles cost silently and nothing else catches it.
- The prewarm test uses a temp dir store (`clipstore.NewStoreAt`), never the
  user's real `$MEEPT_HOME`.
