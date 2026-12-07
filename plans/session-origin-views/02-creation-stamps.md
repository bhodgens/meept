# Creation Stamps: Every Session Site Writes Origin - Implementation Leaf

> **For the implementing agent:** MECHANICAL LEAF: minimal deliberation; do
> not re-derive pinned contracts. Implement ALL tasks. Gate tests exist —
> make SO-02 pass; do NOT edit gate tests. Do NOT commit. Explore with
> search_files/terminal cat; write once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Stamp the C1 origin value at every session creation site listed in the survey.
- **Dependencies:** 01 (column + create-path origin shape from its report)
- **Estimated Context:** 55K
- **Budget:** wall 20m | tool calls 80 | thinking low
- **Concurrency Group:** B

## Goal

New rows carry their true origin; no site left stamping '' (backfill only
covers legacy rows, not new ones).

## Context

- 01's report names the chosen create shape (CreateWithOrigin vs request
  field). Use exactly that.
- Daemon may default a session created with no origin hint to OriginDaemon
  ONLY where no client identity exists; do not guess TUI.

## Verified Anchors

Creation sites (survey-confirmed; re-verify each with grep before editing):

- `internal/tui/app.go:363` + `internal/tui/rpc.go:601-615` — session.create name="default" → **tui** (the TUI's create call gains an origin param; the CLI `meept session create` at `cmd/meept/session.go:136-176` → **cli**, `chat.go:195` "cli-chat" → **cli**, `chat.go:203-257` "oneshot_responses" → **cli**)
- `ui/flutter_ui/.../sidebar_home_screen.dart:177` via `POST /api/v1/sessions` (`api_handlers.go:827`) → **gui** (HTTP route stamps origin "gui" — it is the GUI's own create path; if a non-GUI client hits it, the origin is wrong: acceptable, documented)
- `internal/voice/binding.go:498-527` → **voice** (both shared+fresh paths, beside the SetEmployeeID stamps :504/:526)
- `internal/daemon/employee_chat_session.go:19-32` (Ensure) → **employee**
- `internal/comm/http/server.go:3538-3541` → **mcp**
- `internal/comm/telegram/handler.go:104` → **telegram**

## Interface Contracts (From Parent)

### What This Leaf Exposes

Stamped origins per site (no new exported API; consumers are the gate test + filters).

### What This Leaf Consumes

- C1 values; 01's create-path shape (verbatim from 01's completion report).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Go-side stamps (voice, employee, mcp, telegram, tui-rpc, cli, chat) | Modify files in Verified Anchors | `go build ./... && go test -tags e2e ./e2e/suites/session-origin/ -run TestSessionOrigin -count=1` | SO-02 rows origin=='' | each new row carries its origin | Given a voice call opens; When the session row is created; Then origin=='voice' |
| T2 | GUI create route stamp | Modify: `internal/comm/http/api_handlers.go` (POST /api/v1/sessions ~:827) | same | SO-02 | route stamps 'gui' | Given POST /api/v1/sessions; When row created; Then origin='gui' |

If a site uses Ensure(id,name) where origin is unknowable (e.g.
get_most_recent restore creating a row), stamp by the CALLER's channel — do
not silently inherit; report ambiguous sites instead of guessing.

## Self-Verification Checklist

- [ ] grep: no `store.Create(` / `session.create` call left unstamped among the anchor list
- [ ] No behavior change beyond the origin column write
- [ ] Gate tests untouched

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify + output 3. Deviations (esp. ambiguous sites)

## Review Checklist (For Review Agent)

- [ ] Every anchor stamped with the C1 canonical value
- [ ] No stray origin overwrite on EXISTING rows (creation only)

Output: APPROVED or gaps with file:line.

## Notes

Worktree path per master.
