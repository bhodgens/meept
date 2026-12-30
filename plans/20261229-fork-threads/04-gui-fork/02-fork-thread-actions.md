# GUI Fork Thread Actions - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The failing gate tests ALREADY EXIST -
> make them pass; do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Add `fork thread` to the message bubble menu and session row menu, name dialog, navigate-to-fork, and `fork of <parent>` status-bar label.
- **Dependencies:** 01-remove-thread-ui.md
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C
- **Audit references:** ruling 3a, 4a

## Goal

Let a user fork a conversation from the GUI: right-click/long-press a persisted message bubble (or use the session row menu to fork at the leaf), confirm a name prefilled `fork of <title>`, POST `/api/v1/sessions/{id}/fork`, then open the new session. Show `fork of <parent title>` in the status bar for forked sessions.

## Context

- Bubble widget: `ui/flutter_ui/lib/features/chat/chat_message_bubble.dart` (ChatMessageBubble(message: ChatMessage)); no existing context menu - add `showMenu` on secondary tap + long-press over the bubble.
- `ChatMessage.id` is the backend message id as a string (api_models.dart:520-524). Persisted ids parse as int; live synthetic ids do not -> menu item disabled.
- Row menu: `ui/flutter_ui/lib/features/home/widgets/session_column.dart` `_openSessionMenu` at 1482-1568 (items rename/archive/unarchive/copy-id/delete, switch at 1546+).
- Session switching: `ref.read(activeSessionProvider.notifier).state = newSession;` (pattern at lib/features/chat/chat_input.dart:848).
- Dialog pattern: `lib/dialogs/rename_session_dialog.dart` (TextEditingController-owned StatefulWidget).
- SDK: `lib/services/sdk_client.dart` has deleteSession/archiveSession at 1012-1021; add forkSession.
- Notifier: `lib/services/session_notifier.dart` has renameSession/archiveSession at 402-433; add forkSession.
- Lineage fields: Session.parentKind ("fork"), parentSessionId, leafMessageId (api_models.dart:735,740-742); Session.title.

## Verified Anchors

- [ui/flutter_ui/lib/features/chat/chat_message_bubble.dart:16-33] - ChatMessageBubble constructor
- [ui/flutter_ui/lib/features/home/widgets/session_column.dart:1482-1568] - `_openSessionMenu` (add 'fork' item + case)
- [ui/flutter_ui/lib/models/api_models.dart:520-524] - ChatMessage.id from backend id
- [ui/flutter_ui/lib/models/api_models.dart:735,740-742] - leafMessageId, lineage fields
- [ui/flutter_ui/lib/services/sdk_client.dart:900-945] - session fetch patterns; 1012-1021 - delete/archive
- [ui/flutter_ui/lib/services/session_notifier.dart:402-433] - rename/archive notifier methods
- [ui/flutter_ui/lib/features/chat/chat_input.dart:848] - activeSessionProvider state set pattern
- [ui/flutter_ui/lib/widgets/status_bar.dart:145-160] - status bar span list (add fork-of label)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/services/sdk_client.dart
Future<Session> forkSession(String sessionId, int fromMessageId, {String? name})
// lib/services/session_notifier.dart
Future<Session?> forkSession(String sessionId, int fromMessageId, {String? name})
// lib/dialogs/fork_thread_dialog.dart  -> Future<String?> showForkThreadDialog(context, {required String defaultName})
// Bubble menu item "fork thread": enabled iff int.tryParse(message.id) != null
// Row menu item "fork thread": enabled iff session.leafMessageId != null
```

### What This Leaf Consumes

- C5 GUI fork action + lineage label (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | SDK forkSession | Modify lib/services/sdk_client.dart; Test test/services/sdk_client_fork_test.dart | `cd ui/flutter_ui && flutter test test/services/sdk_client_fork_test.dart` | method missing | test passes | Given POST returns 201 Session JSON; Then forkSession returns Session; body has from_message_id + name |
| T2 | Notifier forkSession | Modify lib/services/session_notifier.dart | `flutter test test/services/session_notifier_fork_test.dart` | method missing | passes | Given panel state; When forkSession called; Then new session present in state and returned |
| T3 | Fork name dialog | Create lib/dialogs/fork_thread_dialog.dart; Test test/dialogs/fork_thread_dialog_test.dart | `flutter test test/dialogs/fork_thread_dialog_test.dart` | dialog missing | passes | Given defaultName "fork of Main"; Then field prefilled; OK returns edited name; cancel returns null |
| T4 | Bubble fork menu | Modify lib/features/chat/chat_message_bubble.dart | `flutter test test/features/chat/chat_message_bubble_fork_test.dart` | no menu | gate passes | Given bubble id "42"; right-click -> menu has enabled "fork thread"; id "tmp-9" -> disabled |
| T5 | Row menu fork item | Modify lib/features/home/widgets/session_column.dart | `flutter test test/features/home/session_column_fork_test.dart` | no item | gate passes | Given session leafMessageId 7; menu -> fork calls forkSession(session.id, 7, name) |
| T6 | Navigate to fork | Modify lib/features/chat/chat_message_bubble.dart / session_column.dart | same tests | active session unchanged | passes | Given successful fork; Then activeSessionProvider.state == new session; list refreshed |
| T7 | Lineage label | Modify lib/widgets/status_bar.dart | `flutter test test/widgets/status_bar_test.dart` | label missing | gate passes | Given session parentKind fork with parent title "Main"; Then status bar shows "fork of Main" |

## Self-Verification Checklist

- [ ] All tasks implemented and gate tests passing
- [ ] `cd ui/flutter_ui && flutter test` full suite green
- [ ] `cd ui/flutter_ui && flutter analyze` clean
- [ ] No hardcoded hex colors (AppPalette roles only)
- [ ] No scope creep; dart format clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every path
2. **Verify command + output:** last 20 lines `flutter test`
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] All C5 behaviors present (menu gating, default name, navigate, label)
- [ ] Failure path: failed POST shows a status message, does not navigate
- [ ] No hardcoded colors; no debug artifacts; no line-number corruption
- [ ] Gate tests untouched and GREEN

Output: APPROVED or specific gaps.

## Notes

- Use `int.tryParse(message.id)` gating: live turn bubbles can carry synthetic ids before persistence; show the item disabled rather than hiding it (ruling 3a).
- Parent title resolution for the status-bar label: find the parent in the loaded session list by parentSessionId; if absent (archived/unloaded), show "fork" alone.
- Row menu item should be placed beside the session actions (rename/archive/copy id/delete).

## Addendum (2026-12-30, gate-validation additions)

1. `ui/flutter_ui/test/support/hermetic_sdk_client.dart` must override the new `SdkApiClient.forkSession` method; `test/services/sdk_fake_surface_test.dart` enforces that HermeticSdkClient overrides every public SdkApiClient method.
2. Gate test pins (do not change the tests): menu item text is `fork thread`; the row-menu fork dialog is an `AlertDialog` prefilled `fork of <title>` and confirming calls `forkSession('s1', 7, name: 'fork of target')` then sets `activeSessionProvider` to the fork; the bubble menu item stays present but disabled for a non-numeric message id; the row item is disabled when `leafMessageId == null`; status bar renders `fork of <parent title>` for `parentKind == 'fork'` and does not render `branch:`.
