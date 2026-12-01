# Talk Loop Opening Lane - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf. The
> gate tests ALREADY EXIST and are committed
> (`internal/voice/talkloop_opening_gate_test.go`). Your job: make them pass.
> Do NOT delete, skip, weaken, or rewrite any gate test. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use read_file on
> existing source files; explore with `search_files` or `grep`. After writing a
> file, do NOT read it back.

## Meta

- **Parent:** ../master.md (Contracts CP0, CP3, CP4)
- **Scope:** the opening branch in the talk loop, and the content-clip authorisation
- **Dependencies:** 02 (config), 04 (class constants)
- **Estimated Context:** ~70K
- **Concurrency Group:** D

## Goal

On the FIRST final of a call, if the caller's utterance falls into a known
answer class and a configured opening line exists for it, speak the cached
line instead of waiting for a turn. Everything else stays byte-identical.

This is the only leaf that changes turn-taking. Be conservative: the legacy
path must be provably unchanged when the new config is absent.

## Context

- `internal/voice/talkloop.go` - `TalkLoopConfig` (GreetingLine at 103-106),
  the `sayClip` helper, the supervisor allowance call, the final-prompt
  dispatch path, and `RecordSpokenLine` wiring. Line 1110 is `ClipID: clipID`
  on the say frame.
- `internal/voice/lanes.go` - `PickLine(lanes, lane, cursor)` round-robin.
- `internal/voice/AGENTS.md:1006-1023` - clip gating rules: a filler-class say
  carries clip_id; live-content turns do not; a store miss falls through to
  live synth with no extra code.
- `internal/voice/AGENTS.md:993-1005` - single speech path; TEXT is the
  transcript source.

## Verified Anchors

- `internal/voice/talkloop.go:100-106` - GreetingLine / FillerLines fields.
- `internal/voice/talkloop.go:1110` - say frame ClipID.
- `internal/voice/AGENTS.md:1010` - live-content turns never carry clip_id (amended by this tree via ContentClipOK).
- `internal/voice/AGENTS.md:1022` - clip_render before keys queues; miss falls through.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// TalkLoopConfig gains:
OpeningLines  map[string][]string // class -> pool, "" = fallback; nil = disabled (legacy)
ContentClipOK bool     // true = a content-lane say may carry clip_id

// TalkDeps gains:
ClassifyAnswer func(transcript string) string // nil = legacy

// First-final behaviour (CP3), in order:
//   1. class := ClassifyAnswer(transcript); "" -> live turn.
//   2. pool := OpeningLines[class], else OpeningLines[""]; line := PickLine(pool, class, cursor); "" -> live turn.
//   3. clip identity nil -> live turn.
//   4. speak the line via sayClip, after the SAME supervisor allowance a
//      content sentence uses. Denial -> live turn.
//   5. do NOT start a turn for this final. The caller row comes from the
//      existing heard path; the spoken row comes from RecordSpokenLine.
//   6. later finals dispatch normally, with the exchange in history.
// Any other final, any non-first final, and any disabled config: unchanged.
```

### What This Leaf Consumes

- 02: `VoiceLanes` opening resolution (the caller passes the pool in; this leaf does not read config)
- 04: `AnswerYes`, `AnswerNo`, `AnswerWhoIsThis`, `AnswerVoicemail`, `AnswerUncertain`
- [Gate tests] `internal/voice/talkloop_opening_gate_test.go`

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Add `OpeningLines` and `ContentClipOK` to `TalkLoopConfig` with doc comments. Absent values must leave every existing branch identical. | Modify: internal/voice/talkloop.go | `go test ./internal/voice/ -run TestTalkLoopOpening` | fields missing | GREEN |
| T2 | Add the `ClassifyAnswer` dep and the first-final branch implementing CP3 steps 1-4. Use `sayClip` for the line (never a new say path) and the EXISTING supervisor allowance call; denial falls through to the live turn. | Modify: internal/voice/talkloop.go | `go test ./internal/voice/ -run 'TestTalkLoopOpeningClip\|TestTalkLoopOpeningSupervisorDenied'` | branch missing | GREEN |
| T3 | Implement CP3 step 5: no turn for the branch final; ensure the caller row and the spoken row are recorded exactly once each via the existing seams. | Modify: internal/voice/talkloop.go | `go test ./internal/voice/ -run 'TestTalkLoopOpeningNoTurn\|TestTalkLoopOpeningSpokenLine'` | rows missing/duplicated | GREEN |
| T4 | Amend the content-clip rule: with `ContentClipOK` true, a content-lane `say` may carry a clip_id; with it false, content says carry none (today's pin must still pass). | Modify: internal/voice/talkloop.go | `go test ./internal/voice/ -run TestTalkLoopClipIDSentinel` then `-run TestTalkLoopOpening` | n/a (must stay GREEN) | GREEN |
| T5 | Verify legacy: run the whole voice package and confirm the greeting, filler, nudge, farewell, and barge-in tests are unchanged. | Verify only | `go test ./internal/voice/` | n/a | GREEN |

## Self-Verification Checklist

- [ ] `go test ./internal/voice/` GREEN, existing talk-loop suites included
- [ ] Gate tests untouched (`git diff --stat` lists talkloop.go only)
- [ ] With `OpeningLines` nil and `ClassifyAnswer` nil, the loop is byte-identical (asserted by a test that runs the legacy fixtures)
- [ ] The opening line goes through `sayClip`; no second speech path exists
- [ ] The supervisor gate is consulted for the branch line, not bypassed
- [ ] No turn starts for the branch final; exactly one user row and one assistant row
- [ ] gofmt clean; `go vet ./internal/voice/` clean; no TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** internal/voice/talkloop.go
2. **Verify command + output:** the voice package run (last 20 lines)
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] CP3 steps 1-6 implemented in the stated order
- [ ] `ContentClipOK` false reproduces the pre-tree clip_id behaviour exactly
- [ ] Supervisor denial path is a fall-through, not an error, and is tested
- [ ] The branch final produces no turn AND no dropped caller audio bookkeeping
- [ ] Legacy fixtures unchanged and GREEN
- [ ] Gate tests untouched

Output: APPROVED or specific gaps with file + line references.

## Notes

- The risk in this leaf is double speech: a cached line plus a turn that also
  answers. Step 5 is what prevents it. If you cannot skip the turn cleanly,
  report it; do not ship both.
- Do NOT read config in this file. The pool and the class function arrive
  through the config struct and the deps seam.
- The round-robin cursor is per call, like the existing lane cursors.

## Dispatch Addendum (2026-12-01, orchestrator)

Phase-0 gate tests landed first and pin more precisely than this leaf text.
These rulings are binding and supersede the text above where they conflict.

1. `OpeningLines` stays `map[string][]string` (class -> pool, `""` = fallback).
   A classifier returning `""` means NO CLASS: run the live turn and never
   look up the fallback pool. The two `""` meanings live in different
   namespaces; do not unify them.
2. The gate pins `TalkDeps.ClassifyAnswer` and `TalkLoopConfig.OpeningLines` /
   `ContentClipOK` field names. Keep them.
3. A10: the pool you receive is `VoiceOpeningLanes(cfg, employeeID)`. It is
   pure resolution; the wiring passes nil when the lane is disabled. Treat a
   nil or empty map as "lane off" and keep the legacy path byte-identical.

