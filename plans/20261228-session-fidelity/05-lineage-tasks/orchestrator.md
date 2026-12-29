# 05 Session Lineage + Task Association - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch node.
> Dispatch leaf implementers, review in-session, re-dispatch gaps, track completion.
> Do NOT implement code yourself. Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 5 leaf documents (00T gate + 4 implementation)
- **Scope:** Durable session-to-session lineage (fork/delegate/continuation) + canonical session_tasks linking + lineage-aware queries and surfaces.

## Goal

`session_tasks` answers "tasks launched from a session" but nothing links a session to a parent session: fork records only name "fork of X", delegate children have child_descriptors.parent_session_id that cannot join to the child session row (child_descriptors lacks the session id; child_id differs), and task links split between conversation id and session id (chat-created tasks link under conversation id, CLI/API under session id). This branch adds `sessions.parent_session_id/parent_kind/parent_message_id`, stamps forks and delegate children, adds `child_descriptors.session_id`, exposes lineage queries/RPC/wire, normalizes session_tasks to canonical session ids with backfill, and adds lineage surfaces (CLI + GUI session detail + lineage-aware task list).

## Architecture

- sessions additive columns: parent_session_id TEXT NOT NULL DEFAULT '', parent_kind TEXT NOT NULL DEFAULT '' (fork|delegate|continuation), parent_message_id INTEGER NOT NULL DEFAULT 0. Index on parent_session_id.
- Writers: ForkSession (source id + message id), delegate child session creation (parent session id, kind delegate), future continuation.
- child_descriptors gains session_id TEXT NOT NULL DEFAULT '' populated with the child session row id; durable children now joinable; delegate child listing reads the store, not only process-local registry.
- Task association: session_tasks.session_id stores canonical session id; dispatcher resolves conversation id -> session id before LinkSession; migration rewrites legacy conversation-id links where the session row exists (dedupe-safe).
- Lineage query helpers + `session.lineage` RPC + Session wire fields; task list `include_lineage=true` walks ancestors; task.steps wire carries session_id + conversation_id.
- Surfaces: CLI `meept session lineage <id>`; GUI session detail lineage section + tasks drawer lineage toggle.

File ownership: leaf 01 owns internal/session/store_lineage.go (new) + store_sqlite.go + store.go + child_descriptor.go/schema + session.go parent fields; leaf 02 owns internal/session/session.go query/RPC handlers + internal/rpc/proxy.go + task wire step fields; leaf 03 owns internal/task/store.go + internal/agent/dispatcher* + migration; leaf 04 owns cmd/meept/session.go, internal/tui, ui/flutter_ui.

## Interface Contracts

### C-E1: Session parent columns + writers (master GC7; owner 01-session-parent-schema.md)

```
// sessions additive columns + index:
//   parent_session_id TEXT NOT NULL DEFAULT ''
//   parent_kind       TEXT NOT NULL DEFAULT ''   // fork|delegate|continuation
//   parent_message_id INTEGER NOT NULL DEFAULT 0
//   CREATE INDEX idx_sessions_parent_session ON sessions(parent_session_id)
// internal/session/store_lineage.go (new):
//   func (s *SQLiteStore) SetParent(ctx, sessionID, parentID, kind string, parentMessageID int64) error
//   func (s *SQLiteStore) GetChildren(ctx, sessionID string) ([]Session, error)
//   func (s *SQLiteStore) GetAncestors(ctx, sessionID string) ([]Session, error)  // walk parent_session_id, cycle-safe
// Writers: ForkSession stamps (sourceID, "fork", sourceLeafMessageID); delegate ensure stamps (parentSessionID, "delegate", 0);
// child_descriptors: ADD COLUMN session_id TEXT NOT NULL DEFAULT ''; delegate Spawn populates it with the child session id.
// Backfill: fork rows whose name is "fork of <name>" resolve to the unique session with that name; ambiguous -> skipped + counted.
```

### C-E2: Lineage queries + wire (GC7; owner 02-lineage-queries-wire.md)

```
// session.Session JSON gains: parent_session_id, parent_kind, parent_message_id (omitempty)
// internal/rpc: session.lineage {session_id} -> {ancestors:[SessionRef], children:[SessionRef]}
//   SessionRef{id,name,description,origin,parent_kind,created_at,last_activity}
// tasks list RPC/HTTP: session_id param + include_lineage bool (default false) -> includes tasks linked to ancestors.
// task.steps wire: each step includes session_id and conversation_id.
```

### C-E3: Canonical task links (GC7; owner 03-task-link-normalization.md)

```
// session_tasks.session_id holds canonical session-* id.
// Dispatcher createTask: resolve conversationID -> session id via session lookup (pass resolver) before LinkSession;
//   if unresolved, store as given (never drop the link).
// Migration (idempotent): for session_tasks rows whose session_id names a conversation_id in sessions.conversation_id,
//   rewrite to sessions.id; skip/merge when target row already exists.
```

### C-E4: Lineage surfaces (GC7; owner 04-lineage-surfaces.md)

```
// CLI: meept session lineage <id> [--json] prints ancestors + children.
// GUI session detail dialog: Lineage section (parent link, children list clickable);
// tasks drawer: "include lineage" toggle sends include_lineage=true; step rows show session/conversation provenance.
// TUI: session trace/detail shows parent + children summary line.
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-lineage-tests.md | leaf (test gate) | none | 40K | Gate |
| 01 | 01-session-parent-schema.md | leaf | 00T validated | 70K | A |
| 02 | 02-lineage-queries-wire.md | leaf | 01 REVIEWED | 65K | B |
| 03 | 03-task-link-normalization.md | leaf | 01 REVIEWED | 60K | B |
| 04 | 04-lineage-surfaces.md | leaf | 02, 03 REVIEWED | 65K | C |

Group B leaves are file-disjoint (02: session query/RPC/task wire; 03: task store/dispatcher/migration).

## Dispatch Protocol

### Phase 0: Test Gate
Dispatch 00T-lineage-tests.md; validate; commit; TESTS_VALIDATED.

### Phase 1: 01-session-parent-schema
One task. Contract C-E1.

### Phase 2: Group B (02 ∥ 03)
One wave. 02 C-E2; 03 C-E3.

### Phase 3: 04-lineage-surfaces
After 02 and 03 REVIEWED. Contract C-E4.

### Phase 4: Review, Commit, Integrate
In-session review; stage exact files; commit; branch Integration Test Plan; docs regen; report COMPLETE.

## Review Checklist

- [ ] All leaf tasks implemented; verify commands green; gate tests untouched
- [ ] C-E1..C-E4 exact (column names, JSON keys, RPC shapes)
- [ ] Fork stamps parent; delegate child stamps parent AND child_descriptors.session_id joinable
- [ ] Cycle-safe ancestor walk; GetChildren returns both fork and delegate children
- [ ] session_tasks write path canonical; migration idempotent and dedupe-safe
- [ ] Surfaces read real lineage; no unwired fields; docs regenerated

## Coding Conventions

- Go 1.27+; gofmt; go vet clean.
- Additive migrations only; index creation in same migration block.
- RPC handlers follow internal/rpc/proxy.go registration shape.
- Flutter palette roles only; widget tests for changed dialogs/drawer.
- Docs regen for new RPC/CLI surfaces; `make docs-check`.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R8 | "session lineage: isn't meept's session tasks a stand in... a session should have an association with all tasks launched from it" | leaves 01-04 | 00T gate |
| R12 | defaults accepted (parent_session_id + parent_kind) | C-E1 | 00T gate |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 00T-lineage-tests.md | COMPLETE | 1 | landed 0d373c35a |
| 01-session-parent-schema.md | COMPLETE | 1 | landed 0d373c35a |
| 02-lineage-queries-wire.md | COMPLETE | 1 | landed 0d373c35a |
| 03-task-link-normalization.md | COMPLETE | 1 | landed 0d373c35a |
| 04-lineage-surfaces.md | COMPLETE | 1 | landed on plan/session-fidelity |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-lineage-tests | 20m | 70 | full | none |
| 01-session-parent-schema | 30m | 110 | full | session suite (~3m) |
| 02-lineage-queries-wire | 25m | 100 | full | none |
| 03-task-link-normalization | 25m | 90 | full | task suite (~3m) |
| 04-lineage-surfaces | 25m | 100 | full | flutter targeted tests (~5m) |

Dispatch policy: one wave per group; stall-watchdog default.

## Integration Test Plan

1. `go build ./... && go vet ./...` clean.
2. `go test ./internal/session/... ./internal/task/... ./internal/agent/... -count=1` green.
3. Fixture: session S, fork F, delegate child C, task T linked from chat (conversation id path): session.lineage(S) returns children [F,C]; lineage(F) returns ancestor S; task list for S with include_lineage finds ancestor tasks; T's session_tasks row stores S.id; step wire shows session_id/conversation_id.
4. Migration: legacy session_tasks row keyed by conv- id rewrites to session id; re-run no-op; duplicate link case merges.
5. CLI + GUI: `meept session lineage S --json` shape matches; drawer toggle fetches lineage tasks.

## Test Gate

Test leaf: 00T-lineage-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F6a | parent columns + fork/delegate stamping + child_descriptors join | C-E1 | TestForkStampsParent, TestDelegateStampsParent, TestChildDescriptorJoin, TestBackfillForkLinks | n/a | VALIDATED |
| F6b | lineage query helpers + RPC + wire + include_lineage | C-E2 | TestGetAncestorsCycleSafe, TestLineageRPCShape, TestTasksIncludeLineage, TestStepWireProvenance | n/a | VALIDATED |
| F6c | canonical session_tasks + migration | C-E3 | TestDispatcherCanonicalLink, TestTaskLinkMigration, TestTaskLinkDedupe | n/a | VALIDATED |
| F6d | CLI/GUI/TUI lineage surfaces | C-E4 | CLI test, Flutter widget tests | n/a | VALIDATED |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty at authoring).

## Open Questions

- Delegate backfill for pre-existing children is not attempted (no reliable join existed); noted in migration output count only.

## Frozen Documents

Leaf documents freeze at dispatch; corrections ride dispatch context as dated addenda.
