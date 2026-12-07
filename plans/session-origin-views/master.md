# Session Origin Views - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 7 documents under this node (1 gate, 6 leaves)
- **Scope:** Sessions carry a stamped `origin`; `session.list` / HTTP list filter by it; the TUI sessions tab and the GUI session view gain an origin filter (default: human-origin) plus project / employee / agent collapsible grouping, capped at 20 recent sessions per bucket with show-more.
- **Execution worktree:** `/Users/caimlas/git/meept/.hermes/worktrees/session-origin-views` (branch `plan/session-origin-views`). ALL leaf dispatch briefs name this absolute path as the working directory.

## Goal

Voice/employee/agent/bot traffic floods the session list: every call mints a
session row (`voice <employee> <ccid>`) and every employee has a standing
`emp-sess-*` row, so a human scanning their TUI/GUI history drowns in
non-human sessions. There is no origin discriminator on `sessions` today
(survey 2026-12-07: no origin/kind/channel/source column exists;
`internal/session/store_sqlite.go:126-358`).

Deliverable: a durable `origin` column stamped at every creation site, an
`origin_any` filter through bus RPC + service + HTTP, and UI support in both
surfaces: filter control (TUI key toggle, GUI dropdown), origin-aware
bucketing (default human-origin), and grouping views by project (existing),
employee (`employee_id` column, exists), and agent (distinct
`session_messages.agent_id`, exists per-message at
`store_sqlite.go:211`), with a 20-per-bucket cap + show-more.

## Architecture

The store gains one additive column via the repo's idempotent
`migrationAddColumn` pattern (no numbered migrations exist) plus a one-shot
best-effort name-prefix backfill in `migrate()`. Creation sites stamp via a
single `session.SetOrigin` helper. The RPC handler and HTTP route accept an
optional origin allow-list — ABSENT params keep the byte-identical
list-everything behavior (CLI/TUI old callers unaffected). Per-bucket caps
are CLIENT-side (the surfaces slice 20 rows per bucket and re-fetch on
show-more) to avoid server-side windowing. UI leaves extend the existing
project bucket trees (`internal/tui/models/sessions_tree.go`,
`ui/flutter_ui/lib/features/sessions/session_tree.dart`) — both already
collapsible; this feature adds an origin mode + two extra group axes.

## Interface Contracts

### C1: origin column + value set

```sql
-- internal/session/store_sqlite.go migrate(), beside :247:
ALTER TABLE sessions ADD COLUMN origin TEXT NOT NULL DEFAULT '';
```

```go
// internal/session/session.go Session struct (beside EmployeeID :147):
Origin string `json:"origin"`
// canonical values (constants in package session):
// OriginTUI="tui" OriginCLI="cli" OriginGUI="gui" OriginVoice="voice"
// OriginEmployee="employee" OriginAgent="agent" OriginMCP="mcp"
// OriginTelegram="telegram" OriginDaemon="daemon"; "" = legacy/unknown
// Owner: 01-store-schema.md; Consumers: all
```

Backfill (inside migrate(), idempotent UPDATE ... WHERE origin='' ):
name='default'→tui; 'cli-chat'/'oneshot_responses'→cli; 'new session'→gui;
name LIKE 'voice:%' OR name LIKE 'voice %'→voice; id LIKE 'emp-sess-%' OR
name LIKE 'employee %'→employee; 'mcp-session'→mcp; 'telegram-%'→telegram.

### C2: filter params (RPC + HTTP)

```
session.list params (bus, internal/session/session.go handleList :2131):
  {"origin_any": ["tui","cli","gui"], "limit": N}   // absent origin_any = ALL (legacy)
GET /api/v1/sessions (internal/comm/http/api_handlers.go :854,
  parseSessionListQuery :4159):
  ?origin=tui,cli,gui   // absent = ALL
store: SQLiteStore.List(originAny []string) — filter appended to the
  existing ORDER BY archived ASC, last_activity DESC (:894); MemoryStore parity.
// Owner: 01 (store+bus handler), 03 (service+HTTP+proxy); Consumers: 04, 05
```

### C3: list row shape (additive)

```json
{"id":"...","name":"...","origin":"voice","employee_id":"companion",
 "agents":["coder","chat"], ...existing keys...}
```
`agents` = DISTINCT non-empty `session_messages.agent_id` for the session
(one grouped query inside List, never per-row). Dart model + TUI types mirror
these keys. // Owner: 01/03; Consumers: 04, 05, 00T

### C4: bucket/cap UI rule (both surfaces)

- Default view: human-origin (`tui`,`cli`,`gui`).
- Filter control: TUI `o` key cycles ALL → HUMAN → VOICE → EMPLOYEE → AGENT → MCP/OTHER; GUI: dropdown with the same six+ALL. (Ruling defaults; owner may veto before dispatch.)
- Group mode: separate control (TUI `g` cycles Project → Employee → Agent; GUI segmented button). Project bucket = existing `bucketFor` (ProjectID→ProjectPath→"unbound"); Employee bucket = `employee_id` (empty→"unassigned"); Agent bucket: session appears under EVERY id in `agents` (empty→"unassigned").
- Cap: newest 20 per bucket (list order is already last_activity DESC); "show more" raises that bucket's slice to 20*k, no refetch needed if full list cached; k doubles per press.
- // Owner: 04/05; verified by 00T e2e for RPC, golden/`flutter test` for surfaces.

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-gate-session-origin-e2e.md | leaf (test) | none | 45K | T |
| 01 | 01-store-schema.md | leaf | 00T | 60K | A |
| 02 | 02-creation-stamps.md | leaf | 01 | 55K | B |
| 03 | 03-api-filter.md | leaf | 01 | 55K | B |
| 04 | 04-tui-views.md | leaf | 01,03 | 80K | C |
| 05 | 05-gui-views.md | leaf | 01,03 | 80K | C |
| 06 | 06-docs-regen.md | leaf | 01..05 | 25K | D |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T first: tests only, must fail RED for missing-implementation
reasons (no `origin` column/keys yet). Validate in-session against the Test
Gate matrix; commit gate tests; mark TESTS_VALIDATED. Never delegate review.

### Wave A: 01

Dispatch 01 alone (blocks 02-06). Review: store tests + go vet + e2e
session-storage suite still green.

### Wave B: 02 ∥ 03

File-disjoint (creation call sites vs services/http/proxy). Both against the
worktree; compile-gate caution: 02 and 03 both touch `internal/` but zero
shared files — verify `git diff --name-only` disjoint before batching.

### Wave C: 04 ∥ 05

Go TUI vs Dart GUI — fully disjoint languages. 06 (docs) after both.

### Phase 3: Integration Review

After all children REVIEWED: run `go build ./... && go test -p 2 ./internal/session/ ./internal/tui/... && (cd ui/flutter_ui && flutter test)` plus the affected e2e suites via `MEEPT_E2E_SCOPE=full bash scripts/e2e-affected.sh <paths.txt>`. Verify C2 absent-param = byte-identical legacy list. Then merge branch to main per the worktree protocol; re-run the gate set on the merged diff.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (C1 values, C2 absent-param legacy, C3 keys, C4 caps)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Tests written and passing (TDD followed)
- [ ] Code follows project conventions (lowercase UI text, tableutil sizing, pkg/id)
- [ ] No scope creep; no obvious bugs or security issues
- [ ] No debug artifacts (print debugging, TODOs, placeholders)
- [ ] No line-number corruption (`     N|` prefixes) in source files

## Coding Conventions

- **Language/Framework:** Go (repo standard library idioms; bubbles v2 TUI; Flutter/Dart GUI); JSON5 config.
- **Naming:** exported symbols need doc comments (deadcode/U1000 gate flags unreachable funcs — wire everything or don't ship it).
- **Imports:** grouped stdlib/external/internal; no unused.
- **Error handling:** wrap with `fmt.Errorf("%w")`; no ignored errors.
- **Testing:** new FEATURE tests go in the hermetic e2e tier (root AGENTS.md); UI leaves carry golden/`flutter test` coverage; store leaf extends existing `store_sqlite_test.go` patterns.
- **Formatting:** gofmt + `make lint`; dart format.
- **IDs:** `pkg/id.Generate()` only.

## Requirement Traceability

| Req | Source (user words) | Plan element | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | "filterable by origin" | C1+C2 / 00T,01,03 | e2e session-origin suite filter tests |
| R2 | "defaulting to only tui/cli sessions" | C4 default / 04,05 | golden + flutter test (ruling note: default = tui+cli+gui; strict tui/cli would empty the GUI view — owner veto option) |
| R3 | "view of sessions belonging to employees, and agents (with a filter)" | C3/C4 buckets / 01(agents),04,05 | bucket tests |
| R4 | "Make that a toggle or a dropdown" | C4 controls / 04 (key), 05 (dropdown) | UI tests |
| R5 | "nested and collapsable tree based on project ... agent by agent, and employee by employee" | C4 group modes / 04,05 (project tree exists; two new axes) | tree tests |
| R6 | "Limit to 20 most recent sessions each for each view" | C4 cap / 04,05 | cap tests |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-session-origin-e2e | TESTS_VALIDATED | 1 | RED verified in-session (5/5 assertion-level, commit 57cb7aaba); SO-02 partial (voice/employee/mcp unreachable e2e -> leaf 02 existing-file unit extensions); backfill -> leaf 01 T2; gate frozen |
| 01-store-schema | COMPLETE | 1 | Reviewed in-session: gate untouched, ORDER BY preserved, ListFiltered/SetOrigin shapes pinned (366659f7b); SO-01/05 green; deviation: Agents no-omitempty (resolved toward frozen gate, recorded) |
| 02-creation-stamps | COMPLETE | 1 | Reviewed in-session: mint-branch-only stamps verified, reuse never overwrites; SO-02/04 green, voice/daemon/telegram/http suites green (2465e37de) |
| 03-api-filter | COMPLETE | 1 | Reviewed in-session: session.go hunks = filter surface only (disjoint from 02), SO-03/04 green, comm/http+services+session suites green (e28cdfa67) |
| 04-tui-views | COMPLETE | 1 | Reviewed in-session: domain clean, parity with 05 verified both ways (complement set, proj:/emp:/ag:, unassigned/unbound), tui suite green (69b6e78cb); o/g key errata resolved in-session |
| 05-gui-views | COMPLETE | 2 | Reviewed in-session: domain clean, complement set retains mcp/daemon/legacy, restore unfiltered by ruling; dart-format gate rerun (f8fb1d73e), sessions+providers 211 green post-format; PopupMenuButton erratum recorded |
| 06-docs-regen | COMPLETE | 2 | Child report good; fixed forward in-session: CLI --origin gap closed (5f6... session.go), llms-readme refresh needed go run ./cmd/llmdoc (docs-generate doesn't cover it); docs-check + agents-check green |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T | 20m | 70 | full (test design) | none |
| 01 | 25m | 110 | full | none |
| 02 | 20m | 80 | low (mechanical stamp wiring to pinned C1) | none |
| 03 | 20m | 80 | full (query surface) | none |
| 04 | 25m | 120 | full | golden regen may need 2 runs |
| 05 | 25m | 120 | full | flutter test sweep ~4m declared |
| 06 | 10m | 40 | low | `make docs-generate` bounded sweep |

Dispatch policy: one `delegate_task` call per wave, tasks[] over the
file-disjoint leaves; `low`-tier briefs open with "MECHANICAL LEAF: minimal
deliberation; do not re-derive pinned contracts."

## Integration Test Plan

- `go test -p 2 ./internal/session/ ./internal/tui/models/ ./internal/services/` green.
- e2e: `go test -tags e2e ./e2e/suites/session-origin/ ./e2e/suites/session-storage/ ./e2e/suites/session-binding/` green (storage/binding = regression: absent filter must not change existing results).
- GUI: `cd ui/flutter_ui && flutter test test/features/sessions/` green.
- Manual parity: TUI `o`/`g` cycle vs GUI dropdown + segmented control show the same six buckets for identical store state (parity rule in ui-and-feature-rules).
- CLI: `meept session list` output unchanged for a legacy DB (byte-identical default) + `--origin` flag (leaf 03) added.

## Test Gate

Test leaves: 00T-gate-session-origin-e2e.md — dispatched in Phase 0,
validated by the control agent (orchestrator, in-session).

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | origin column + backfill | 01 | store_sqlite_test.go EXTENSION (existing file; backfill incl. — per 00T report, harness has no pre-migration seed path) | session-origin-01 | VALIDATED |
| F2 | creation stamps | 02 | existing-file extensions: voice/binding_test.go, daemon employee_chat_session test, comm http + telegram handler tests (e2e-unreachable paths; repo rule bans NEW feature-test files, extension is the sanctioned shape) | session-origin-02 | VALIDATED |
| F3 | origin filter RPC+HTTP | 03 | n/a | session-origin-03, -04 | VALIDATED |
| F4 | agents array in rows | 01 | n/a | session-origin-05 | VALIDATED |
| F5 | TUI filter+group+cap | 04 | golden `sessions_view.txt` + sessions_test.go | cli-surface n/a | VALIDATED |
| F6 | GUI filter+group+cap | 05 | dart tests in test/features/sessions/ | n/a | VALIDATED |

Delta log: 2026-12-07, F1, plan->tests+leaf, backfill seeded via store unit
extension (harness limitation); F2, plan->leaf, 4 creation paths unreachable
hermetically, covered as existing-file unit extensions (00T report).

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Open Questions

- R2 strictness: owner chose "tui/cli default" wording; plan implements
  tui+cli+gui default with the filter one key away — flagged in
  Requirement Traceability for veto before Wave C dispatch.
- Agent view via task ownership vs message authorship: plan uses
  message-authorship (`session_messages.agent_id`) because task→session join
  keys were not verified in the survey; if task-based grouping is required,
  amend C3 with a join key first.

## Notes

- Shared-tree hazards: primary checkout carries sibling WIP — every dispatch
  brief MUST name the worktree path. Pre-commit gates run per-commit in the
  worktree; `e2e/manifest.json` edits keep indent-2 + path_map +
  scenarios[] (self-check blocks the commit otherwise).
- Deadcode gate: no orphan helpers (e.g. List variants must be called).
- TUI `ModalSessionPicker` deprecated — do not extend it; sessions tab only.
