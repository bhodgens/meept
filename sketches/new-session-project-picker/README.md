# new-session project picker — three placements

Where "which project is this session for?" lives when a session starts:

- `201-dropdown-menu` — a picker in the top bar
- `202-composer-chip` — a chip in the composer
- `203-modal-browser` — a full-screen project browser

## Decision

**201 dropdown-menu shipped**, reconstructed from the shipped app rather than recorded at
the time: `lib/features/home/widgets/project_picker.dart` sits in the top bar, and the
app-wide `activeProjectProvider` it writes is what plans, tasks and the board read.

Rejected on review: 202 duplicated a control that already had a home, 203 interrupted the
first turn with a modal.
