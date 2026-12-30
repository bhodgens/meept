## Variant: new collection dialog with searchable picker (V1a, chosen)

### Design stance
The new-collection dialog is also the picker: name, description, and a searchable multi-select over sessions and automations are set in one step. Aging is not in the dialog; it is the daemon policy.

### Key choices
- Layout: V1 lane model. "+" in the column header opens a 600px dialog.
- Members: two tabs (sessions, automations), a search field, checkbox rows grouped by project, and a live "N selected" count in the footer.
- Policy line: a read-only box shows "keep hot 30d" and "rolls together" with hover tooltips and a pointer to settings → session aging.
- Result: on create, the new collection lands in the collections lane. Selected session rows in the feed receive the collection chip.

### Trade-offs
- Strong at: one flow. Members are chosen before the collection exists.
- Weak at: the dialog hides the feed, so selection happens without the feed context. Long lists scroll inside the dialog.

### Best for
Users who create a collection on purpose and know the set up front.

Open: `sketches/collections/05-new-collection-picker/index.html`
