# EditGuard Test Gate - Leaf 01T

> **For the implementing agent:** You are the TEST-GATE implementer for
> this leaf. Write tests ONLY, no implementation. Tests must fail RED for
> missing-implementation reasons (`undefined: guard`, missing
> `editguard` markers). Do NOT delete, skip, weaken, or rewrite any gate
> test later. Do NOT commit — the orchestrator handles all git
> operations. Do NOT use read_file on existing source files - explore
> with search_files or terminal cat. Report what you wrote, files
> touched, and the RED proof (test output).

## Meta

- **Parent:** ../master.md
- **Scope:** Full unit + integration test suite for the EditGuard safety
  net, authored before implementation exists.
- **Dependencies:** none
- **Estimated Context:** ~25K
- **Budget:** wall 15m | tool calls 30 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** serial (gate runs first)
- **Audit references:** master.md Requirement Traceability R1-R6

## Goal

Author the complete test suite that proves R1-R6, before the guard
package and tool integration exist. The suite fails RED today and is the
acceptance gate for leaves 01 and 02.

## Context

Meept is a Go monorepo. The guard package will live at
`internal/tools/guard`. Tools live at `internal/tools/builtin`. The
contracts you test against are frozen in master.md C1 and C2 — read
them; they define exact signatures and behavior.

## Verified Anchors

- `internal/tools/guard/` — package does NOT exist yet; tests target it
  by import path `github.com/bhodgens/meept/internal/tools/guard`.
- `internal/tools/builtin/` — existing package; integration tests go in
  a NEW file `editguard_integration_test.go` there (same package, so
  unexported helpers are reachable).

## Interface Contracts (From Parent)

Consume master.md C1 (Guard API) and C2 (site table) verbatim. Expose
nothing; this leaf produces test files only:
- `internal/tools/guard/guard_test.go` (package guard)
- `internal/tools/builtin/editguard_integration_test.go` (package builtin)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Guard unit tests: Snapshot creates backup file with pre bytes under dir; path format `<basename>.<unixnano>.bak`; Verify passes on match, errors on mismatch and on unreadable path; Snapshot prunes to 20 per basename keeping newest; BackupsFor lists newest-first; nil-receiver Snapshot/Verify no-op (R1-R3, R6) | Create: internal/tools/guard/guard_test.go | `go test ./internal/tools/guard/ -count=1` | `no required module provides package` / `undefined: guard` | all subtests pass | Given InitGuard(tempdir); When Snapshot(path, []byte("pre")); Then a .bak file exists under tempdir containing exactly "pre" and BackupsFor(path) returns it first |
| T2 | Nil-Default no-op test: with Default == nil, guard.DefaultVerify(path, want) returns nil and guard.DefaultSnapshot returns ("", nil) (R6) | Modify: internal/tools/guard/guard_test.go | same as T1 | `undefined: guard.DefaultSnapshot` | passes | Given Default nil; When DefaultSnapshot/DefaultVerify; Then no error, no file created |
| T3 | Integration tests over the six C2 sites through Execute() entrypoints: after a file_edit direct write, exactly one marker line `[editguard backup: <path>]` appended to result and the backup file holds the pre-image; after a file_write overwrite of an existing file, backup exists; file_write to a NEW file takes NO snapshot and NO marker; file_delete leaves a backup; resolve AcceptChange snapshots Original; verify-failure injection (chmod the state dir 0500 between snapshot and verify? NO — inject by making the target file unwritable is wrong; instead assert via a fake: set guard.Default to a Guard whose dir is invalid → verify failure returns Success:false error containing "editguard" and a backup path; guard-dir invalid means Snapshot fails but edit STILL APPLIES = log-and-continue R4) | Create: internal/tools/builtin/editguard_integration_test.go | `go test ./internal/tools/builtin/ -run TestEditGuard -count=1` | `undefined: guard.InitGuard` / no marker found | all subtests pass; every C2 row covered by ≥1 subtest | Given guard inited to tempdir; When Execute file_edit with valid anchors; Then result Success true, exactly one `[editguard backup:` line, backup file exists with original bytes, and on-disk content equals intended output (read-back by TEST, not by tool) |

TDD shape: write the tests, run them, capture the RED output. Do not
create any non-test .go file.

## Self-Verification Checklist

- [ ] All tasks written; RED output captured for each verify command
- [ ] Master C1 signatures used exactly (no invented API)
- [ ] No non-test files created
- [ ] No scope creep

**DO NOT COMMIT.**

## Completion Report Format

1. **Files touched:** paths
2. **RED proof:** last 15 lines of each verify command output
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] Tests compile-fail ONLY on missing implementation, not on syntax
- [ ] Every R1-R6 row has ≥1 test
- [ ] No weakened assertions (assert on backup file BYTES, not existence)

Output: VALIDATED or specific gaps with file:line.

## Notes

The verify-failure injection must not depend on chmod semantics (flaky on
some filesystems). Use a Guard pointed at an invalid directory (e.g. a
path under a FILE) — Snapshot fails (log-and-continue still applies the
edit), while Verify reads the real file and only fails if bytes differ;
to force a verify failure inject a mismatch by making the tool compute
wrong output is impossible — instead test Verify mismatch directly at the
guard unit level (T1) and test the tool-level wiring by asserting the
marker + on-disk content. The tool-level verify-failure path is covered
by making the file change on disk between write and verify via a
concurrent goroutine is FORBIDDEN (flaky); accept T1-level coverage for
mismatch plus tool-level assertion that verify is CALLED (marker text)
and backup bytes correct. Document this coverage decision in the report.
