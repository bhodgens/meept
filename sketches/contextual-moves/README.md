# Contextual moves — two variants each

Four surfaces the review said should leave the Tools directory, each mocked in two
places. Every file has an A/B switch in the top bar; `index.html#b` opens variant B
directly.

Open: `open .scratch/sketches/contextual-moves/0{1,2,3,4}-*/index.html`

## 01 branches (fit 10, value 8)

- **A - project popover.** The project chip in the plans/projects top bar carries the
  branch (`⑂ main · ↑39`) and opens an anchored list with checkout, copy and worktree
  paths.
  Strong at: reachable from anywhere the project is named, no new pane.
  Weak at: no conversation context; a long branch list overflows a popover.
- **B - session header + right pane.** The session header shows a green branch pill;
  clicking it opens the branch list in the right slot beside tasks and trace.
  Strong at: you switch branches where you are working, and the worktree path is in view.
  Weak at: only meaningful once a session is bound.
- **Recommendation:** B as the default, with A's chip left on the plans surface for
  unbound work. They share one list widget, so both is cheap.

## 02 kanban (fit 10, value 8)

- **A - project tab.** The board becomes a tab on the project surface next to overview,
  plans and tasks.
  Strong at: consistent with how plans and tasks already live; full width for columns.
  Weak at: you cannot see a card and its task at the same time.
- **B - pane beside tasks.** Task tree left, board right, so a card and its task stay in
  view together.
  Strong at: triage while reading the tree; the lease and WIP state sit next to the work.
  Weak at: columns get narrow; needs a wide window.
- **Recommendation:** A as the home, B as an optional split toggle on the board header.
  The split is the better working mode; the tab is the better default.

## 03 memory review (fit 9, value 7)

- **A - attention queue.** One `needs you` surface with kind chips: approvals, memory
  claims, reflection, all with the same row anatomy and approve/reject in one column.
  Strong at: nothing waiting on the owner is invisible; one place to clear the day.
  Weak at: it is a new surface to build and to keep sorted.
- **B - inline in memory.** A banner inside the memory panel ("3 claims await review")
  with the claims expanded in place.
  Strong at: review where the memories live; no new surface.
  Weak at: you only see it if you open memory, which is the problem with the current
  placement.
- **Recommendation:** A. B is a useful secondary entry point, not the home.

## 04 changes (fit 9, value 7)

- **A - review page.** The drawer keeps a summary; "review all" opens a full-width page
  with the file list, diff and accept/reject per file.
  Strong at: the right shape for a large change set; room for the diff.
  Weak at: leaves the conversation.
- **B - right pane.** A changes tab in the right slot beside tasks and trace, with
  accept/reject per file and a compact diff.
  Strong at: review while the conversation stays visible; matches the existing drawer tabs.
  Weak at: cramped for multi-file diffs.
- **Recommendation:** B as the default and A as the escalation for large sets. They
  compose: the pane shows the first few files, "review all" opens the page.

## Note on the pairs

Three of the four recommendations are "B default, A escalation" or the reverse: the two
variants are not competing designs, they are two entry points to one list widget. Build
the widget once, mount it in both places, and the cost of both is close to the cost of one.

## Interactions (verified, not claimed)

Each page carries a `?selftest=1` harness that drives the controls and reports
`data-selftest`. All four pass, 23 assertions total:

- 01 branches: project chip opens the popover; a row selects; checkout asks to confirm then
  switches the branch and updates the chip and the header pill; the A/B switch swaps host.
- 02 kanban: tabs switch panes; a card moves between columns with its WIP counter; add-card
  increments the count; a card opens its sheet.
- 03 memory review: kind chips filter the queue; a row updates the detail pane; approve or
  reject removes the row and decrements the top-bar pills and the inline banner count.
- 04 changes: a file click loads its diff; accept or reject marks the row and the footer
  count; accept-all clears the queue; the right-slot tabs switch panes.

## Decision

Recorded 2027-01-01, after the work landed:

- **branches -> drawer tab, scoped to the selected plan.** Variant B. The drawer already owns
  session detail, and a branch belongs to the worktree a plan is running in. Variant A's
  project-chip popover was kept as the entry point when no plan is selected.
- **kanban -> project-scoped board on the shared surface kit.** Variant A. A board is a
  project artifact, so it follows the app-wide project picker with a local override.
- **memory review -> one attention queue.** Variant A. Approvals, memory claims and
  reflection proposals were three separate places to look; they now merge into the overwatch
  attention queue with per-origin resolve.
- **changes -> drawer tab, with a review page on demand.** Variant B for normal review,
  variant A for a large change set.

The Tools entries for branches, changes and memory review were then retired and their routes
redirected to these homes, so each object has one place.
