# sketches — conceptual proof for GUI decisions

Design evidence, not product code. Each folder is one exploration: interactive HTML
variants plus captured renders of the state that was actually chosen. They exist so a
decision can be re-read months later without re-deriving it from the shipped widget.

Convention per folder:

- `index.html` — the gallery or the prototype itself (open it directly; no build step)
- `NN-<variant>/` — one folder per candidate layout, each with its own `index.html`
- `shots/` — PNG captures of the variants as rendered
- `README.md` — what was being decided, the trade-offs, and which variant won

Nothing here runs in the app and nothing here is imported by it. When a sketch is
superseded by shipped code, leave the folder in place and say so in its README; the
value is the record, not the artifact.

| folder | what it explores |
|---|---|
| `collections` | the collections surface |
| `composer-modes` | the composer's mode controls, four variations |
| `contextual-moves` | moving branches, kanban, memory review and changes out of Tools into context; two placements each, with a hub page explaining what relates to what |
| `dropdown-menus` | dropdown / command-menu treatments, including the chosen command menu |
| `gui-layouts` | four interactive layout prototypes for the shell |
| `ios-app` | iOS shell mockups: tab bar, panels, rail, chat-first |
| `mission-control` | mission-control / overwatch pane layout |
| `new-session-project-picker` | three ways to pick a project when starting a session (menu, composer chip, modal) |
| `palette-compare` | palette candidates, compared side by side |
| `plans-projects-overview` | four plans-surface layouts, including the chosen dropdown-split |
| `queue-automations-tools` | the consistency review of the three admin surfaces and their rebuilt mockups |
| `session-citizens` | how a session row is presented |
| `session-consolidation` | four ways to consolidate the session column and its panels |
| `session-sidebar-top` | the top of the session sidebar |
| `settings-tools` | settings and tools directory variations |
| `tasks-visualization` | five task-surface layouts, including the chosen 302 tree outline |
| `theme-configurator` | the theme configurator sketch |

Related, but not kept here: `.scratch/` holds throwaway session notes and one-off
scripts and is gitignored (owner decision 2027-01-01); durable proofs get promoted
into this directory, reusable maintenance scripts into `scripts/`. The audit trail
lives under `.hermes/audits/`, where new files are also gitignored.
