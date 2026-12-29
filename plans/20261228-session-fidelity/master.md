# Session Store Fidelity (Hermes->meept gap fixes) - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 8 branch orchestrators (37 leaves including 8 test-gate leaves)
- **Scope:** Implement the ten validated session-data fidelity gaps in meept: timestamps/names consistency, project git binding, reasoning retention + per-iteration persistence + tool schemas, cost/usage attribution and display, session lineage, session-store verification, Hermes-adopted lifecycle mechanisms, and sessions.db time-series aging. Owner accepted the defaults recorded in Requirement Traceability; no minimal-shape implementations.

## Goal

The 2026-12-28 session-shape audit (Hermes Agent -> meept) found ten defects/gaps in meept's session data model. This tree fixes all ten fully:

1. Timestamps and session names are inconsistent across the store (two layout constants, three writers, non-UTC message writes, last_activity not bumped on message save, two competing name fields with no title model).
2. Projects carry a directory and git URL, but the session-create path never walks up for `.git`, dedupe is by path not git URL, and sessions record no repo root or branch.
3. Model reasoning is parsed then discarded everywhere; training exports omit it; intermediate tool-call iterations are never persisted as messages.
4. Cost/usage is collected per LLM call but task_id/goal_id/session_id are mostly empty, task token_usage is never fed, plan rollups are structurally zero, and no per-session spend view exists.
5. Tool schemas offered to the model are never persisted, so past turns cannot be reproduced for training/replay.
6. No semantic verification exists for the session store (dangling links, pairing, FTS drift, orphans); task evidence is invisible in `meept task get`.
7. Tool-call seq exists per message row, but the write path collapses a turn's iterations onto one final assistant row, losing iteration order (the real training-order defect).
8. Session lineage has no session-to-session link (fork parent, delegate child); session_tasks covers task association only, with a dual-key quirk.
9. Five Hermes session-store mechanisms are worth adopting: end_reason taxonomy, durable turn leases, session JSONL export/import, cost provenance, FTS5 trigram index; plus compaction outcome telemetry.
10. sessions.db is one unbounded file with no retention; a monthly-archive + facade design keeps the hot file small.

Owner decisions accepted (see Requirement Traceability): reasoning column AND per-iteration assistant rows; tool_schema_blobs table + llm_calls hash; sessions.parent_session_id + parent_kind; description is the single displayed title (name becomes stable slug/fallback); monthly archives + ArchivedStore facade, archived-only auto-roll, hot-only search, auto-thaw on open; single timestamp constant migrate.IsoTime everywhere with UTC-normalized message timestamps.

## Architecture

All sessions.db changes are additive columns/tables created by the existing idempotent `migrate()` (store_sqlite.go:126-402). New columns: session_messages.reasoning; sessions.parent_session_id/parent_kind/parent_message_id/end_reason/imported_session_id; child_descriptors.session_id. New tables: session_turn_leases (sessions.db); session_rollover_ledger (sessions.db); archive_meta (per archive file); tool_schema_blobs (metrics.db). New metrics.db columns: llm_calls.toolset_hash, tool_count, cost_status, cost_source, and session-id-normalized attribution. New packages: internal/session/verify.go (same package) and internal/session/archive (new package requiring path_map + allowlist in the same commit per new-package checklist).

Because most branches edit internal/session/store_sqlite.go and session.go, branches execute in serial stages (S1..S7) with only branch 02 and branch 03 running concurrently in S2 under explicit file-ownership (02 owns internal/session/session.go; 03 must not edit it). Within a branch, leaves run in file-disjoint waves.

Aggregate ABI: session.Store interface (store.go:107-283) is preserved; the aging facade implements it. Three concrete `*session.SQLiteStore` asserts (components_lifecycle.go:1340, components_boot_session.go:106, attention_rpc.go:314) are replaced by capability interfaces in branch 08.

## Interface Contracts

### GC1: Timestamp canonical forms (owner: 01-timestamps-names)

```
// internal/migrate/timepad.go (SINGLE source of truth)
const IsoTimeLayout = "2006-01-02T15:04:05.000000000Z07:00"
func IsoTime(t time.Time) string            // UTC-normalized, fixed-width
func ParseIsoTime(s string) (time.Time, error) // lenient for legacy rows

// Canonical forms (both UTC):
//  sessions.created_at / last_activity / last_user_message_at / designation_*
//  session_threads.created_at / last_activity  -> migrate.IsoTime fixed-width
//  session_messages.timestamp / task/plan/queue/metrics event stamps -> RFC3339 seconds UTC (time.RFC3339)

// internal/session/recency.go keeps package-private wrappers recencyTime/parseRecencyTime
// calling migrate.IsoTime/ParseIsoTime; sessionRecencyLayout is removed.
// Write contract: session_messages.timestamp ALWAYS t.UTC().Format(time.RFC3339).
// Backfill: legacy offset-bearing message timestamps normalized to UTC RFC3339;
// fixed-width backfill extended to sessions.last_user_message_at + designation_*.
```

### GC2: Session create + title model (owner: 01-timestamps-names)

```
// internal/session/store.go
type CreateParams struct {
    ID                string          // optional; empty = mint session-<16hex>
    Name              string          // stable machine label (slug)
    Description       string          // displayed title; user-authored when DescriptionUserSet
    DescriptionUserSet bool
    Origin            Origin
    CreatedAt         time.Time       // zero = now
    ProjectID         string
    ProjectPath       string
    DetectionContext  DetectionContext
    GoalID            string
    CreateConversationID bool         // default true: mint conv-<16hex> when empty
}
// SQLiteStore.CreateSession(ctx, CreateParams) (Session, error) - ONE atomic INSERT;
// Origin validated against the enum; empty Name -> "default"; created_at from CreatedAt;
// last_activity = created_at; conversation_id = id when Ensure-style callers need it.
```

Title rule: displayed title = Description, fallback Name, fallback "Untitled". Auto-namer writes Description only when DescriptionUserSet=false; user rename writes Description and sets DescriptionUserSet=true. `UpdateName` is internal/slug only (delegate/voice/CLI labels). No `name=id` fallback on Ensure: use "default".

### GC3: Reasoning retention (owner: 03-reasoning-training)

```
// internal/session/store_sqlite.go migration: ALTER TABLE session_messages ADD COLUMN reasoning TEXT NOT NULL DEFAULT ''
// internal/session/store.go
type Message struct {
    // ... existing fields ...
    Reasoning string `json:"reasoning,omitempty"`
}
// Rules: persisted for role=assistant from llm Response.Reasoning (final and per-iteration);
// llm.StripThinking remains on the provider-bound conversation history (never send stored reasoning back unless
// the provider/model opts in). Persistence copy is taken BEFORE strip. Fork copies reasoning.
```

### GC4: Per-iteration persistence + ordering (owner: 03-reasoning-training)

```
// session_messages.entry_type gains value "tool_iteration" (intermediate assistant rows).
// Each assistant tool-call iteration = one session_messages row:
//   role="assistant", entry_type="tool_iteration", content=<text if any>, reasoning=<reasoning>,
//   tool_calls linked via session_tool_calls.message_id=<that row id>, seq dense 0..N-1.
// Final assistant reply = one row entry_type="message".
// Read rule: chat bubble surfaces render entry_type="message" only; trace/tasks/export include all.
// Order: (session_id, id) order over rows; per-row seq is dense; export composes turn order from row id + seq.
```

### GC5: Tool schema capture (owner: 03-reasoning-training)

```
// metrics.db
CREATE TABLE tool_schema_blobs (
  hash TEXT PRIMARY KEY, json BLOB NOT NULL, tool_count INTEGER NOT NULL, created_at TEXT NOT NULL
);
-- canonical hash: sha256 hex of json.Marshal(tools) where tools is the exact []llm.ToolDefinition passed to llm.WithTools
// llm_calls additive columns: toolset_hash TEXT NOT NULL DEFAULT '', tool_count INTEGER NOT NULL DEFAULT 0
// Read: RPC metrics.toolset.get {hash} -> {json, tool_count}; HTTP GET /api/v1/metrics/toolsets/{hash}
```

### GC6: Cost attribution + provenance (owner: 04-cost-usage)

```
// llm_calls additive columns: cost_status TEXT NOT NULL DEFAULT 'unknown'  // estimated|provider_reported|unpriced|unknown
//                              cost_source TEXT NOT NULL DEFAULT ''         // models_json5|provider|none
// Attribution: every LLM call carries session_id (session id, NEVER conv-*), task_id, goal_id, agent_id
// via WithTaskScope/WithAgentScope (or context helpers for auxiliary callers).
// task_steps.token_usage / tasks.token_usage JSON: {input_tokens,output_tokens,cached_tokens,reasoning_tokens,cost_usd}
// Populated from step-job envelope token_usage on completion.
// HTTP GET /api/v1/usage/session/{id} -> {session_id, totals{...}, by_model[...]}
```

### GC7: Session lineage (owner: 05-lineage-tasks)

```
// sessions additive columns:
//   parent_session_id TEXT NOT NULL DEFAULT ''
//   parent_kind       TEXT NOT NULL DEFAULT ''  // fork|delegate|continuation
//   parent_message_id INTEGER NOT NULL DEFAULT 0
// child_descriptors additive column: session_id TEXT NOT NULL DEFAULT ''  // child session row id (durable join)
// RPC session.lineage {session_id} -> {ancestors:[SessionRef], children:[SessionRef]}
// session wire (get/list) includes parent_session_id, parent_kind, parent_message_id.
// session_tasks.session_id stores canonical session id; conversation-id links normalized (backfill + write path).
// task.steps wire includes session_id, conversation_id. GetTasksForSession(include_lineage bool).
```

### GC8: Verification contract (owner: 06-verification)

```
// internal/session/verify.go
type Finding struct { Code, Severity, SessionID string; MessageID int64; Detail string }
type VerifyReport struct { Findings []Finding; Sessions int; Messages int; Errors int; Warnings int }
func VerifyStore(ctx context.Context, db *sql.DB, opts VerifyOptions) (*VerifyReport, error)
// Finding codes: TREE_PARENT_MISSING, TREE_PARENT_CROSS_SESSION, TREE_CYCLE, LEAF_DANGLING,
// LEAF_CROSS_SESSION, TOOLCALL_ORPHAN, TOOLCALL_UNPAIRED, TOOLCALL_SEQ_GAP, FTS_MISSING_ROW,
// FTS_ORPHAN_ROW, TS_BAD_RECENCY, TS_BAD_MESSAGE, ORPHAN_PROJECTION, ORPHAN_DESCRIPTOR,
// ORPHAN_VECTOR, SCHEMA_VERSION_RANGE, PROJECTION_WATERMARK
// CLI: meept session verify [id|--all] [--json] [--fix]   RPC: session.verify
```

### GC9: Lifecycle mechanisms (owner: 07-lifecycle-hermes)

```
// sessions.end_reason TEXT NOT NULL DEFAULT ''
//   enum: agent_close|cli_close|session_new|archive|idle_reap|cron_complete|compression_replaced|error|lease_expired|import
// sessions.imported_session_id TEXT NOT NULL DEFAULT ''   // source id for idempotent self-import
// CREATE TABLE session_turn_leases (
//   session_id TEXT NOT NULL, kind TEXT NOT NULL,           -- kind: turn|compaction
//   holder TEXT NOT NULL, acquired_at INTEGER NOT NULL, expires_at INTEGER NOT NULL,
//   PRIMARY KEY(session_id, kind));
// FTS: CREATE VIRTUAL TABLE session_messages_fts_trigram USING fts5(content, tokenize='trigram')
//      + triggers (INSERT/UPDATE/DELETE) + backfill; search mode "substring".
// Compaction entry JSON: {summary, compressed_ids, attempt, fallback_used, tokens_before, tokens_after, summary_model, failures[]}
// Export: meept session export <id> [--out F] --format meept-jsonl ; RPC session.export
// Import: meept session import <file> [--id-policy new|preserve] ; RPC session.import
```

### GC10: sessions.db aging (owner: 08-db-aging)

```
// Archive files: <archive_dir>/sessions-YYYYMM.db (bucket = month of last_activity), identical schema via migrate(),
// plus archive_meta(key TEXT PRIMARY KEY, value TEXT NOT NULL): embedding_dim, format_version, created_at, source.
// sessions.db hot tables:
// CREATE TABLE session_rollover_ledger (
//   session_id TEXT PRIMARY KEY, archive_file TEXT NOT NULL, state TEXT NOT NULL, -- committing|done
//   message_id_map_json TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
// internal/session/archive: Manager (Eligible, Rollover, Recover, VacuumHot), ArchivedStore implements session.Store
//   (Locator, read-only archive handles, ErrArchivedReadOnly, Thaw(ctx,id) with message-id remap, search fan-out opt-in).
// Config [session.aging]: enabled=false default, grace_days=45, cold_grace_days=365, archive_dir="", search_archives=false, auto_thaw=true.
// CLI: meept session rollover [--dry-run] [--all] ; RPC session.rollover.
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-timestamps-names/orchestrator.md | branch | none | 60K/leaf | S1 |
| 02 | 02-project-git/orchestrator.md | branch | 01 creates; no runtime dep | 55K/leaf | S2 (owns session.go) |
| 03 | 03-reasoning-training/orchestrator.md | branch | 01 | 70K/leaf | S2 (must not edit session.go) |
| 04 | 04-cost-usage/orchestrator.md | branch | 01, 03 (metrics schema serialization) | 70K/leaf | S3 |
| 05 | 05-lineage-tasks/orchestrator.md | branch | 01, 03, 04 | 65K/leaf | S4 |
| 06 | 06-verification/orchestrator.md | branch | 01, 03, 05, 07 | 55K/leaf | S6 |
| 07 | 07-lifecycle-hermes/orchestrator.md | branch | 01, 05 | 65K/leaf | S5 |
| 08 | 08-db-aging/orchestrator.md | branch | all schema branches (01..07) | 75K/leaf | S7 |

Stage order: S1=01, S2=02 ∥ 03, S3=04, S4=05, S5=07, S6=06, S7=08. Branch 02 and 06 do not touch sessions.db migration except where stated; the serial stage order exists because branches 01/03/04/05/07/08 share internal/session/store_sqlite.go or internal/metrics/store.go.

## Dispatch Protocol

Full recipe: skill `hierarchical-plan-execution`.

### Per stage

1. Read the stage's branch orchestrator and dispatch its test-gate leaf (00T-*) first: tests only, fail RED for missing-implementation reasons. Validate returned tests in-session (never a delegated reviewer) against the branch's Test Gate matrix; on delta update the LESSER artifact to the GREATER; commit gate tests; set branch TESTS_VALIDATED.
2. Dispatch implementation leaves per the branch's concurrency waves via one `delegate_task` call per wave, `tasks[]` sized to the concurrency cap over file-disjoint leaves. Context per child: full leaf text + branch orchestrator contracts + master GC contracts it consumes + coding conventions + verified anchors + "Do NOT commit. Do NOT run git add. Do NOT use read_file on existing source; use search_files or terminal cat. Write once and stop. Report every NEW problem found with evidence."
3. Review in-session (main model, never a delegated reviewer): read changed files, verify contract fields exactly, run leaf verify commands, grep debug artifacts/line-number corruption, confirm gate tests unmodified (`git diff` empty for them). Pass: stage ONLY the leaf's files and commit with the leaf id. Fail: re-dispatch with findings, max 3 cycles, then escalate.
4. Update the branch tracking table after every transition. Branch COMPLETE only when all leaves COMPLETE and the branch Integration Test Plan passes.
5. Cross-stage gate: before moving to the next stage run `go build ./... && go vet ./...` and the touched package suites to prove the shared store files compile for later branches.

### Discovered issues

Implementers list every new problem found with evidence. Orchestrator files each as a GitHub issue at discovery; never leave it only in a transcript.

### Status rule

Parent determines completion. Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS | IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED.

## Review Checklist

- [ ] All tasks from the leaf implemented; leaf verify commands run and green
- [ ] Master/branch contract fields match EXACTLY (column names, JSON tags, RPC shapes)
- [ ] Gate tests pass GREEN and were not edited by the implementer
- [ ] Additive migration is idempotent: fresh DB and existing DB both migrate; re-open no-ops
- [ ] Backfills present where the leaf specifies (no silent partial migration)
- [ ] No unwired fields: every new column/table/flag has a production reader and a production writer (pitfall-49)
- [ ] No debug artifacts, TODOs, placeholders, line-number corruption
- [ ] Docs regenerated when exported surface changed (`make docs-generate`, `go run ./cmd/llmdoc ...`, `make docs-check`)
- [ ] New packages have path_map + allowlist entries in the same commit (internal/session/archive)
- [ ] No scope creep into sibling-branch files per the stage ownership table

## Coding Conventions

- **Language:** Go 1.27+; GOTOOLCHAIN comes from go.mod - do not pin a toolchain by hand.
- **Naming:** exported types/functions get doc comments; JSON tags exact per contracts.
- **Errors:** wrap with `fmt.Errorf("<area>: %w", err)`; return early; sentinel errors for not-found/read-only.
- **SQL:** additive only via `migrationAddColumn` / `CREATE TABLE IF NOT EXISTS` in the owning `migrate()`; never rewrite history tables; every query parameterized; new tables carry needed indexes in the same migration block.
- **Tests:** table-driven Go tests beside source; e2e under e2e/suites/ for RPC/CLI surfaces; no golden files unless contract-pinned; use `-count=1`.
- **Flutter:** AppPalette roles only (no raw hex outside lib/theme/); update widget tests with behavior.
- **Config:** durations as seconds ints; new sections in internal/config/schema_*.go with defaults registry entries.
- **Formatting:** gofmt; `go vet ./...` and `go vet -tags e2e ./e2e/...` clean.
- **Docs:** any changed exported package surface -> `make docs-generate`; hand-written docs -> regenerate `docs/generated/llms-readme-full.txt`; `make docs-check` must pass.

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element | Verified by |
|-----|---------------------------------------------|--------------|-------------|
| R1 | "timestamps and session names. These need to be consistent" | 01 branch (GC1, GC2) | 01T gate + 01 leaves |
| R2 | "project: I thought we'd designed meept to have an associated git repo with a project... a directory, preferably a git repo" | 02 branch | 02T gate |
| R3 | "reasoning: we should be retaining reasoning, that's extremely important for training!" | 03 branch leaves 01-02 (GC3, GC4) | 03T gate |
| R4 | "cost/usage: how are we displaying these things if they're not being collected? they should be... or is it just not at the session level, but present for tasks?" | 04 branch (GC6) | 04T gate |
| R5 | "tool schemas: what does this mean, and why would we want it?" | 03 branch leaf 03 (GC5) | 03T gate |
| R6 | "verification tooling: is this something that would be useful to meept? what shape should it have?" | 06 branch (GC8) | 06T gate |
| R7 | "tool-call seq: isn't this important for training? why aren't we doing this? can we do this?" | 03 branch leaf 02 (GC4) | 03T gate |
| R8 | "session lineage: isn't meept's session tasks a stand in... a session should have an association with all tasks launched from it" | 05 branch (GC7) | 05T gate |
| R9 | "is there anything that hermes does which would be beneficial to meept? if so, what/why?" | 07 branch (GC9: end_reason, leases, export/import, trigram, compaction telemetry; cost provenance in 04) | 07T gate |
| R10 | "age out entries into an older session.db file, keeping only the most recent stuff... time-series" | 08 branch (GC10) | 08T gate |
| R11 | "there should be no 'minimal shape' implementations, everything should be robust" | All branches: backfills, crash recovery, full surface wiring (RPC+CLI+GUI/TUI where applicable), e2e + docs gates | per-branch Integration Test Plans |
| R12 | "accepting your defaults" | Decisions D1-D6: reasoning column + per-iteration rows; tool_schema_blobs + hash; parent_session_id + parent_kind; description single title; monthly archives/archived-only/hot-search/auto-thaw; migrate.IsoTime single constant | GC1-GC10 |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 01-timestamps-names | COMPLETE | 1 | landed 5826eb68c |
| 02-project-git | COMPLETE | 1 | landed 26ca880f7 |
| 03-reasoning-training | COMPLETE | 1 | landed 26ca880f7 |
| 04-cost-usage | COMPLETE | 1 | landed 0d373c35a |
| 05-lineage-tasks | COMPLETE | 1 | landed on plan/session-fidelity | 01-03 landed 0d373c35a; 04 in flight |
| 06-verification | COMPLETE | 1 | landed on plan/session-fidelity |
| 07-lifecycle-hermes | COMPLETE | 1 | landed on plan/session-fidelity | 01-02 landed 0d373c35a; 03-06 pending |
| 08-db-aging | COMPLETE | 1 | landed on plan/session-fidelity |

## Execution Budgets

| Branch/leaf | Wall | Tool calls | Thinking | Gate exceptions |
|-------------|------|-----------|----------|-----------------|
| 01 gate + 3 leaves | 25m each | 80-120 | full | none |
| 02 gate + 2 leaves | 25m each | 80-110 | full | none |
| 03 gate + 4 leaves | 30m each | 100-140 | full | shadow package suite (~3m) |
| 04 gate + 4 leaves | 25-30m | 90-130 | full | metrics/tasks suites (~5m) |
| 05 gate + 4 leaves | 25m | 80-120 | full | none |
| 06 gate + 3 leaves | 25m | 80-110 | full | e2e verify suite (~10m) |
| 07 gate + 6 leaves | 25-30m | 90-140 | full | e2e lifecycle suite (~10m) |
| 08 gate + 3 leaves | 30-35m | 120-160 | full | `make test -p 2` subset (~15m) |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the concurrency cap over file-disjoint leaves in a branch; stages are strictly serial (except S2 02∥03). Children run under the no-progress stall watchdog; only the declared suite runs are named gate exceptions.

## Integration Test Plan

1. `go build ./... && go vet ./... && go vet -tags e2e ./e2e/...` - clean after every stage.
2. Fresh-DB boot and legacy-DB migration: create a scratch MEEPT_HOME; boot daemon; verify all new columns/tables exist; restart; verify migration idempotent.
3. Cross-branch contract test: one session created via session.create with project + git repo, one chat turn with tools + reasoning, one task linked + step completed with token_usage, one fork and one delegate child, one archive rollover + thaw; then run `meept session verify --all` -> zero findings.
4. Reasoning round-trip: stored reasoning present in session_messages.get, absent from provider-bound history (assert StripThinking still runs); shadow export includes reasoning + structured tool calls + toolset_hash.
5. Cost round-trip: a scoped call lands llm_calls with session_id/task_id/goal_id/cost_status; /api/v1/usage/session/{id} and /api/v1/usage/rollup return non-zero for the fixture; task step token_usage non-zero.
6. Lineage round-trip: fork shows parent_kind=fork; delegate child shows parent_kind=delegate joinable from child_descriptors; task linked from chat session resolves under canonical session id.
7. Aging round-trip: archived session older than grace moves to sessions-YYYYMM.db; hot store row gone; session.messages.get on archived id auto-thaws (or returns read-only when auto_thaw=false) with identical message content and remapped ids; search hot-only default, substring/archives opt-in returns archived hits.
8. Gates: `make docs-check`, `make agents-check`, `make graphs-check` green at every branch completion that touches docs/config/graphs.

## Test Gate

Each code branch has its own 00T test leaf dispatched at branch start (Stage-ordered to avoid same-package test-file collisions). Matrix rows map user features to gate leaves; each branch orchestrator carries the detailed matrix and validates it before implementation dispatch.

| # | Feature | Source | Gate leaf | Status |
|---|---------|--------|-----------|--------|
| F1 | Timestamp single writer + UTC message stamps + backfills + last_activity bump | 01 | 01-timestamps-names/00T | VALIDATED |
| F2 | Atomic create + title model across surfaces | 01 | 01-timestamps-names/00T | VALIDATED |
| F3 | Project git walk-up + git_url identity + session git context | 02 | 02-project-git/00T | VALIDATED |
| F4 | Reasoning persistence + per-iteration rows + tool schema blobs + export fidelity | 03 | 03-reasoning-training/00T | VALIDATED |
| F5 | Call attribution + task token_usage + cost provenance + usage surfaces | 04 | 04-cost-usage/00T | VALIDATED |
| F6 | parent_session_id + lineage queries + canonical task links + UI | 05 | 05-lineage-tasks/00T | VALIDATED |
| F7 | VerifyStore checks + CLI/RPC/fix + task evidence display | 06 | 06-verification/00T | VALIDATED |
| F8 | end_reason + leases + trigram + compaction telemetry + export/import | 07 | 07-lifecycle-hermes/00T | VALIDATED |
| F9 | Archive rollover + ArchivedStore facade + daemon integration | 08 | 08-db-aging/00T | VALIDATED |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty at authoring).

## Open Questions

- Q1: `[session.aging] enabled` default false (opt-in per repo opt-in-defaults discipline) - owner may flip to true after first live rollover. Default in tree: false, CLI/RPC available.
- Q2: archive backup policy - tree includes archive files in `GetLocalDBPaths` (backed up like hot store). Owner can later exclude immutables.
- Q3: archived-session write semantics - tree auto-thaws on resume/open when `auto_thaw=true` (default); read-only error when false.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as dated addenda. Never edit a dispatched leaf mid-execution.

## Notes

- Source reports for this tree (read-only audits, 2026-12-28): timestamps/names, project, reasoning/seq, cost, tool schemas, lineage, aging design, Hermes comparison, verification. Anchors below are from those audits; re-grep at dispatch time per leaf Verified Anchors.
- Repo running with sibling sessions: stage order keeps shared files serialized; re-check `git status` before staging.
- No new external dependencies. No schema rewrite of existing columns.
