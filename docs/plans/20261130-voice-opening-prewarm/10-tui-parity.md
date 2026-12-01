# TUI and GUI Parity - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf. This
> leaf owns display only: one TUI status element, its Flutter mirror, and the
> parity test. Do NOT commit - the orchestrator handles all git operations
> after review. Do NOT use read_file on existing sources; explore with
> `search_files` or `grep`. After writing a file, do NOT read it back.

## Meta

- **Parent:** ../master.md (Contracts CP9, CP2)
- **Scope:** show opening-cache and inbound-hold state in the TUI and the Flutter GUI
- **Dependencies:** 07, 08 (final state fields and telemetry strings)
- **Estimated Context:** ~45K
- **Concurrency Group:** F

## Goal

Repo rule: TUI and Flutter GUI stay at parity on status elements, and every
feature needs a user surface. An operator must be able to see whether the
opening cache is armed for an employee and whether an inbound hold is active.

## Context

- `internal/tui/haru_status.go` is the closest precedent: one status element,
  lowercase strings, parity-tested against the Dart mirror. Mirror its shape.
- TUI rules (`docs/agents/ui-and-feature-rules.md`): all UI text lowercase,
  bubblezone for clickable elements, tables sized on both axes with
  `tableutil.Size` and `tableutil.SetRows`.
- Flutter mirror: the Dart `voiceEventLine` counterpart lives with the other
  voice event strings in `ui/flutter_ui`; shared code avoids top-level
  `dart:io` (guard with `kIsWeb`).
- This leaf writes its own tests. The test-first gate leaves do not cover
  display; the gate matrix row F13 marks display as cross-reference verified.

## Verified Anchors

- `internal/tui/haru_status.go` - precedent element and its tests.
- `docs/agents/ui-and-feature-rules.md` - lowercase, bubblezone, table sizing.
- `internal/voice/AGENTS.md:1006-1023` - clip identity and lane names to display.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/tui/voice_opening_status.go
// One line element, lowercase, no new bus topic:
//   "opening: cached <n>/<m> · hold <ms>ms · class <class>"
// Fields come from existing voice config plus the store read the daemon
// already performs. Unknown or disabled -> "opening: off".
func VoiceOpeningStatusView(cfg OpeningStatusInput) string
type OpeningStatusInput struct{ Enabled bool; Cached, Total int; HoldMs int; Class string }
```

Parity rules:

- The same field order and the same lowercase labels in the TUI and the Dart
  mirror.
- The Dart mirror is a pure string function with the same input struct fields.
- The parity test asserts both directions (TUI string equals Dart string for
  the same input, and vice versa for the off case).

### What This Leaf Consumes

- 07: store/line counts and the class value
- 08: the held milliseconds
- CP2 defaults for display when a block is absent

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Add the TUI element and its input struct. All lowercase; `off` when disabled. | Create: internal/tui/voice_opening_status.go | `go test ./internal/tui/ -run TestVoiceOpeningStatus` | symbol missing | GREEN |
| T2 | Add the Dart mirror string function with identical field order and labels. | Modify: ui/flutter_ui (the voice status string module) | `flutter test test/voice_opening_status_test.dart` (or the repo's existing parity test command) | function missing | GREEN |
| T3 | Add the parity test covering: enabled case, disabled case, hold 0, hold positive, every class value. | Create: internal/tui/voice_opening_status_test.go | `go test ./internal/tui/ -run 'TestVoiceOpeningStatusParity\|TestVoiceOpeningStatus'` | test missing | GREEN |
| T4 | Mount the element in the voice status view beside the existing clip and haru elements; verify table sizing rules are respected if it is placed in a table. | Modify: the voice status view file | `go test ./internal/tui/` | not mounted | GREEN |

## Self-Verification Checklist

- [ ] `go test ./internal/tui/` GREEN
- [ ] All displayed text is lowercase
- [ ] No new bus topic; the element reads state that already exists
- [ ] Parity test asserts both directions
- [ ] Dart mirror guards platform code with `kIsWeb` if it touches any
- [ ] No code change outside TUI, Dart mirror, and this leaf's tests
- [ ] gofmt clean; `go build ./...` GREEN; no TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files created/modified:** list
2. **Verify command + output:** TUI and Dart runs (last 20 lines each)
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] Field order and labels identical on both sides
- [ ] `off` state cannot crash on nil or absent config
- [ ] No new event ring kind or bus topic was added
- [ ] Lowercase everywhere; no em-dashes in displayed strings
- [ ] Tests cover every class value and both hold states

Output: APPROVED or specific gaps with file + line references.

## Notes

- Do not add a live count refresh loop. The element renders from state the
  voice status view already holds.
- Do not invent a "cache hit rate" display; that number is not in the config
  or the store metadata in v1.
