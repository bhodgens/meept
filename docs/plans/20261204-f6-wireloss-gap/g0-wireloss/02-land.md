# G-02 Land — Orchestrator-Executed Landing Step

> **For Hermes:** this step is performed BY the orchestrator in-session,
> NOT dispatched. It runs after G-01 review passes and 07-01 lands.
> Do NOT commit before review passes — this leaf's commits are made by
> the orchestrator as its defined tasks.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** commit the gap fix + wiring in the worktree; update the
  parent master doc; clean up.
- **Dependencies:** G-01 REVIEWED; 07-01 COMPLETE.
- **Estimated Context:** 20K
- **Budget:** wall 20m | calls 60 | thinking low

## Goal

Land the gap fix as two hooks-green commits, amend the parent master doc,
and (when every tree leaf is COMPLETE) merge the worktree branch to main
per the isolation policy.

## Tasks

### Task 1: verify the worktree state

```bash
cd .hermes/worktrees/context-engineering
git status --short
grep -rn MASKWIRE internal/ || echo "probes clean"
go build ./... && gofmt -l internal/ e2e/
```
Expected: only intended files modified; probes clean; build green; no
gofmt output.

### Task 2: stage and commit (two commits)

Commit A — the F6 gap fix:
```bash
git add internal/agent/loop_masking.go \
        internal/agent/loop.go \
        internal/agent/registry.go \
        internal/daemon/components.go \
        internal/llm/akv_client.go \
        e2e/suites/context-engineering/masking_test.go \
        e2e/suites/context-engineering/flagoff_test.go \
        e2e/suites/context-engineering/kv_tier_test.go
# plus the hop file(s) G-01 touched
MEEPT_PARALLEL_HOOKS=0 git commit -m "fix(context-eng): F6 mask rewrite reaches dispatch view (gap G-0)"
```
Never --no-verify: Go files staged, all gates green on this exact set.

Commit B — the gap plan doc:
```bash
git add docs/plans/20261204-f6-wireloss-gap/ NEXT-STEPS.md
git commit -m "docs(plans): F6 wire-loss gap tree - root cause + landing record"
```

### Task 3: amend the parent master

- docs/plans/20261202-context-engineering/master.md: branch 03 e2e row
  note -> gate-GREEN (F6/shape/stability pass).
- NEXT-STEPS.md: delete the F6 blocker section (resolved; keep branch 07
  status if still open, otherwise delete the file's blocker content).

### Task 4: merge to main (per isolation policy)

Only after EVERY leaf across the whole tree is REVIEWED/COMPLETE and all
gates green, in the PRIMARY checkout:

```bash
cd /Users/caimlas/git/meept
git merge plan/context-engineering
# re-run gate set scoped to the merged diff
go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -count=1
go build ./...
```
Then: `git worktree remove .hermes/worktrees/context-engineering` and
`git branch -d plan/context-engineering`.

### Task 5: report

Final status: plan completion percentage, gates green list, commits
landed (hashes), merge state.

## Self-Verification Checklist

- [ ] Two commits, both hooks-green without --no-verify
- [ ] Parent master amended; NEXT-STEPS blocker removed
- [ ] Merge gates green in primary checkout (if merged)
- [ ] Worktree removed after merge
