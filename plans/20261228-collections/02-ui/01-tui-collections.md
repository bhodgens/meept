# TUI Collections Lane - Implementation Leaf

> **DISPATCH INSTRUCTION:** You are the implementer for this leaf. The UI test gate ALREADY EXISTS
> and is committed (`e2e/suites/tui-flows/collections_lane_test.go`): make it pass GREEN. Implement
> ALL tasks below. Do NOT delete, skip, weaken or rewrite any gate test - report a suspected-wrong
> gate test to the orchestrator instead. Do NOT commit. Do NOT run git add. Do NOT use read_file on
> existing source files - explore with search_files or terminal cat. After writing a file, do NOT
> read it back; write once and stop. Report what you built, files touched, deviations, and every NEW
> problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement contract C5 for the TUI: `sessions | collections` lane switch in the sessions view, the collections lane (rows, derived hot state, read-only policy row), picking a collection to filter the feed, collection chips on session rows, and the `+` new-collection dialog with a searchable multi-select session picker; update `docs/workflows/tui.md`.
- **Dependencies:** UI gate `00T-ui-tests.md` validated; C4 surfaces in worktree (backend group B landed)
- **Estimated Context:** 90K
- **Budget:** wall 25m | tool calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Give the TUI the V1 collections lane at parity with the Flutter GUI: `c` toggles between the sessions
lane and the collections lane; the collections lane lists collections (name, member count, derived
`hot · never archived` or `hot until <deadline>`), shows the read-only aging policy row (`keep hot
90d`, `never archive`, `rolls together`) and a hint toward the GUI settings; picking a collection
filters the session feed to its members; `+` opens the new-collection dialog; created collections
appear and member rows get a chip.

## Context

- View model: `internal/tui/models/sessions.go:56` `type SessionsModel struct`; `:163`
  `originAnyFor`; `:281` `SetViewKeys`; `:293` `cycleOriginFilter`; `:302` `cycleGroupMode`; `:453`
  `Update` (key handling around `:553-700`); `:811` `View`; `:885` `renderHeader`;
  `:1105` `renderSessionDetailModal` (modal render pattern).
- Existing sessions-view keys: `n` (new session), `f` (find), `o` (origin filter), `g` (group mode),
  `r` (refresh), `d`/`D` (archive/delete), `t` (trace), `i` (detail), `?` (help), `enter`,
  `left`/`right`, `esc`, `up`/`down`/`j`/`k`. `c` and `+` are FREE (pinned by C5 for lane toggle and
  new-collection dialog).
- RPC client: `internal/tui/rpc.go` (`h.rpc.Call("session.collection.list", params)`; the sessions
  model has `m.rpc` - inspect the `SessionsModel` fields for the client handle and the
  `fetchSessions` command at `sessions.go:365` for the async message pattern; add
  `CollectionsUpdateMsg` style messages modelled on `SessionsUpdateMsg`).
- Config read: TUI is co-located with the daemon and reads `$MEEPT_HOME/meept.json5` through
  `internal/config`: `config.MainConfigPath()` (`internal/config/main_config_io.go:25`) +
  `config.LoadJSON5Config(path)` (`internal/config/config.go:294`) -> `cfg.Session.Aging` with
  `EffectiveNeverArchiveHot()` / `EffectiveRollTogether()` (C2). On any load error fall back to the
  defaults (KeepHotDays 90, never hot true, roll together true) - never fail the view.
- Table sizing: any table uses `internal/tui/tableutil.Size` / `tableutil.SetRows`.
- Docs: `docs/workflows/tui.md:19` (sessions view bullet), `:33` Configuration (keybindings).
- File ownership: you own `internal/tui/models/sessions.go`, new
  `internal/tui/models/collections.go`, `docs/workflows/tui.md`. Do NOT touch
  `ui/flutter_ui/**` or `e2e/**`.

## Verified Anchors

- internal/tui/models/sessions.go:56,163,281,293,302,365,453,553,811,885,1105.
- internal/tui/models/collections.go - new file (this leaf).
- internal/config/main_config_io.go:25 `MainConfigPath`; internal/config/config.go:294 `LoadJSON5Config`.
- internal/config/schema_workflow.go:589,617,634 - `AgingConfig` + effective getters (C2).
- e2e/suites/tui-flows/collections_lane_test.go (gate test - read it with terminal cat to match keys).
- docs/workflows/tui.md:19,33.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- TUI lane switch (`c`, keybindings.sessions.lane default `c`), collections lane render, filter by
  selected collection, collection chips on session rows, `+` new-collection dialog (name,
  description, searchable multi-select picker over sessions, `<N> selected` footer), create via RPC
  `session.collection.create {name, description, session_ids}`.
- Updated `docs/workflows/tui.md`.

### What This Leaf Consumes

- C5 UI contract (master) - lane labels, derived state text, policy row chips, dialog, chips, pinned
  TUI keys (`c`, `+`, `enter`).
- C4 RPC contract (owner 03-collections-surfaces.md) - `session.collection.list/get/create` shapes.
- C2 Aging config - `cfg.Session.Aging` effective getters.
- C6 Tests - `e2e/suites/tui-flows/collections_lane_test.go`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Lane state + `c` toggle + collections fetch + collections lane render (rows, derived state, policy row) | Create: `internal/tui/models/collections.go`; Modify: `internal/tui/models/sessions.go` | `go test -tags e2e -count=1 -p 2 ./e2e/suites/tui-flows/ -run TestCollectionsLane` | gate fails: view lacks `collections` lane/name/derived text | lane renders collections with name, member count, `hot · never archived` (never hot effective) or `hot until ...`, and a policy line (`keep hot 90d  never archive  rolls together`) | Given a collection with 2 members and default aging config; When `c` pressed in sessions view; Then header shows `sessions | collections` with collections active and rows render the C5 strings |
| T2 | Picking a collection filters the session feed; chips on member rows | Modify: `internal/tui/models/collections.go`, `internal/tui/models/sessions.go` | `go test -tags e2e -count=1 -p 2 ./e2e/suites/tui-flows/ -run TestCollectionsLane` | gate fails: feed not filtered / no chip | picking a collection shows only member sessions; picking it again (or switching lane) restores the full feed; member rows carry a collection chip (e.g. `[work]`, lowercase) | Given collection "work" holds s1; When the collection is picked; Then the feed lists s1 only and its row carries the chip; no per-collection retention control is rendered |
| T3 | `+` new-collection dialog: name, description, searchable multi-select session picker, `<N> selected` footer, create via RPC | Modify: `internal/tui/models/collections.go`, `internal/tui/models/sessions.go` | `go test -tags e2e -count=1 -p 2 ./e2e/suites/tui-flows/ -run TestCollectionsLane` | gate fails: dialog not opened / create not sent | `+` opens dialog titled `new collection`; typing in the picker search narrows the session list; multi-select updates footer `N selected`; `enter` on the create action sends `session.collection.create` and the new row appears in the lane | Given the collections lane; When `+` pressed, name typed, one session selected, create submitted; Then `session.collection.create` was called with the name/description/session_ids and the collection renders in the lane |
| T4 | Document the lane, keys and dialog | Modify: `docs/workflows/tui.md` (`:19` sessions view, `:33` Configuration) | `grep -n "collections lane\|keybindings.sessions.lane\|hot · never archived\|new collection" docs/workflows/tui.md` | doc lacks the lane | all strings present with key defaults (`c`, `+`) | Given the doc; When read; Then the lane switch, collections lane content, filter, dialog and keybinding override are documented lowercase |

**Behaviour rules:**
- Lane state lives on `SessionsModel` (e.g. `laneSessions` / `laneCollections`); the lane switch
  reloads collections (`session.collection.list`) and keeps the origin filter/group mode untouched.
- Derived state: when `aging.EffectiveNeverArchiveHot()` is true render `hot · never archived`;
  otherwise for the most recently active member render `hot until <YYYY-MM-DD>` (last_activity +
  keep_hot_days, UTC date, zero-padded). Use the middleware-dot string exactly (`·`, U+00B7) as C5
  pins.
- Policy row: `keep hot <N>d  never archive  rolls together` - `never archive` only when
  `EffectiveNeverArchiveHot()` is true, `rolls together` only when `EffectiveRollTogether()` is
  true; include a short hint `settings: meept gui settings` or similar hint that the settings live in
  the GUI (lowercase, read-only - no TUI toggle).
- Chips: `[<collection name>]` after the session title for each collection containing the session
  (fetched from the collections list; no extra RPC per row).
- Dialog: reuse the sessions detail modal's overlay/border pattern (`sessions.go:1105`); no new
  global modal registration unless the existing pattern requires it (`internal/tui/app.go`
  `ActiveModal()` stays untouched if the dialog lives inside the sessions view).

## Self-Verification Checklist

- [ ] Gate test `TestCollectionsLane` GREEN; gate file untouched
- [ ] `go build ./...` clean; `gofmt -l internal/tui` empty
- [ ] `go test -p 2 -short ./internal/tui/... -count=1` green (existing TUI pins, incl. golden/parity tests)
- [ ] All rendered text lowercase; keys `c` / `+`; keybindings.sessions.lane override wired
- [ ] C5 policy strings and derived state exact; no per-collection retention chips; no automations tab
- [ ] `docs/workflows/tui.md` updated; only owned files modified
- [ ] No debug artifacts; no line-number corruption

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created/modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list with rationale
4. **Discovered issues:** every NEW problem with evidence

## Review Checklist (For Review Agent)

- [ ] C5 TUI items: lane switch, collections rows, derived state, policy row, filter, chips, dialog, create RPC
- [ ] Keys `c` / `+`; `keybindings.sessions.lane` default `c`
- [ ] Config read via `config.LoadJSON5Config(config.MainConfigPath())` with defaults fallback
- [ ] Lowercase UI text; existing golden/parity tests updated only where the header readout legitimately changes (document in report)
- [ ] Gate test untouched; docs updated; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Existing TUI golden tests may pin the sessions header string `sessions  (N)  filter: ...  group: ...`:
  if so, add the lane readout only in the collections lane or update the golden deliberately and
  record it - the gate pins the collections strings, not the sessions header.
- Reading main config synchronously per render is cheap; cache it per collections fetch.
- `session.collection.list` returns `{collections: [...]}`; `Collection.member_ids` drives the chips
  and the filter without per-collection `get` calls.
