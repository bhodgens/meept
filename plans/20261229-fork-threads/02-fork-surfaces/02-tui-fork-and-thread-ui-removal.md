# TUI Fork Command + Thread UI Removal - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The failing gate tests ALREADY EXIST -
> make them pass; do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Add TUI `/fork` command and remove the TUI thread indicator + thread switching surface.
- **Dependencies:** 01-cli-session-fork.md
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 120 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** C
- **Audit references:** ruling 5a, 4a (TUI), thread deprecation

## Goal

Add `/fork` (fork current session at its leaf message) and `/fork <message-id> [name]`
to the TUI, wired to the existing `RPCClient.ForkSession` (internal/tui/rpc.go:1217-1233),
and delete every TUI thread surface: thread indicator widget/state, thread switch
messages, and the `session.thread.list` call.

## Context

- Slash commands: `internal/tui/command_handler.go` executeBuiltin switch (cases at ~204-274), help list in `executeHelp` (~283), `helpForCommand` (~333).
- Autocomplete command list: `internal/sharedclient/slash.go` `builtinCommands` map (~51-68).
- Command list for chat model: `internal/tui/models/chat.go` `builtinCommands()` (~3944).
- RPC client: `RPCClient.ForkSession(sessionID string, fromMessageID int64, name string)` exists at internal/tui/rpc.go:1217-1233 and has no caller.
- Leaf message id: `types.Session.LeafMessageID *int64` (internal/tui/types/types.go:245); session.get returns it; the chat model has sessionID.
- Thread surface files: internal/tui/thread_indicator.go, internal/tui/models/thread_indicator.go (+ test), internal/tui/app.go (threadIndicator field 291, 530, 1481-1482, 1586-1587, 1627-1628), internal/tui/models/chat.go (321-322, 549, 1934-1977, 2999-3037, 3145, 3944...), internal/tui/rpc.go thread RPC helpers (session.thread.create at 1537, switch/list/delete helpers), internal/tui/types/types.go thread types/msgs.

## Verified Anchors

- [internal/tui/command_handler.go:202-274] - `executeBuiltin` switch (~30 cases)
- [internal/tui/command_handler.go:283-332] - `executeHelp` command list
- [internal/sharedclient/slash.go:51-68] - `builtinCommands` map
- [internal/tui/models/chat.go:3944] - `builtinCommands()` list
- [internal/tui/rpc.go:1217-1233] - `ForkSession` (unused)
- [internal/tui/types/types.go:245] - `LeafMessageID`
- [internal/tui/thread_indicator.go:1-220] - thread indicator widget
- [internal/tui/models/thread_indicator.go] - compact indicator state
- [internal/tui/models/chat.go:1934-1977] - thread switch/list handlers
- [internal/tui/app.go:291,530,1481-1482] - threadIndicator wiring
- [internal/tui/rpc.go:1537] - `session.thread.create` caller

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// /fork                         -> forks current session at leaf (types.Session.LeafMessageID)
// /fork <message-id> [name]     -> forks at message id with optional name
// both call RPCClient.ForkSession; result prints "forked session <id>" style system message
// palette/autocomplete/help list includes "fork"
// thread indicator + thread switching + session.thread.* TUI calls DELETED
```

### What This Leaf Consumes

- C4 TUI fork grammar (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add `/fork` case + arg forms | Modify internal/tui/command_handler.go; internal/sharedclient/slash.go; internal/tui/models/chat.go builtinCommands | `go test ./internal/tui/... -run TestCommandHandler_Fork -count=1` | command missing | test passes | Given `/fork` with leaf id 7 and session s1; When executed with fake RPC; Then session.fork called {session_id:s1, from_message_id:7}; with `/fork 9 myname` -> from_message_id:9 name:myname |
| T2 | Leaf id resolution / missing leaf error | Modify internal/tui/command_handler.go | same run TestCommandHandler_ForkNoLeaf | n/a | test passes | Given session without leaf; Then system error "no messages to fork" |
| T3 | Add help + autocomplete entries | Modify command_handler.go executeHelp/helpForCommand + sharedclient/slash.go | `go test ./internal/tui/... ./internal/sharedclient/... -run Fork -count=1` | n/a | tests pass | `/help` lists `/fork`; autocomplete returns fork |
| T4 | Delete thread indicator | Delete internal/tui/thread_indicator.go, internal/tui/models/thread_indicator.go, internal/tui/models/thread_indicator_test.go; modify app.go | `go test ./internal/tui/... -count=1` | references break | package builds, tests pass | Given app init; Then no thread indicator rendered |
| T5 | Delete thread chat handlers + RPC helpers | Modify internal/tui/models/chat.go (1934-1977, thread state, view lines), internal/tui/rpc.go thread methods, internal/tui/types/types.go thread types/msgs, models/chat_test.go thread cases | `go test ./internal/tui/... -count=1` | thread symbols remain | grep of session.thread./ThreadIndicator/threadIndicator in internal/tui returns zero | Given compiled TUI; Then no thread messages handling |

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] C4 satisfied exactly
- [ ] `rg -n "thread_indicator|ThreadIndicator|threadIndicator|session\\.thread\\." internal/tui` returns zero (non-test and test)
- [ ] `go build ./...`
- [ ] No scope creep; gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every path
2. **Verify command + output:** last 20 lines `go test ./internal/tui/... -count=1`
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] `/fork` uses existing RPCClient.ForkSession; no new RPC topic invented
- [ ] `/fork` without leaf gives a clear error, no panic
- [ ] Thread surface grep-zero verified
- [ ] Gate tests untouched and GREEN
- [ ] No debug artifacts; no line-number corruption

Output: APPROVED or specific gaps.

## Notes

- `types.Session.LeafMessageID` may be stale in the chat model if the session was loaded before the last turn; if absent, fetch via RPC session.get before erroring (prefer a single session.get call).
- Check tests referencing ThreadSwitchMsg / ThreadListChangedMsg and remove them with the types.
