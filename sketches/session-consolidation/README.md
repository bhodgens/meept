# session consolidation — four layouts

How the session column, its transcript and its panels fit together:

- `101-column-first` — every session detail inline in the column
- `102-master-detail` — column plus a full right pane
- `103-drawer-detail` — column, transcript, and a collapsible context drawer
- `104-command-driven` — sessions reachable only through the palette

## Decision

**103 drawer-detail shipped**, reconstructed from the shipped app rather than recorded at
the time: the shell carries a session column plus `context_drawer.dart`, whose tabs now
include session, plans, branches, trace and changes.

Rejected on review: 101 lost the transcript width, 102 made the pane permanent and
expensive, 104 hid sessions a user could not name.
