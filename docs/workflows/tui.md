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
