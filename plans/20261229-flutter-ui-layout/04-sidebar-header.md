# Session sidebar header - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The failing gate tests ALREADY EXIST and are
> committed - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files - use
> search_files or grep. After writing a file, do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Replace the six-row session sidebar header with a two-row progressive-disclosure header: tabs row + compact filter row with one popover, and a conditional three-lane tab row.
- **Dependencies:** 00T-gate-shell-sidebar-tests.md
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Audit references:** R7, R8

## Goal

Owner picked progressive disclosure (variation 01) plus a variant: when grouping
is `three lanes`, show the three lane tabs in a row under the header. Remove the
session count badge, drop the `Spacer()`, put status/origin/grouping into one
popover behind a filter button, and persist the lane selection.

## Context

- Layout spec (verify it exists before starting): `sketches/session-sidebar-top/01-progressive-disclosure-2-three-lanes.html`.
- `ui/flutter_ui/lib/features/home/widgets/session_column.dart` owns the 288px column header.
- Tests pin the old header shape; do not edit them (gate owns them).

## Verified Anchors

- lib/features/home/widgets/session_column.dart:1076-1092 - status line, count arg, LoadBar
- lib/features/home/widgets/session_column.dart:1436-1543 - header container, tabs row, count badge 1472-1482, Spacer 1483, search/+ /collapse
- lib/features/home/widgets/session_column.dart:1549-1652 - status pills + origin popup
- lib/features/home/widgets/session_column.dart:1664-1739 - grouping label + popup
- lib/features/home/widgets/session_column.dart:1740-1782 - lane sub-tabs
- lib/features/home/widgets/session_column.dart:360-370 - kSessionColumnLanePref read
- lib/features/home/widgets/session_column.dart:983-990 - _selectViewLane
- lib/features/home/widgets/session_column.dart:832-845 - lane tab provider wiring
- lib/features/home/widgets/session_column.dart:1028,1041-1050 - filter + visible list
- lib/features/home/widgets/collections_lane.dart:38-123 - collections lane header (must stay intact)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/features/home/widgets/session_column.dart
// Row 1: tabs 'sessions' | 'collections' (unchanged behaviour).
// Row 2: Expanded filter button key 'session-filter-button' showing a one-line state summary,
//   then 'session-search' (>=44 hit), 'session-new' (+), 'session-column-collapse' (<<).
// Count badge removed. No Spacer in any header row.
// Filter popover holds: status (all|active|needs review), origin, grouping (identity feed|three lanes|project only).
// Row 3: key 'session-lane-tabs' ONLY when grouping == three lanes, with keys
//   'session-lane-projects', 'session-lane-employees', 'session-lane-agents'.
// Header height at rest (2 rows, no lane row) <= 64px.
// Lane + view lane selection persisted through kSessionColumnLanePref.
```

### What This Leaf Consumes

- C4 session sidebar header (definition in master.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Remove the count badge and the Spacer | Modify: lib/features/home/widgets/session_column.dart:1077-1083,1432,1470-1483 | `flutter test --no-pub test/features/home/session_column_hierarchy_test.dart` | gate: badge text renders today | no count text; no Spacer | Given 50 sessions; When rendered; Then no count badge shows |
| T2 | Build the compact filter row + popover | Modify: lib/features/home/widgets/session_column.dart:1436-1739 | same command | gate: no 'session-filter-button' key | button opens popover with status, origin, grouping; each control wired to the existing providers | Given the header; When the filter button is tapped; Then a popover opens and choosing 'needs review' filters the list |
| T3 | Add the conditional three-lane tab row | Modify: lib/features/home/widgets/session_column.dart:1740-1782 | same command | gate: no 'session-lane-tabs' key | lane row shows only in three lanes mode | Given grouping three lanes; When rendered; Then 3 lane tabs show; in identity feed they do not |
| T4 | Persist lane selection and keep 44px hit targets | Modify: lib/features/home/widgets/session_column.dart:360-370,832-845,983-990 | `flutter test --no-pub test/features/home/session_column_wave_a_test.dart` | gate: tap-target checks | kSessionColumnLanePref written; surviving controls >=44 hit | Given a lane tap; When it changes; Then the pref is written and stays selected after rebuild |
| T5 | Keep the collections lane untouched | none expected | `flutter test --no-pub test/qa/qa_chat_sessions_helpers.dart` is a helper - run `flutter test --no-pub test/features/home/session_column_modes_test.dart` | n/a | collections tests pass | Given the collections tab; When shown; Then the existing collections lane renders as before |

## Self-Verification Checklist

- [ ] All tasks implemented and gate tests pass
- [ ] C4 satisfied exactly (keys, heights, conditional lane row)
- [ ] Existing filter, origin, grouping, lane wiring still reaches the same providers
- [ ] `dart format`; `flutter analyze --no-pub` clean on touched files
- [ ] No scope creep (do not change session rows or collections lane)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none or list with rationale

## Review Checklist (For Review Agent)

- [ ] Gate tests pass; gate files untouched
- [ ] Header is 2 rows at rest, ticked <=64px; lane row only in three lanes
- [ ] Popover closes on outside tap and Esc; controls reach providers
- [ ] Analyzer clean; no dead pref key

Output: APPROVED or specific gaps with file + line references.

## Notes

- Use PopupMenuButton or showMenu; the repo pattern for popovers is in the existing origin/grouping popups (session_column.dart:1549-1739).
- If the mockup file `01-progressive-disclosure-2-three-lanes.html` is absent, use `01-progressive-disclosure.html` in the same directory plus the C4 lane-row rule, and report the fallback.
- Keep `session-new-empty` and the empty state working.
