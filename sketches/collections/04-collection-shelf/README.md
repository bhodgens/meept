## Variant: collections shelf (V4)

### Design stance
Collections are a first-class destination. A shelf of cards shows every collection and its retention state at a glance.

### Key choices
- Layout: a "collections" item in the left rail opens a shelf in the main pane. The sessions column stays as the session list.
- Cards: name, description, session count, member timeline, keep hot and roll together chips, and last update time.
- Filters: all, keep hot, rolls together, has archived members.
- Detail: opening a card shows the member list with hot or archived state, notes, thaw, remove, and add sessions.
- Creation: "new collection" opens the name, description, and retention form.

### Trade-offs
- Strong at: overview. Every collection, count, and retention flag is visible on one screen.
- Weak at: collections live away from the chat context. Assignment starts from the card detail, not from a session row.

### Best for
Users who treat retention as a periodic review: open the shelf, check which sets are hot, thaw or archive.

Open: `sketches/collections/04-collection-shelf/index.html`
