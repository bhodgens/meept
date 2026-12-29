# Composer icon rail - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The failing gate tests ALREADY EXIST and are
> committed - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files - use
> search_files or grep. After writing a file, do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Replace the three composer text chips with a 30x30 icon rail, add tooltips, raise entry auto-expand to 16 lines and remove the dead whitespace above the entry.
- **Dependencies:** 00T-gate-chat-tests.md
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Audit references:** R2, R3, R5, R6

## Goal

Owner picked the icon-rail mockup. Replace `_ComposerChip` with a vertical
column of three 30x30 icon buttons (`composer-steer`, `composer-verbose`,
`composer-tts`), top-aligned with the entry so the column adds no height; give
each a hover/focus tooltip; raise the rest-state entry maxLines from 8 to 16 so
pasted text auto-expands.

## Context

- Layout spec (verify it exists before starting): `sketches/composer-modes/01-icon-rail-2-spec.html`.
- `ui/flutter_ui/lib/features/chat/chat_input.dart`: constants 60-80, composer Row 2559-2647, `_ComposerChip` 2805-2883, `_EntryField` 2891-3135, send button 3140-3248.
- Existing tests pin the old shape; do not edit them (gate owns them).

## Verified Anchors

- lib/features/chat/chat_input.dart:65 - _kComposerPadH = 16
- lib/features/chat/chat_input.dart:68 - _kComposerPadV
- lib/features/chat/chat_input.dart:71 - _kChipHeight = 26
- lib/features/chat/chat_input.dart:77 - _kChipPadH
- lib/features/chat/chat_input.dart:175-176 - _minLines = 3, _maxLines = 8
- lib/features/chat/chat_input.dart:463-470 - _expandEntry/_collapseEntry
- lib/features/chat/chat_input.dart:2559-2647 - composer Row
- lib/features/chat/chat_input.dart:2805-2883 - _ComposerChip
- lib/features/chat/chat_input.dart:2891-3135 - _EntryField
- lib/features/chat/chat_input.dart:3140-3248 - _SendButton

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/features/chat/chat_input.dart
// Keys: 'composer-steer', 'composer-verbose', 'composer-tts' (IconButton/InkWell boxes 30x30).
// Semantics labels: 'steer', 'verbose: <quiet|normal|verbose>', 'tts'; toggled state set.
// Tooltips (Tooltip.message, excludeFromSemantics: true):
//   steer   -> 'steer mode: inject the next message into the running turn (ctrl+s)'
//   verbose -> 'reply verbosity: <level> - click to cycle (ctrl+v)'
//   tts     -> 'read aloud: speak assistant replies (ctrl+t)'
// Rest entry maxLines = 16; expanded maxLines = 40 clamped to available pane height.
```

### What This Leaf Consumes

- C2 composer mode controls (definition in master.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Raise the rest entry maxLines to 16 | Modify: lib/features/chat/chat_input.dart:175-176 | `flutter test --no-pub test/features/chat/chat_input_test.dart` | gate: maxLines is 8 | TextField maxLines == 16 at rest | Given a fresh ChatInput; When it builds; Then maxLines is 16 |
| T2 | Replace _ComposerChip with the 30x30 icon rail widget | Modify: lib/features/chat/chat_input.dart:2559-2647,2805-2883 | same file command | gate: no 'composer-steer' key | three keys exist, each 30x30, top == entry top, hover/focus works | Given a fresh ChatInput; When built; Then the three icon buttons stack 4px apart, 30x30, top-aligned with the entry |
| T3 | Add the three tooltips | Modify: lib/features/chat/chat_input.dart (icon widget) | same file command | gate: no Tooltip | each control has a Tooltip with the exact message | Given the rail; When hovering a control; Then the tooltip text matches C2 |
| T4 | Top-align the row so the rail adds no height and no blank sits above the entry | Modify: lib/features/chat/chat_input.dart:2559-2647 | same file command | gate: composer height check | composer height for a 3-line entry equals pad + entry + pad | Given an empty 3-line entry; When built; Then the composer has no extra vertical blank above the entry |
| T5 | Clamp expanded mode to pane height | Modify: lib/features/chat/chat_input.dart:463-470,2891-3135 | same file command + `flutter test --no-pub test/e2e/gui_conversation_test.dart` | n/a | no RenderFlex overflow at 1440x900 and 1280x700 with a 40-line draft | Given a 40-line draft expanded; When the window is short; Then the composer does not overflow and the list shrinks |

## Self-Verification Checklist

- [ ] All tasks implemented and gate tests pass
- [ ] C2 satisfied exactly (keys, sizes, labels, tooltip strings)
- [ ] steer/verbose/tts behaviours unchanged (toggleSteerMode, verbosity cycle, toggleTts)
- [ ] `dart format`; `flutter analyze --no-pub` clean on touched files
- [ ] No scope creep (do not touch tts provider/settings)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none or list with rationale

## Review Checklist (For Review Agent)

- [ ] Gate tests pass; gate files untouched
- [ ] Visual: rail 30x30, top-aligned, no blank band above the entry
- [ ] Tooltip strings match C2; semantics labels present
- [ ] Analyzer clean; no unused chip constants left

Output: APPROVED or specific gaps with file + line references.

## Notes

- Icon choice: steer = Icons.bolt or Icons.subdirectory_arrow_right; verbose = Icons.format_align_left with 1-3 lit bars or a small level glyph; tts = Icons.volume_up. Confirm against the mockup.
- Keep the mic button and send button untouched.
- If the mockup file `01-icon-rail-2-spec.html` is absent, use `01-icon-rail.html` in the same directory and report the fallback.
