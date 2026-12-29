# Flutter UI layout polish - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 6 documents (2 test-gate leaves, 4 implementation leaves)
- **Scope:** Fix five owner-reported Flutter GUI layout defects in the chat surface, the right drawer, and the sessions sidebar header.

## Goal

The meept Flutter GUI has five reported layout defects. This tree fixes all of
them in one campaign: the chat reading column leaves a blank strip beside the
drawer, the text entry no longer grows with pasted content, the mode controls
are wide and unhoverable, the right drawer has no outward collapse handle and
its hover strip covers the composer, and the sessions sidebar header stacks six
rows of filters. The owner picked two mockups as layout specs:
`sketches/composer-modes/01-icon-rail-2-spec.html` (or the closest verified
revision present) and
`sketches/session-sidebar-top/01-progressive-disclosure-2-three-lanes.html`.

## Architecture

All changes are Flutter/Dart in `ui/flutter_ui/lib`. Four leaves own disjoint
files: the message list column, the composer, the shell/drawer strips, and the
session column. No new packages, no Go changes. Tests live beside the widgets in
`ui/flutter_ui/test`. Gate tests are written first and must be RED against
current code.

## Interface Contracts

### C1: conversation column geometry

```
// ui/flutter_ui/lib/features/chat/chat_message_list.dart
// The column fills the centre pane width minus the same 16px inset the composer uses.
// NO fractional width (kChatColumnFraction is removed or unused).
// ValueKey('conversation-column') stays on the column widget.
// Owner: 01-chat-column.md
// Consumers: 00T-gate-chat-tests.md (test/e2e/gui_conversation_test.dart)
```

### C2: composer mode controls

```
// ui/flutter_ui/lib/features/chat/chat_input.dart
// Three icon buttons stacked vertically, top-aligned with the entry, hit box 30x30,
// 4px vertical gap, icon size 14-16px, each wrapped in Tooltip.
// Required widget keys: 'composer-steer', 'composer-verbose', 'composer-tts'.
// Required semantics labels: 'steer', 'verbose: <quiet|normal|verbose>', 'tts'.
// Default entry maxLines = 16; expanded mode still available from the caret, clamped to pane height.
// Owner: 02-composer-icon-rail.md
// Consumers: 00T-gate-chat-tests.md
```

### C3: shell collapse strips

```
// ui/flutter_ui/lib/features/home/gui_shell.dart
// _ReopenStrip: visualWidth = 12, hitWidth = 22 (slack 10 placed AWAY from the centre pane).
// New right-drawer collapse strip key 'context-drawer-collapse', icon chevron_left,
// placed at left: 0 inside the drawer slot (gui_shell.dart drawer slot), hit width 22.
// Existing keys 'context-drawer-reopen' and 'session-column-collapse' stay.
// No strip rect may intersect the composer rect or any 'composer-*' control rect.
// Owner: 03-drawer-collapse.md
// Consumers: 00T-gate-shell-sidebar-tests.md
```

### C4: session sidebar header

```
// ui/flutter_ui/lib/features/home/widgets/session_column.dart
// Header rows: tabs row (sessions|collections) + one compact filter row.
// Count badge removed. Keys: 'session-filter-button' opens a popover holding
// status (all|active|needs review), origin, and grouping (identity feed|three lanes|project only).
// Lane tab row key 'session-lane-tabs' renders ONLY when grouping == three lanes,
// with tab keys 'session-lane-projects', 'session-lane-employees', 'session-lane-agents'.
// Lane selection persists through kSessionColumnLanePref (now written on change).
// Owner: 04-sidebar-header.md
// Consumers: 00T-gate-shell-sidebar-tests.md
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-chat-tests.md | leaf (test gate) | none | 45K | A |
| 00U | 00T-gate-shell-sidebar-tests.md | leaf (test gate) | none | 45K | A |
| 01 | 01-chat-column.md | leaf | 00T | 30K | B |
| 02 | 02-composer-icon-rail.md | leaf | 00T | 55K | B |
| 03 | 03-drawer-collapse.md | leaf | 00U | 40K | B |
| 04 | 04-sidebar-header.md | leaf | 00U | 55K | B |

Same-letter children have no inter-dependencies and dispatch together. Group B
leaves own disjoint write sets: 01 = chat_message_list.dart, 02 =
chat_input.dart, 03 = gui_shell.dart + context_drawer.dart, 04 =
session_column.dart. Verify the disjointness before dispatch (rule 47).

## Dispatch Protocol

For each concurrency group, in dependency order. Full recipe: skill
`hierarchical-plan-execution`.

### Phase 0: Test Gate (code branches, before ANY implementation dispatch)

Dispatch 00T and 00U first: tests only, fail RED against the current code.
Validate in-session (never delegate review) against the Test Gate matrix;
apply the delta protocol; run `dart format` on each touched test file; commit
gate tests; set children to TESTS_VALIDATED. Then implementation may dispatch.
See references/tests-first-gate.md.

### Phase 1: Dispatch Concurrency Group A (gate tests)

Both gate leaves at once: goal names the leaf path; context carries the leaf
text, the contracts C1-C4, the conventions, and the exact verify command
`cd ui/flutter_ui && flutter test --no-pub <test files>`. Include the no-commit,
no-git-add, no-read-back rules. Gate leaves may edit only their named test files.

### Phase 2: Dispatch Concurrency Group B (implementation)

After gate validation and commit, dispatch 01, 02, 03, 04 in one
`delegate_task` call. Each brief carries its leaf text, C1-C4, the layout spec
path, the do-not-edit-gate-tests rule, and the verify command for its own test
files. Implementation leaves edit only their lib files.

### Phase 3: Review and Commit Each Child

Review in-session (the main model - never a delegated reviewer). Check the leaf
spec, contracts, Review Checklist; run the leaf's test files; gate-test diff
must be empty. Pass: commit + status REVIEWED. Gaps: re-dispatch with findings,
max 3 cycles, then escalate.

### Phase 4: Integration Review

After ALL children REVIEWED: run `flutter analyze --no-pub` (must be zero) and
the full `flutter test --no-pub` in the worktree; confirm no file overlap
between leaves; commit the docs regen only if generated docs changed. Pass: set
children COMPLETE, report COMPLETE.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (keys, sizes, signatures)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
      (any such diff = automatic NEEDS_FIXES)
- [ ] Tests written and passing (TDD followed)
- [ ] Code follows project conventions
- [ ] No scope creep; no obvious bugs or security issues
- [ ] No debug artifacts (print debugging, TODOs, placeholders,
      commented-out code)
- [ ] No line-number corruption (`     N|` prefixes) in source files

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language/Framework:** Dart, Flutter (package `meept_ui`, `ui/flutter_ui`).
- **Strings:** lowercase UI labels; hyphens, never em-dashes.
- **Theme:** use `CyberpunkColors.active` roles only; no raw hex, no `Colors.*`.
- **Keys:** `ValueKey('kebab-case')` for anything a test measures.
- **A11y:** every mouse affordance has Semantics (button, label, toggled) and a
  keyboard focus path; tooltip via `Tooltip(excludeFromSemantics: true)`.
- **Testing:** widget tests under `ui/flutter_ui/test`; measure with
  `tester.getRect`/`getSize`; no full-suite runs inside a leaf.
- **Formatting:** `dart format` on every changed Dart file before reporting.
- **Analysis:** `flutter analyze --no-pub` scoped to touched files is clean.

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element (leaf/task/contract) | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | "session chat scrollbar has whitespace between the side of the chat pane and the edge of the drawer. this should be removed." | 01-chat-column.md T1 / C1 | gui_conversation_test.dart full-width column test |
| R2 | "the auto-expansion of the text entry area doesn't work anymore. It should be able to automatically expand at least 15+ lines automatically based on the content in it. There is excessive whitespace above the text entry area. This should scale with the text box." | 02-composer-icon-rail.md T1, T2 / C2 | chat_input_test.dart maxLines 16 + composer height tests |
| R3 | "the steer/verbose/tts buttons ... should be small and unobtrusive and stacked vertically" + owner pick "composer-modes: use the icon rail" | 02-composer-icon-rail.md T1 / C2 | chat_input_test.dart icon-key + 30x30 + top-align tests |
| R4 | "the right drawer should have a collapse button on its outward perimeter like the left drawer on sessions. The width of this collapse area should be about half what it is now, and should not bleed over into the text entry area" | 03-drawer-collapse.md T1, T2 / C3 | fix_shell_sessions_test.dart strip width + no-overlap tests |
| R5 | "the steer/verbose/tts buttons should have mouseover tooltips." | 02-composer-icon-rail.md T1 / C2 | chat_input_test.dart Tooltip tests |
| R6 | "explain what the 'tts' button does to me, it may be extraneous." (answered in chat; ruling: keep feature, keep the icon in the rail) | 02-composer-icon-rail.md T1 (tts icon stays); two-store divergence DEFERRED to a GitHub issue | chat_input_test.dart tts key present |
| R7 | "remove the session count from the find/new session/new collection row in the session drawer" | 04-sidebar-header.md T1 / C4 | session_column_hierarchy_test.dart no-badge test |
| R8 | "Create a number of different mockups ... the top of the session sidebar has gotten very noisy" + owner pick "progressive disclosure, with a variation: when 'three lanes' is selected, present 3 tabs underneath" | 04-sidebar-header.md T2, T3 / C4 | session_column_hierarchy_test.dart filter popover + lane-tab tests |
| R9 | "create a hierarchial plan for our changes and then implement it." | master.md + all leaves | tracking table COMPLETE |

Rule (canon C1-Trace): every user requirement maps to a plan element that integrates it. DEFERRED rows name where the work goes. Silent omission is a defect.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-chat-tests | TESTS_VALIDATED | 1 | RED confirmed in worktree: column width, icon rail keys, maxLines 16 (5 failures) |
| 00T-gate-shell-sidebar-tests | TESTS_VALIDATED | 1 | RED confirmed in worktree: strip widths 22, drawer collapse key, C4 header (11 failures) |
| 01-chat-column | REVIEWED | 1 | full-width column; gate green; 1765-test suite green |
| 02-composer-icon-rail | REVIEWED | 1 | 30x30 rail + tooltips + maxLines 16; expanded clamp via MediaQuery viewport height |
| 03-drawer-collapse | REVIEWED | 1 | 22/12 strips; context-drawer-collapse strip; reopen strips bounded to 120px top handle so they clear the composer |
| 04-sidebar-header | REVIEWED | 1 | 2-row header + filter popover + conditional lane tabs; lane pref persisted; header 62.5px |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until the branch's
test-gate leaves reach TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-gate-chat-tests | 20m | 80 | full | none |
| 00T-gate-shell-sidebar-tests | 20m | 80 | full | none |
| 01-chat-column | 12m | 50 | full | none |
| 02-composer-icon-rail | 25m | 110 | full | none |
| 03-drawer-collapse | 18m | 80 | full | none |
| 04-sidebar-header | 25m | 120 | full | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves. Full-suite
`flutter test --no-pub` is a declared orchestrator-only gate (5-15 min), never
inside a leaf.

## Integration Test Plan

Commands in the worktree, expected output:

```
cd ui/flutter_ui && flutter analyze --no-pub      # "No issues found!"
cd ui/flutter_ui && flutter test --no-pub test/e2e/gui_conversation_test.dart \
  test/features/chat/chat_input_test.dart test/qa/fix_shell_sessions_test.dart \
  test/qa/shell_navigation_qa_test.dart test/features/home/session_column_hierarchy_test.dart \
  test/features/home/session_column_wave_a_test.dart   # all pass
cd ui/flutter_ui && flutter test --no-pub          # full suite passes
```

Cross-boundary check: R4's no-overlap test measures the composer controls
(C2 keys) against the strip rects (C3); R1's column width equals pane width
minus the composer's 16px insets.

## Test Gate

Test leaves: 00T-gate-chat-tests.md, 00T-gate-shell-sidebar-tests.md -
dispatched in Phase 0, validated by the control agent (orchestrator, in-session).

| # | Feature (from plan) | Source (leaf/spec section) | Unit tests | E2E tests | Status |
|---|---------------------|----------------------------|-----------|-----------|--------|
| F1 | full-width chat column | 01-chat-column.md T1 | chat_message_list test | gui_conversation_test.dart: column width == pane width, left == pane left | PENDING |
| F2 | entry auto-expand to 16 lines | 02-composer-icon-rail.md T1 | chat_input_test.dart: maxLines 16 at rest | n/a (widget test only) | PENDING |
| F3 | icon rail controls 30x30 top-aligned | 02-composer-icon-rail.md T2 | chat_input_test.dart: keys, size, top alignment, composer height | n/a | PENDING |
| F4 | tooltips on mode controls | 02-composer-icon-rail.md T3 | chat_input_test.dart: Tooltip.message per control | n/a | PENDING |
| F5 | drawer strips 22px and no composer overlap | 03-drawer-collapse.md T1,T2 | fix_shell_sessions_test.dart: widths, key, rect non-intersection | n/a | PENDING |
| F6 | sidebar header compact, no count badge | 04-sidebar-header.md T1,T2 | session_column_hierarchy_test.dart, wave_a | n/a | PENDING |
| F7 | three-lane tab row conditional | 04-sidebar-header.md T3 | session_column_hierarchy_test.dart | n/a | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: none yet

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda (dated, appended to the dispatch brief). Never edit a
dispatched leaf document mid-execution.

## Open Questions

Owner rulings received in chat on 2026-12-29:
- Composer controls: icon rail (variation 01).
- Sidebar header: progressive disclosure (variation 01) plus 3 lane tabs under
  the header when grouping is three lanes.
- tts: explanation delivered; chip stays as the third icon. Two-store divergence
  (SharedPreferences vs client.json5) DEFERRED, file as GitHub issue.
- Caret mode: kept as a secondary control; default auto-expand is 16 lines.
- Right drawer: keep the header `>` and add the outward edge strip.

## Notes

- Errata (2026-12-29, orchestrator):
  - Gate repair: `test/qa/fix_shell_sessions_test.dart` C3 non-overlap test now
    passes `stubDrawer: false` (the stub drawer carried no `drawer-close`);
    no assertions changed.
  - Gate repair: the C4 header-height test measures tabs row top to filter row
    bottom (it previously measured to the first session row, which includes the
    56px project group header); the <=64 assertion is unchanged.
  - Deviation: `_ReopenStrip` reopen handles (column and drawer) are bounded to
    a 120px top handle (`reopenHeight`) so the 22px hit strip at the window
    edge clears the composer band; the full-height strip overlapped the
    composer rect.
  - Deviation: the new `context-drawer-collapse` icon is `Icons.chevron_right`
    (master C3 text said chevron_left; leaf 03 table wins - it points outward
    into the drawer).
  - Deviation: expanded-mode line clamp uses `MediaQuery.sizeOf(...).height`
    minus shell/composer chrome (ChatInput has unbounded height in the ChatView
    column, so LayoutBuilder constraints cannot be used).
  - Pre-existing base break fixed in the gate commit: `test/support/hermetic_sdk_client.dart`
    `createCollection` stub lacked the `automationIds` named param added by
    gh-541; it blocked every test importing qa_helpers.

- Existing pins that MUST be rewritten by the gate leaves:
  `test/e2e/gui_conversation_test.dart` (0.84 ratio), `test/features/chat/chat_input_test.dart`
  (maxLines 8, chip gap 18, 44px chip box), `test/qa/fix_shell_sessions_test.dart`
  (strip widths 44), `test/qa/shell_navigation_qa_test.dart` (strip loops),
  `test/features/home/session_column_wave_a_test.dart` (44px tap target).
