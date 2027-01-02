# plans / projects overview — four layouts

- `001-current-faithful` — reproduce what shipped at the time
- `002-three-pane-gantt` — table, chart and detail as three peers
- `003-dropdown-split` — one project context in the top bar, plans as the content
- `004-portfolio-kanban` — projects as columns

## Decision

**003 dropdown-split shipped.** The plans surface has no project dropdown of its own; it
reads the one app-wide project context the top bar writes (`activeProjectProvider`), so a
project switch cannot disagree between surfaces. Implemented as the rebuilt
`lib/features/plans/plans_tab.dart` (table + chart + burn modes over one rollup).

Rejected: 002 was too dense to read at 1280px, 004 turned a backlog into a board and lost
the phase structure.
