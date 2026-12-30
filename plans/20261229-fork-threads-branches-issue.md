# Branches review issue draft (handover)

Status: handover artifact written by the plans/20261229-fork-threads tree (leaf 05-docs-gates).
Agents cannot run `gh issue create` in this repo (owner-gated). Paste the command below to file it.

## Title

review: branches concept and code (retained after thread removal)

## Body

### Context

The 2026-12-29 fork-threads campaign fully removed the "threads" subsystem
(topic partitions inside a session) and replaced the session thread UI with a
`fork thread` action: a "fork thread" is a session fork at a message
(`SQLiteStore.ForkSession`, internal/session/store_sqlite.go:3059-3348), copying
the root-to-message prefix into a new session.

Branches were deliberately retained for a later concept/code review.

### What is retained

- `internal/session/branch.go` - `BranchManager` (`NavigateToBranch`,
  branch summarization, `branch_point` entries).
- `cmd/meept/branch.go` - CLI family `meept branch list|navigate|tree`
  (`branch fork` was removed in this campaign; `meept session fork` is primary).
- Message tree storage: `session_messages.parent_id`, `session_messages.branch_id`,
  `sessions.leaf_message_id`, `GetMessagePath`, `GetLeafMessageID`.
- Config: `session.branches_enabled` (default false, deprecated in favor of threads),
  `session.branching`, `session.branch_summary_threshold`, `session.max_branches`,
  `session.auto_fork`, `session.restore_message_limit`.

### Review questions

1. Concept: with threads removed and forks (new session) as the branch primitive,
   does in-session branching (leaf pointer navigation in one session) still have a
   use case? Which one: retry alternatives, exploratory tails, context restore?
2. Overlap: branch navigation (in-session prefix share + abandoned-message summary)
   vs session fork (copy prefix into a new session) vs chat `/retry` `/undo`.
   Should one model absorb the others?
3. Code state: is the branch path wired end-to-end (RPC `session.branch.navigate`,
   `session.branches.list`, `session.tree.get`, TUI/GUI surfaces), and is it dead
   code with branches disabled by default?
4. Decision targets: delete; keep enabled; fold into fork (fork at message with
   leaf navigation inside the fork); or revive branch semantics as a "fork inside
   one session".
5. Config surface: if kept, do the `branches_enabled` / `branching` /
   `branch_summary_threshold` / `max_branches` / `auto_fork` keys stay?

### Anchors

- `internal/session/branch.go:20-65` - BranchManager + NavigateToBranch contract
- `internal/session/branch.go:66-110` - navigation entry, abandoned messages, summary
- `cmd/meept/branch.go:13-45` - branch CLI family (fork subcommand removed 2026-12-29)
- `internal/session/store_sqlite.go:3059-3348` - ForkSession (new fork primitive)
- `internal/config/schema_workflow.go:542-550` - branches/threads config comments
- `docs/reference/generated/*` - regenerated after thread removal

### Acceptance

- Written ruling recorded on this issue: delete, keep, or fold into fork.
- Follow-up work filed as separate issues with anchors.

## Paste-ready command

```
gh issue create \
  --repo bhodgens/meept \
  --title "review: branches concept and code (retained after thread removal)" \
  --body-file plans/20261229-fork-threads-branches-issue.md
```

(Strip the title/body headings or keep them; the body above is the issue text.)
