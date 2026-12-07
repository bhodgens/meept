# Store Schema: origin Column + Backfill + agents - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. The gate
> tests exist and are committed — make them pass; do NOT delete, skip,
> weaken, or rewrite any gate test. Do NOT commit. Do NOT use read_file on
> existing source files — explore with search_files/terminal cat; write once
> and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** `sessions.origin` column, Session model fields, List filtering, agents enrichment, name-prefix backfill, MemoryStore parity.
- **Dependencies:** 00T (TESTS_VALIDATED)
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 110 | thinking full
- **Concurrency Group:** A

## Goal

Deliver C1 + the store half of C2/C3: rows carry `origin`; `ListFiltered`
applies an allow-list; every List row carries `agents` from one grouped
`session_messages` query; legacy rows get a best-effort origin backfill
inside `migrate()`.

## Context

- `internal/session/store_sqlite.go` - migrate() additive-column pattern, Create/Ensure/CreateForOwner INSERTs, List SELECT
- `internal/session/session.go` - Session struct + bus handlers (List only in this leaf; handleList param work belongs to 03 — expose ListFiltered, let 03 call it)
- `internal/session/AGENTS.md` - recency layout rule: no new timestamp writes here
- `format_migration.go` - SessionFormatVersion stays 1 (this is not a format change)

## Verified Anchors

- `internal/session/store_sqlite.go:126-358` - migrate(), 38 `migrationAddColumn` call sites
- `internal/session/store_sqlite.go:247` - `employee_id` ADD (insert origin line beside)
- `internal/session/store_sqlite.go:545,593,656` - Create/Ensure/CreateForOwner INSERT column lists (:562,:601,:676)
- `internal/session/store_sqlite.go:887-895` - List SELECT column list + ORDER BY archived ASC, last_activity DESC (:894)
- `internal/session/session.go:88-169` - Session struct (EmployeeID :147)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// package session constants:
OriginTUI, OriginCLI, OriginGUI, OriginVoice, OriginEmployee, OriginAgent,
OriginMCP, OriginTelegram, OriginDaemon = "tui","cli","gui","voice",
"employee","agent","mcp","telegram","daemon"
// Session fields: Origin string `json:"origin"`; Agents []string `json:"agents,omitempty"`
// Store method: ListFiltered(originAny []string) ([]*Session, error)
//   (List() stays = ListFiltered(nil); no signature break)
// Create-path origin: CreateWithOrigin(name, origin string) OR origin field on
//   CreateForOwnerRequest — pick ONE; document in report; 02/03 consume it.
```

### What This Leaf Consumes

- C1 values + backfill map (master C1 verbatim)
- C3 row keys (`origin`, `agents`)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | Add column + model fields + constants | Modify: `internal/session/store_sqlite.go` (migrate + all INSERT/scan sites), `internal/session/session.go` | `go build ./internal/session/ && go test -p 2 ./internal/session/ -count=1` | gate SO-01: no origin key | column exists, rows marshal origin | Given a fresh store; When migrate runs; Then origin column present, default '' |
| T2 | Backfill UPDATEs in migrate() | Modify: `store_sqlite.go` | store-level assertion via existing test file pattern (extend `store_sqlite_test.go` — existing file, allowed) | legacy rows origin='' | named legacy rows get C1-mapped origins | Given a row named 'voice companion local-x' pre-migration; When migrate runs; Then origin='voice' |
| T3 | ListFiltered + agents enrichment | Modify: `store_sqlite.go` List internals; add grouped `SELECT DISTINCT session_id, agent_id FROM session_messages` join | `go test -p 2 ./internal/session/ -count=1 && go test -tags e2e ./e2e/suites/session-origin/ -run TestSessionOrigin -count=1` (partial pass ok until 03 lands) | SO-03/SO-05 red on store path | filter + agents populated | Given sessions with mixed origins; When ListFiltered(["voice"]); Then only voice rows, each with agents slice |
| T4 | MemoryStore parity | Modify: `internal/session/store_memory.go` (List + filter + fields) | same | parity tests fail | identical behavior | Given MemoryStore; When filtering; Then same results as SQLite |

## Self-Verification Checklist

- [ ] List() callers unchanged (absent filter = all rows, order identical)
- [ ] Every INSERT site writes origin (grep for the column list)
- [ ] No deadcode: ListFiltered called by 03's handleList (flag in report if not yet wired — orchestrator gates)
- [ ] Gate tests untouched

**DO NOT COMMIT.**

## Completion Report Format

1. **Files touched** 2. **Verify + output** 3. **Deviations** (esp. the chosen create-path origin shape)

## Review Checklist (For Review Agent)

- [ ] C1 exact: values, defaults, backfill map
- [ ] recency columns untouched; ORDER BY unchanged
- [ ] No line-number corruption

Output: APPROVED or gaps with file:line.

## Notes

Worktree path per master. If sessions also insert via a different helper
discovered mid-leaf, stamp origin there too and report it.
