# GUI Fork + Thread Removal Gate Tests - Test Gate Leaf

> **For the implementing agent:** You are the test-gate implementer for this leaf.
> Write tests ONLY - no implementation code. Tests must fail RED for
> missing-implementation reasons. Do NOT commit - the orchestrator handles
> git operations after validation. Do NOT use read_file on existing source
> files to copy line-numbered content. After writing a file, do NOT read it back.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Flutter widget tests for the fork thread menu, name prompt, lineage label, and thread UI absence.
- **Dependencies:** none
- **Estimated Context:** 50K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Budget exceptions:** `flutter test` (~5m) - bounded sweep.
- **Concurrency Group:** A
- **Audit references:** ruling 3a, 4a, 8a

## Goal

Pin the GUI contract with widget tests: bubble menu fork item enabled for persisted message ids and disabled otherwise; row menu fork item forks at leaf; name dialog default `fork of <title>`; after fork the new session becomes active; status bar shows `fork of <parent>` for `parentKind == "fork"`; thread UI widgets/providers are absent.

## Context

- Test dirs: ui/flutter_ui/test/widgets/ (status_bar_test.dart pattern), ui/flutter_ui/test/features/home/, ui/flutter_ui/test/features/chat/ (search existing bubble tests).
- Widgets: ChatMessageBubble (lib/features/chat/chat_message_bubble.dart), session column row menu (lib/features/home/widgets/session_column.dart _openSessionMenu).
- Models: ChatMessage.id is the backend message id string (api_models.dart:520-524); Session.leafMessageId (735); Session.parentKind/parentSessionId (740-742).
- Provider: activeSessionProvider (state setter pattern at chat_input.dart:848).

## Verified Anchors

- [ui/flutter_ui/lib/features/chat/chat_message_bubble.dart:16-33] - ChatMessageBubble fields (message)
- [ui/flutter_ui/lib/features/home/widgets/session_column.dart:1482-1568] - `_openSessionMenu`
- [ui/flutter_ui/lib/models/api_models.dart:520-524,735,740-742] - ChatMessage.id mapping, leafMessageId, lineage fields
- [ui/flutter_ui/lib/widgets/status_bar.dart:51-58,147-156] - current thread branch label (to remove)
- [ui/flutter_ui/lib/services/sdk_client.dart:1012-1021] - delete/archive session patterns (for forkSession)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
test/features/chat/chat_message_bubble_test.dart       // fork menu item enabled/disabled
test/features/home/session_column_fork_test.dart       // row menu fork item
test/widgets/status_bar_fork_lineage_test.dart         // fork of <parent> label
test/widgets/thread_selector_test.dart                 // deleted
test/theme/thread_selector_theme_test.dart             // deleted (thread UI absent)
```

### What This Leaf Consumes

- C5 GUI fork action + lineage label (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Bubble fork enabled/disabled | Create/modify bubble test | `cd ui/flutter_ui && flutter test test/features/chat/chat_message_bubble_fork_test.dart` | no fork item | passes after 02 | Given bubble with message id "42"; When menu opened; Then fork item enabled; id "tmp-1" -> disabled |
| T2 | Row menu fork at leaf | Create session_column_fork_test.dart | `flutter test test/features/home/session_column_fork_test.dart` | no fork entry | passes after 02 | Given session with leafMessageId 7; When row menu; Then "fork thread" entry present |
| T3 | Lineage label | Modify status_bar_test.dart | `flutter test test/widgets/status_bar_test.dart` | no fork-of label | passes after 02 | Given active session parentKind fork parent name "Main"; Then status bar shows "fork of Main" |
| T4 | Thread UI absent | Delete thread selector tests; adjust remaining thread refs | `flutter test` | deleted files referenced | full suite green after 01 | Given suite; Then no thread selector references |

## Self-Verification Checklist

- [ ] RED tests written with exact names; compile-fail or assertion-fail for missing behavior
- [ ] No implementation code added
- [ ] No deviations (or documented)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** test file paths
2. **Verify command + output:** RED output
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] Tests assert C5 behavior not implementation details
- [ ] Existing status_bar tests preserved
- [ ] No golden/hex violations introduced (no-hex gate)

Output: APPROVED or specific gaps.

## Notes

- Check existing test harness for provider overrides (ProviderScope overrides for sessionProvider/activeSessionProvider) in test/widgets/status_bar_test.dart.
- The no-hex guard walks lib/ recursively; new dialog widgets must use AppPalette.
