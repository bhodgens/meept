# Closeout Enforcement (C4+C5) - Branch Orchestrator

> **For the executing agent:** You dispatch, review in-session, and commit
> this branch's leaves per the root orchestrator (../master.md). Children
> never commit.

## Meta

- **Parent:** ../master.md
- **Contracts owned:** [C4] worktree audit CLI, [C5] prune predicate +
  closeout hook
- **Worktree:** the tree's isolation worktree

## Goal

`meept worktree audit` classifies violations with ruled exit-code
postures; `meept worktree prune` removes only provably-safe worktrees;
the closeout hook shells out to the audit CLI instead of reimplementing
the logic, and blocks pushes only when the config says `push`.

## Interface Contracts (From Parent)

- [C4] audit classes: merged-present, stale, dirty-merged (report only,
  never prune candidate), live-merged (report only). Exit: off->0 always;
  warn->0 + print; push->1 on merged-present or stale. `--json` lines.
  The hook shells out to the CLI; the hook never parses meept.json5.
- [C5] prune predicate: merged + clean + not-live + (PruneMergedWorktrees
  OR --apply). Without --apply: report and exit 0. dirty-merged and
  live-merged are NEVER pruned under any flag. Cleanup order: git worktree
  remove, git worktree prune, git branch -d (never -D).

## Child Index

| Child | Scope | Depends on |
|---|---|---|
| 00T-closeout-gates.md | RED tests C4/C5 | - |
| 05-audit-cli.md | C4 | 00T TESTS_VALIDATED |
| 06-prune-helper.md | C5 command | 00T + 05 |
| 07-closeout-hook.md | hook upgrade + Makefile | 05 |

## Dispatch Protocol

1. Dispatch 00T-closeout-gates. Validate against the root's Test Gate
   matrix rows for C4/C5 in-session; commit; TESTS_VALIDATED.
2. Dispatch 05-audit-cli. Review; commit. Then dispatch 06-prune-helper
   and 07-closeout-hook together (file-disjoint: cmd vs .githooks+Makefile).
   Review; commit per leaf.
3. File Discovered-Issues as GitHub issues at discovery.
4. Report branch status to root after each transition.

## Coding Conventions

Per root. The audit/prune fixtures use throwaway temp repos created under
$TMPDIR or /Volumes/tmp - never inside the repo tree. CLI code may use
os.Getwd (runs in user's shell); the audit command must resolve the repo
from its --repo flag or Getwd, never from daemon state.

## Completion Tracking Table

| Child | Status | Commit |
|---|---|---|
| 00T-closeout-gates | PENDING | - |
| 05-audit-cli | PENDING | - |
| 06-prune-helper | PENDING | - |
| 07-closeout-hook | PENDING | - |

## Integration Test Plan

`go build ./...` + `go test ./cmd/meept/... -count=1` green + the script
selftests (hook + prune) against temp repos.

## Review Checklist

- [ ] 00T tests RED for missing-symbol reasons
- [ ] Exit-code postures exact: off/warn/push per [C4]
- [ ] dirty-merged and live-merged NEVER prune candidates (pinned by a
      test that proves the predicate refuses them under --apply)
- [ ] Hook shells out to `meept worktree audit`; zero config parsing in
      bash
- [ ] branch cleanup uses -d, never -D
- [ ] No scope creep beyond C4/C5

## Test Gate

Covered by the root master.md Test Gate matrix rows for C4/C5.

## Execution Budgets

Per root master.md Execution Budgets table (rows 00T-closeout-gates,
05-audit-cli, 06-prune-helper, 07-closeout-hook).
