# CLI Session Fork - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The failing gate tests ALREADY EXIST -
> make them pass; do NOT delete, skip, weaken, or rewrite any gate test.
> Do NOT commit - the orchestrator handles all git operations after review.
> Do NOT use read_file on existing source files - explore with search_files
> or terminal cat. After writing a file, do NOT read it back - write once
> and stop. Report what you built, files touched, and any deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Add `meept session fork <message-id>` and delete `meept branch fork`.
- **Dependencies:** 00T-e2e-fork-suite.md
- **Estimated Context:** 45K
- **Budget:** wall 15m | tool calls 60 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** B
- **Audit references:** ruling 6c

## Goal

Make `fork` a first-class session command: `meept session fork <message-id> [--session <id>] [--name <name>]`. Remove the `branch fork` subcommand from the retained branch family (branch list/navigate/tree stay for the later review issue).

## Context

- Session CLI lives in cmd/meept/session.go: `newSessionCmd()` registers subcommands (list/create/get/delete/attach/detach/messages/trace/needs_attention/lineage/export/import/verify/rollover), each with its own `xxxConnectDaemon` dial seam for tests.
- The existing fork command is `newBranchForkCmd` in cmd/meept/branch.go:111-138 with runner `runBranchFork` at 338-378 (calls RPC `session.fork` with session_id, from_message_id, name and prints new_session_id).
- `resolveMostRecentSessionID(client)` exists in cmd/meept (used by runBranchFork).

## Verified Anchors

- [cmd/meept/session.go:18-42] - `newSessionCmd` + AddCommand lines
- [cmd/meept/session.go:48-51] - dial seam naming pattern (`sessionListConnectDaemon`)
- [cmd/meept/branch.go:13-45] - `newBranchCmd` (AddCommand lines incl. fork)
- [cmd/meept/branch.go:111-138] - `newBranchForkCmd`
- [cmd/meept/branch.go:338-378] - `runBranchFork`
- [cmd/meept/main.go:171] - newBranchCmd wiring (branch family stays)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// cmd/meept/session.go
func newSessionForkCmd() *cobra.Command   // Use: "fork <message-id>", flags: --session, --name
// sessionForkConnectDaemon dial seam (test pattern)
// cmd/meept/branch.go: fork subcommand removed; list/navigate/tree unchanged
```

### What This Leaf Consumes

- C3 CLI vocabulary (parent orchestrator)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add `session fork` subcommand | Modify cmd/meept/session.go; Test cmd/meept/session_fork_test.go | `go test ./cmd/meept/ -run TestSessionForkCmd -count=1` | command missing | test passes | Given args `fork 42 --session s1 --name x`; When RunE runs with fake client; Then RPC session.fork called with session_id=s1, from_message_id=42, name=x |
| T2 | Session defaults to most recent | Same files | same run, second test | n/a | test passes | Given no --session; Then resolveMostRecentSessionID used |
| T3 | Delete branch fork | Modify cmd/meept/branch.go; Test cmd/meept/branch_fork_removed_test.go | `go test ./cmd/meept/ -run TestBranchForkRemoved -count=1` | branch fork still present | test passes (cmd not found) | Given `meept branch --help`; Then no `fork` subcommand |
| T4 | Update docs-inside-help | (same files) | `go test ./cmd/meept/ -count=1` | help text references branch fork | all cmd tests pass | Long/Short text mentions session fork only |

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] C3 satisfied exactly
- [ ] `go build ./cmd/meept` clean
- [ ] No scope creep; gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** cmd/meept/session.go, cmd/meept/branch.go, test files
2. **Verify command + output:** last 20 lines `go test ./cmd/meept/ -run Fork -count=1`
3. **Deviations:** none / list

## Review Checklist (For Agent Review)

- [ ] `meept session fork` output matches old branch fork output (new session id + name)
- [ ] branch list/navigate/tree untouched
- [ ] Gate tests untouched and GREEN
- [ ] No debug artifacts; no line-number corruption

Output: APPROVED or specific gaps.

## Notes

- Copy the dial-seam pattern: tests replace `sessionForkConnectDaemon` with a fake client and restore on cleanup.
- Reuse `resolveMostRecentSessionID` - do not duplicate resolution logic.
