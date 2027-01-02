# Flutter GUI

## Overview

The Flutter desktop UI (`ui/flutter_ui/`) is the graphical counterpart to the terminal TUI. It targets macOS, linux, and windows from a single dart codebase, communicating with the platform over HTTP + WebSocket. Where the TUI leads on a feature, the Flutter GUI follows, and vice versa — see [tui](tui.md) for the terminal surface and the "ui conventions" section of `CLAUDE.md` for the parity rule.

## Problem

Power users want a keyboard-driven terminal experience; everyone else wants a pointer-friendly window. Maintaining two clients is only sustainable when feature parity is explicit, so neither surface silently regresses.

## Connection

The GUI talks to the daemon over HTTP + WebSocket and verifies the daemon
certificate by SHA-256 fingerprint pinning. The GUI endpoint must equal
`transport.http.addr` in `~/.meept/meept.json5`, including host and port: the
shipped template binds `127.0.0.1:8081`, and the GUI defaults to
`localhost:8081` (see `scripts/gui-daemon-connect.py`). If they differ, the GUI
sits in "connecting..." forever and no request reaches the daemon.

Authentication uses the per-installation dev key when
`transport.http.api_keys` is empty. The key is stored at `$MEEPT_HOME/dev_key`
(`$MEEPT_HOME` defaults to `~/.meept`) and honors the same `MEEPT_HOME`
override as the daemon, so set `MEEPT_HOME` consistently for both processes. A
mismatched home makes the GUI send one key while the daemon expects another,
which surfaces as a hard HTTP 418.

### First-run pairing (distribution builds)

A distributed GUI build carries NO embedded API key (`make build-gui-dist`,
issue #59). On first launch with no stored key:

1. **desktop** (kIsWeb false): the client auto-pairs by reading the local
   `$HOME/.meept/dev_key` file when it is readable (same machine, same
   `MEEPT_HOME`). Web never does this (no filesystem).
2. otherwise the **pairing gate** screen asks for the one-time pairing code
   the daemon prints to its console on startup (valid 15 minutes, single
   use, `crypto/rand`, loopback-only endpoints `GET /api/v1/pair/status` +
   `POST /api/v1/pair/exchange`).

The exchanged key is stored in client storage (keychain on macOS, local
storage on web) and the connection stack re-creates with it. Desktop builds
from `make build-gui` and `make devbuild` are also keyless: they use the same
local `$HOME/.meept/dev_key` read/pairing flow instead of embedding a key.
Only the explicit web-dev targets (`make gui-web-run` / `make gui-dev-server`)
embed the key, because a browser cannot read the local file; the pairing code
is never logged at info level.

### Connection status window (top-bar chip)

The top bar carries a `connected` / `connecting` / `disconnected` chip
(`ui/flutter_ui/lib/features/home/widgets/gui_topbar.dart`). Clicking it
opens the state-aware connection window (`connection_status.dart`,
`ConnectionStatusDialog`):

- **disconnected**: the target address, failed-attempt count, last attempt
  time, diagnosis tag and last failure detail, with `connect` and `close`.
- **connecting**: the target address, attempt number, next-retry countdown,
  last attempt and last failure detail, with `retry` (resets the backoff and
  tries immediately) and `close`.
- **connected**: the daemon address, live connection duration, daemon
  service info (state, pid, uptime, version, tls fingerprint,
  certificate), every configured MCP server with its runtime state and
  error count, and a `pair another client` section: `generate pairing code`
  calls `POST /api/v1/setup/pair/code` and shows the one-time code, its
  local expiry time, the instance URL and TLS fingerprint, plus a copy
  button. Daemon errors (for example a 403 local-plane-only refusal) render
  inline. Actions: `disconnect` and `close`.

## Surfaces

### Status bar

Bottom of every screen (`ui/flutter_ui/lib/widgets/status_bar.dart`). Mirrors `App.renderStatusBar` in `internal/tui/app.go`. The widget takes `selectedTabIndex` as a constructor param — the rest of the state is read via Riverpod.

**Transient override:** when `statusMessageProvider` is non-null (e.g. "session archived"), the transient message replaces the connection/status segments. The `verbosity:` element stays visible in both states — it is invariant across the bar via `_verbositySpan` — matching TUI.

When no transient message is set, segments render in code order, joined by `' · '`:

| # | segment | source | notes |
|---|---------|--------|-------|
| 1 | connection | `connectionStateProvider` + `connectionStatusProvider` | `● connected` or `○ disconnected` followed by the status string |
| 2 | session | `activeSessionProvider` | `session: <title.lowercase>`; **omitted entirely** when no session active or title is empty or `"default"` |
| 3 | fork lineage | `activeSessionProvider` + `sessionProvider` | `fork of <parent title.lowercase>` when the active session has `parentKind == 'fork'` and the parent row is loaded; bare `fork` when the parent is unloaded/archived; **conditional** (GUI-only: the TUI status bar has no fork-lineage span) |
| 4 | keybind hint | derived from `selectedTabIndex` (constructor param) | tab-specific: chat=`^k focus · / cmd · ^f find · ^v verbosity`, sessions=`dbl-click open · ⌫ archive`, other=`j/k navigate · enter select`. plans->projects overview redesign (2026-12-26): the GUI plans section dropped list keyboard nav, so its footer hint (the `kSectionHints` copy of this mapping, `gui_section.dart`) reads `project · mode · filter · select plan for detail`; the status-bar legacy-tab fallback is unchanged because the tabbed bar predates the rebuilt section |
| 5 | project | `currentProjectProvider` | `[name branch*]` (git mode, `*` appended when dirty) or `[local:name]`; **omitted entirely** when project is not active |
| 6 | verbosity | `verbosityProvider` | `verbosity: quiet\|normal\|verbose` — see [verbosity](#verbosity) below |
| 7 | acp | `acpStatusProvider` | `acp:<n>` live agents; omitted when 0 |
| 8 | pending changes | `sessionPendingChangesProvider` (status_bar.dart) | `<n> pending changes` in warning color via `SdkApiClient.listPendingChanges` for the active session; **conditional**, only while > 0 (TUI parity) |
| 9 | claims to review | `memoryReviewPendingProvider` (status_bar.dart) | `<n> claims to review` in warning color via `GET /api/v1/memory/review-queue` (the REST bridge to the same `memory.reviewQueue` RPC the TUI uses); **conditional**, only while > 0 (TUI parity) |
| 10 | acp permissions pending | `acpPermissionProvider` (status_bar.dart) | `<n> acp permissions pending` in warning color while the human relay has pending requests (TUI parity: `acp perms: N pending` — the label strings differ deliberately per surface, see [acp](acp.md) "Surface label parity note"); **conditional**, only while > 0; relay-global, not session-gated |

The status bar is always rendered on the home scaffold; it does not disappear on modals or dialogs. Project names are truncated to 16 grapheme clusters (`chars.length > 16`) using `String.characters` (grapheme-aware) to avoid splitting surrogate pairs.

### Command palette

Triggered by `Ctrl+X` on every platform (`ui/flutter_ui/lib/widgets/command_palette.dart`) — identical to the TUI `ctl-x` leader key per the UI-conventions parity rule (the former macOS-only `Cmd+X` variant was removed; same for `Ctrl+K` focus and `Ctrl+F` find). GUI palette keys themselves are hardcoded and not client-configurable (see the note in `config/client.json5`).

The palette is a modal overlay with a queryable list. Items:

- chat
- sessions
- plans
- tasks
- agents
- find…
- new session
- edit description
- projects

Keyboard navigation:

| key | action |
|-----|--------|
| `↑` / `↓` | move selection (wraps around) |
| `enter` | activate the highlighted item |
| `esc` | close the palette without activating |

Typing filters the list case-insensitively against item labels.

### Tool panels

Every tool panel opens through the router (`/tools/<name>`, and `/settings` for the settings screen) and renders inside the shared chrome in `ui/flutter_ui/lib/widgets/tool_panel_shell.dart`, so one control set works identically in every panel:

| control | action |
|---------|--------|
| back arrow (tooltip `back (esc)`) | leave the panel, return to the origin section (chat when none was remembered) |
| `esc` | same as the back arrow |

`exitToolPanel` pops a pushed detail page when the router can pop; otherwise it returns to the route the user came from (`toolReturnPathProvider`, set by `rememberToolOrigin`), falling back to `/`. Key events reach the primary focus first, so an inner `esc` consumer (the find bar, the command palette, a modal) keeps priority and the panel stays open.

### Tools directory

One registry lists the 10 GUI tools: `kToolEntries` in `ui/flutter_ui/lib/features/home/tools_dropdown.dart`, grouped `lookup` (memory, search, prompts) / `authoring` (reflection, skills) / `dev` (kanban) / `connect` (calendar, users) / `observe` (metrics, voice). `toolRoutePaths` / `toolRouteFor` stays the single route resolver; `openToolFromMenu` remains the shared open helper (the drawer's changes card and the palette's `projects` pick still use it).

Three directory entries were retired on 2026-12-30 because each duplicated a surface that lives in a better place: `branches` (the drawer's `branches` tab, `ContextTab.branches`), `changes` (the drawer's rebuilt changes review body, `_ChangesBody`) and `memory-review` (the overwatch attention queue, `attention_pane.dart`). Their legacy routes stay registered as redirects in `core/router.dart`, so palette rows, deep links and route restore keep working: `/tools/branches` → `/?drawer=branches`, `/tools/changes` → `/?drawer=changes`, `/tools/memory-review` → `/overwatch`. Pinned by `test/e2e/surface_tools_e2e_test.dart` ("retired duplicate entries").

The rail `tools` entry opens the tools hub at `/tools` inside the rail shell, so the rail, top bar and footer stay visible. The hub (`ui/flutter_ui/lib/features/tools/tools_hub.dart`) shows the grouped 10-tool list with a filter field on the left; the right pane carries the selected tool's title, description, refresh control and the same panel widget its `/tools/<name>` route mounts. **Settings is not in the tools list** — settings lives on the rail only (`/settings`). Back and esc from the hub, and from every tool panel's shared `ToolPanelShell`, return to the route the user came from; a direct open with nothing remembered goes to `/`.

Per-row availability is the DAEMON's answer, not a client guess. The hub renders `GET /api/v1/capabilities` (see [the HTTP API reference](../reference/http-api.md#capabilities)): one state per directory tool id — `ready` / `needs config` / `off`, with the daemon's `reason` shown verbatim, so a state is never carried by colour alone (`features/tools/tools_availability.dart`, `ToolAvailabilityState`). The client's older local probes (calendar `503`, `[kanban]` flags + a `listBoards` refusal, `multiuser.enabled`) survive ONLY as a fallback for a daemon that predates the endpoint (HTTP 404), and the state records which source produced the rendered answer (`AvailabilitySource`). An unknown wire state maps to no local state rather than a guess (`toolAvailabilityForCapabilityState` returns null) and such a row keeps the ready-by-default shape.

The terminal tool is not part of the GUI: there is no `/tools/terminal` route, no menu entry, no sidebar case, and no layout-4 quick-access item. The daemon-side PTY service and its HTTP endpoints are unchanged, so the TUI terminal surface still works.

### Settings command hub

`/settings` renders inside the rail shell (`ui/flutter_ui/lib/features/settings/settings_page.dart` -> `settings_hub.dart`, wrapped in `ToolPanelShell`), so the rail, top bar and footer stay mounted. It replaces the retired single-scroll settings panel (legacy `settings_panel.dart` stays in the tree but is unmounted).

- Left list: 13 high-level sections by name only — `connection`, `appearance`, `chat`, `speech`, `notifications`, `keybindings` (client.json5), `orchestrator`, `session aging`, `models`, `mcp servers`, `config files`, `users`, `setup` (daemon).
- Right pane: the selected section's topic cards (e.g. `appearance` -> palette, markdown rendering, chrome, timestamps) with Material switches, dropdowns and text fields. Dotted row keys auto-bind to the shared `clientConfigProvider` (`lib/providers/client_config_provider.dart`), which writes through `PATCH /api/v1/config/client`; orchestrator fields save through `PUT /api/v1/config/orchestrator`; `session aging` reads and writes the daemon main config through `GET`/`POST /api/v1/config/main`; `users` is read-only status.
- Tooltips: every row and its control carry plain-words help (`InfoTip` + `Tooltip` in `settings_row.dart`).
- Hidden syntax: structured settings never render dotted keys, JSON5 snippets or patch text. Raw JSON5 appears only under `config files`, behind a collapsed `edit raw` disclosure (client.json5, models.json5, menubar.json5, meept.json5).
- Save bar: appears only when the section has unsaved edits (`discard` / `save`); leaving with unsaved edits asks `discard and exit` through the open-panel exit guard. Back and esc return to the origin route.

#### Models and MCP sections

- `models` (daemon): edits the user `models.json5` through `GET`/`PUT
  /api/v1/config/models/structured` — 19 model slots (chat/work models,
  decision/safety slots, `disabled_providers`), `model_aliases`
  (add/edit/delete; `null` deletes an alias), and a read-only provider
  overview whose rows show each model's effective context limit and its
  source (`config`, `discovered`, `catalog`, `unknown`) from `model_meta`.
  Saving sends only the changed slots and aliases and reloads the daemon
  models runtime without a restart; unsaved edits guard section switches
  and exit.
- `mcp servers` (daemon): lists configured MCP client servers from
  `GET /api/v1/mcp/servers` (5 s poll), an enable switch
  (`PUT .../enabled`, optimistic with revert), an add/edit dialog
  (`POST /api/v1/mcp/servers`, `PUT /api/v1/mcp/servers/{name}`), and a
  delete with confirm (`DELETE /api/v1/mcp/servers/{name}`). Secret values
  arrive masked as `***` and untouched lines are sent back verbatim so the
  daemon restores the stored secrets.

#### Palette editor

Under `appearance` -> `palette`, the `rendering.ui_theme` row is registry-driven (every merged variant: built-ins plus `~/.meept/theme.json5`). An `edit palette` button opens the palette editor modal (`ui/flutter_ui/lib/features/settings/palette_editor_dialog.dart`): 19 role rows with hex fields and an HSV picker, a clickable miniature shell preview where tapping an element selects the role that styles it (activating a multi-role element again cycles through its roles), and Save, which writes the variant and applies it; the variant list refreshes through `paletteRevisionProvider`. On desktop Save writes `~/.meept/theme.json5` via `saveUserThemeVariant`; on web the dialog saves through the daemon (`POST /api/v1/themes`) and refreshes the registry from `GET /api/v1/themes`. The daemon write is loopback-only: a browser on the daemon host saves normally, while a remote web GUI (LAN/Tailscale) gets `403` `theme write is restricted to loopback clients` (shown as the dialog's error line) and cannot persist a palette; the `GET` list stays readable.

#### Background image

Two client.json5 keys under the `appearance` -> `palette` topic:

- `rendering.background_image` (bool, default `true`) — `show background image` switch (global, not per palette); `false` renders the app without the background picture.
- `rendering.background_image_file` (string, default `""`) — `background image` select. Background pictures are **palette-scoped**:
  - The bundled `gui-bg.png` asset belongs exclusively to the `meept` palette. `meept-clean` (a colour-identical duplicate of `meept`) and every other palette ship **no** built-in background picture; under them `BackgroundImage` renders its child only (no image, no tint matte) until the user adds a file for that palette.
  - User files are stored per palette at `~/.meept/backgrounds/<palette>/<file>`. The select offers `gui-bg (built in)` only when the active palette has a built-in asset, and always lists the active palette's own user files plus `choose image file...` (which opens a path dialog and copies a png/jpg/webp into the active palette folder). The select is disabled while the show switch is off; the `image path` row appears only after choosing a file (or when a custom file is already stored). Reflected live on palette switches.
  - `backgroundPrefsProvider` derives `show`, the resolved `file`, and the active palette from the client config store and palette registry; a stored file name that does not exist in the active palette's directory resolves to `""`, so rendering falls back to that palette's built-in asset (only `meept`) or none. Legacy flat files stored directly under `~/.meept/backgrounds/<file>` (the pre-palette-scoping layout) belong to the `meept` palette: under `meept` they still resolve and paint (after `~/.meept/backgrounds/meept/<file>` is checked first) and they appear in `meept`'s image select; under `meept-clean` and every other palette they neither resolve nor are listed. New uploads/copies always go to the active palette's folder. `BackgroundImage` / `TintedBackgroundImage` honour this on every mount and palette change.

#### Session aging card

`session aging` is a daemon settings section (`ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart`, body `SessionAgingCard` in `session_aging_card.dart`, key `session-aging-card`). It edits the global `[session.aging]` block of the daemon main config file and reads/writes it through the existing daemon-config HTTP surface: `GET /api/v1/config/main` (`{path, content, writable}`) to load and `POST /api/v1/config/main` (`{content: <json5 text>}`) to save. There is no config RPC; loopback hosts only.

Controls (all lowercase, pinned keys):

| key | control | label | config key |
|-----|---------|-------|------------|
| `session-aging-never-archive-hot` | switch | `keep collection members hot` (hint `never archive hot sessions`) | `session.aging.never_archive_hot` |
| `session-aging-keep-hot-days` | number | `keep hot period` (hint `days after last activity`) | `session.aging.keep_hot_days` |
| `session-aging-roll-together` | switch | `roll collection sessions together` | `session.aging.roll_together` |
| `session-aging-grace-days` | number | `archived grace` (hint `days after last activity`) | `session.aging.grace_days` |
| `session-aging-cold-grace-days` | number | `cold grace` (hint `days after last activity`) | `session.aging.cold_grace_days` |
| `session-aging-interval-hours` | number | `check interval` (hint `hours`) | `session.aging.interval_hours` |
| `session-aging-prune-instead-of-archive` | switch | `prune instead of archive` | `session.aging.prune_instead_of_archive` |
| `session-aging-save` | button | `save` | writes the block |

- Defaults when the `session.aging` block (or a key) is absent mirror the daemon: `keep_hot_days` 90, `never_archive_hot` on, `roll_together` on, `prune_instead_of_archive` off, `grace_days` 45, `cold_grace_days` 365, `interval_hours` 24. A missing `never_archive_hot` or `roll_together` reads as on.
- `keep hot period` is disabled while `keep collection members hot` is on (collection members are never archived in that state).
- Validation: the numeric fields must be whole numbers `>= 0`, and `archived grace` must be less than `cold grace`; an invalid value shows a visible error (`session-aging-error`) and blocks the save.
- Save semantics: the card decodes the current main config with `decodeJson5Object` (`lib/features/settings/json5_ish.dart`), sets the seven `session.aging` keys (always writing explicit `true`/`false` for the two boolean toggles), preserves every other top-level block and every sibling key inside `session.aging` (`enabled`, `archive_dir`, `search_archives`, `auto_thaw`), and re-encodes the document as indented JSON text before `POST /api/v1/config/main`. That re-encode drops JSON5 comments; the `config files` section's raw `meept.json5` editor remains the comment-preserving path for hand edits. A 400 (daemon json5 rejection) or 403 (non-loopback / read-only file) surfaces the daemon message in the card. A read-only main config disables the save button and shows a notice.

### Composer mic (speech-to-text)

When `stt.enabled` is true, the chat composer renders a 44x44 mic button (`composer-mic`, `chat_input.dart`) in its trailing controls, with tooltip/semantics `start dictation` / `stop dictation` and a `mic_none` / `mic` glyph. Tapping starts recording, tapping again stops and transcribes; the transcript inserts at the cursor, or sends immediately when `stt.auto_send` is true. Recording uses `stt.language`; failures surface in the composer status line (`speech-to-text failed: ...`). `sttProvider` (`lib/providers/stt_provider.dart`) reads `stt.enabled`, `stt.engine`, `stt.language` and `stt.auto_send` from the shared client config store; with `stt.enabled` false the mic is not rendered.

### Verbosity

Cycles through three levels (`ui/flutter_ui/lib/providers/verbosity_provider.dart`):

| level | tier | what shows (per `verbosity_provider.dart` docstring) |
|-------|------|------------|
| `quiet` | 0 | only high-level completion events |
| `normal` | 1 | tool results + agent completions (default) |
| `verbose` | 2 | everything including tool starts |

Cycled by **`Ctrl+V` on every platform** — deliberately not `Cmd+V` on macOS so the shortcut matches the TUI verbatim (`CLAUDE.md` UI conventions). The active level is shown in the status bar and gates which `agent_progress` WebSocket events the UI surfaces: events with `tier` greater than the current level are dropped client-side.

**Persistence:** each cycle fire-and-forgets a `PATCH /api/v1/config/client` with `{"chat": {"verbosity": "<name>"}}` so the choice survives app restarts (RFC 7396 merge-patch — unrelated keys in `client.json5` are preserved). The TUI does the equivalent via a direct disk write in its own Ctrl+V handler. UI state updates immediately; persistence failures are swallowed (best-effort — see `verbosity_provider.dart`).

### Agent tiles

The agents tab (`ui/flutter_ui/lib/features/agents/agents_tab.dart`) renders one tile per registered employee using a `SliverGridDelegateWithMaxCrossAxisExtent`:

```dart
maxCrossAxisExtent: 150
crossAxisSpacing:   8
mainAxisSpacing:    8
childAspectRatio:   2.6
```

Each tile is a single row: a 20px agent icon followed by the agent name in `bodySmall` with text ellipsis. Tiles are keyed by `ValueKey(agent.id)` so Riverpod rebuilds are stable across list mutations.

### Voice badge (voice-agent-visibility C3)

A voice-bound employee's tile carries a mic badge (`Icons.mic` + `Tooltip`) in the card trailing row, rendered only when the roster row's `voice_legs` is non-empty — voice-less fleets render nothing new. The tooltip text is `voice: <tts_voice>·<leg> (+haru)` (`(+haru)` only when `haru == true`; the space before `(` is a documented GUI-vs-TUI deviation from the TUI cell's no-space `+haru`, noted inline in `agents_tab.dart`). The roster `type:` line gains a `voice: <tts_voice>·<leg>` segment (`, '`-joined for multi-leg rows) under the same non-empty gate.

### Supervisor escalation element (bughunt C-5 mount)

The agents tab goals pane (the agent-detail surface, the same one the TUI detail view renders the element on) mounts `SupervisorStatusWidget` (`supervisor_status.dart`) when the event-sourced `supervisor_category` is present for the selected agent (`agentProvider.supervisorCategories`). The category is event-sourced only: `agent.model_escalated` rides the WS `agent_progress` lane, a supervisor-sourced payload carries the additive `supervisor_category` key (C-RS5), and a frame on that topic WITHOUT the key clears the element — the exact `supervisorStateMsg` semantics of `internal/tui/agents_panel.go`. The agents.roster serves no supervisor category, so this event cache is the only source on both surfaces; the element text is byte-matched to the TUI (`supervisor: <category>`, lowercase) and pinned by `test/features/agents/supervisor_mount_test.dart` plus the cross-surface gate fixture.

### Voice page haru leg name (bughunt C-4/G-4 parity)

The voice page's per-call status row renders the leg column from `voice.local.status` (`"<leg> - since <ts>"`). When a call's telemetry ring produces a `haru_leg_attached` event, the row's leg column flips to `local haru` — the GUI mirror of the TUI status token's leg flip (`internal/tui/models/voice.go` `StatusLine`/`ApplyHaruEvent`, `HaruStatusToken`). Same ring, same event, same status semantics; pinned by `test/features/voice/voice_page_test.dart` (bughunt C-4/G-4 case).

### Session archive UI

Mirrors the TUI's `d` / `shift+d` keys with pointer affordances. See [session.md → archive](session.md#archive) for the full semantics, RPC, and HTTP details. In short:

- default icon: `Icons.archive_outlined` — tap to toggle soft-archive
- archived tiles render at `Opacity(0.5)` (greyed)
- long-press opens a context menu with "delete permanently" (hard `DELETE`)
- double-tap activates the session and routes to chat (`tabActivationProvider = HomeTab.chat`, `context.go('/')`)

### Session origin filter + group modes (session-origin-views C4)

The sessions view (`ui/flutter_ui/lib/features/home/widgets/session_column.dart`) carries a TUI-parity control row above the tree: an origin dropdown (key `session-origin-filter`) cycling `all / human / voice / employee / agent / other` — default `human` (origins `tui`/`cli`/`gui`) — and a group-mode dropdown (key `session-group-mode`) cycling `project / employee / agent`. Same semantics as the TUI (`docs/workflows/tui.md`): `human`/`voice`/`employee`/`agent` fetch server-side via `GET /api/v1/sessions?origin=a,b`; `all`/`other` fetch everything and `other` client-drops the known origins (`originQueryParam` / `sessionMatchesOriginFilter` in `session_notifier.dart`), keeping the TUI complement rule so mcp/telegram/daemon/legacy `''` rows land in `other`. Buckets are collapsible with namespaced collapse keys (`proj:`/`emp:`/`ag:` prefixes) so a bucket name cannot collide across group modes; each bucket shows the newest 20 (`bucketRowCap` in `session_tree.dart`) with a `show more (N)` tile that raises that bucket's slice by 20 per press, no refetch. Startup restore/auto-resume always scan an unfiltered `all`-origins fetch (`_sessionsForRestore` in `session_notifier.dart`) so the visible filter can never hide a session from restore. The `Session.origin` field is parsed from the API row (`api_models.dart`).

### Sessions collections lane

TUI-parity lane switch + collections list layered on the same session column (`ui/flutter_ui/lib/features/home/widgets/session_column.dart`, lane widgets in `collections_lane.dart`, dialog in `new_collection_dialog.dart`, model in `lib/models/collection.dart`). Backend: HTTP `/api/v1/session-collections` CRUD + member routes (RPC `session.collection.*`). All text lowercase.

- Header layout (owner correction 2026-12-29): three rows in the column header — the lane tab row with extra top spacing (16px of whitespace above `session-header-tabs`), an icons row (key `session-header-icons`) holding the search icon (`session-search`), the lane-aware `+` (`session-new`) and the `<<` collapse control (`session-column-collapse`), then the filter summary line BENEATH the icons (key `session-header-filter`, wrapping `session-filter-button` which opens the filter popover). Three-lanes grouping adds its own `session-lane-tabs` row below.
- Lane switch: `sessions` | `collections` in the column header (keys `session-lane-sessions`, `session-lane-collections`); the active lane is marked. Switching lane clears any collection filter and the inline search query. The `+` (`session-new`) is lane-aware: in `sessions` it opens the new-session modal (`new session` semantics); in `collections` it opens the new-collection dialog directly (`new collection` semantics) when no collection is picked, and when a collection IS picked (active collection id set) it opens an anchored context menu under the `+` with two lowercase items — `modify collection` (`session-collection-menu-modify`) and `new collection` (`session-collection-menu-new`). `new collection` opens the same empty create dialog; `modify collection` opens the same dialog prefilled in edit mode. The collections lane has no duplicate in-lane `+`.
- Inline search: tapping `session-search` toggles a header text box (`session-search-field`, autofocus, lowercase hint `search sessions` / `search collections`) with an explicit `clear` (`session-search-clear`) and close (`session-search-close`) control. In `sessions` lane, typing (debounced ~250ms) or submitting calls `POST /api/v1/search/semantic` with `scope: sessions` and filters the visible session rows to the result session ids (`type: session` -> `id`; message hits -> `session_id`); empty query restores the unfiltered list, server errors render inline lowercase (`session-search-error`), and the search composes with the filter popover and filter pills. In `collections` lane the semantic endpoint has no collections scope, so the query filters the rendered collection rows client-side by case-insensitive substring over name + description (documented in code). Closing clears the query and restores the view.
- Collections lane (key `collections-lane`): one row per collection (`collection-row-<id>`) showing the name, member count (`N sessions`, or `N sessions · M automations` when the collection has automation members), and the derived retention state read live from the main config: `hot · never archived` when `session.aging.never_archive_hot` is effective (the default), else `hot until <last_activity + keep_hot_days>`. Empty state invites creating one; a search with no matches shows `no matching collections`.
- Read-only aging policy row removed (owner correction 2026-12-29): the collections lane no longer renders the inline policy chips or the `settings` link (`collection-policy-row` / `collection-policy-settings` are gone). The settings page (`session aging` card, reached from the rail settings entry) owns those knobs; each collection row keeps its derived retention state.
- `+` control in the header opens the `new-collection-dialog` (key): `collection-name-field`, `collection-description-field`, a source tab toggle (`collection-picker-tab-sessions` | `collection-picker-tab-automations`) above a searchable multi-select picker (`collection-picker-search`) with a footer count (`collection-picker-count`, `<N> selected`, counting both sources). The sessions source filters `collection-picker-session-<id>` rows by session title/id; the automations source lists scheduler jobs from `GET /api/v1/scheduler/jobs` as `collection-picker-automation-<id>` rows filtered by job name/id (case-insensitive). `collection-create-submit` POSTs `{name, description, session_ids, automation_ids}` to `/api/v1/session-collections` (`automation_ids` is always sent, possibly empty).
- Modify collection (owner UI correction 2026-12-29): the same dialog in edit mode — opened from the `+` context menu on a picked collection — uses lowercase `modify collection` title and `save` action, prefills name/description, selects the collection's `member_ids` (intersected with loaded sessions for the picker rows) and `automation_ids`, starts on the `sessions` source tab, and pre-fills the footer count with members + automations. `save` (same `collection-create-submit` key) does sequential requests: `PATCH /api/v1/session-collections/{id}` (`updateCollection`) only when name or description changed, then the membership DIFF — `POST .../members {session_id}` for newly selected sessions and `DELETE .../members/{id}` for dropped ones, `POST .../members {automation_id}` for new automations (`addCollectionAutomation`) and `DELETE .../members/{id}?kind=automation` for dropped ones (`removeCollectionAutomation`). Errors surface lowercase in the dialog like the create path; the lane reflects the updated name/description/counts after save.
- On create the new collection appears in the lane and its member session rows carry a chip (`session-collection-chip-<id>`).
- Collections lane session feed (owner correction 2026-12-29): the feed renders ONLY the active (picked) collection's member sessions — non-member sessions never appear in the collections lane. With no collection picked (including after re-picking the active collection to clear it, or switching lane) the feed area is empty with the lowercase hint `pick a collection to see its sessions` (`collections-hint`) and zero session rows. Picking a collection row filters the feed to its members; no per-collection retention controls render.

### Cached detail providers

A `FutureProvider.family<Session, String>` (`sessionDetailFamily` in `ui/flutter_ui/lib/providers/session_detail.dart`) provides per-id caching for the sessions detail pane.

`SessionsDetailPane` accepts an optional `sessionId`; when provided it consumes `sessionDetailFamily(sessionId)` instead of re-fetching, so navigation from the sessions list into a detail view reuses the cached row data. `HomeScreen` also warms the cache for the `default` session on connect.

### Provider request lifetime (dispose cancels in-flight dio)

A provider that can be disposed while its HTTP request is still out must cancel that request, or dio keeps its connect/receive timeout timers armed after the owning widget tree is gone. In widget tests that is the framework's teardown failure ("a timer is still pending even after the widget tree was disposed"); in a running app it is a request that outlives the screen which asked for it (issue #285).

The contract, uniformly: create a `CancelToken`, register `ref.onDispose(cancel.cancel)` (or cancel it from the notifier's `dispose`), pass it into the dio call, and keep the provider's public type and resolved value unchanged so no caller changes — a cancelled fetch resolves the same fallback a failed one does (`0`, `null`, or an empty list).

| surface | provider | cancel seam |
|---------|----------|-------------|
| status bar `N claims to review` | `memoryReviewPendingProvider` (`widgets/status_bar.dart`) | `ref.onDispose` → `client.dio.get(..., cancelToken:)` |
| status bar / drawer / footer pending count | `sessionPendingChangeEntriesProvider` (`providers/session_pending_changes.dart`) | `ref.onDispose` → `SdkApiClient.listPendingChanges(..., cancelToken:)` |

`SdkApiClient._getList` rethrows dio's own cancellation instead of wrapping it in `SdkApiException`, so a caller can tell "cancelled" from "the daemon rejected this" (`CancelToken.isCancel`). `test/e2e/gui_provider_dispose_cancel_test.dart` is the gate: it parks one real request per surface on a daemon that never answers, unmounts the tree, disposes the container, and asserts no dio timer is still armed.

### ACP permission relay dialog

TUI-parity surface for the human permission relay (full contract in
[acp.md](acp.md) "Relay surfaces"). `ui/flutter_ui/lib/providers/acp_permission_provider.dart`
subscribes via `websocket.subscribeToAcpPermissions()` to the WS
`agent_progress` frames on `acp.permission.requested`/`.resolved`
(race-safe snapshot merge; an HTTP-resolve elsewhere dismisses the dialog
through the resolved frame, same as the TUI modal walking its FIFO queue).
`ui/flutter_ui/lib/widgets/acp_permission_dialog.dart` shows
"AcpPermissionDialog" — title `acp permission request (xN)` while
requests stack — with lowercase `allow`/`deny` buttons (plus a third
`always` button rendered iff the requested frame's `options` carry an
`allow_always`-kind entry; acp-always-allow leaf 02) that POST
`/api/v1/acp/permissions/resolve`; a failed resolve keeps the dialog open
and retains the error for retry. The status badge/count span is unchanged
by the always option (pending count looks the same either way). The
dialog host is mounted by the
`MaterialApp.builder` in `ui/flutter_ui/lib/core/router.dart` above the
Navigator (via `rootNavigatorKey`) so it renders regardless of the active
route, mirroring the TUI's `runModal` layering; it is web-safe (no
`dart:io`). The status bar shows the `<n> acp permissions pending` span
(segment 10 above) while any request awaits an answer.

### Overwatch tab (overwatch-tab tree, 2026-12)

The GUI's mission-control surface, routed from `GuiSection.overwatch` next to
Agents (`lib/features/overwatch/`). Board mode: a project rail (ALL bucket +
per-project cards with mission/ask/cost rollups) over a mission-card grid;
`selectedProjectProvider`/`selectedMissionProvider` drive the board -> drill
swap — card taps enter drill (MissionPanes GRAPH/COST/VERDICTS left,
AttentionPane decision queue right, per the mockup), the back affordance
clears both providers. Data sources are the OW contracts: OW-C1
`GET /api/v1/projects/{id}/missions` (missions carry goal/plans/tasks/rollup/
asks + the leaf-07 `verdicts[]` fold-in) and OW-C2 `GET /api/v1/attention`
(gate_approval/task_approval/budget/reopen/blocked, plus `changes` from issue
#287 — staged file changes, session-scoped at the source and attributed to a
project through the session binding, resolved through `changes.accept`). Drift rule: asks badges
and the pane watch the SAME `attentionProvider` — one count path. Resolve
dispatches the feed's own envelope through `/api/v1/bus/call`: the item-level
rpc names the live option, and leaf-07 option-level `options[].resolve`
carries task_approval's paired reject -> `task.reject` and the `changes` kind's
paired `changes.reject` (options with no backend rpc stay disabled with a
tooltip — gate_approval's decline, budget's continue, reopen's leave closed,
and both of blocked's options). Poll cadence is 15s, armed only
while the tab is visible (activation-gated like the agents tab); failed polls
keep the last data behind the stale banner. Theme follows AppPalette via
`OverwatchColors` getters only (no literal hex — gate test). Pinned by
`test/e2e/overwatch_*_test.dart` (integration path:
`overwatch_integration_test.dart`).

The attention pane is ONE ordered queue over THREE client-side sources
(`features/overwatch/attention_combined_provider.dart`,
`combinedAttentionProvider`): the OW-C2 feed above, pending memory claims
(`listMemoryReviewQueue`, `memory.reviewQueue`) and pending reflection
proposals (`getReflectionProposalsRaw`). Memory claims and reflection proposals
used to be reachable only from the retired `/tools/memory-review` panel and the
reflection panel; the fold is CLIENT-SIDE — the daemon's attention-feed schema
is untouched and no new item kind is asked of it.

- Origin is carried, never guessed: every row keeps its `AttentionOrigin`
  (`attention` / `memory` / `reflection`) and the id its source's own verb
  takes, so resolve routes to the seam that source really owns —
  `resolveAttention` (with the feed's per-option rule) for feed items,
  `promoteClaim` / `rejectClaim` for memory claims, and
  `applyReflectionProposal` / `skipReflectionProposal` for reflection
  proposals. No origin invents an RPC.
- Pane ids are the raw feed id for feed rows and `<origin>:<native id>` for the
  two side sources, so the journaled set and the per-card spinner key all three
  origins through one map.
- Order: actionable before read-only (a card nobody can press never sits at the
  top), then newest first by the timestamp each source carries (`age_secs` for
  feed items, `created_at` for claims and proposals); a row with no timestamp
  sorts last and renders `no timestamp`; ties break on origin order then id.
- Header counts: `N open · M journaled`, plus `K memory` / `K reflection` only
  for origins that actually hold open asks (an all-feed queue reads exactly as
  before), or `queue drained` when empty.
- Side sources ride the board's 15 s poll (one load per fully-successful poll —
  two extra requests per tick, ~16/min against the daemon's default 1200/min
  per-identity budget, burst 200; loopback callers are exempt) and
  reload after every side resolve. Each leg is independent and best-effort: a
  failing or still-loading memory/reflection leg is named in the pane and never
  reads as `nothing pending`.
- Pinned by `test/e2e/overwatch_*_test.dart` and the combined-provider unit
  tests.

### Chat header (branch chip)

`ChatView` (`ui/flutter_ui/lib/features/chat/chat_view.dart`) renders a 48px
surface band with the session title on the left and, when the session's bound
project is a git repo with a live branch, a branch chip (`chat-header-branch`,
lowercase branch name).

The chip is **session-scoped**: `session.projectId` →
`projectStatusProvider(projectId)` (`lib/providers/project_provider.dart`,
the same feed the status bar's project segment uses) →
`GET /api/v1/projects` + `GET /api/v1/projects/{id}/status`. No active
session, no bound project, a `local`-mode project, a git project whose status
read fails, or an empty branch all render **no chip** — never a placeholder.
The header deliberately does NOT fall back to `currentProjectProvider`: that
notifier names the first `status == "active"` project in the daemon list, so
it would label an unbound session after whichever project sorted first.
Branch switches through the projects panel invalidate the project-status
provider, so the chip and the status bar's project part pick up the new
branch instead of a cached one.

### Fork session action (threads-removal 04-gui-fork)

The GUI's session fork action lives on two surfaces and hits the same HTTP
endpoint (`POST /api/v1/sessions/{id}/fork`, `SdkApiClient.forkSession`) via
`SessionNotifier.forkSession` (which appends the new row to the local session
list and makes it the active session):

- **Message bubble** (`ui/flutter_ui/lib/features/chat/chat_message_bubble.dart`):
  secondary tap or long-press opens a one-item context menu with `fork session`,
  enabled only when the bubble carries a persisted (int-parseable) message id;
  live turn bubbles with synthetic ids show it disabled. The shared
  `fork session` dialog (`ui/flutter_ui/lib/dialogs/fork_session_dialog.dart`)
  prefills `fork of <session title>`; on submit the fork is anchored at that
  message id.
- **Session row** (`ui/flutter_ui/lib/features/home/widgets/session_column.dart`):
  the row context menu carries `fork session`, enabled only when the session
  has a `leaf_message_id`; it forks at the leaf with the same dialog.

On success the fork becomes the active session and the status line shows
`forked: <title.lowercase>`; a failure shows `fork failed: <error>` and never
navigates. A forked session's status bar then carries the `fork of <parent>`
lineage segment (segment 3 above).

### Automations tab (dsh-autoparity 04, 2026-12)

- automations section (rail key a, rail-only): /automations, chips enabled|paused|ended|all (ended client-side per plan R8), rows show name, friendly schedule label, next run; row menu run now / pause / resume / delete (confirm-first); run-now refusals pin the verbatim error on the row; detail page = rules + records tabs with conversation links.

Detail page (`features/automations/automation_detail.dart`, route
`/automations/detail`, full-screen over the shell with the job view riding
`extra`; opened by row tap from the list). Rules tab rows (each omitted
when its field is missing, so pre-C5 daemon payloads still render): name,
friendly schedule label + raw cron, timing kind, type, enabled/paused/ended
pill, `next run` / `last run`, run count + last error, permission posture
(`full | workspace-write | read-only`, unset renders `inherit`), and — while
`floor_ends_at` is in the future — `delivery floor: locked until <time>`:
the C4 floor makes run-now refuse until that timestamp, and RunNow's
refusal text is pinned verbatim on the page. The target row shows the kind
and, for `session`/minted `new_once`/post-first-run `new`, a
`session <short id>` link; a `new_once` job whose session has not been
reserved yet renders a non-link `pending creation` pill (C2).

Records tab (`GET /api/v1/scheduler/jobs/{id}/history`, 04/01): delivery
receipts newest-first, each row a status pill (`pending` / `in_flight` /
`delivered`), local scheduled/delivered times, the prompt's first line
muted, `recovery_note` when set, and a `view conversation` button. `load
more` pages with `before=<oldest rendered message_id>` (the server cursor
is exclusive); repeat pages dedupe by message_id and collapse the button,
so paging never loops. Empty state: `no deliveries yet`.

Conversation linkage: there is no per-session deep-link route — the
sessions detail pane is state-driven, so a link tap fetches the session by
id (`getSession`), sets `activeSessionProvider`, and `go('/sessions')`; an
unknown/unfetchable id shows `session <id> not available` as a snack bar
and never throws (a minted-but-archived session legitimately has no
conversation to open). This pins dsh R4 "every run is a chat entry".

Parity deviation (documented per the repo rule, plan 04-Q1 / ruling R7):
the rail key `a` has no TUI counterpart yet — the TUI has no automation
view, so the GUI section is key-only until a TUI surface lands.

### Shell (rail, context column, drawer, footer)

There is exactly ONE shell: `GuiShell` in
`ui/flutter_ui/lib/features/home/gui_shell.dart`. The router renders it for every
section route (`core/router.dart`, `_LayoutShell`), and the section comes from
the route, so the rail, top bar, body, column and footer always agree. The
former `gui.layout` fork (`toptabs` / `sidebar`) and its five preview layouts are
gone; a persisted `gui.layout` value is still read by
`StorageService.getGuiLayout()` for one release and ignored.

Geometry (GUI-C2, frozen):

| element | value |
|---|---|
| rail | 68 wide (44 icon-only when the window is under 720 tall); item 60 x 52, icon 15px, label 9.5px |
| top bar | 48 tall |
| context column | 288 default, 240-380 resizable |
| drawer | 340, collapsing to exactly 0 (no gap) |
| footer | 32 tall |
| composer | 100% of the centre pane; conversation column 100% with a 16px side inset (no fractional cap) |
| chat transcript | 16px left inset (matches the composer); on the right the list keeps the same 16px text gutter plus the 8px scrollbar thumb, and the scrollbar itself sits 6px off the pane edge (so the right side no longer reads tighter than the left) |
| composer mode rail | three 30x30 icon buttons (steer / verbose / tts) top-aligned left of the entry; entry auto-expands to 16 lines |
| collapse handles | 22px hit / 12px visual strips; right-drawer outward handle inside the drawer slot |
| session header | tabs row + one filter row (status/origin/grouping in a popover); three-lane tabs only in three-lanes mode |

Seven sections, in `GuiSection` declaration order — that order IS the rail order
and the `ctrl`+1..7 order (`core/gui_section.dart`):

```
c chat   s sessions   l plans   t tasks   e agents   o overwatch   q queue
```

`projects` takes `p` and `overwatch` takes `o` (the TUI's bindings), which is
why `plans` is `l`. The rail prints these letters; it does not hard-code digits.

Accent law (GUI-C3):

- Accents come from `AppPalette` roles only: `primary` for active nav and the
  primary action, `secondary` for positive/in-progress state and tool traces,
  `surface`/`surfaceAlt` for panels, `border` for rules. Zero literal hex in
  `lib/`.
- The `info` role is banned in this shell (blue). Informational marks use
  `secondary`.
- Brand text is `meept`, lowercase, spelled out.

#### Session lineage surfaces

The session detail dialog (`features/home/widgets/session_detail_dialog.dart`)
renders a `lineage` section fetched from `GET /api/v1/sessions/{id}/lineage`:
the direct parent row and the clickable children list (capped at 6, then
`+N more`); clicking either switches `activeSessionProvider` to that session
and closes the dialog. Step rows in the Tasks section show their `session_id` /
`conversation_id` provenance when present on the step wire. (The drawer's
`include lineage` tasks toggle retired with the drawer Tasks tab: the Tasks
section is project-scoped, not session-scoped, so a lineage-inclusive task
list is no longer a thing to toggle.)

#### Drawer tabs

The drawer (`features/home/widgets/context_drawer.dart`, `ContextDrawer`) hosts
five tabs: `session`, `plans`, `branches`, `trace`, `changes` (`ContextTab`).

The `branches` tab (2026-12-30, `features/home/widgets/drawer_branches_tab.dart`)
IS the branches surface — the retired `/tools/branches` route redirects to
`/?drawer=branches`. Git branches are PROJECT-scoped
(`GET /api/v1/projects/{id}/branches`), so the tab renders the SELECTED PLAN's
project's branches (`drawerActivePlanProvider`) and marks two facts in words,
never colour alone:

- `current` on the branch the daemon has checked out (`is_current`, or `is_head`
  when the worktree is detached; such a row also tags `detached`).
- `THIS PLAN` on the branch the plan recorded on its worktree binding
  (`Plan.worktree_branch`, set by the phase provisioner). That is normally a
  REAL branch the plan's phase worktree lives on — `meept/phase/<task>/<phase>`
  (`internal/plan.PhaseWorktreeBranch`), which a user can list, check out and
  merge — and the row carrying it is a normal branch row of the project. When
  the plan has no binding — serial mode, a non-git project, a legacy row — the
  branch its SOURCE SESSION recorded in `detection_context.git_branch` stands in
  (`sessionRecordedBranchProvider`). When neither names one, the header says
  `shows the project's current branch` instead of guessing; when the named
  branch is not in the project's list it says that too (`plan's branch <name>
  is not in this project's branches; shows the project's current branch`).
- `detached at <sha>` (LEGACY / edge case): a binding recorded by an older
  daemon, or one describing a pre-existing worktree whose HEAD really is
  detached. Phase worktrees are created on named branches now, so this is no
  longer the normal case; when it does appear the pane states it in words
  (`the plan works detached at <sha>`) and tags NO branch — the session fallback
  is skipped, because claiming the session's branch would name a branch the plan
  is not on.
- Header: `project <name-or-id>` / `plan <title>` plus that scope sentence. No
  plan → `no active plan`; a plan with no project → `plan has no project;
  branches are project-scoped` (the projects list is not a substitute: the plan
  picks the scope).
- The only action is a confirm-gated `checkout` on a non-current row, through
  `SdkApiClient.checkoutBranch` (`POST /api/v1/projects/{id}/checkout`); no
  button exists without that seam. Keys: `drawer-branch-row:<name>`,
  `drawer-branch-plan:<name>`.

The `tasks` tab is RETIRED (302-tree-outline ship): tasks have exactly one surface, the
full-width rail section `features/tasks/tasks_section.dart` mounted for
`GuiSection.tasks` — see `docs/workflows/tasks-visualization.md`. The `changes` tab renders the OW-C2
attention feed's `changes` kind as GUI-C4 decision cards
(`features/home/widgets/change_card.dart`, `changeCardsFromAttention`): the
feed is the only source, `changeCardsProvider`
(`providers/session_pending_changes.dart`) filters `kind == "changes"`, and the
tab asks for one feed read when it opens because the feed's 15s poll is armed by
the Overwatch tab's visibility gate. The pending-changes registry still feeds the
counts (footer chip, status bar, session-column review pill) but no longer feeds
a card anywhere. This tab IS the changes review surface: the `/tools/changes`
panel duplicated it and was retired on 2026-12-30, so the route redirects to
`/?drawer=changes` and the tab's own bulk row no longer links to a panel.
Resolve is option-level: `A` (`changes.accept`) takes the same
`acceptPendingChange` call the retired panel took, `B` dispatches its own
`changes.reject` envelope through `/api/v1/bus/call`, and an option the feed
gives no resolve renders disabled with a tooltip. Either pick re-polls the feed
and invalidates the pending-change counts, so the card goes and the chips follow.
Pinned by `test/e2e/gui_change_cards_feed_test.dart` and
`test/e2e/surface_plans_tasks_e2e_test.dart` (changes group).

The tab has TWO modes under one `pending | journal` switch
(`drawer-changes-mode`, pills `drawer-changes-mode-pending` /
`drawer-changes-mode-journal`; the selected pill carries `Semantics(selected:
true)`, so `pending` being the default is pinnable without reading private
state — two pills, not a TabBar, because the drawer body is one scrolling
column):

- `pending` (default) is the review half described above: attention-feed cards,
  the registry's diff bytes for the selected row (`_kDrawerMaxChangeRows` = 8
  rows, then a `+n more` line naming the remainder), per-file `A`/`B` and the
  bulk row.
- `journal` lists ACCEPTED entries from
  `GET /api/v1/changes/journal?session=&limit=` (`_kDrawerJournalLimit` = 50,
  rendered exactly as the daemon ordered and capped it — never an implied
  "all"): path, status word, accepted-at and the session when the wire carries
  one, each with a CONFIRM-GATED revert (`revert` arms `confirm revert`; the RPC
  `POST /api/v1/changes/journal/{id}/revert` via `revertJournalEntry` fires once
  from the confirm and the row stays inert while in flight). Reverted, expired
  and superseded entries are terminal and carry no control; the result line is
  `reverted: <path>` or `revert failed: <reason>`. A `503 change journal not
  enabled` is a STATE, not an error: the tab prints `change journal not enabled`
  once and never retries on its own (a re-read happens only on a fresh mount, or
  when switching to `journal` before any read completed). The journal read rides
  the SAME one-second activation tick as the pending half — one activation site,
  no HTTP before it fires (POL-05).

#### Key map

Bare letters dispatch (no modifier), through one path:
`LeaderKeyController.onSingleKey` (`core/shortcuts.dart`) →
`GuiShell._dispatchSingleKey` → `kSectionKeys` for a section or
`CommandPalette.keyIndex` for everything else → `applyPaletteItem`
(`features/home/widgets/palette_dialog.dart`), the same function the palette
dialog uses, so a pressed letter and a clicked row cannot diverge. A focused
text field wins: the shell declines every bare key while an `EditableText` has
focus, so typing `l` into the composer or the palette filter never navigates.
Pinned by `test/e2e/gui_key_dispatch_test.dart`.

| key | action | destination |
|---|---|---|
| `c` | chat | `/` |
| `s` | sessions | `/sessions` |
| `l` | plans | `/plans` |
| `t` | tasks | `/tasks` |
| `e` | agents | `/agents` |
| `o` | overwatch | `/overwatch` |
| `q` | queue | `/queue` |
| `p` | projects | `/?drawer=branches` (the sessions drawer's branches tab; `/tools/branches` redirects here) |
| `w` | voice | `/tools/voice` |
| `/` | search | `/tools/search` |
| `f` | find (sessions section only) | `/tools/search` |
| `a` | activity view | `/activity` |
| `b` | kanban board | `/kanban` |
| `i` | intake status | `/intake` |
| `m` | memory | `/tools/memory` |
| `v` | memory review | `/overwatch` (the attention queue; `/tools/memory-review` redirects here) |
| `u` | users | users panel |
| `r` | edit description | session description dialog |
| `n` | new session | sessions section, then create |
| `?` | shortcut reference | help dialog |
| `ctrl+x` | command palette | modal |
| `ctrl+k` | focus composer | chat section |
| `ctrl+f` | find in session | chat section |
| `ctrl+v` | cycle verbosity | status |
| `ctrl+p` | fuzzy finder | `/tools/search` |
| `ctrl+s` | steer / sessions | chat or `/sessions` |
| `ctrl+t` | toggle tts | status |
| `ctrl+c` | stop the active turn | chat |
| `esc` | stop the active turn (composer focused, nothing open above it) | chat |
| `cmd+\` / `ctrl+\` | toggle the drawer | shell |
| `esc` | close drawer / dismiss dialog | shell |

The two `esc` rows are one binding with a precedence rule (issue #282): while
the composer holds focus, no dialog/palette/find bar is open and a turn is in
flight, Escape stops that turn through the SAME stop path an explicit stop uses
(`ChatNotifier.stopTurn` → the `/stop` steer) rather than blurring. Anything
open above the composer keeps its own Escape, and an idle composer keeps the
dismiss/blur meaning. The transcript records the cancel as a persistent
`notice` entry (`turn cancelled`, muted row, no bubble), never a snackbar; the
composer's hint line states which of the two Escape means is armed
(`esc stop turn` vs `esc dismiss`).

`queue` is the one section with no palette row (documented as `palette:queue` in
the TUI parity manifest); its `q` still switches sections because section keys
are read from `kSectionKeys`, not from the palette list.

### Route restore (ui-view-restore leaf 02; issue #299 fix A)

`services/route_restore.dart`: at startup `main()` calls `loadRestoredRoute()`
and seeds the module-level `gRestoredRoute` before the router builds, so the
first frame opens on the last route (`core/router.dart` `buildRouter` reads it
as the `initialLocation`; explicit argument wins, `/` is the fallback). The
restore GATE (`ui.restore.flutter`) is read from the hand-edited
`client.json5`; the saved ROUTE is read from the machine-owned
`ui-state.json5` store, served at `GET /api/v1/config/ui-state`.

Every route change fires a debounced (500ms) read-modify-write of the state
store: GET the current file, set `last_view.flutter`, PUT the whole thing
back via `SdkApiClient.setUIState` — so the TUI's `last_view.tui` sibling key
survives, and client.json5 (the hand-edited file) is never written by a
navigation. Restore is skipped when `ui.restore.flutter` is explicitly
`false`, the saved value is not a `/`-prefixed path, or the fetch fails (any
failure degrades to `/`; nothing throws). `meept://` deep links keep
priority: they navigate after launch and overwrite whatever the restore
seeded.

## Formatting

Dart code under `ui/flutter_ui/` is formatted with `dart format` and kept that
way. Two make targets cover it:

| command | what it does |
|---------|--------------|
| `make fmt-gui` | formats the tree in place (`dart format ui/flutter_ui`) |
| `make fmt-check-gui` | check only; exits non-zero when any Dart file needs formatting |

`make fmt-check-gui` is part of `make lint-ci`, so the CI-shaped gate fails on
unformatted Dart. It also runs at commit time: the pre-commit hook
`.githooks/pre-commit-dart-format` (step 17 of `.githooks/pre-commit`) checks
only the Dart files staged in the commit and blocks the commit when one is
unformatted, so an unrelated unformatted file elsewhere does not stop you.

Both targets resolve the dart binary the same way: `dart` on PATH first, then
the dart bundled with the Flutter SDK
(`flutter/bin/cache/dart-sdk/bin/dart`). Override with `DART=/path/to/dart` on
the make command line. When no dart is found the check fails with a clear error
instead of passing silently.

Run `make fmt-gui` before staging Dart changes.

The tree is briefly red while this is adopted: a one-time reformat of the
existing unformatted files is being applied in a separate change, so until it
lands `make fmt-check-gui` and `make lint-ci` fail on those files. After it
lands the tree is clean and both gates stay green.

## Edge cases

- **Grey transcript on session swap:** `ChatMessageList` previously showed "no messages yet" during the brief window between selecting a new session and the messages RPC resolving. The empty-state now checks `chatState.isLoading` before rendering the placeholder, so a loading session never shows a stale empty message.
- **Platform key parity:** `Ctrl+V` (not `Cmd+V`) cycles verbosity on macOS; the TUI and Flutter surfaces use identical shortcuts. Document deviations from this rule explicitly.
- **Plan-gate approval affordance (documented TUI/GUI parity deviation, interactive-usability D-3):** when a strategic gate parks a task at approval (`task.pending_approval`), the TUI renders an approval card directly in the chat transcript (`internal/tui/app.go`, the `task.pending_approval` event case; `/plan approve|reject <task-id>` drives `task.approve`/`task.reject` — `internal/tui/command_handler.go` `executePlanApproval`). The GUI chat-stream plan bubbles render gate STATUS only; the approve/reject actions live in the plans tab (`plans_tab.dart` — the `pending_approval` card wires `approvePlan`/`rejectPlan`), with the tab-flash notice drawing the operator there when a new gate opens. Deliberate, not an omission: in the GUI the chat stream is a read-oriented transcript and the plans tab is the single decision surface, so gate actions keep one home per surface instead of two competing buttons. Documented per the repo parity rule (interactive-usability tree, Open Item D-3).

---

*Initial version covers status bar, command palette, verbosity, agent tiles, session archive UI, cached detail providers, and layout modes (2026-06 Flutter GUI gap fixes + 2026-07 sidebar layout).*

## iOS build (wave 1 of the iOS port, #592)

- **Runner:** `ui/flutter_ui/ios/` (generated with `flutter create --platforms=ios --org com.meept .`).
  Bundle id `com.meept.ui` (tests `.RunnerTests`), display name `meept`.
  Info.plist carries `NSMicrophoneUsageDescription`, `NSSpeechRecognitionUsageDescription`,
  and the `meept` URL scheme; `ios/Runner/DeepLinkChannel.swift` bridges
  `meept://` into the Dart `com.meept/deep_link` channel (`getInitialLink` /
  `onDeepLink`), mirroring the macOS runner.
- **Host precondition (issue #611):** Xcode 26.2 on the build host reported the iOS
  platform component missing even with `iPhoneOS26.2.sdk` present. Run
  `xcodebuild -downloadPlatform iOS` once per host (and on macOS CI runners)
  before `flutter build ios --no-codesign`.
- **SPM note (issue #612):** `flutter_secure_storage` and `flutter_tts` lack Swift
  Package Manager support on Flutter 3.50.1, so the iOS build uses CocoaPods and
  Flutter warns that SPM-less plugins become an error in a future release. CI pins
  Flutter 3.50.1; revisit at the next Flutter major.
- **Unsigned gate:** `cd ui/flutter_ui && flutter build ios --no-codesign`
  (verified: `Xcode build done`, `Runner.app` built, ~2-3 min after the first pod install).
- **Off-host pairing (daemon):** `transport.http.allow_remote_pairing` (default
  false) opts non-loopback clients into `/api/v1/pair/*` and the multi-user
  `/api/v1/setup/pair/*` device pairing routes (shared allow-request
  predicate, fail closed when off); pairing responses carry `cert_sha256`
  (lowercase hex SHA-256 of the server cert DER) for client pinning.
- **Off-host config (daemon):** `transport.http.allow_remote_config` (default
  false) opts authenticated non-loopback clients (validated bearer key or
  multi-user identity) into `GET`/`POST /api/v1/config/main` and
  `POST /api/v1/themes`, backing the raw config editor and the users awareness
  panel on iOS. Loopback is always admitted; with the flag off or auth disabled
  remote callers fail closed (403/401). The read returns `meept.json5` verbatim
  (including `transport.http.api_keys`), so the daemon warns at startup when the
  flag is on; writes keep JSON5 validation, `.bak`, and atomic replace.
