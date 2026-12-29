# Shell and sidebar gate tests - Test Gate Leaf

> **For the implementing agent:** You are the implementer for this TEST-GATE
> leaf. Write tests ONLY; do not change product code. Every new or changed
> assertion must fail RED against the current code for a missing-implementation
> reason (record the failure line). Do NOT run git add or git commit. Explore
> with search_files or grep; after writing a file do not read it back. Report
> the files touched and the RED output lines.

## Meta

- **Parent:** ../master.md
- **Scope:** Rewrite and add the shell/sidebar tests that pin contracts C3 and C4.
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A
- **Audit references:** R4, R7, R8

## Goal

Pin the new shell and sidebar header contracts as failing tests: collapse
strips 22px wide with a new right-drawer collapse strip and zero composer
overlap, and a session header without the count badge that carries one filter
popover plus a conditional three-lane tab row.

## Context

- Repo: /Users/caimlas/git/meept/ui/flutter_ui (Flutter, package meept_ui).
- Tests run with `flutter test --no-pub <file>` from ui/flutter_ui.
- Gate tests are FROZEN once the orchestrator validates them.

## Verified Anchors

- test/qa/fix_shell_sessions_test.dart:413-449 - drawer close size, session-column-collapse strip 44/18, reopen strip 44/18, tap toggles.
- test/qa/shell_navigation_qa_test.dart:255-300,467-515,930-936 - strip finders and collapse/reopen flows.
- test/e2e/gui_shell_grid_test.dart:180-215,262-300 - reopen strip counts.
- test/features/home/session_column_hierarchy_test.dart:383-413 - collapse control tests.
- test/features/home/session_column_wave_a_test.dart:1077-1130 - 44px tap targets incl. `session-search`, min fontSize 11.
- lib/features/home/gui_shell.dart:415-470,884-938 - strips, `visualWidth 18`, `hitWidth 44`, slack placement.
- lib/features/home/widgets/session_column.dart:1436-1790 - header rows, badge 1472-1482, Spacer 1483, collapse 1519-1541, pills, origin, grouping, lane tabs.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// Tests pin these exact expectations (contracts C3 and C4):
// C3: _ReopenStrip visual width 12, hit width 22.
//     key 'session-column-collapse' rect sits inside the column (rect.right <= kRailWidthExpanded + kContextColumnWidth).
//     When drawer is open: key 'context-drawer-collapse' exists, width 22, left == drawer left edge.
//     No strip rect (all 4 keys) intersects the composer rect or any 'composer-*' control rect.
// C4: no session count badge text in the header; key 'session-filter-button' exists and opens a popover
//     containing status / origin / grouping controls.
//     key 'session-lane-tabs' exists only when grouping == three lanes, with keys
//     'session-lane-projects', 'session-lane-employees', 'session-lane-agents'.
//     header height at rest <= 64px (tabs row + filter row, no lane row).
```

### What This Leaf Consumes

- C2 composer keys `composer-steer`, `composer-verbose`, `composer-tts` for the non-overlap assertion (measure by key; if a key is absent the test may measure the composer rect only).
- C3 shell strips; C4 sidebar header keys.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Rewrite strip width pins to 22 hit / 12 visual and add the drawer collapse strip + no-overlap checks | Modify: test/qa/fix_shell_sessions_test.dart:413-449 | `flutter test --no-pub test/qa/fix_shell_sessions_test.dart` | strip width is 44; no context-drawer-collapse key | all strip widths 22, key exists, zero rect intersections | Given the shell at 1440x900 with the drawer open; When it renders; Then the strips are 22 wide, the drawer collapse strip sits at the drawer left edge, and no strip rect intersects the composer |
| T2 | Update shell navigation strip tests to the 22px geometry | Modify: test/qa/shell_navigation_qa_test.dart:255-300,467-515,930-936 | `flutter test --no-pub test/qa/shell_navigation_qa_test.dart` | width/offset pins assume 44 and left==rail+column | taps still toggle, offsets match C3 | Given a 1440x640 shell; When the collapse strip is tapped; Then the column closes and the reopen strip shows at the rail edge |
| T3 | Replace count-badge and header pins with the compact header contract | Modify: test/features/home/session_column_hierarchy_test.dart (header group), test/features/home/session_column_wave_a_test.dart:1077-1130 | `flutter test --no-pub test/features/home/session_column_hierarchy_test.dart test/features/home/session_column_wave_a_test.dart` | count badge text '50' renders today; no filter button key | no badge, filter button opens popover, header <= 64px | Given 50 sessions; When the column renders; Then no count badge text shows and the filter button opens a popover with status, origin and grouping |
| T4 | Add the three-lane condition test | Modify: test/features/home/session_column_hierarchy_test.dart | same command as T3 | no 'session-lane-tabs' widget exists | lane row appears only in three lanes mode | Given grouping identity feed; When grouping switches to three lanes; Then 'session-lane-tabs' with 3 lane keys appears; switching to project only hides it |

## Self-Verification Checklist

- [ ] All tasks implemented and tests run
- [ ] Every new/changed assertion is RED against current code (failure lines reported)
- [ ] No product code changed
- [ ] `dart format` run on touched test files
- [ ] `flutter analyze --no-pub` clean on touched files

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** RED failure lines (last 25 lines)
3. **Deviations:** none or list with rationale

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; assertions fail RED for the right reason
- [ ] Pins match contracts C3 and C4 exactly
- [ ] No product code changed; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Reuse the existing `_pumpColumn` helper in session_column_hierarchy_test.dart.
- Keep `expectMinTapTarget` checks for surviving keys ('session-search', 'session-new', 'session-column-collapse' still need >=44 hit area; the popover trigger also >=44).
- Strip rects: measure by the four keys 'session-column-collapse', 'session-column-reopen', 'context-drawer-reopen', 'context-drawer-collapse' using find.byKey and tester.getRect on each element found.
