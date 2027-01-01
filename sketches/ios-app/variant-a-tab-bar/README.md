# variant a — bottom tabs

Stance: use the standard iOS navigation pattern. Five bar items: sessions, plans,
tasks, agents, more. The more sheet holds overwatch, queue, automations, tools,
settings, and connect-to-daemon. Context opens as a bottom sheet with the real 5
context tabs (session, plans, branches, trace, changes). The sessions column uses
the current Flutter header (sessions|collections lane tabs, search/+ /<< icons, filter
summary popover) and the current composer icon rail (steer, verbosity, tts). Selecting a session pushes
the conversation over the list with a back chevron.

Key choices:
- 390×844 frame; status bar + home indicator drawn; 44pt minimum targets.
- Tab bar buttons carry `aria-selected`; nav sections in the more sheet navigate and close.
- Connection chip in the top bar opens the connect/pair bottom sheet from any screen.
- All UI text lowercase, palette and type from `tokens_data.dart` meept variant.

Trade-offs:
- Four sections need two taps (more → section); no persistent rail context.
- Best match to iOS conventions and the lowest discovery cost.
- Best for: default shell; pick this unless chat is the only daily surface.

Verified: 57/57 portrait and 59/59 landscape self-test checks pass; no horizontal overflow.
Landscape: bottom tab bar compacts to 44pt; sessions splits into session column +
conversation; other sections full width.
Files: `index.html`, screenshots `../shots/a.png`, `../shots/a-collections.png`, `../shots/a-chat.png`, `../shots/a-landscape.png`, `../shots/connect.png`.
