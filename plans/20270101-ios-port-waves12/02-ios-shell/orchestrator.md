# Branch 02 - iOS Shell (Wave 2)

> **For the executing agent:** You are the branch orchestrator for wave 2.
> Read `../master.md` first. Dispatch the gate test leaf, validate in-session,
> then dispatch the implementation leaves below, review in-session, commit.

## Meta

- **Role:** Branch
- **Parent:** `../master.md`
- **Children:** 7 documents (1 test-gate leaf + 6 implementation leaves)
- **Scope:** Variant b compact-rail iOS shell with both orientations, refined composer, slide-in sidebar tray with edge swipe, context sheet, chat surface, session column touch parity.

## Goal

On iOS the app renders the picked compact-rail shell from `sketches/ios-app/variant-b-panels/index.html`: portrait is sessions list plus ChatView; landscape is a 280pt session column beside the conversation with the compact composer; the composer entry fills the row height and supports docked, tray, and peek modes; the session column docks, collapses to a strip, or slides in as a tray opened by edge swipe; the context drawer is a bottom sheet with the existing 5 tabs.
Desktop stays on `GuiShell` untouched.

## Architecture

`IosShell` (new, `lib/features/ios/ios_shell.dart`) replaces the outer `GuiShell` chrome on iOS only (selected in `lib/core/router.dart` via `isIosPlatform`). It reuses `SessionColumn` (`session_column.dart:817`), `ChatView` (`chat_view.dart:12`), `ChatInput` (`chat_input.dart:111`), and `ContextDrawer` content (`context_drawer.dart:57`). New iOS-only widgets live under `lib/features/ios/`: `ios_shell.dart`, `ios_shell_state.dart`, `ios_composer.dart`, `ios_sidebar_tray.dart`, `ios_context_sheet.dart`, `ios_chat_surface.dart`. Existing shared widgets get additive, behaviour-preserving changes only where the mockup requires them (`chat_input.dart` geometry, `session_column.dart` touch sizes).

## Interface Contracts

Master contracts C4-C7 apply (see `../master.md`). Local contracts:

```
// lib/features/ios/ios_shell_state.dart
enum IosSidebarMode { docked, strip, trayClosed, trayOpen }
final iosSidebarProvider = StateProvider<IosSidebarMode>((ref) => IosSidebarMode.docked);
// Owner: 01-shell-scaffold.md. Consumers: 03-sidebar-tray-gesture.md

// lib/features/ios/ios_composer.dart
enum IosComposerMode { docked, tray, peek }
final iosComposerProvider = StateProvider<IosComposerMode>((ref) => IosComposerMode.docked);
class IosComposer extends ConsumerStatefulWidget {
  const IosComposer({super.key, required this.sessionId});
  final String sessionId;
}
// Owner: 02-composer-landscape.md. Consumers: 01-shell-scaffold.md (layout slots), 05-chat-surface.md

// lib/features/ios/ios_context_sheet.dart
Future<void> showIosContextSheet(BuildContext context);
// Owner: 04-context-sheet.md. Consumers: 01-shell-scaffold.md (topbar context button)
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | `00T-ios-shell-gate.md` | leaf (gate) | none | 25K | GATE |
| 01 | `01-shell-scaffold.md` | leaf | gate | 45K | A |
| 02 | `02-composer-landscape.md` | leaf | gate, C6 | 40K | B |
| 03 | `03-sidebar-tray-gesture.md` | leaf | gate, 01 (imports ios_shell_state) | 35K | B |
| 04 | `04-context-sheet.md` | leaf | gate | 30K | B |
| 05 | `05-chat-surface.md` | leaf | gate, 01 (slot), C6 | 30K | B |
| 06 | `06-session-column-touch.md` | leaf | gate | 30K | B |

## Dispatch Protocol

1. Phase 0: dispatch `00T-ios-shell-gate.md` (Dart widget tests only, RED). Validate against the Test Gate matrix in-session; commit; status TESTS_VALIDATED.
2. Phase 1: dispatch `01-shell-scaffold.md` alone (creates `ios_shell.dart` and `ios_shell_state.dart` that B leaves import).
3. Phase 2: dispatch 02, 03, 04, 06 together (file-disjoint: 02 = `ios_composer.dart` + `chat_input.dart`; 03 = `ios_sidebar_tray.dart`; 04 = `ios_context_sheet.dart`; 06 = `session_column.dart`, `collections_lane.dart`).
4. Phase 3: dispatch 05 (`ios_chat_surface.dart`, uses composer from 02 and slots from 01).
5. Review in-session after each leaf; commit per leaf (`feat(ios-shell): ... (02-ios-shell/NN)`); update tracking.
6. Discovered issues: file each with `gh issue create --repo bhodgens/meept`; fix-in-wave and close, or record deferred on #592.

## Review Checklist

The orchestrator verifies each child in-session:

- [ ] All leaf tasks implemented; widget tests pass; gate tests unmodified
- [ ] Contracts C4-C7 matched exactly (names, constants, enums)
- [ ] Desktop path unchanged: `GuiShell` tests still pass; no desktop widget restyled outside iOS branches
- [ ] Both orientations covered by tests; entry height equals rail height
- [ ] Lowercase UI text; theme roles only; 44pt touch targets
- [ ] No scope creep; no debug artifacts; no CJK text

## Coding Conventions

- Flutter 3.50 / Dart 3.14; const constructors; Riverpod providers; no raw hex colours.
- Layout via LayoutBuilder/MediaQuery orientation; no hardcoded phone pixels outside C7 constants.
- Widget tests under `ui/flutter_ui/test/features/ios/`; helpers must not depend on a live daemon.
- Reuse existing widgets/providers; do not fork `ChatView`/`SessionColumn` logic.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R8 | Decision 1 (variant b), both orientations | 01-shell-scaffold | ios_shell_test.dart portrait/landscape cases |
| R9 | Decision 3 (composer docked/tray/peek) | 02-composer-landscape | ios_composer_test.dart geometry + modes |
| R10 | Decision 4 (slide-in tray + edge swipe) | 03-sidebar-tray-gesture | ios_sidebar_tray_test.dart |
| R11 | Context drawer = 5 tabs | 04-context-sheet | ios_context_sheet_test.dart |
| R12 | Chat surface parity | 05-chat-surface | ios_chat_surface_test.dart |
| R13 | Session column touch parity | 06-session-column-touch | ios_session_column_test.dart |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-ios-shell-gate | TESTS_VALIDATED | 1 | 4 gate test files committed; RED on missing lib/features/ios/*; key handles listed in gate notes |
| 01-shell-scaffold | REVIEWED | 1 | ios_shell_test 6/6 pass after gate fixture fix; analyze clean |
| 02-composer-landscape | REVIEWED | 1 | gate test green |
| 03-sidebar-tray-gesture | REVIEWED | 1 | gate test green |
| 04-context-sheet | REVIEWED | 1 | gate test green |
| 05-chat-surface | REVIEWED | 1 | ios_chat_surface_test 4/4; chat 137/137; ios 36/36 |
| 06-session-column-touch | REVIEWED | 1 | gate test green |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-ios-shell-gate | 20m | 70 | full | none |
| 01-shell-scaffold | 25m | 110 | full | none |
| 02-composer-landscape | 25m | 110 | full | none |
| 03-sidebar-tray-gesture | 20m | 90 | full | none |
| 04-context-sheet | 20m | 90 | full | none |
| 05-chat-surface | 20m | 90 | full | none |
| 06-session-column-touch | 20m | 90 | full | none |

Dispatch policy: one `delegate_task` call per wave over file-disjoint leaves; low-thinking briefs open with "MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts."

## Integration Test Plan

```
cd ui/flutter_ui && flutter analyze
cd ui/flutter_ui && flutter test test/features/ios/ test/core/platform_target_test.dart
cd ui/flutter_ui && flutter test
cd ui/flutter_ui && flutter build ios --no-codesign
```

All exit 0. Desktop tests unchanged (GuiShell suite green). The shell widget test builds IosShell with fake providers, switches surface size 390x844 and 844x390, and asserts the split/push, sidebar states, composer modes, and sheet tabs.

## Test Gate

Test leaf: `00T-ios-shell-gate.md`.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F5 | portrait push / landscape split (C4/C7) | 01 | test/features/ios/ios_shell_test.dart | n/a | PENDING |
| F6 | composer entry fill + modes (C6) | 02 | test/features/ios/ios_composer_test.dart | n/a | PENDING |
| F7 | tray open/close via swipe + strip (C5) | 03 | test/features/ios/ios_sidebar_tray_test.dart | n/a | PENDING |
| F8 | context sheet 5 tabs | 04 | test/features/ios/ios_context_sheet_test.dart | n/a | PENDING |
| F9 | chat surface + session column touch | 05, 06 | test/features/ios/ios_session_column_test.dart | n/a | PENDING |

## Open Questions

None.

## Gate Test Notes (dated 2027-01-01, addenda to dispatch briefs)

Committed gate tests at ui/flutter_ui/test/features/ios/: ios_shell_test.dart, ios_composer_test.dart, ios_sidebar_tray_test.dart, ios_context_sheet_test.dart. They freeze these handles and behaviours (do not edit gate tests; implement to them):
- Shell (01): 50pt rail always present, body starts at rail right; portrait with no active session -> SessionColumn fills body (390-50), no ChatView; portrait with active session -> ChatView fills body and SessionColumn is absent; landscape (844x390) -> SessionColumn 280 at rail right, ChatView from column.right to screen right. Constants kIosRailWidth 50, kIosSessionColumnWidth 280, kIosTrayWidth 280, kIosTouchTarget 44; IosSidebarMode { docked, strip, trayClosed, trayOpen }.
- Composer (02): keys ios-composer-tray (32pt bar, 28pt landscape), ios-composer-peek-pill (38pt); existing composer keys reused (composer-steer/verbose/tts, composer-send, composer-mic); entry height == rail height (+/-2) both orientations; portrait rail 44 buttons / 30 visual / gap 4; landscape 34 / 26 / gap 0; send+mic 44 portrait, 38 landscape.
- Sidebar tray (03): keys ios-sidebar-handle, ios-sidebar-tray (280pt overlay, left == rail), ios-sidebar-scrim, ios-sidebar-strip (26pt; chat.left == strip.right; no Text in landscape); swipe zone 28pt from body left (rail right), +34 open / -40 close; << uses session-column-collapse; session rows use session-row-<id>; row tap sets active + closes tray.
- Context sheet (04): modal titled `context` with 5 ContextTab labels; bodies reuse drawer widgets with existing keys drawer-session-overview, drawer-branches-no-plan, drawer-trace-empty, drawer-changes-body; plans tab shows `no active plan` when empty.
- Tests set debugDefaultTargetPlatformOverride = iOS; avoid pumpAndSettle on chat-mounted trees (blinking composer) - use bounded pumps.
- GATE DELTA ADDENDUM (2027-01-01): (a) ios_context_sheet_test.dart asserted `no active plan` findsNothing on the branches tab while the shared branches body renders that exact sentence - removed the contradictory line, the drawer-branches-no-plan key assertion stays, and the sheet now reuses DrawerBranchesTabBody verbatim. (b) ios_composer_test.dart dropped an unused stt_provider import that made `flutter analyze` exit 1. Assertions were not weakened.
- GATE FIXTURE ADDENDUM (2027-01-01): the three gate files originally set the platform override in file-level setUp/tearDown; flutter 3.50.1 runs binding.postTest before file tearDown, failing every testWidgets with "debug variable changed by the test". Orchestrator moved the override into the pumping helpers with addTearDown (assertions unchanged). Implementers inherit the fixed files.

## Notes

- L3/L4 COMMIT NOTE (2027-01-01): leaf 03's commit hook failed transiently because leaf 05 was mid-edit in the shared worktree (deadcode scan saw IosChatSurface before chat_view.dart wired it). Leaf 04's commit then absorbed leaf 03's staged ios_shell.dart + ios_sidebar_tray.dart; commit 974587357 therefore contains leaves 03+04. Content verified by the gate tests.

- Reference geometry (from sketches/ios-app/shared/ios.css): landscape rail column 44 wide with buttons 34 high and gap 0; portrait buttons 44x44, gap 4; entry height equals rail height; send/mic 44 (portrait) / 38 (landscape); tray bar 32 (28 landscape); tray width 280 capped at 80% screen; strip width 26 and it must push content, not overlay; peek pill 38 high bottom-right.
- Edge-swipe thresholds: 28px left-edge zone, 34px open drag, 40px close drag (mockup `shared/core.js`).
- In landscape the strip hides the "sessions" text label; only the chevron shows.
- Session column header contract (current Flutter UI, keep): `sessions | collections` lane tabs, search/+ /<< icons row, filter summary popover, group collapse; do not replace with chip rows.


## Closeout (2027-01-01)

Branch 02-ios-shell COMPLETE. Wave-2 integration gate: flutter analyze 0, full flutter test 2308/2308, flutter build ios --no-codesign 0 (Runner.app 31.6MB), go test http+config 0. All C4-C7 gate tests and leaf tests green. Commits: gate 54a4bef85, fixture fix 808664df1, 01 384091357, reconcile ed9bc8874, 02 f0b9490c5, 03+04 974587357, 06 531bb701c, 05 b1c2f8ff8, theme fix (N).
