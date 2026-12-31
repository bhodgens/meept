# Change Review (Pending Changes + Journal)

Human-facing surfaces for reviewing staged file changes before they are
applied, and for inspecting/reverting changes after they were applied. This
closes the parity-audit gap "no user-facing diff surface": humans no longer
need to ask the agent to see or resolve pending changes.

The underlying mechanics are described in
[adversarial-input-defense.md](adversarial-input-defense.md) (write staging,
pre-image hashes, drift guard) and [change-journal.md](change-journal.md)
(journal storage and revert semantics). This page documents the review
surfaces.

## How it works

1. **Stage** — `file_edit`, `write_file`, and `stage_write` register a
   pending change (original content + SHA256 pre-image hash + unified diff)
   instead of writing directly.
2. **Review** — a human opens the review surface (TUI `ctrl+d`, the Flutter
   drawer's `changes` tab, or the HTTP API) and sees the list of staged changes
   with diffs.
3. **Accept or reject** — accepting applies the change through the *shared
   accept path* (`ResolveTool.AcceptChange`): fence re-validation, pre-image
   drift check, write, journal record. Rejecting drops the staged change and
   leaves the file untouched. Every surface (tool, TUI, HTTP, Flutter) calls
   the same code path, so accept semantics can never diverge.
4. **Revert** — applied changes are journaled; list them and revert to the
   pre-image (guarded by the three-way checksum, see
   [change-journal.md](change-journal.md)) via the CLI, HTTP, or RPC.

Drift guard (all surfaces): if the on-disk file changed after staging,
accept refuses with `file changed since staging` (HTTP `409`) and keeps the
change staged for re-staging against the current content.

## HTTP API

All routes live on the platform HTTP server under `/api/v1/*` and inherit the
server's API-key auth middleware. Enabled with the REST API
(`transport.http.rest`, default on); wired via `WithChangesAPI`.

| Method | Route | Success | Errors |
|--------|-------|---------|--------|
| GET | `/api/v1/sessions/{sid}/pending-changes` | `[{id, file_path, diff, created_at, expires_at}]` | `503` if the changes API is not wired |
| POST | `/api/v1/pending-changes/{id}/accept` | `{"status":"applied"}` | `409` drift, `404` unknown id |
| POST | `/api/v1/pending-changes/{id}/reject` | `{"status":"rejected"}` | `404` unknown id |
| GET | `/api/v1/changes/journal?session=<sid>&limit=<n>` | `[{id, session_id, file_path, post_sha, applied_at, change_ids, pre_image_size}]` | `503` if the journal is disabled |
| POST | `/api/v1/changes/journal/{id}/revert` | `{"restored_path":"<path>"}` | `409` drift, `400` size-capped / pre-image missing, `404` unknown id, `403` fence refused |

Notes:

- The pending-changes list streams **diffs only** — never full file bodies.
- The journal list **never returns pre-image bytes**; only `pre_image_size`
  travels, so clients can show a revertable/size column cheaply.
- A malformed or negative `limit` falls back to the journal default (100).

Example session:

```bash
KEY="***"
# What is awaiting review in this session?
curl -s -H "Authorization: Bearer ***" \
  http://127.0.0.1:8081/api/v1/sessions/session-abc/pending-changes | jq

# Approve one staged change.
curl -s -X POST -H "Authorization: Bearer ***" \
  http://127.0.0.1:8081/api/v1/pending-changes/stage-123/accept

# Discard it instead.
curl -s -X POST -H "Authorization: Bearer ***" \
  http://127.0.0.1:8081/api/v1/pending-changes/stage-123/reject

# Applied changes (newest first).
curl -s -H "Authorization: Bearer ***" \
  "http://127.0.0.1:8081/api/v1/changes/journal?session=session-abc&limit=20" | jq

# Undo one applied change.
curl -s -X POST -H "Authorization: Bearer ***" \
  http://127.0.0.1:8081/api/v1/changes/journal/change-456/revert
```

## TUI

Open the changes panel with **`ctrl+d`** (requires an active session and a
terminal at least 120 columns wide; below that the status line says
`context panel needs 120 columns`). The key unhides the context panel, selects
its `changes` tab and takes body focus. The status bar shows
`<n> pending changes (ctrl+d)` while any changes await review (polled every 10
seconds and refreshed after each action).

Each directory's pending changes render as one GUI-C4 decision card (bordered,
1-cell padding): a dim `file change` tag with the age, the question, a `why:`
line (`n files · +added/-removed · oldest age`) behind a 2-cell left rule, the
recommendation when the data supports one, and two option rows.

Card keys (all UI strings lowercase):

| Key | Action |
|-----|--------|
| `j` / `k` | move between cards (also `up`/`down`) |
| `a` | arm option `A` — approve all |
| `b` | arm option `B` — review one by one |
| `enter` | activate the armed option (nothing happens with none armed) |
| `esc` | disarm, then release panel focus |

Arming and activating are separate keystrokes on purpose: `enter` alone never
accepts anything, so a destructive approve-all is always a deliberate second
action. Option `A` accepts every change the card owns; option `B` opens the
per-file list.

Per-file list keys:

| Key | Action |
|-----|--------|
| `j` / `k` | move the highlighted file |
| `a` | accept that file |
| `r` | reject that file |
| `esc` | back to the cards |

After an accept/reject the list refreshes automatically, the resolved card
disappears, the chip count drops, and the status bar shows `change accepted` /
`change rejected`, or the platform error (e.g. the drift message) on failure.
The TUI calls the platform over its RPC socket (`changes.list` /
`changes.accept` / `changes.reject`), which dispatches to the same shared
accept path as the HTTP routes. The older pending-changes modal (and its
full-diff viewer) is gone.

## Flutter GUI

The GUI's changes surface is the sessions drawer's `changes` tab
(`ui/flutter_ui/lib/features/home/widgets/context_drawer.dart`, `_ChangesBody`).
The `/tools/changes` panel that used to duplicate it was retired on 2026-12-30,
and its route redirects to `/?drawer=changes`. The tab has two halves under one
`pending | journal` switch:

- `pending` (default): the attention feed's `changes` kind as decision cards,
  plus the selected file's diff bytes from the pending-changes registry, with
  per-file accept / reject and the bulk action. Accept goes through the same
  `acceptPendingChange` path the retired panel used; reject dispatches
  `changes.reject` through `/api/v1/bus/call`.
- `journal`: accepted entries from
  `GET /api/v1/changes/journal?session=&limit=` (limit 50, rendered exactly as
  the daemon ordered and capped it) with a CONFIRM-GATED per-entry revert
  (`POST /api/v1/changes/journal/{id}/revert`). Reverted / expired / superseded
  entries are terminal and carry no control. A `503 change journal not enabled`
  renders as that state once — no error treatment, no retry loop.

The contract it consumes is the HTTP table above; the tab never invents a
route. Pinned by `test/e2e/gui_change_cards_feed_test.dart` and
`test/e2e/surface_plans_tasks_e2e_test.dart` (changes group). Drawer-level
detail (keys, mode switch, activation tick) lives in
[flutter_gui.md](flutter_gui.md).

## The attention feed (`changes` kind)

`GET /api/v1/attention` (RPC `attention.list`) carries staged changes as a
sixth kind, so approvals and file changes answer one question in one queue
(issue #287). An item looks like:

```json
{
  "id": "att:changes:session-abc:stage-123",
  "kind": "changes",
  "project_id": "proj-a", "goal_id": "goal-a", "plan_id": "plan-a",
  "task_id": "", "step_id": "",
  "question": "Accept the staged change to /tmp/proj-a/only.go?",
  "why": "Session session-abc staged a write to /tmp/proj-a/only.go (1 added, 1 removed lines). ...",
  "options": [
    {"key": "A", "label": "accept change"},
    {"key": "B", "label": "reject change",
     "resolve": {"rpc": "changes.reject", "params": {"id": "stage-123"}}}
  ],
  "recommendation": {"key": "A", "rationale": "..."},
  "evidence": [{"kind": "change", "ref": "stage-123"}],
  "created_at": "2026-12-20T07:14:50Z", "age_secs": 0,
  "resolve": {"rpc": "changes.accept", "params": {"id": "stage-123"}}
}
```

Rules that make it cheap and correct:

- **Attribution.** A change carries a session id, never a project. The feed
  reads the session's own binding (`sessions.project_id`, plus `goal_id` for
  the goal/plan keys) in one pass and places the change in that project. A
  scoped call (`?project_id=`) sees only that project's sessions' changes; the
  all-scope call sees every change whose session is bound to *some* project. A
  session with no project binding is left out — a file change with no project
  is not a project ask.
- **One aggregate read.** `PendingChangesRegistry.GetBySessions(ids)` returns
  the pending changes for a whole session set in a single pass. The feed calls
  it once per `attention.list`, never once per session.
- **Resolve verbs.** The item-level resolve is `changes.accept`; option B
  carries `changes.reject` at option level. Both are registered RPCs, so no
  option is a dead end — this is the case that lifts OW-C2's "no-backend
  options stay disabled" rule for this kind.
- **Ids are deterministic and idempotent**:
  `att:changes:<session_id>:<change_id>` — stable across calls so a client can
  dedupe, and unique in the all-scope view where a change id alone is not.

`project.missions` `asks` counts stay task-store only: a `changes` item is
counted by `attention.list` and not by `asks`, the same way `gate_approval` and
`budget` are.

## The `tool_confirm` kind (issue #304)

Staged file changes have a twin: parked **tool calls**. When the security
gate marks a call confirm-class (`NeedsConfirm` — the send_message rule
family carries `RequiresConfirmation=true`, armed by
`security.require_confirm_send_actions`), the executor parks it in the
confirm-pending registry and returns the model an actionable error
(`action requires operator confirmation (confirmation_id: conf-…). The
turn ends here; … Do not retry this call.`). The turn ends; the call does
not run until an operator answers.

- **Auto-pass.** `reply_to_user` never parks (`autoPassTools` beside
  `ToolActionMap` in `internal/agent/executor.go`): parking the
  tell-the-user surface would hang the conversation. Outbound
  agent/team messaging (`send_agent_message`, `team_message`,
  `request_handoff`) parks when the rule demands confirmation.
- **Feed shape.** The seventh attention kind `tool_confirm` mirrors
  `changes`: session-scoped at the source, project-attributed through
  the session binding, one aggregate read
  (`ConfirmPendingRegistry.GetBySessions`) per `attention.list`. Item
  ids are `att:tool_confirm:<session_id>:<confirmation_id>`.
- **Resolve verbs.** Item-level resolve approves
  (`tool_calls.confirm {id, approve: true}`); option B rejects
  (`approve: false`) at option level. Both dispatch the registered RPC
  (`internal/daemon/confirm_rpc.go`) — approve executes the staged call
  through the executor's normal path, reject drops it with "rejected by
  operator".

## CLI

The CLI covers the journal side (see `meept changes --help`):

```bash
meept changes list                 # applied changes + revertable flag
meept changes revert change-456    # restore the pre-image
```

Pending changes on the CLI are resolved through the agent's `resolve` tool
(accept/reject by change ID or `all`), which shares the same accept path.

## Edge cases

- **Drift on accept**: refused with the short pre-image/current hashes in
  the message; the change stays staged. Re-stage against the current file.
- **Drift on revert**: refused with `changed since apply`; the file is left
  untouched.
- **Size-capped journal entries** (>1 MiB pre-image): listed with
  `pre_image_size = 0` but not revertible (HTTP `400`).
- **Journal disabled** (database failed to open at platform start): journal
  routes answer `503`; staging/accept/reject still work without revert
  history.
- **Legacy staged changes** (no pre-image hash, mid-upgrade): accept proceeds
  with a warning log, matching the resolve tool.
