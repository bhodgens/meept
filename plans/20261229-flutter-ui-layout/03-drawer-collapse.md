# Shell collapse strips - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. The failing gate tests ALREADY EXIST and are
> committed - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files - use
> search_files or grep. After writing a file, do not read it back.

## Meta

- **Parent:** ../master.md
- **Scope:** Narrow the shell collapse strips to 22px hit / 12px visual, keep them out of the centre pane, and add an outward collapse strip on the right drawer.
- **Dependencies:** 00T-gate-shell-sidebar-tests.md
- **Estimated Context:** 40K
- **Budget:** wall 18m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Audit references:** R4, R5 (shell side)

## Goal

The shell overlay strips are 44px hit / 18px visual with 26px of slack on the
content side, and the right drawer has no outward collapse strip. Make the
strips 22/12 and place them so no strip rect touches the composer, then add a
`context-drawer-collapse` strip on the drawer's left edge.

## Context

- `ui/flutter_ui/lib/features/home/gui_shell.dart` mounts the strips in a Stack over the shell Row.
- `_ReopenStrip` at 884-938: `visualWidth = 18` (905), `hitWidth = 44` (908), slack (919), ordering (931).
- Column strip at 439-453 (`left: railWidth + kContextColumnWidth`), reopen at 422-435 (`right: 0`, `alignEnd: true`), column reopen at 454-465.
- Drawer slot at 397-414: `SizedBox(key: kContextDrawerSlotKey, width: drawerOpen ? kContextDrawerWidth : 0, child: ...)`; `kContextDrawerWidth = 340` (context_drawer.dart:20).

## Verified Anchors

- lib/features/home/gui_shell.dart:397-414 - drawer slot
- lib/features/home/gui_shell.dart:415-470 - the three Positioned strips
- lib/features/home/gui_shell.dart:884-938 - _ReopenStrip
- lib/features/home/widgets/context_drawer.dart:20 - kContextDrawerWidth
- lib/features/home/widgets/context_drawer.dart:155-169 - header `drawer-close`

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// lib/features/home/gui_shell.dart
// _ReopenStrip.visualWidth = 12; _ReopenStrip.hitWidth = 22; slack = 10 on the side AWAY from the centre pane.
// 'session-column-collapse' strip: left = railWidth + kContextColumnWidth - hitWidth, alignEnd: true
//   (slack on the column side; visual hugs the pane boundary).
// 'context-drawer-collapse': new strip at the drawer slot's LEFT edge (inside the 340px slot),
//   icon Icons.chevron_right, semanticLabel 'collapse context panel', onTap: _closeDrawer.
// 'context-drawer-reopen' keeps right: 0, hit 22.
// 'session-column-reopen' keeps left: railWidth, hit 22.
// No strip rect intersects the composer rect ('composer') or a 'composer-*' control rect.
```

### What This Leaf Consumes

- C2 composer keys (non-overlap assertion); C3 shell collapse strips (definition in master.md).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Narrow _ReopenStrip to 12 visual / 22 hit and move slack away from the pane | Modify: lib/features/home/gui_shell.dart:884-938, 415-470 | `flutter test --no-pub test/qa/fix_shell_sessions_test.dart` | gate: strip widths 44 / offsets at rail+column | strips 22 wide, column strip ends at pane boundary | Given the shell; When rendered; Then each strip is 22 wide and no strip crosses into the centre pane |
| T2 | Add the right-drawer outward collapse strip inside the drawer slot | Modify: lib/features/home/gui_shell.dart:397-414 | same command | gate: no 'context-drawer-collapse' key | key present when drawer open, left == drawer slot left | Given the drawer open; When rendered; Then a 22px collapse strip sits at the drawer's left edge and closes the drawer on tap |
| T3 | Keep the header `drawer-close` and both reopen strips working | Modify: lib/features/home/gui_shell.dart (verify only) | `flutter test --no-pub test/qa/shell_navigation_qa_test.dart test/e2e/gui_shell_grid_test.dart` | gate: strip offsets | all strip taps toggle state | Given the drawer closed; When the reopen strip is tapped; Then the drawer opens |
| T4 | Verify the two geometry tests in gui_shell_grid_test.dart pass unchanged | none expected | `flutter test --no-pub test/e2e/gui_shell_grid_test.dart` | n/a | pass | Given the grid test; When run; Then it passes |

## Self-Verification Checklist

- [ ] All tasks implemented and gate tests pass
- [ ] C3 satisfied exactly (12/22, keys, offsets)
- [ ] Header `drawer-close` still present and functional
- [ ] `dart format`; `flutter analyze --no-pub` clean on touched files
- [ ] No scope creep (do not move the drawer content or tabs)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none or list with rationale

## Review Checklist (For Review Agent)

- [ ] Gate tests pass; gate files untouched
- [ ] No strip rect intersects the composer or a composer control
- [ ] New drawer collapse strip visible at the drawer left edge, chevron points right
- [ ] Analyzer clean

Output: APPROVED or specific gaps with file + line references.

## Notes

- The Stack order matters: late children paint on top. Keep the new strip a sibling of the existing strips.
- Measure non-overlap in the gate with `Rect.overlaps`.
- If the drawer slot is 0 wide when closed, the new strip must not render (only when `drawerOpen && drawerAllowed`).
