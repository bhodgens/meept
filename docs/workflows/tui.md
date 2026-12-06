# TUI

## Overview

Terminal UI built with bubbletea v2 (`internal/tui/`). Provides chat, sessions, tasks, plans, agents, and search views.

## Problem

The platform exposes RPC + HTTP; the TUI is the primary interactive client for terminal users. It needs to support all major workflows without forcing users to memorize commands.

## Behavior

- **Views** (`internal/tui/app.go`): `ViewChat`, `ViewSessions`, `ViewTasks`, `ViewPlans`, `ViewAgents`, `ViewSearch`. Tab-switching via number keys; `?` for help.
- **Pending changes modal** (`internal/tui/modals/pending_changes.go`): `ctrl+d` lists staged changes of the current session (via `changes.*` RPC); `j`/`k` navigate, `v` views the full diff, `a` accepts, `r` rejects, `esc` closes. Status bar shows a count indicator while changes await review. See [change review](change-review.md).
- **ACP permission relay modal** (`internal/tui/acp_permission.go`, acp-human-permission-relay leaf 04): when the daemon's human relay publishes `acp.permission.requested` (permission_mode "human" or decision-lane escalation), the TUI opens a modal showing agent id, session id, bounded summary, created time, and request id. Keys reuse the destructive-confirm precedent's vocabulary — `y` allow, `a` always (acp-always-allow leaf 02: resolves decision `always`, echoing the agent's own `allow_always` option; the modal footer advertises `[a] always` ONLY when the pending head carries an `allow_always`-kind option in the frame's additive `options` key, otherwise the 3-key footer stays), `n` deny, `esc` dismiss without answering (the request stays pending and the daemon's `relay_timeout` fails it closed). No new global keybinding, so the palette manifest (`gui_inventory.json`) and parity test are untouched. `y`/`a`/`n` answer via RPC `acp.permissions.resolve`; the modal auto-dismisses (or walks to the next queued head, FIFO) when the `acp.permission.resolved` frame lands — including when another client (GUI/CLI) or the timeout answered it — and toasts the decision. A failed resolve keeps the modal open and allows retry (press `y`/`n` again). Pending count line "acp perms: N pending" shows in the modal footer while open and in the status bar after an esc-dismiss.
- **Chat view** (`internal/tui/models/chat.go`): message rendering, input textarea, in-session find via `ctrl+f` (Spec A). Find bar supports case-sensitive (`alt+c`), regex (`alt+r`), prev/next (`shift+enter`/`enter`), and ANSI highlighting.
- **Sessions view** (`internal/tui/models/sessions.go`): list sessions, switch, delete. Press `f` to open global search.
- **Search view** (`internal/tui/models/search.go`): debounced semantic search (250ms) across all scopes. Scope cycling via `tab`, navigate via `up`/`down`/`j`/`k`, open via `enter`, close via `esc`.
- **Tasks view** (`internal/tui/models/tasks.go`): three modes cycled with `tab` — tasks, scheduled jobs, lineage (`t` toggles lineage). Each mode has its own column set; switching modes reinstalls the columns and re-renders the cached rows together. Rows are only ever written for the mode that is displayed, so a fetch that lands after a mode switch is ignored.
- **Table rendering** (`internal/tui/models/*.go`, `internal/tui/agents_panel.go`): every table is sized on both axes through `internal/tui/tableutil.Size` and its rows written through `tableutil.SetRows`. Two failures come from skipping that: a table given only a height keeps a zero-width viewport and renders a header over an empty body, and a row with more cells than the column list panics (`index out of range`) inside `bubbles/table`. Changing columns must clear the rows first (`SetColumns` re-renders them) and repopulate from cache afterwards, or every terminal resize blanks the table.
- **Mode badge** (`internal/tui/models/chat_nav.go`): a classified assistant reply renders a `[direct]` / `[plan]` / `[quickplan]` / `[recall]` badge under the bubble (F13c). Live turns take the classification from the `turn.terminal` event (`attachTurnCorrelation`); a transcript restored from the server has no terminal events, so the async hydration cmd (`dispatchTraceHydrateCmd`, armed off the Update loop by `loadServerMessages`) fetches the persisted `session.dispatch_trace` rows and `applyRestoredClassifications` joins each bubble to its turn EXACTLY by `turn_id` (issue #187: the chat handler stamps the chat.submit turn id onto the user row's metadata side channel; the TUI reads it into `ChatMessage.TurnID`). Transcripts without turn ids fall back to the M12 arrival-order positional join with text as disqualifier. A stale-generation guard (`badgeHydrationGen`) drops hydration results superseded by a session switch (fail-soft: an unjoinable or legacy row renders NO badge, never a wrong one). The fetch passes an explicit limit (`dispatchTraceRowLimit`, 200) instead of silently eating the RPC's default of 50.
- **Terminal outcome relay (issue #172)** (`internal/agent/handler.go`): chat turns are async - the `chat.submit` ack returns the turn id and the real result arrives later as a `turn.terminal` event. When a turn's execution runs under a different conversation (task/step scope) instead of the user's chat turn, the outcome is still relayed under the ORIGINAL turn id so the awaiting client's turn-scoped filter matches:
  - **Resume-approved-plan turns** (`1a1ad1479`): the `approval_requested` quick-plan park persists the chat.submit turn id on the plan row (`plans.turn_id`); the approved-plan resume sweep carries it onto the resumed intent so the minted task stamps `Task.TurnID` (`tasks.turn_id`), and `Execute` stamps the running/idle edges with it. Execution lives in the task conversation, but the terminal still reaches the user's chat turn.
  - **Parked quick-plan turns** (`5f7b2c210`): `publishTaskTerminalRelay` recovers the originating turn id with the live task→turn registry edge first, then falls back to the persisted `Task.TurnID` when no live edge exists (the parked turn completed long before the approval resume minted the task); with neither, it mints a fresh id (headless/legacy, no turn-scoped awaiter). The handler keeps the task→turn registry edge alive at the parked ack so the later task-end relay can reuse it.
  - **Idempotency per turn id** (`660da856c`, pin b): the task-end relay is idempotent per turn id - `claimTurnTerminalRelay` is mutex-guarded first-claim-wins, so a duplicate `task.completed` delivery, a completed/failed race on one task, or a rejected event arriving after the outcome relay can never publish a SECOND `turn.terminal` under an id whose client already got its answer.
  - **Claim-first-wins contrast**: the handler's own async-ack `parked` terminal (`publishTurnTerminal` direct, not the relay funnel) never claims the relay slot, so the real result relay still flows after the ack - suppressing it would reintroduce the #172 hang.
- **RPC client** (`internal/tui/rpc.go`): calls `search.semantic` and other RPC methods on the platform.

## Configuration

Keybindings configurable via `~/.meept/client.json5`. Default leader key: `space`.

## Edge Cases

- Search model nil-safe when RPC unavailable: shows "search unavailable" instead of crashing.
- Find bar auto-closes on session change.
- Search result navigation for non-message types (task/memory/plan): logs debug; MVP-deferred.
- Agents panel supervisor element survives roster refresh (bughunt C-5): the C-RS5 `supervisor_category` is event-sourced from `agent.model_escalated` (WS agent_progress); `agents.roster` rows carry none, so the panel caches the category per agent id and merges it back onto every fresh roster and drill-in row (merge, not overwrite). An empty category in the event payload clears both the row and the cache.

---

*Updated with Global Semantic Search spec (search view); bughunt C-5 supervisor-category roster-merge note.*
