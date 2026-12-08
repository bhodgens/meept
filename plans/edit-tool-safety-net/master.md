# Edit-Tool Safety Net - Master Orchestrator

> **For the executing agent:** This document orchestrates the tree. Dispatch
> children, review their work IN-SESSION (main model), commit only after
> review passes, and keep the tracking table current.

## Meta

- **Tree root:** plans/edit-tool-safety-net/
- **Repo:** meept (Go monorepo)
- **Scale ruling:** Owner rule 2026-12-03 — flat plan normally fits this
  change (2 subsystems, 4 files), but the owner explicitly requested a
  hierarchical plan. Tree kept minimal: master + 2 leaves + no branch.
- **Execution mode:** Direct dispatch (delegate_task), primary checkout,
  feature branch `plan/edit-tool-safety-net` off main (single-campaign
  exemption — no sibling session is live in this repo at authoring time;
  re-check `git worktree list` before wave 1 and create
  `.hermes/worktrees/edit-tool-safety-net` instead if one appears).

## Goal

Copy/edit/delete tools in meept silently destroy file state: a bad model
edit writes over the only copy. Add a transparent safety net so agents
cannot torpedo files and so agents never spend tokens on it:

1. Before any destructive write (file_edit apply, file_write overwrite,
   file_delete, recovery writes), save the pre-image to a per-session
   backup on disk. Best-effort: a backup failure must not block the edit.
2. After every successful write, verify the on-disk bytes equal the
   intended bytes (read-back hash compare). A mismatch returns an error to
   the model naming the backup path so it can recover without re-reading
   the file.
3. The tool result text carries a one-line backup marker. No new tool
   calls, no extra read-back by the agent: the verification and backup are
   the tool's job.

## Architecture

New package `internal/tools/builtin/editguard` (single-file package inside
`internal/tools/builtin/` is WRONG — it must be its own importable package
so `internal/comm/http` review surfaces can list backups later):

- `internal/tools/guard/guard.go` — `Guard` struct + `Snapshot(ctx, path,
  pre []byte) (backupPath string, err error)` + `Verify(path string,
  want []byte) error`.
- Storage layout: `<sessionStateDir>/editguard/<basename>.<timestamp>.bak`
  where sessionStateDir is the daemon state dir (~/.meept). Cap: keep the
  most recent N=20 backups per file basename, prune oldest on write.
- Tools call a package-level `guard.Default` (lazily initialized, config
  comes from the existing daemon state-dir resolution, not new config).
  Guard failures (disk full, permission) are LOGGED and skipped: the edit
  proceeds. Verification failures are NOT skipped: they return a failed
  ToolResult naming path + backup path.

## Interface Contracts (tree-wide, frozen)

### C1 Guard API (owned by leaf 01)

```go
package guard // import "github.com/bhodgens/meept/internal/tools/guard"

// Default is the process-wide guard. Nil-safe: all methods check nil
// receiver and no-op (Snapshot returns "", nil; Verify returns nil) so
// tools need no nil checks.
var Default *Guard

// InitGuard sets Default. Called once from daemon wiring. dirEmpty means
// guard disabled.
func InitGuard(dir string)

// Snapshot stores pre as a backup file for path. Returns the backup path.
// Best-effort contract: on internal error returns ("", err) and the CALLER
// decides to log-and-continue. Prunes to keepMaxBackups (20) per basename.
func (g *Guard) Snapshot(path string, pre []byte) (string, error)

// Verify reads path and compares SHA256 against want. Returns nil on
// match; error naming path, expected/actual short hashes on mismatch or
// unreadable file.
func (g *Guard) Verify(path string, want []byte) error

// BackupsFor lists backup paths for one file, newest first. Used by
// revert surfaces later; leaf 02 wires no consumer.
func (g *Guard) BackupsFor(path string) ([]string, error)
```

### C2 Tool integration points (owned by leaf 02)

All in `internal/tools/builtin`:

| Site | File:anchor | Mode |
|---|---|---|
| file_edit direct write | file_edit.go:437 `os.WriteFile(resolved, []byte(output), 0o644)` | snapshot `content` before, verify `output` after |
| file_edit recovery write | file_edit.go:324 | same, pre = `content` |
| file_edit session-chain write | file_edit.go:346 | same, pre = `content` |
| file_write overwrite | filesystem.go executeWrite direct-mode `os.OpenFile(resolved, flag, 0o644)` (filesystem.go:685); snapshot only when the file exists AND NOT appendMode | verify content after write |
| file_delete | filesystem.go DeleteFileTool.Execute (~line 810) | snapshot before unlink; no verify |
| resolve AcceptChange | resolve.go:265 `os.WriteFile(change.FilePath, ...)` | snapshot `change.Original` before, verify `change.Modified` after |

Guard calls are one-liners. Evidence: on verify failure the ToolResult is
`Success:false` with error text containing `editguard` and the backup path.
On success, append nothing to the result text except on snapshot-taken
paths: append `\n[editguard backup: <path>]` (single line, keeps tokens
low). File creation (file_write to a new file) takes NO snapshot and
appends NO marker.

### C3 Wiring (owned by leaf 02, verified by leaf 01T tests? No — leaf 01T)

- Leaf 01T (gate) writes tests against the C1 API and the C2 table BEFORE
  implementation dispatches.
- Daemon wiring: `internal/daemon/components.go` calls
  `guard.InitGuard(stateDir)` once at component construction, next to the
  existing `pendingChangesRegistry := builtin.NewPendingChangesRegistry()`
  (components.go:4216). State dir resolution reuses whatever mechanism
  resolves `~/.meept` for the change journal
  (`DefaultJournalDBPath = "~/.meept/changes.db"` at
  change_journal.go:23). CLI-only surfaces (`meept changes revert`) keep
  working without the guard — InitGuard absent means Default is nil and
  every guard call no-ops.

## Requirement Traceability

| Req ID | Requirement | Leaf |
|---|---|---|
| R1 | Pre-image snapshot before every destructive write in C2 table | 01T, 02 |
| R2 | Read-back verify after every write in C2 table | 01T, 02 |
| R3 | Backup on disk under state dir, pruned to 20/basename | 01T, 02 |
| R4 | Guard failure = log-and-continue; verify failure = failed ToolResult naming backup path | 01T, 02 |
| R5 | Token-transparent: one marker line max; no extra agent tool calls | 01T, 02 |
| R6 | Nil-guard no-op when InitGuard never called | 01T, 02 |

## Child Index

| Child | Type | Scope | Depends on | Est. context |
|---|---|---|---|---|
| 01T-guard-and-tool-tests.md | test gate | C1 API tests + C2 integration tests | none | ~25K |
| 01-guard-package.md | leaf | C1: internal/tools/guard package | 01T (gate) | ~30K |
| 02-tool-integration.md | leaf | C2+C3: wire six sites + daemon InitGuard | 01 (imports guard), 01T (gate) | ~45K |

## Dispatch Protocol

0. **Test gate (leaf 01T):** dispatch first. Brief: write tests ONLY, no
   implementation; tests must fail RED with missing-implementation errors
   (`undefined: guard`, missing backup dir). Do NOT commit. Validate the
   returned tests against the C1 API and the Requirement Traceability
   table in-session; commit gate tests when every row is covered, mark
   TESTS_VALIDATED.
1. **Leaf 01** dispatch (single task): implement the guard package to make
   gate tests green for C1. Do NOT commit.
2. **Review leaf 01 in-session** (main model reads the diff, runs
   `go test ./internal/tools/guard/ ./internal/tools/builtin/ -run
   TestEditGuard -count=1`). Commit on pass.
3. **Leaf 02** dispatch (single task): integrate all six sites + wiring.
   Do NOT commit.
4. **Review leaf 02 in-session**: run `go build ./... && go vet ./... &&
   go test ./internal/tools/builtin/ -count=1`. Verify every C2 row has a
   snapshot+verify call at the exact anchor. Commit on pass.
5. **Merge:** top-level completion only — `git merge
   plan/edit-tool-safety-net` in primary checkout, gate set scoped to the
   merged diff (`go build ./... && go vet ./... && go test
   ./internal/tools/... -count=1`), remove branch.

### Concurrency

Leaves are serial by dependency (01T -> 01 -> 02). No parallel wave; cap
filling does not apply to a 2-leaf chain.

## Coding Conventions

- Go standard style; gofmt clean; no new linter exceptions without a
  dated comment justifying them (existing `//nolint:gosec // G703:` shape
  is the model).
- Tool results follow existing `tools.ToolResult` shapes; error strings
  start lowercase, wrap with `%w`.
- No config-file changes: guard dir is derived from the existing state
  dir. No new deps.
- Tests: table-driven, `t.Run` subtests, temp dirs via `t.TempDir()`.
- Do NOT modify pending_changes.go staging semantics; guard is additive.

## Execution Budgets

| Leaf | wall | tool calls | thinking tier | gate exceptions |
|---|---|---|---|---|
| 01T | 15m | 30 | full | none |
| 01 | 20m | 40 | full | none |
| 02 | 25m | 60 | full | `go test ./internal/tools/builtin/ -count=1` (~5-10m, declared bounded sweep) |

Dispatch policy: children run under a no-progress stall watchdog; the
declared bounded sweep above must be read as progress, not a hang.

## Completion Tracking Table

| Child | Status |
|---|---|
| 01T-guard-and-tool-tests.md | VALIDATED (tests committed with leaf 01 — co-commit posture, u1000 blocks test-only RED commits) |
| 01-guard-package.md | COMPLETE (6912d3e93, gate tests co-committed; 1 mechanical gate-test regex fix sanctioned) |
| 02-tool-integration.md | COMPLETE (1ee031b98; 8/8 integration tests, full builtin suite green) |

## Test Gate

Gate leaf 01T covers the full suite before implementation (see Child
Index). Coverage matrix:

| Feature (Req) | Unit test (leaf 01T T1/T2) | Integration test (leaf 01T T3) | Status |
|---|---|---|---|
| R1 snapshot-before-write | `TestSnapshotCreatesBackupWithPreBytes`, `TestSnapshotOverwritePathIsUnique` | `TestEditGuardFileEditDirectWrite`, `TestEditGuardFileEditRecoveryWrite`, `TestEditGuardFileWriteOverwrite`, `TestEditGuardFileDelete`, `TestEditGuardResolveAcceptChange` | COMPLETE |
| R2 read-back verify | `TestVerifyMatch`, `TestVerifyMismatchNamesPathAndHashes` | marker + content assertions in the per-site tests above | COMPLETE |
| R3 disk backup + prune 20 | `TestSnapshotPrunesTo20NewestPerBasename`, `TestPruneKeeps20PerBasenameNotGlobal`, `TestBackupsForNewestFirst`, `TestBackupsForUnknownPathEmpty` | backup-file assertions in the per-site tests | COMPLETE |
| R4 failure semantics | `TestVerifyUnreadableFileErrors`, `TestSnapshotAgainstInvalidDirFailsBestEffort` | `TestEditGuardInvalidGuardDirEditStillApplies` (fail-open) | COMPLETE |
| R5 token transparency | — (marker is string shape) | exactly-one-marker-line assertions (`editguard_integration_test.go` marker helpers) | COMPLETE |
| R6 nil no-op | `TestNilReceiverSnapshotNoOp`, `TestNilReceiverVerifyNoOp`, `TestNilReceiverBackupsForNoOp`, `TestNilDefaultWrappersNoOp`, `TestDefaultWrappersDelegateWhenSet` | — (unit covers) | COMPLETE |

(There is no single `TestGuard` entry point; gate runs scope by the
function names above, e.g. `go test ./internal/tools/guard/ -count=1`
and `go test ./internal/tools/builtin/ -run TestEditGuard -count=1`.)

## Integration Test Plan

After both leaves: build all, vet all, run builtin package suite, then
one live end-to-end probe: start a scratch daemon? NO — keep it
hermetic. The integration proof is the leaf 02 test
`TestEditGuardIntegration` exercising file_edit/file_write/file_delete
through their Execute() entrypoints against temp dirs with InitGuard
pointed at a temp state dir, asserting backup files exist and verify
failure surfaces the backup path.

## Review Checklist

- [ ] Every C2 table row wired; no site missed (grep the anchors)
- [ ] Contracts C1 match exactly; leaf 02 imports only the C1 surface
- [ ] Guard failures logged not fatal; verify failures fatal-with-backup-path
- [ ] No stray artifacts; no scope creep; tests pass
- [ ] Tracking table current

## Open Questions

None — design pinned in-session with the owner's request; no spec
ambiguities found during survey.
