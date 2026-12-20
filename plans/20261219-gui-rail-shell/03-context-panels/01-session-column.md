# Leaf 03-01 — Session context column

## DISPATCH INSTRUCTION

Implementer: build the persistent session column the rail shell uses, with
project grouping and three filters. Do NOT commit. Do NOT run `git add`.

## Meta

- Parent: `orchestrator.md` (branch 03)
- Scope: new file `features/home/widgets/session_column.dart`, plus a filter
provider if one does not already exist.
- Dependencies: root test gate validated.
- Estimated context: 60K.

## Goal

Build a project-grouped, filterable session column that replaces the old sidebar list.

**Budget:** 30 min wall | 110 tool calls | thinking tier: full | gate exception:
`flutter test test/e2e` ~4 min.

## Tasks

### 1. Reuse the grouping that already exists

`sidebar_home_screen.dart:688-1045` already groups sessions by project
(`_ProjectGroup`, `_ProjectGroupItem`, `_SidebarSessionRow`). Read that code for
the grouping and row anatomy. Do NOT import it (it is deleted by leaf 01-04);
re-implement inside `session_column.dart`.

### 2. Column structure

- Header: `sessions` label, count badge, `+ new` button that calls the existing
  `createSessionRequestProvider` path.
- Filter row: three pills `all | active | needs review`. `active` means the
  session is the current one or has a running turn. `needs review` means pending
  changes > 0 OR pending claims > 0.
- Body: project group header (lowercase, 10px, muted) then rows. Row height 46,
  status dot (running / ok / error), name ellipsised, sub-line `N msgs · <when>`.
- Selected row: `surfaceAlt` background plus a 3px `primary` left rule and
  `aria-current` equivalent via `Semantics(selected: true)`.

### 3. Behaviour

Tapping a row sets `activeSessionProvider` and does NOT navigate. The top bar
breadcrumb and the chat pane follow from that provider (leaf 01-01 wires it).

### 4. Empty and error states

- No sessions: render `no sessions` plus the `+ new` action.
- Provider error: render the existing error text style, never a blank column.

## Interface Contract

```dart
class SessionColumn extends ConsumerWidget {
  const SessionColumn({super.key});
}
```

Reads `sessionProvider`, `activeSessionProvider`, `sessionPendingChangesProvider`,
`memoryReviewPendingProvider`. Writes `activeSessionProvider` only.

The gate pins one more seam — a pure predicate, so the filter is testable without
scripting two stub endpoints:

```dart
bool sessionNeedsReview({required int pendingChanges, required int pendingClaims});
```

Test keys required: `session-column` on the root, `session-group-<project>` on each
group header, `session-row-<id>` on each row.

## Self-Verification Checklist

- [ ] `TestSessionColumnProjectGroups`, `TestSessionColumnFilters`,
      `TestSessionColumnSelectionUpdatesHeader` pass.
- [ ] Two projects render two headers; one project renders one.
- [ ] Filter state survives a rebuild but not a route change.
- [ ] No `info` role, no hex literal.

## Review Checklist

- [ ] Grouping logic matches the old sidebar's semantics (same project key).
- [ ] Row anatomy matches GUI-C2 (46px rows, 3px active rule).
- [ ] No import of any file leaf 01-04 deletes.

## Do NOT commit
