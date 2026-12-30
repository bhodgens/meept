# GUI Fork Thread + Thread UI Removal - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 3 leaves (1 test-gate + 2 implementation)
- **Scope:** Remove the Flutter thread UI and add the `fork thread` action (bubble + session row), name prompt, navigate-to-fork, and `fork of <parent>` lineage label.

## Goal

Replace the GUI thread surface with the fork model per rulings 3a and 4a: delete the thread selector/service and the thread status-bar label; add `fork thread` to the message bubble menu (at that message) and the session row menu (at leaf), with a name prompt and post-fork navigation; show `fork of <parent>` in the status bar for forked sessions. Runs in stage S2, concurrent with 02-fork-surfaces (Flutter vs Go).

## Architecture

- Thread UI files: `lib/widgets/thread_selector.dart`, `lib/services/thread_service.dart`, mount in `lib/features/chat/chat_view.dart:7,183-184`, status-bar provider `lib/widgets/status_bar.dart:51-58,147-156`, comments in `lib/core/shortcuts.dart:69` and `lib/features/home/gui_shell.dart:376`; tests under `ui/flutter_ui/test/`.
- Fork action: `lib/services/sdk_client.dart` gains `forkSession`; `lib/services/session_notifier.dart` gains a `forkSession` notifier method; a dialog `lib/dialogs/fork_thread_dialog.dart`; bubble menu in `lib/features/chat/chat_message_bubble.dart`; row menu in `lib/features/home/widgets/session_column.dart:1482-1568` (`_openSessionMenu`).
- Session switching pattern: `ref.read(activeSessionProvider.notifier).state = session;` (see lib/features/chat/chat_input.dart:848).
- Lineage: `Session.parentSessionId/parentKind/parentMessageId` (lib/models/api_models.dart:740-742), `Session.leafMessageId` (api_models.dart:735), `Session.title`.

## Interface Contracts

### C5: GUI fork action + lineage label

```
// lib/services/sdk_client.dart
Future<Session> forkSession(String sessionId, int fromMessageId, {String? name})
// POST /api/v1/sessions/$sessionId/fork  body {"from_message_id": fromMessageId, "name": name ?? ""}  -> 201 Session

// lib/services/session_notifier.dart
Future<Session?> forkSession(String sessionId, int fromMessageId, {String? name})
// calls sdkClient.forkSession, prepends/appends the new session to state, refreshes the list

// Bubble menu: enabled only when int.tryParse(message.id) != null
// Row menu: from_message_id = session.leafMessageId (disabled when null)
// Dialog default name: "fork of <session.title>"
// After fork: activeSessionProvider.state = newSession (navigate to the fork)
// Status bar: session.parentKind == "fork" -> "fork of <parentTitle>" (parent resolved from loaded session list by parentSessionId)
```

### C7 (partial): thread UI removal in GUI

```
// deleted: thread_selector.dart, thread_service.dart, sessionBranchProvider + label, thread imports/comments
// grep: "thread" (case-insensitive) in ui/flutter_ui/lib must match only unrelated comments (verify zero thread UI refs)
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gui-fork-tests.md | leaf (gate) | none | 50K | A |
| 01 | 01-remove-thread-ui.md | leaf | 00T | 45K | B |
| 02 | 02-fork-thread-actions.md | leaf | 01 | 60K | C |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T first (Flutter widget tests RED on missing fork entries and on thread UI presence assertions). Validate; commit; TESTS_VALIDATED.

### Phase 1: 01-remove-thread-ui, review, commit.

### Phase 2: 02-fork-thread-actions (shares status_bar.dart with 01 - serial), review, commit.

### Phase 3: Integration Review

Run `flutter test`; verify C5; report COMPLETE.

## Review Checklist

- [ ] All tasks from each leaf implemented
- [ ] C5 satisfied
- [ ] Gate tests GREEN; gate-test diff empty
- [ ] No hardcoded hex colors (AppPalette roles)
- [ ] Thread UI grep-zero; dart format clean
- [ ] No debug artifacts; no line-number corruption

## Coding Conventions

- Dart/Flutter: `dart format`; riverpod `ConsumerWidget`/`ConsumerStatefulWidget`; theme via AppPalette roles; dialogs mirror `lib/dialogs/rename_session_dialog.dart`.
- Tests: widget tests under `ui/flutter_ui/test/` (test/widgets, test/features); e2e Dart tests under `ui/flutter_ui/test/e2e` only if touched.
- Keep the public API minimal; reuse `activeSessionProvider` for navigation.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R2 | "replace the session 'thread' UI surface with a 'fork thread' option" | 01, 02 | widget tests |
| R6 | ruling 3a | 02 | widget tests |
| R7 | ruling 4a | 02 | status_bar widget test |
| R11 | ruling 8a | 00T | gate tests |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gui-fork-tests | REVIEWED | 1 | Gate validated 2026-12-30: 5 RED fork gates remain after removal leaf. |
| 01-remove-thread-ui | REVIEWED | 1 | Committed 6cf77d3b8. |
| 02-fork-thread-actions | REVIEWED | 1 | Reviewed + committed 36a6e64d7: sdk/notifier forkSession, fork_thread_dialog, bubble + row menu fork thread, status-bar fork-of label, HermeticSdkClient override; non-gate QA count 4->5. flutter test full suite GREEN (1910 pass); analyze 1 pre-existing info. |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|------------|----------|-----------------|
| 00T-gui-fork-tests | 20m | 70 | full | `flutter test` (~5m) |
| 01-remove-thread-ui | 20m | 80 | low | none |
| 02-fork-thread-actions | 25m | 120 | full | none |

Dispatch policy: serial in this branch (status_bar.dart shared); review before the next dispatch.

## Integration Test Plan

1. `cd ui/flutter_ui && flutter test`
2. `rg -n -i "thread_selector|thread_service|sessionBranchProvider|ThreadService" ui/flutter_ui/lib` -> zero
3. `cd ui/flutter_ui && flutter analyze`

## Test Gate

Test leaves: 00T-gui-fork-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F7 | Bubble menu fork (persisted id) | 00T | widget test fork_thread_bubble_menu_test.dart | n/a | PENDING |
| F7 | Row menu fork at leaf | 00T | widget test fork_thread_row_menu_test.dart | n/a | PENDING |
| F7 | Unpersisted bubble disabled | 00T | widget test | n/a | PENDING |
| F7 | Lineage label | 00T | status_bar widget test | n/a | PENDING |
| F7 | Thread UI absent | 00T | grep/test absence | n/a | PENDING |

## Notes

- The GUI session model already carries lineage fields; no model change needed.
- `session_column.dart` row menu is `_openSessionMenu` at ~1482-1568; add the fork item there and handle `case 'fork'`.
- Message bubble has no existing context menu (search found none); add a `GestureDetector` (onSecondaryTap/long-press) wrapping the bubble body with `showMenu`.
- Do not add `fork thread` to the thread_selector (deleted) - it lives on bubbles and session rows.
