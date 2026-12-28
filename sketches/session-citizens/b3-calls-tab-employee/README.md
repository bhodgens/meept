# B3 · calls tab on the employee page

**Stance:** Voice leaves the session column; calls live under the employee page with a calls tab.

## Key choices
- Layout: agents > employee > calls tab
- Identity: employee page owns the call list + summaries
- Read-only: call dialog with hang up / transcript
- Sessions column: origin filter defaults to human

## Trade-offs
- Strong at: strongest isolation; calls belong to the employee
- Weak at: voice not visible from the chat surface

## Best for
Users who treat calls as employee activity, not sessions.

Open `index.html` in a browser.
