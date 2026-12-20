# meept gui — layout explorations (4 interactive prototypes)

Four self-contained HTML files. No build step, no server, no dependencies.

Open them directly:

    open sketches/gui-layouts/01-current.html
    open sketches/gui-layouts/02-variant-a-rail-split.html
    open sketches/gui-layouts/03-variant-b-reading-column.html
    open sketches/gui-layouts/04-variant-c-command-center.html

| file | what it is |
|---|---|
| `01-current.html` | reconstruction of the shipped layout, plus an `annotations` button that pins the findings onto the screen |
| `02-variant-a-rail-split.html` | proposal A: icon+label rail, persistent session list, context drawer |
| `03-variant-b-reading-column.html` | proposal B: no rail, centred reading column, command-first, panel on demand |
| `04-variant-c-command-center.html` | proposal C: attention queue + work surface + inspector, density control, bulk actions |

Everything is interactive: tab and section switching, session switching, sending
messages, collapsing plan cards, expanding tool traces, approving changes,
filtering command palettes, keyboard shortcuts, and the accessibility controls
in proposal B (text size, line length, reduced motion).

---

## Method

All geometry below is measured from the Flutter source at commit `a195d966c`
in this worktree, not estimated. The prototypes use the real `cyberpunk` colour
tokens from `ui/flutter_ui/lib/theme/tokens_data.dart`, so what you see is the
current palette, not a new one.

Measured facts used by every prototype:

| fact | value | source |
|---|---|---|
| top-level tabs | 6 (chat, sessions, plans, tasks, agents, queue) | `features/home/home_screen.dart:100` |
| tab bar bottom rule | 2px primaryDark | `widgets/tab_bar.dart:24` |
| toolbar row | padding 16 horizontal / 4 vertical, 2 controls then a Spacer | `features/home/home_screen.dart:713-744` |
| connection label size | 10px monospace | `features/home/home_screen.dart:182` |
| destinations behind hamburger | 12+ routes | `features/home/tools_dropdown.dart:15-28` |
| chat header | full-bleed orange bar, 16/8 padding | `features/chat/chat_view.dart:104-127` |
| chat body order | header, message list, input | `features/chat/chat_view.dart:129-131` |
| status bar height | 28px | `widgets/status_bar.dart:212` |
| status bar type | 12px monospace, one line, ellipsis | `widgets/status_bar.dart:192-208`, `:223-227` |
| status bar fields | session, keybind hint, project, verbosity, acp, branch, changes, claims, permissions | `widgets/status_bar.dart:105-190` |
| separator | ` · ` | `widgets/status_bar.dart:241-244` |
| sessions tab split | 280px list + 1px divider + detail | `features/sessions/sessions_overview_tab.dart:18-23` |
| sidebar shell width | 220px | `features/home/sidebar_home_screen.dart:742-743` |
| sidebar toggle | 18px wide | `features/home/sidebar_home_screen.dart:635-636` |
| command palette | 480px AlertDialog | `features/home/home_screen.dart:529-531` |
| body type sizes | 11px and 12px variants | `theme/typography.dart:50-56`, `:61-69` |
| responsive hooks in the whole GUI | 2 | `features/metrics/metrics_panel.dart:291`, `features/chat/chat_message_bubble.dart:209` |
| `Semantics(` widgets in the whole GUI | 0 | grep over `ui/flutter_ui/lib` |

---

## Findings

Ranked by how much they cost a user, not by how easy they are to fix.

### 1. The interface has two navigation systems and no shared model

Six destinations sit in the tab bar. Twelve more sit behind one unlabelled
icon. The two shells (`core/router.dart:328-335`) disagree: the sidebar shell
carries the session list but renders only the chat tab, so five tabs are
unreachable from it. A user switching shells loses their mental map.

*Evidence:* `home_screen.dart:100`, `tools_dropdown.dart:15-28`,
`core/router.dart:328-335`.

### 2. The tools menu is unlabelled

The hamburger is a 24x22px glyph with no visible text. Twelve destinations are
hidden behind it, and nothing on screen says so.

*Evidence:* `home_screen.dart:721-740`.

### 3. Status is one dense line of 12px monospace

Nine fields share a single line, separated by ` · `, clipped with an ellipsis.
On a narrow window the warnings - `pending changes`, `claims to review`,
`acp permissions pending` - are the first thing to disappear, because they sit
at the end of the run. The most actionable information has the lowest priority.

*Evidence:* `status_bar.dart:105-208`.

### 4. The status bar is 28px tall

Every status item, including the clickable connection toggle, sits in a 28px
bar. WCAG 2.2 AA (2.5.8) asks for 24x24 CSS px minimum; 28px passes that but
is far below the 44px that pointer and touch guidance recommends. The file
comment records the bar used to be 22px.

*Evidence:* `status_bar.dart:211-212`.

### 5. Muted text fails AA contrast on every surface

Measured with the WCAG relative-luminance formula:

| pair | ratio | verdict |
|---|---|---|
| `textMuted #6B7280` on `#000000` | 4.34:1 | fails AA 4.5:1 for body text |
| `textMuted #6B7280` on `surface #1A1A1A` | 3.60:1 | fails AA body; passes only large text |
| `textPrimary #E0E0E0` on black | 15.91:1 | passes |
| `primary #FF6600` on black | 7.15:1 | passes |
| black on the orange header | 7.15:1 | passes |
| `border #333` on black | 1.66:1 | fails 3:1 for meaningful boundaries |

`textMuted` is used for metadata, secondary labels and the status separator, so
the least important text is also the least readable. Raising it to about
`#8A93A3` clears 4.5:1 on black without changing the palette's character.

### 6. Type runs small and never scales by layout

Body copy is 11-13px in the places that carry state: 10px connection label,
11px tab labels, 12px status bar. The GUI contains exactly two responsive
hooks, so no shell adapts its column widths to the window.

*Evidence:* `home_screen.dart:182`, `status_bar.dart:223-227`,
`typography.dart:50-69`, and the two hooks listed above.

### 7. The visual weight is inverted

The chat header is a full-bleed saturated orange bar with bold black text, so
the session name out-weighs the conversation it labels. The tab bar underneath
carries a second 2px orange rule. Two saturated bands compete with the content
that matters.

*Evidence:* `chat_view.dart:104-127`, `tab_bar.dart:24`.

### 8. There are no semantic labels

`Semantics(` appears zero times in `ui/flutter_ui/lib`. Text buttons expose
their label to a screen reader by default; icon-only controls, custom-painted
rows and the 8px connection dot do not. This is a structural gap, not a
cosmetic one.

*Evidence:* grep over `ui/flutter_ui/lib` returns 0 matches.

### 9. Session context is only visible inside the chat pane

In the top-tabs shell, the active session name appears only in the chat header.
Every other tab hides it. Switching sessions costs a full navigation to the
sessions tab and back.

*Evidence:* `chat_view.dart:106-127`, `tab_content.dart` (chat case only).

---

## The three proposals

Each prototype fixes findings 1-3 and 5-8, and each makes a different bet about
the primary job.

### Proposal A - rail + split (`02-variant-a-rail-split.html`)

**The bet:** the session is the unit of work, so it should always be visible.

- 68px rail with icon **and** text label on every item, 52px targets, keyboard
  focus ring, `aria-current="page"`.
- Persistent 288px context column whose contents follow the section: sessions,
  plans, tasks, agents, queue or tools.
- 48px top bar: breadcrumb, global search, find, context toggle, connection
  chip. No second orange band; the header is surface-coloured, so content is
  the brightest thing on screen.
- 340px context drawer with three tabs (plan, tools, changes), collapsible with
  `cmd+\` or a button, `aria-pressed` on the toggle.
- Footer split into three zones: state, hint, status chips. Warnings are chips,
  so they never get truncated away.
- Composer carries mode chips (steer, verbose, tts, share) as real toggles, so
  hidden states are visible before you send.

**Cost:** ~370px of horizontal space leaves the conversation at 1024px wide. On
a laptop, the drawer has to be closed while reading.

**Pick this if:** you work across many sessions at once and switch often.

### Proposal B - reading column (`03-variant-b-reading-column.html`)

**The bet:** the conversation is the product, and reading is the job.

- No rail and no list. A 52px top bar with a session switcher that opens a
  filterable popover.
- Content column capped at `68ch` (about 70-80 characters at 16px), the
  long-standing typography target for comfortable reading.
- 16px body at 1.6 line height, with real `Aa` controls: text size 13-21px,
  line length narrow/wide, reduce-motion switch. These are the accessibility
  affordances the current client lacks.
- Plan and changes live in a 430px slide-over that overlays rather than
  shrinking the column, with a scrim, `aria-modal`, and focus moved into it on
  open.
- Footer shows three things only: state, an attention chip, and an `all status`
  expander. Nine fields are still available, on demand.

**Cost:** no persistent session visibility. Switching sessions is one extra
step every time. The wide margins are deliberate and will look empty on a
large monitor.

**Pick this if:** most of your time is spent reading long agent output and you
value calm over density.

### Proposal C - command center (`04-variant-c-command-center.html`)

**The bet:** the work is a queue of decisions, and the interface should say what
needs you now.

- 46px omnibar: typing filters the queue, `>` switches it to commands.
- 300px attention queue grouped into needs action / running / recent, with
  urgency colour **and** text, plus row checkboxes.
- Bulk actions: select several items, approve or dismiss them in one go. The
  current client can only act one item at a time.
- Centre surface with three views - conversation, board, plan - where the board
  is a real table with sortable columns and a monospace numeric column.
- Density control (comfortable / compact) switches row height 34px to 28px and
  type 14px to 13px, so the same screen serves a 13" laptop and a 27" monitor.
- 384px inspector shows the selected item, its diff, and its actions, so acting
  never means leaving the list.
- 30px status strip with a `more` expander instead of nine permanent fields.

**Cost:** it assumes you triage. A user who just wants to chat pays for a queue
they ignore. Bulk approve needs care: one mistaken bulk action is expensive.

**Pick this if:** you run plan trees, fix waves and parallel agents, and your
problem is knowing what needs you rather than reading a transcript.

---

## Accessibility checklist, and where each proposal lands

| requirement | A | B | C |
|---|---|---|---|
| 2.5.8 target size, 24px min | yes (52px rail) | yes (34-40px) | yes (28-34px) |
| 2.5.5 enhanced, 44px | rail, composer | composer | composer |
| 1.4.3 contrast, 4.5:1 body | yes | yes | yes |
| 1.4.4 resize text 200% | rem-free px but no clipping | yes, Aa control | 13-14px floor |
| 1.4.11 non-text 3:1 | yes | yes | yes |
| 2.4.7 visible focus | yes | yes | yes |
| 2.4.1 bypass blocks | skip link | skip link | skip link |
| 1.3.1 roles and relationships | nav/main/aside, aria-current | dialog + aria-modal | listbox, checkbox roles |
| 2.3.3 reduce motion | yes | switch + media query | media query |
| 4.1.2 name, role, value | aria-pressed, aria-expanded | same | aria-selected, aria-checked |

Notes: all three use `prefers-reduced-motion`, `:focus-visible` rings, and
live regions for the transcript. Every prototype keeps UI copy lowercase, which
matches the repo rule in `AGENTS.md`; the uppercase you see on some headings is
CSS `text-transform`, so the underlying text stays lowercase.

---

## Verification

These prototypes were tested, not just written.

- `check.py` - extracts every inline script, runs `node --check` on it, confirms
  every `getElementById` target exists, and checks tag balance. All four pass.
- `interact.py` - appends an assertion script to a copy of each page, renders it
  in headless Chrome, and reads results back out of the document title. 33
  assertions across the four files, all passing. Covers: section switching,
  message send, plan fold, change approval, palette open, drawer and panel
  toggling, text-size control, session switching, board rendering, density
  toggle, bulk approve.
- `smoke.sh` - headless render check that a page's boot path actually ran.
- `shot.sh` - 1440x900 screenshots in `shots/`.
- Visual check of each screenshot for overlap, clipping and missing panes.

## Not covered

- No real daemon calls. Send is simulated, so no turn runs.
- No dark/light variants, no other palettes. Layout only, as asked.
- Touch and mobile breakpoints are stubbed (one media query each), not designed.
- Mid-turn steering, find-in-session and slash autocomplete are shown as chips
  and hints, not implemented.
