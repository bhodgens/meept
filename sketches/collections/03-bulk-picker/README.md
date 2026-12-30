## Variant: bulk select + palette picker (V3)

### Design stance
Filing sessions into a collection is a bulk action. Select rows, then use one command palette step to pick or create the collection.

### Key choices
- Selection: every row has a checkbox. A bulk bar shows the count with "add to collection" and "clear".
- Palette: Cmd+K opens an overlay with a search field. It lists matching collections (with hot and roll tags) and a "+ new collection: <text>" row.
- Grouping: the grouping dropdown gains a "collection" option. The feed renders one group per collection with retention chips, plus an unfiled group.
- Feedback: rows update their collection chips in place. A toast confirms the count added.

### Trade-offs
- Strong at: speed for many sessions. The creation path is one line of text.
- Weak at: checkboxes add visual weight to the session row. The palette hides retention detail until a collection is created or opened.

### Best for
Power users who file sessions in batches and live in the keyboard.

Open: `sketches/collections/03-bulk-picker/index.html`
