## Variant: collection dossier drawer (V2)

### Design stance
A collection is a dossier: one place that holds the member set, the per-member state (hot or archived), and the retention rules.

### Key choices
- Layout: the existing right drawer pattern (as in the session-citizens final mockup) holds a collections list and an open dossier.
- Detail: the dossier lists members with message count, last activity, state chip, and an optional note. Archived members show their archive month and open read-only.
- Actions: thaw an archived member, remove a member, add sessions from a project picker, toggle keep hot and rolls together.
- Assignment: a "+ coll" button on a session row opens a checklist that also syncs the dossier member list.
- Live state: the session list rows carry collection chips and stay unchanged otherwise.

### Trade-offs
- Strong at: retention management. Every member state and rule is visible in one panel.
- Weak at: the drawer takes 360px from the chat pane. The collections overview needs one click to open.

### Best for
Users who manage retention explicitly and want the archived and hot state of a collection in view.

Open: `sketches/collections/02-collection-dossier-drawer/index.html`
