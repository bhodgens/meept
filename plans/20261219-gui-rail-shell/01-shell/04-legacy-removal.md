# Leaf 01-04 — Legacy shell and layout removal

## DISPATCH INSTRUCTION

Implementer: delete the two old shells, the five preview layouts and the retired
layout preference, then prove nothing dangles. Do NOT commit. Do NOT run
`git add`.

## Meta

- Parent: `orchestrator.md` (branch 01)
- Scope: deletions plus one preference retirement. Runs last in the tree.
- Dependencies: leaf 01-02 (routing), leaf 01-03 (dialogs), branch 02 REVIEWED,
leaf 03-01 REVIEWED.
- Estimated context: 45K.

## Goal

Delete both old shells, the five layout previews and the layout preference without breaking any surface.

**Budget:** 25 min wall | 90 tool calls | thinking tier: full | gate exception:
`flutter analyze` full sweep ~2 min.

## Tasks

### 1. Delete the old shells

```
git rm ui/flutter_ui/lib/features/home/home_screen.dart
git rm ui/flutter_ui/lib/features/home/sidebar_home_screen.dart
git rm -r ui/flutter_ui/lib/layouts
git rm ui/flutter_ui/lib/main_layout_preview.dart
git rm ui/flutter_ui/lib/core/home_tab_compat.dart   # if leaf 02 created it
```

Delete the matching tests: `test/layouts/` and any test importing
`main_layout_preview.dart` or `sidebar_home_screen.dart`.

### 2. Retire the layout preference (root Q1, Q5 assumed answers)

- `providers/preferences_provider.dart:37` — delete `guiLayoutProvider` and
  `GuiLayoutNotifier`.
- `main.dart:183` — delete the `ref.read(guiLayoutProvider.notifier).load()` call.
- `features/settings/client_prefs_editor.dart:44` — remove the
  `['toptabs', 'sidebar']` choice row and its handler at `:209`.
- Keep reading any persisted `rendering.gui_layout` value for one release: the
  config field stays in Go, the client simply ignores it. Add a comment saying so.

### 3. Fix dangling references

Grep and fix every survivor:

```
grep -rn "HomeTab\|guiLayoutProvider\|main_layout_preview\|sidebar_home_screen\|layouts/layout_" ui/flutter_ui/lib
```

Expected zero hits after this leaf, except the ignore comment from step 2.

### 4. Delete the provider shim

Leaf 03-02 re-exported `sessionPendingChangesProvider` from
`widgets/status_bar.dart`. Now move the export target: import
`providers/session_changes.dart` directly everywhere and delete the shim.

### 5. Update docs

`docs/workflows/flutter_gui.md` gains a short "Shell" section: rail (68), column
(288), drawer (340), the seven sections in order, the accent law from GUI-C3, and
the fact that there is exactly one shell.

### 6. File the absence-review issue (R11, owner answer Q5)

After the deletions are committed, file a GitHub issue titled
`docs(gui): how to review the deleted layouts` with:

- the four deleted paths and the commit that deleted them,
- the exact recovery command per path,
  `git show <deletion-commit>^:<path> > /tmp/<basename>`,
- where the old look is still visible: `sketches/gui-layouts/01-current.html`
  (interactive reconstruction) and `sketches/mission-control/`,
- what replaced each: rail shell for `home_screen.dart`, session column for
  `sidebar_home_screen.dart`, nothing for `layout_1..5` (they were never
  reachable from the app),
- the acceptance criterion for closing it: the shell has run on a real desktop
  for a release without a rollback request.

### 7. File the backend `changes` issue with a rationale (Q6)

File a second issue, `feat(attention): a changes source in attention.list`, whose
body carries reasoning, not just a task list:

- why: there are two decision surfaces today, changes resolving through
  `/api/v1/pending-changes/{id}/accept` and approvals through `task.approve`, so a
  user learns two mental models for one act.
- what blocks it: `attention.list` is goal/project scoped
  (`internal/rpc/attention.go:198-230`); changes are session scoped; no aggregate
  read exists; the OW-C2 resolve verb set would gain `changes.accept` and reopen
  the "no-backend options stay disabled" rule.
- why not in this tree: it changes a contract frozen 2026-12-19 and adds Go plus a
  pinned Dart resolve path to a tree already at 23 documents.
- what makes it cheap later: `ChangeCardModel` is frozen to the OW-C2 field names,
  so migration repoints one provider and changes no widget.
- portal impact: none. One daemon per tenant, `/api/v1/*` already proxied.
- acceptance: a `changes` kind in `attention.list`, resolve through
  `resolve.rpc`, and the pending-changes modal gone from both clients.

Report BOTH issue URLs in the leaf report. Close neither issue.

## Interface Contract

Exposes nothing. Removes `HomeTab`, `guiLayoutProvider`, `HomeScreen`,
`SidebarHomeScreen`, and the five `Layout*` widgets. Anything still importing
them is a bug in this leaf.

## Self-Verification Checklist

- [ ] `flutter analyze` clean.
- [ ] `flutter test` full suite green.
- [ ] `flutter test test/e2e/gui_legacy_removal_test.dart` green.
- [ ] The three greps in step 3 return zero production hits.
- [ ] `make test -p 2` unaffected: this tree changes no Go. Say so in the report.
- [ ] Settings screen still opens and saves its remaining preferences.

## Review Checklist

- [ ] Nothing behavioural was deleted along with the shells; dialogs and
      shortcuts survive (verified by leaf 01-03 tests).
- [ ] No orphaned test fixture or mock references a deleted file.
- [ ] Docs updated.
- [ ] Deadcode gate clean (`make lint` scoped to the GUI if available).

## Do NOT commit

Report the deletion list, greps, and full test output.
