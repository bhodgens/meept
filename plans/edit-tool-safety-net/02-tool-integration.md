# EditGuard Tool Integration - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> The gate tests are committed and the guard package is landed — make the
> integration gate tests pass; do NOT delete, skip, weaken, or rewrite
> any gate test. Do NOT commit — the orchestrator handles all git
> operations after review. Do NOT use read_file on existing source files
> — explore with search_files or terminal cat. After writing a file, do
> NOT read it back — write once and stop. Report files touched, verify
> output, deviations.

## Meta

- **Parent:** ../master.md
- **Scope:** Wire EditGuard into the six C2 write sites + daemon InitGuard.
- **Dependencies:** leaf 01 (guard package landed), 01T (gate tests committed)
- **Estimated Context:** ~45K
- **Budget:** wall 25m | tool calls 60 | thinking full
- **Budget exceptions:** `go test ./internal/tools/builtin/ -count=1`
  (~5-10m) — a declared bounded sweep; the stall watchdog reads it as
  progress.
- **Concurrency Group:** serial
- **Audit references:** master.md R1-R5

## Goal

Every destructive write in `internal/tools/builtin` takes a pre-image
snapshot and verifies its own write, with one marker line in the result
and no extra agent-facing steps. Guard failures log-and-continue; verify
failures fail the ToolResult naming the backup path.

## Context

- `internal/tools/builtin` — all six sites live here (master C2 table).
- `internal/tools/guard` — landed package (C1); import as
  `github.com/bhodgens/meept/internal/tools/guard`.
- `internal/daemon/components.go` — daemon wiring (C3).
- Logging: builtin tools use `log/slog` (`slog.Warn("WriteFileTool: ...")`
  shape — see filesystem.go:701).

## Verified Anchors

- file_edit.go:324 — recovery write `os.WriteFile(resolved, []byte(result), 0o644)`
- file_edit.go:346 — session-chain recovery write (same shape)
- file_edit.go:437 — direct-mode write `os.WriteFile(resolved, []byte(output), 0o644)`
- filesystem.go:559-752 — WriteFileTool.executeWrite; direct-mode open at
  filesystem.go:685; guard applies ONLY when file exists && !appendMode
- filesystem.go:~810 — DeleteFileTool.Execute (unlink site)
- resolve.go:265 — AcceptChange write
- components.go:4216 — `pendingChangesRegistry := builtin.NewPendingChangesRegistry()`
- change_journal.go:23 — `DefaultJournalDBPath = "~/.meept/changes.db"`

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Modified tool behavior per master C2 (marker line + evidence semantics).
- `guard.InitGuard(stateDir)` called from daemon component construction.

### What This Leaf Consumes

- C1 guard API verbatim (master.md). Call `guard.DefaultSnapshot` /
  `guard.DefaultVerify` ONLY — never touch `guard.Default` directly.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | file_edit: snapshot+verify helper (one small unexported func wrapping DefaultSnapshot/DefaultVerify + slog.Warn on snapshot error + marker append) wired at all three write sites; each site snapshots pre-bytes BEFORE os.WriteFile and verifies intended bytes AFTER | Modify: internal/tools/builtin/file_edit.go | `go test ./internal/tools/builtin/ -run TestEditGuard -count=1` | integration tests fail (no marker) | gate T3 file_edit subtests pass | Given valid hashline edit; When Execute; Then Success true, one `[editguard backup:` line, backup bytes == pre-image |
| T2 | file_write: in executeWrite direct mode, snapshot existing file when !appendMode; verify after write; NO snapshot/marker for new-file creates or append | Modify: internal/tools/builtin/filesystem.go | same | subtests fail | gate T3 file_write subtests pass | Given existing file "old"; When write "new"; Then backup contains "old", no marker dupes |
| T3 | file_delete: snapshot before os.Remove | Modify: internal/tools/builtin/filesystem.go | same | subtests fail | gate T3 delete subtest passes | Given file; When delete; Then backup holds full bytes |
| T4 | resolve AcceptChange: snapshot Original before write, verify Modified after | Modify: internal/tools/builtin/resolve.go | `go test ./internal/tools/builtin/ -run 'TestEditGuard|TestAcceptChange' -count=1` | subtests fail | gate subtest passes | Given staged change; When accept; Then backup == Original, disk == Modified |
| T5 | Daemon wiring: InitGuard next to pendingChangesRegistry construction, dir = filepath.Dir of resolved journal/state dir | Modify: internal/daemon/components.go | `go build ./...` | builds but not wired (grep proof required) | grep shows InitGuard call; build passes | Given daemon boot; When components construct; Then guard.Default != nil |
| T6 | Full builtin suite + build + vet green | — | `go build ./... && go vet ./... && go test ./internal/tools/builtin/ -count=1` | — | all ok | — |

Snapshot-failure handling at every site: log `slog.Warn` with site tag
(e.g. `"file_edit: backup snapshot failed"`) and CONTINUE the edit.
Verify-failure handling: return `tools.ToolResult{Success: false,
Error: ...}` where the error text contains `editguard`, the file path,
and the snapshot path (from Snapshot's return) so the model can recover
without re-reading. Marker: append `\n[editguard backup: <path>]` to the
existing success Result string — exactly one line, only when a snapshot
was taken.

## Self-Verification Checklist

- [ ] Gate integration tests untouched and passing
- [ ] All six C2 rows wired (grep each anchor)
- [ ] No new deps; gofmt clean
- [ ] No scope creep (do not touch staging semantics)

**DO NOT COMMIT.**

## Completion Report Format

1. **Files touched**
2. **Verify command + output** (last 20 lines)
3. **Deviations**

## Review Checklist (For Review Agent)

- [ ] Gate tests unmodified
- [ ] Every C2 anchor actually wired; snapshot BEFORE write, verify AFTER
- [ ] Failure semantics: snapshot-fail continue / verify-fail fail-result
- [ ] Marker exactly one line; absent on create/append
- [ ] No artifacts

Output: APPROVED or gaps with file:line.

## Notes

- The file_edit pending/staging branch (registry wired, non-autonomous)
  stages instead of writing: guard does NOT apply there — the accept path
  (T4) covers it. Do not snapshot inside the staging branch.
- Autonomous/`direct` file_write paths go through the same direct-mode
  open: guard applies there (that is the whole point — autonomous agents
  are the risk case).
- Guard calls sit INSIDE the existing //nolint:gosec blocks' spirit: no
  new nolint needed since guard does the file I/O, tools keep their
  existing writes.
