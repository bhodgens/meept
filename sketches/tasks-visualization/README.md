# tasks visualization — five layouts

The task surface was the worst-performing pane in the console. Five full-page layouts were
drawn and reviewed before any code changed:

- `301-timeline-swimlanes` — time on the x axis, lanes per agent
- `302-tree-outline` — two-pane outline with a state filter strip
- `303-card-kanban` — the board idiom
- `304-focused-now` — a single "what is running" card
- (plus the drawer variants that were rejected)

## Decision

**302 tree-outline shipped.** It is the only option that keeps the whole plan as one
readable tree while still showing per-step detail, and it survives a narrow window. It was
implemented as a full-width rail section (`lib/features/tasks/tasks_section.dart`), and the
old drawer Tasks tab and its list/detail widgets were deleted rather than kept beside it -
two homes for one object is what made the surface feel unreliable. Recorded in
`docs/workflows/tasks-visualization.md`.

Rejected: 301 as too wide for the layout, 303 because the board already exists for delivery
work, 304 because it hides the history that plan review needs.
