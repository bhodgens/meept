# 00T — GUI rail shell test gate

## DISPATCH INSTRUCTION

Implementer: write tests ONLY. No implementation, no stubs beyond what makes the
test file compile against the contract, and every test must fail RED because the
symbols do not exist yet. Do NOT commit. Do NOT run `git add`. Report results.

## Meta

- Parent: `plans/20261219-gui-rail-shell/master.md` (root)
- Scope: the full test surface for this tree.
- Dependencies: none. This leaf blocks every implementation leaf.
- Estimated context: 45K.

## Goal

Pin every contract in this tree as failing tests before any implementation lands.

**Budget:** 30 min wall | 120 tool calls | thinking tier: full | gate exception:
`flutter test test/e2e` full tier run, ~4 min.

## Contract this gate pins

Read `master.md` sections GUI-C1 through GUI-C5 and quote the values verbatim in
the tests. Do not invent values. The seven route paths, the geometry numbers and
the banned `info` role are all literal in the master.

## Tasks

### 1. Navigation contract test

File: `ui/flutter_ui/test/e2e/gui_shell_test.dart`

- `TestGuiSectionOrder`: `GuiSection.values` has 7 members and their order is
  `[chat, sessions, plans, tasks, agents, overwatch, queue]`.
- `TestGuiSectionRoutes`: `kSectionRoutes` maps each section to exactly
  `/`, `/sessions`, `/plans`, `/tasks`, `/agents`, `/overwatch`, `/queue`.
- `TestHomeTabRemoved`: `flutter analyze` is the check, not a test — leave a
  code comment saying so. Do not write a test that imports `HomeTab`.
- `TestRouterRoutesIntact`: build the router, assert every path in
  `kSectionRoutes` resolves (`GoRouter.routeInformationProvider` or a
  `Navigator` pump), and that `/overwatch` still resolves.

Expected failure: `GuiSection` and `kSectionRoutes` do not exist.

### 2. Rail contract test

File: `ui/flutter_ui/test/e2e/gui_rail_test.dart`

- `TestRailHasSevenSections`: pump the new shell, find 7 rail entries.
- `TestRailEveryEntryHasVisibleLabel`: every rail entry renders its lowercase
  text label (`find.text('sessions')`, etc.). Icon-only entries fail.
- `TestRailToolsThenSettings`: the tools entry is immediately above the settings
  entry, and the settings entry routes to `/settings`.
- `TestRailTargetSize`: every rail entry has a tap target of at least 60x52.
- `TestRailBrandText`: the top bar renders `meept` and does NOT render `mp`.

Expected failure: `GuiShell`, `GuiRail`, `GuiTopBar` do not exist.

### 3. Conversation geometry test

File: `ui/flutter_ui/test/e2e/gui_conversation_test.dart`

- `TestComposerSpansCentrePane`: at a 1440x900 surface, the composer's width
  equals the centre pane's width within 1 logical pixel (R1).
- `TestConversationColumnIsEightyFourPercent`: the conversation column width is
  0.84 x centre pane width within 2 logical pixels at 1440, 1280 and 1024 (R2).
- `TestNoFixedWidthCap`: the conversation column is NOT constant across the three
  widths (a fixed 760 cap would make it constant).
- `TestSendButtonSize`: the send button measures 44x44.
- `TestChatHeaderIsNotFilledAccent`: the chat header's background is a surface
  role, not `primary` (R3: no saturated band).

Expected failure: shell and header widgets do not exist.

### 4. Theme law test

File: `ui/flutter_ui/test/e2e/gui_accent_law_test.dart`

- `TestNoInfoRoleInNewShell`: source scan of the seven new widget files finds no
  `CyberpunkColors.info` and no `AppPalette.info` usage (R3).
- `TestNoHexInNewFiles`: the same files contain zero `0x[0-9A-Fa-f]{8}` literals.
- Model the file list from `master.md` Architecture; skip a file that does not
  exist yet instead of failing on absence (the implementation leaves create them).

Expected failure: the file list resolves to the full set and `info` usage appears
in the drawn widgets.

### 5. Change card test

File: `ui/flutter_ui/test/e2e/gui_change_card_test.dart`

- `TestChangeCardAnatomy`: a `ChangeCardModel` with two options renders the kind
  tag, the question, the `why:` line, and both option rows with keys `A` and `B`.
- `TestChangeCardEmptyState`: the drawer changes tab with a zero count renders
  the empty text and zero cards.
- `TestChangeCardResolve`: tapping option `A` calls `onResolve('A')` exactly once.
- `TestChangeCardFromProvider`: the projection turns a 3-file pending set into a
  question of the exact shape `approve 3 changes in <dir>/` and a why line
  containing `3 files`.

Expected failure: `ChangeCard`, `ChangeCardModel` do not exist.

### 6. Session column test

File: `ui/flutter_ui/test/e2e/gui_session_column_test.dart`

- `TestSessionColumnProjectGroups`: sessions with two distinct projects render two
  group headers.
- `TestSessionColumnFilters`: the `needs review` filter shows only sessions with
  pending changes or claims.
- `TestSessionColumnSelectionUpdatesHeader`: selecting a session updates the top
  bar breadcrumb text.

Expected failure: `SessionColumn` does not exist.

### 7. Extend the existing no-hex guard

File: `ui/flutter_ui/test/e2e/overwatch_no_hex_test.dart` (edit, not new)

Add the seven new widget paths to the existing scan list so one guard covers the
whole shell. Do not weaken the existing overwatch assertions.

### 8. Legacy removal pins

File: `ui/flutter_ui/test/e2e/gui_legacy_removal_test.dart`

- `TestNoLayoutPreviewImports`: no file under `lib/` imports
  `main_layout_preview.dart` or any `layouts/layout_*` file.
- `TestNoGuiLayoutPref`: the string literals `toptabs` and `sidebar` appear
  nowhere under `lib/`.
- `TestNoSidebarShell`: `sidebar_home_screen.dart` does not exist.

Expected failure: all three currently fail.

### 9. Rail density pins (R10)

File: `ui/flutter_ui/test/e2e/gui_rail_test.dart` (same file as section 2)

- `TestRailCompactUnderShortWindow`: at a 1440x640 surface the rail is 44 wide
  and every entry is 44x44.
- `TestRailExpandedAtNormalHeight`: at 1440x900 the rail is 68 wide and items are
  60x52.
- `TestCompactRailKeepsAccessibleNames`: in compact mode every entry still
  exposes a `Semantics` label equal to its section name (a tooltip alone is not
  enough for a screen reader).

### 10. House variant pins (R9)

File: `ui/flutter_ui/test/theme/house_variant_test.dart`

- `TestHouseVariantRegistered`: `kTokensData` contains a `meept` variant with
  exactly 18 roles.
- `TestHouseVariantHasNoBlue`: parsing the `meept` roles yields no hex whose blue
  channel exceeds its red and green channels by more than 16, which excludes
  `#3399FF` and any near-blue.
- `TestHouseVariantMatchesCyberpunkExceptTwo`: every role equals `cyberpunk`'s
  value except `info` and `textMuted`.
- `TestDefaultVariantIsMeept`: with no stored theme, startup resolves
  `initialThemeName` to `meept`.

Go side is pinned by the existing suite and needs no new file:
`theme.TestVariantSet` must report 10 variants, and
`theme.TestNoHardcodedVariantLists` must stay green.

Expected failure: `meept` is absent from `kTokensData`, so all four fail.

## Interface Contract

This gate exposes nothing. It pins the contract for the implementation leaves and
must not introduce production symbols.

## Self-Verification Checklist

- [ ] `cd ui/flutter_ui && flutter analyze` — the gate tests compile-fail is
      not acceptable; the tests must fail at RUNTIME or on missing symbol, not
      by breaking analyze for unrelated files.
- [ ] `flutter test test/e2e` shows every new test RED, and shows the previously
      green suites still GREEN.
- [ ] Every test names the Req ID it pins (R1-R8) in a doc comment.
- [ ] No production file is created or modified except the no-hex guard edit.
- [ ] `dart format --set-exit-if-changed` clean on every new test file.

## Review Checklist

- [ ] Each test asserts a literal value from the master contract, not a
      re-computation.
- [ ] No test asserts implementation details (private widget names) that the
      leaves are free to choose.
- [ ] RED reasons are recorded per test in the report (which symbol is missing).
- [ ] Coverage matrix in the master Test Gate section is fully claimed.

## Do NOT commit

Write tests, run them, report. The orchestrator commits after review.
