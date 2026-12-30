# GUI Thread UI Removal - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The failing gate tests ALREADY EXIST -
> make them pass; do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Delete the Flutter thread UI (selector widget, service, status-bar thread label, mounts, comments) and its tests.
- **Dependencies:** 00T-gui-fork-tests.md
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 80 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Audit references:** ruling 1a, 4a

## Goal

Remove every thread-facing widget/provider in the Flutter GUI so the chat view has no thread selector and the status bar has no `branch: <topic>` thread label. Thread selector tests are deleted; remaining tests touching the thread label are updated to the removed state.

## Context

- Files to delete: `ui/flutter_ui/lib/widgets/thread_selector.dart`, `ui/flutter_ui/lib/services/thread_service.dart`; tests `ui/flutter_ui/test/widgets/thread_selector_test.dart`, `ui/flutter_ui/test/theme/thread_selector_theme_test.dart`.
- Mount: `ui/flutter_ui/lib/features/chat/chat_view.dart:7` (import) and `:183-184` (`ThreadSelector(sessionId: widget.sessionId)`).
- Status bar: `ui/flutter_ui/lib/widgets/status_bar.dart:51-58` (`sessionBranchProvider`) and `:147-156` (label render block).
- Comments referencing threads: `ui/flutter_ui/lib/core/shortcuts.dart:69`, `ui/flutter_ui/lib/features/home/gui_shell.dart:376`.
- Tests referencing thread strings: status_bar_test.dart, test/e2e/gui_chat_branch_chip_test.dart, test/e2e/gui_conversation_test.dart, test/qa/mock_dataset_contract_test.dart, test/e2e/overwatch_no_hex_test.dart.

## Verified Anchors

- [ui/flutter_ui/lib/features/chat/chat_view.dart:7,183-184] - ThreadSelector import + mount
- [ui/flutter_ui/lib/widgets/status_bar.dart:51-58] - sessionBranchProvider
- [ui/flutter_ui/lib/widgets/status_bar.dart:147-156] - thread branch label render
- [ui/flutter_ui/lib/services/thread_service.dart] - thread RPC service (delete)
- [ui/flutter_ui/lib/widgets/thread_selector.dart] - thread selector widget (delete)
- [ui/flutter_ui/test/widgets/thread_selector_test.dart] - delete
- [ui/flutter_ui/test/theme/thread_selector_theme_test.dart] - delete

## Interface Contracts (From Parent)

### What This Leaf Exposes

- No ThreadSelector / ThreadService / sessionBranchProvider symbols in lib/.
- Status bar renders no thread label.

### What This Leaf Consumes

- C7 (partial) thread UI removal in GUI (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Delete thread selector widget + service | Delete lib/widgets/thread_selector.dart, lib/services/thread_service.dart | `rg -n "thread_selector|thread_service|ThreadSelector|ThreadService" ui/flutter_ui/lib` | files exist | zero matches | Given grep; Then no thread UI files/symbols |
| T2 | Remove chat_view mount | Modify lib/features/chat/chat_view.dart | `cd ui/flutter_ui && flutter analyze` | import/mount broken | analyze clean | Given chat view; Then no thread selector rendered |
| T3 | Remove status bar thread label | Modify lib/widgets/status_bar.dart (delete provider + label block) | `flutter test test/widgets/status_bar_test.dart` | label code remains | test passes (updated) | Given active session; Then no "branch:" thread label |
| T4 | Clean comments + tests | Modify shortcuts.dart:69 comment, gui_shell.dart:376 comment; delete thread selector tests; update status_bar_test/e2e thread refs | `cd ui/flutter_ui && flutter test` | refs break | full suite green | Given flutter test; Then green |

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] `rg -n -i "thread" ui/flutter_ui/lib` shows only unrelated comments (no thread UI symbols)
- [ ] `cd ui/flutter_ui && flutter test` green
- [ ] No scope creep (no fork action here - leaf 02); dart format clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every path (deleted + modified)
2. **Verify command + output:** last 20 lines `flutter test`
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] No thread UI symbols or provider remain
- [ ] Status bar layout still renders other spans correctly
- [ ] Gate tests untouched; suite green
- [ ] No debug artifacts; no line-number corruption

Output: APPROVED or specific gaps.

## Notes

- `status_bar_test.dart` may assert the old `branch:` label; update to assert absence of thread label (leaf 02 will add the `fork of <parent>` label in the same slot).
- Check `test/e2e/gui_chat_branch_chip_test.dart` naming: it may test the branch/thread chip; update it to the remaining semantics or delete only thread cases.

## Addendum (2026-12-30, gate-validation additions)

1. `ui/flutter_ui/lib/features/home/widgets/gui_footer.dart:12,180` also imports and watches `sessionBranchProvider`. Remove that import and update the footer's branch label usage in the same change; deleting the provider without this breaks the build.
2. `ui/flutter_ui/test/e2e/gui_provider_dispose_cancel_test.dart` was already updated by gate leaf 00T (ThreadSelector + sessionBranchProvider imports/watches dropped; parked-request precondition now 2). Keep it green.
3. Thread selector tests (`test/widgets/thread_selector_test.dart`, `test/theme/thread_selector_theme_test.dart`) are already deleted by the gate leaf.
