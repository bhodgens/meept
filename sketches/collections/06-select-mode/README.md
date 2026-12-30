## Variant: new collection select mode (V1b)

### Design stance
Pressing "+" turns the sessions column into a selection pane. The rail and chat pane dim and disable, and the column holds the whole flow in place. Aging stays in daemon settings.

### Key choices
- Layout: body class `selecting` dims rail and main pane. The column gets an orange left edge and stays live.
- Step 1: tabs for sessions and automations. Rows toggle with checkboxes in place. A sticky bar shows the count with cancel and "next".
- Step 2: name and description in the same column, plus a read-only policy box with hover tooltips. Back returns to selection.
- Result: on create, the collection lands in the collections lane and selected feed rows get the chip. Esc cancels at any step.

### Trade-offs
- Strong at: low chrome. No modal, and selection happens in the real list.
- Weak at: no search field in the column. The dimmed chat pane cannot be used during selection.

### Best for
Users who select straight from the session list they already read.

Open: `sketches/collections/06-select-mode/index.html`
