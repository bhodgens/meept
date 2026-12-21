# God-file decomposition (#251) — master

Goal: reduce the three largest files in the repo to reviewable size by moving
code into same-package companion files. No exported API change, no behavior
change, no package moves.

## Approach (pinned)

- All splits stay inside the owning package. Same-package moves change zero
  imports for consumers and zero exported names.
- Boundaries are quoted ANCHOR TEXT, never raw line numbers. Line numbers drift
  after the first cut; every leaf re-locates its slice by anchor.
- Cuts run BOTTOM-UP within a file (highest range first) so unprocessed ranges
  keep their survey numbering.
- One leaf edits the original file at a time; leaves within a branch are
  serialized. Branches run in parallel (file-disjoint).
- `go doc -all` output is the API pin: the review step diffs it before every
  commit. A non-empty diff is a defect, not a discovery.

## Branches

| Branch | File | Leaves | Status |
|---|---|---|---|
| 01-schema | internal/config/schema.go (8,076) | 00T + 08 | DISPATCHED |
| 02-loop | internal/agent/loop.go (13,748) | 00T + 11 | DISPATCHED |
| 03-components | internal/daemon/components.go (13,187) | TBD | BLOCKED (divergent copies in live sibling worktrees gui-fixes-2 / gui-layout-explore; also NewComponents is a single 5,499-line function needing a stage carve, see 03-components/orchestrator.md) |

## Interface Contracts

- Package clauses unchanged; imports are per-file; no exported name changes.
- `go doc -all` pin per package; no _test.go edits; anchors not line numbers.

## Child Index

| Node | Path | Role |
|---|---|---|
| 01-schema | 01-schema/orchestrator.md | branch: schema.go -> 15 files |
| 02-loop | 02-loop/orchestrator.md | branch: loop.go -> 29 files |
| 03-components | 03-components/orchestrator.md | branch: BLOCKED |

## Test Gate

Per branch ratchet tests (00T leaves) authored RED first: schema.go <= 200 lines
with each schema_*.go <= 1500 and DefaultConfig().ValidateAll() nil plus a
74-field json-tag pin; loop.go <= 1200 lines with each loop_*.go <= 2100 and
AgentLoop/NewAgentLoop still declared. Implementation dispatch only after the
branch's 00T is committed and RED for the line-count reason.

## Review Checklist

See each branch orchestrator; every leaf commit is reviewed in-session with the
anchors/deletions/git-diff-w/godoc pins.

## Coding Conventions

gofmt + goimports on touched files; moved code keeps its //nolint directives;
no new TODOs; leaves never touch .githooks or _test.go.

## Shared contracts

- Package clauses: unchanged (`package config`, `package agent`).
- Imports are per-file: each new file gets only what it uses (unused imports
  are hard errors). `goimports -w` after every creation.
- `.githooks/deadcode-baseline*.txt` entries are keyed `path + symbol`. Any
  moved symbol whose baseline line names the original path must be re-keyed in
  the same orchestrator commit. Leaves never touch .githooks.
- Tests never change in a move-only leaf. If a test fails, the cut was wrong.
- Line-count invariant per original file: `git diff --numstat` deletions equal
  the original line count; additions = deletions + one package/import header per
  new file.

## Verification pins (review step, every commit)

```
go build ./internal/<pkg> && go vet ./internal/<pkg>
go test ./internal/<pkg> -count=1 -short
gofmt -l internal/<pkg>/            # must print nothing
go doc -all ./internal/<pkg> | sort > /tmp/api-after.txt   # diff vs before: empty
```

Branch-complete gates additionally run the package's full suite uncached, the
repo analyzers for the package, and (schema branch) `make docs-generate` +
`make docs-check` because docs/reference/generated/config.md is regenerated
from declaration order.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking tier | Gate exceptions |
|---|---|---|---|---|
| 00T (each branch) | 15 min | 30-60 | low | none |
| impl leaves | 25 min | 60-120 | full | package test 60-110s is a named exception |
| branch close | 40 min | 80-150 | full | full package suite (daemon 109s) |

Children run under the no-progress stall watchdog, not a wall-clock cap. Every
embedded long suite above is a declared gate exception.

## Dispatch Protocol

1. Orchestrator creates/uses worktree `plan/20261220-godefwork`.
2. Dispatch 00T gate leaves first (tests only, RED by design, do not commit).
3. Orchestrator validates gate tests in-session, commits them, marks branch
   TESTS_VALIDATED.
4. Dispatch impl leaves one per branch in parallel across branches; within a
   branch strictly serial (same original file).
5. Review in-session (main model): read the diff, run pins, verify anchors were
   respected, check for formatting churn inside moved blocks.
6. Orchestrator commits (specific files only), updates the tracking table.

## Completion Tracking Table

| Branch | 00T | Leaves done | Status |
|---|---|---|---|
| 01-schema | PENDING | 0/8 | PENDING |
| 02-loop | PENDING | 0/11 | PENDING |
| 03-components | — | 0 | BLOCKED |

## Integration Test Plan

- Per branch: full package suite uncached + analyzers.
- Merge to main only at branch completion: `git merge plan/20261220-godefwork`
  from the primary checkout is NOT used; the branch lands as one merge after
  all three branches complete OR per-branch completion if the owner prefers
  (default: one merge at the end).
- After merge: re-run affected-suite selection (the pre-push gate on a scratch
  remote) before claiming green — the #294 lesson: verify with the gate's own
  suite selection, never a hand-picked subset.
