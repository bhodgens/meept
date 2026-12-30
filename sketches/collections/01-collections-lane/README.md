## Variant: collections lane (V1, winner)

### Design stance
A collection is a named filter over the session feed. Retention is NOT a property of a collection: one daemon aging policy applies to every collection member.

### Key choices
- Layout: rail + sessions column + chat pane. A two-tab lane switch (sessions | collections) sits under the header.
- Interaction: picking a collection filters the feed in place. The filter bar shows the name, item count, and clear.
- Assignment: row hover "+ coll" opens a checklist modal with an inline "create new" field. The + button opens a name/description form.
- Aging policy: the collections lane shows the daemon policy as read-only chips: "keep hot 30d" and "rolls together". Hover a chip for the rule. A "settings →" link points to settings → session aging.
- Derived state: each collection row shows "hot until YYYY-MM-DD", computed from the newest member activity plus the keep-hot days.

### Trade-offs
- Strong at: low interface cost. Collections stay simple, and the aging model has one place to change.
- Weak at: a collection cannot opt out of the global rule. One collection cannot pin for longer than another.

### Best for
Users who keep the session feed open all day and treat retention as one daemon policy.

Open: `sketches/collections/01-collections-lane/index.html`
