# variant c — chat-first

Stance: the phone app is a messaging client. Sessions list is home. Selecting a
session pushes the conversation. A sections grid page (opened from the top-left
menu button) holds plans, tasks, agents, overwatch, queue, automations, tools,
settings, and connect. Context opens as a bottom sheet with the same 5 tabs.

Key choices:
- No persistent navigation bar; the conversation keeps the full width.
- The sections page is a 2-column tile grid; back returns to sessions home.
- The connection chip stays in the top bar, so pairing is one tap from anywhere.

Trade-offs:
- Most chat space and the most familiar mental model for a phone.
- Every section is two taps away (menu → tile); most divergence from desktop muscle memory.
- Best for: daily chat use over dashboard browsing.

Verified: 59/59 portrait and 61/61 landscape self-test checks pass; no horizontal overflow.
Landscape: session column + conversation split; the sections grid stays a full-page overlay.
Files: `index.html`, screenshots `../shots/c.png`, `../shots/c-chat.png`, `../shots/c-landscape.png`.
Fidelity: shares the current session column (lane tabs + collections lane + filter
popover) and the icon-rail composer with the other variants.
