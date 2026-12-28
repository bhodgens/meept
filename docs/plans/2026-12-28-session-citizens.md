# Session citizens: GUI for employees, voice calls and automations

Date: 2026-12-28
Status: phases 0-5 implemented in the Flutter GUI (uncommitted working tree); see §6 for the as-built map
Mockups: `sketches/session-citizens/index.html` (chosen pages: `final-a-sessions.html`,
`final-b-voice-calls.html`, `final-c-automations.html`, `final-d-agents-tabs.html`)

## 1. Decisions

1. **Session column grouping (A).** Identity feed is the default. Three-lane
   (`projects | employees | agents`) and project-only modes are configuration
   options. Mode key: `gui.session_column_grouping` = `identity_feed`
   (default) | `lanes` | `project`.
2. **Voice (B3).** Voice sessions leave the session column by default. Calls
   live on the employee page under a `calls` tab. The session column keeps the
   same identity-feed view as A. Every call session carries its calling
   employee and an automatic description (direction, number, duration,
   turns); the raw `voice:...` machine name is not a title.
3. **Automations (C1).** A project group in the session column carries an
   `automations` sub-group. The automations tab stays the config surface.
4. **Agents tab (D3, additive).** The agents section has two top tabs:
   `activity` (today's card grid + goals/executions/facts pane) and `list`
   (roster + employee dashboard, default). `+ new employee` opens the wizard
   modal and posts `POST /api/v1/agents`.
5. **Steer model (decision b).** Three actions: observe (always), control
   (pause / resume / hang up), interject (explicit, never default). Read-only
   by default for `voice` and `agent` origins. Employee standing chat stays
   steerable. Whisper is out of scope: gh issue #487.
6. **Right context drawer is session-only.** The drawer shows on the sessions
   (chat) section only. It is hidden on plans, tasks, agents, overwatch,
   queue and automations.

## 2. Current code (verified)

| Area | Where | Gap |
|---|---|---|
| Session classifiers | `internal/session/session.go:23-48` (origin), `:206` (employee_id), `:215` (agents projection), `:228` (message_count) | Data exists; UI does not use it for grouping or badges |
| Voice binding | `internal/voice/binding.go:61,71` (names), `:511` (SetEmployeeID), `:518` (SetOrigin voice) | No project set; no auto description; no call-card fields on the session row |
| Session column | `ui/flutter_ui/lib/features/home/widgets/session_column.dart:285-385` (`groupSessionsByProject`), `:1633-1720` (row) | Project-only grouping; row has no origin badge, owner name or lock |
| Origin filter | `session_column.dart:1146`; `services/session_notifier.dart:18` | Exists; default `all` |
| Drawer mount | `ui/flutter_ui/lib/features/home/gui_shell.dart:352-366`; `widgets/context_drawer.dart:31` (`ContextTab`) | Mounted for every section; topbar toggle and reopen strip also unconditional |
| Agents tab | `ui/flutter_ui/lib/features/agents/agents_tab.dart:506-764` | Card grid only; no tabs; no create button |
| Employee create API | `internal/employee/api_handlers.go:73-92` (`POST /api/v1/agents`, `PATCH`, constitution) | Exists; GUI has no modal |
| Automations | `internal/scheduler/jobs.go:52-168` (`AgentJobConfig.SessionRoot`, `AgentID`, `TargetSessionID`) | No `project_id`; mapping must resolve `session_root` path to a project |
| Voice calls data | `internal/voice/callstore.go`; `ui/flutter_ui/lib/services/voice_service.dart` (`status()`) | Live status only; no per-employee call history endpoint wired to the GUI |

## 3. Phases

### Phase 0 - drawer scoping (small, independent)
- `gui_shell.dart`: render `kContextDrawerSlotKey` / `ContextDrawer` / reopen
  strip only when `widget.section == GuiSection.chat`. Hide the topbar drawer
  toggle elsewhere. Guard `_toggleDrawer`, `_setDrawerOpen` narrow-window
  yield, and the drawer keyboard shortcut on the same condition.
- Keep `guiDrawerOpenProvider` value across switches (state preserved, not
  cleared). Tests: drawer absent on plans/tasks/agents; present on chat.

### Phase 1 - session column modes (A)
- Add `SessionColumnMode { identityFeed, lanes, projectOnly }` and a config
  value `gui.session_column_grouping` (default `identity_feed`). Read it the
  same way `gui.layout` is read (`storage_service.dart:306-328`), and allow a
  client.json5 override.
- Implement `groupSessionsByOwner(sessions, mode)`: identity feed =
  `project:` and `employee:` groups in one recency-sorted list; lanes = three
  lane lists (projects / employees / agents); project-only = current
  `groupSessionsByProject`.
- Row badges: origin chip (`voice`, `employee`, `agent`), owner name,
  lock glyph for read-only origins. Row click sets the active session as now.
- Tests: grouping unit tests for all three modes; golden row badge test.

### Phase 2 - steer model
- Derive `steerable = origin in {tui, cli, gui, employee} or origin == ""`.
- Read-only origins: composer disabled, banner shown, `interject` button
  enables typing and marks the message as a user message on that session.
- Control actions in the banner: `hang up` for live voice calls, `pause` /
  `resume` for employees.
- Server side: no new gate required for phase 2 (interject is the same chat
  request). Add a client-side guard only.

### Phase 3 - voice calls on the employee page (B3)
- Auto description: when the voice binding mints or reuses a session, set the
  description (direction, number, employee, started time) through a new
  auto-description lane that respects `description_user_set`.
- Expose call metadata per session: direction, number, duration, turn count,
  live state. Source: `voice_calls` rows already keyed by `call_id` and
  `session_id` (confirm column presence; add it if the call store binds only
  by call id).
- Employee page: new `calls` tab (call cards with summary, open call dialog,
  transcript copy, hang up). Voice rows excluded from the session column when
  mode is `identity_feed` (they live under the employee page). Document how
  to find a call from the session search.

### Phase 4 - automations sub-group (C1)
- Resolve each automation job to a project: match `AgentJobConfig.SessionRoot`
  to `Project.LocalPath` (normalise both paths the way `session_column.dart`
  does). Unmatched jobs go to an unassigned bucket inside the column.
- Project group renders an `automations` sub-group after its session rows:
  name, cadence, next run, owner badge, status dot. Row click opens the
  existing automation detail page.
- Data: `automationProvider` already lists jobs; join in the column, no new
  endpoint.

### Phase 5 - agents: activity | list tabs (D3)
- Agents section gains a two-tab header: `activity` = current `AgentsTab`
  body; `list` = new master-detail view (roster + employee dashboard), `list`
  is the default. Tab state is session-local (or persisted like other client
  prefs; pick one and pin it).
- Employee dashboard (list tab): now / today / next cards, recent sessions
  and calls, constitution summary, pause / resume / edit.
- `+ new employee` opens the wizard modal: identity, role, prompt, model + tier, tools allowed / forbidden, voice legs, goal, trigger. Submit maps to `POST /api/v1/agents` (`agents.create` -> `Manager.Hire`).
- Only employees can be hired: `Manager.Hire` requires a constitution (`ErrConstitutionRequired`). The modal does NOT offer a bot/agent kind select. Role agents come from `config/agents/<id>/AGENT.md` (registry rows, roster type `agent`). Plain bots are the legacy constitution-less tier (roster type `bot`); they are migrated with `meept agents migrate` and their trigger fails with `ErrEmployeeNoConstitution` until hired.

## 4. Open questions

1. Does `agents.create` accept `tools_forbidden`, or does that live only in
   the constitution amendment lane? Resolved for kind: only employees can be
   hired (constitution required). Check the remaining tool-list fields before
   building the modal.
2. Do `voice_calls` rows carry `session_id`? If not, add the column so a call
   card can be fetched by session id.
3. Should the column grouping mode apply to the TUI too (parity rule), or is
   the TUI's `g` group-mode cycle the parity surface?
4. Automations in the column: what the label for the no-project bucket is when
   `session_root` matches no project.
5. Config surface: is `gui.session_column_grouping` a client-only preference
   (client.json5) or a daemon config key with a configui section?

## 5. Out of scope
- Whisper (spoken operator text on the live call): gh issue #487.
- Voice call audio playback in the GUI.

## 6. As-built (2026-12-28)

- Drawer scoping: `gui_shell.dart` (`drawerAllowed` = chat section and no
  breadcrumbLabel) gates the slot, reopen strip and toggle; `gui_topbar.dart`
  hides the toggle when `onToggleDrawer` is null. Test:
  `test/e2e/gui_shell_grid_test.dart` `TestDrawerScopedToSessions`.
- Session column: `session_column.dart` adds `SessionColumnMode`
  (identity feed default; lanes; project only), `sessionColumnModeProvider`
  persisted to `StorageService` key `gui_session_column_grouping`,
  `groupSessionsByIdentityFeed` / `groupSessionsForProjectsLane` /
  `groupSessionsByAgentOwner`, row origin chip + owner name + lock glyph, and
  the `automations` sub-group under project groups (join by target session id
  or `session_root` path; `AutomationJobView` gained `agentId` + `sessionRoot`).
  Voice-origin sessions are excluded from the column. Tests:
  `test/features/home/session_column_modes_test.dart`; updated
  `test/qa/chat_sessions_qa_test.dart` (dated contract delta).
- Steer model: `core/session_steer.dart` (`isReadOnlySession`: voice and agent
  origins only); `chat_input.dart` renders the read-only banner + `interject`
  toggle (`composer-interject`) and blocks `_sendNormal` until armed.
- Agents section: `features/agents/agents_surface.dart` (tabs activity | list,
  list default), `agents_list_tab.dart` (session-sidebar-style roster +
  employee dashboard with overview | calls | sessions | goals),
  `new_employee_dialog.dart` (wizard modal -> `POST /api/v1/agents` via
  `SdkApiClient.createEmployee`). `section_content.dart` routes agents to
  `AgentsSurface`. Tests: `test/features/agents/agents_surface_test.dart`.
- Verification: `flutter analyze lib` clean; home/agents/chat/qa/e2e suites
  green (see session log for counts).
