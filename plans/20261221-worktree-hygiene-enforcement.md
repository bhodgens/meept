# Worktree + scratch hygiene: how meept enforces it today, and how to make it strong

Research/design note (2026-12-21). Goal: understand meept's existing
worktree/scratch discipline and get it *strongly enforced at project scope*,
preferably procedurally or via a dedicated process/agent.

## The problem being solved

Models doing project work are supposed to:

1. work in an isolated git worktree,
2. put scratch/tmp data in a designated location (repo `.scratch/`, or
   `/Volumes/tmp`, never the home dir),
3. merge the branch and clean up the worktree when done.

They are lazy about all three: worktrees go unmerged or un-pruned, and scratch
files land outside the worktree root. This doc maps what meept already enforces
and the gaps.

## What meept already has (grounded)

### 1. Per-session working-dir resolution (`internal/session/working_dir.go`)

`ResolveWorkingDir` precedence: `WorktreePath > ProjectPath > DetectionContext.CWD`.
There is NO `os.Getwd()` fallback in daemon code (AGENTS.md hard rule; the
daemon's CWD is never the project). This is the resolution *mechanics*, not
enforcement — it says which dir a session *prefers*, not where it *may* write.

### 2. Per-session fence/jail (`internal/security/fence.go`, `internal/agent/fence_stage.go`)

This is the strongest existing enforcement. `NewSessionFenceStage` builds a
per-session `FenceChecker` whose `jailRoot` is the session working dir, plus
an *extra writable root* = the session scratch dir
`<MEEPT_HOME data root>/scratch/<sanitized session id>`
(`sessionScratchRoot`). `CheckPathJailed`/`CheckCommandJailed`:

- inside jail root OR scratch root -> allowed,
- outside both -> `ErrOutsideSessionRoot`,
- symlink resolution on both sides.

This already confines writes to exactly two locations: the worktree and the
session's designated scratch dir. Issue #138 closed the "session bound to
worktree A wrote into worktree B" hole. This is the core mechanism any
stronger rule should build on.

### 3. Worktree provisioning + teardown seams

- `internal/daemon/phase_worktree.go`: `phaseWorktreeProvisioner` materializes a
  `git worktree add --detach` per phase under `<state|data>/phase-worktrees/`.
  It degrades to "no worktree" (Warn-and-continue) rather than fail the phase.
- `internal/workspace/manager.go Close()`: removes a worktree under its
  configured root, `git worktree remove` then fallback `rm -rf`, idempotent.
- `internal/selfimprove/applier.go discardWorktree`: removes its temp verify
  worktree + `git worktree prune` best-effort.
- `internal/tui/command_worktree.go` `/worktree remove` and
  `internal/rpc/projects.go` `project.worktree.remove`: manual release of a
  session's worktree.
- `internal/project/worktree.go`: worktree create/remove.

So create and remove primitives exist. What is missing is *who triggers
remove when the branch lands*.

### 4. Pre-commit closeout WARNING hook (`.githooks/pre-commit-worktree-closeout`)

This is the closest existing thing to enforcement — and it is
INFORMATIONAL ONLY. It emits
`WARN: merged worktree still present: <path>` when a linked worktree's HEAD is
an ancestor of `main`, but "always exits 0 so it can never block a commit." It
never removes anything and never gates. The hook exists; it does not enforce.

Observed live in this repo right now:
`.hermes/worktrees/godefwork` is merged onto main (HEAD `13c07cfbf` is an
ancestor of `main`) but the worktree is still checked out, and
`/Volumes/tmp/attrib-theme` is a detached leftover. That is the exact failure.

### 5. Existing hygiene/cleanup tooling

- `scripts/meept-tmp-audit.py`: classifies/cleans `/tmp/meept*` entries,
  age/liveness/protective-allowlist guarded, `--clean` interactive. Audit-only
  by default. Not wired to any gate.
- e2e harness `sweepStaleBinDirs` reaps stale `/tmp/meept*` dirs (test-only).

### 6. Repo-level docs/conventions

- `.gitignore`: `/scratch/`, `/.tmpwave/`, `.hermes/worktrees/` ignored;
  comment "park on socrates or /tmp, never in repos".
- AGENTS.override.md (owner, gitignored): port sweeps `-p 2`; slot fields must
  actually be wired (pitfall-49: unwired = not COMPLETE).
- The multi-agent-git-coordination skill (developer-side, not a meept product
  gate) spells out substantial worktree discipline — but it is guidance
  carried by the agent's skills library, not enforced by meept.

## The gaps

1. **No enforcement of closeout.** The only worktree hygiene hook is a warning
   that deliberately exits 0. Nothing deletes a merged leftover, nothing
   blocks a commit/push while one exists. The observed state (merged-but-present
   worktrees) is therefore the *expected*, not the exceptional, outcome.

2. **Jail is worktree+scratch, but scratch placement is not enforced as a
   rule.** The fence confines writes to `worktree ∪ <data>/scratch/<session>`.
   It does not express the owner's stronger rule (repo scratch -> `repo/.scratch/`;
   big scratch -> `/Volumes/tmp`, NEVER `~`). Those are skills/doc convention,
   not fence policy. A model writing a 100 GB target dir into its home dir is
   not stopped by the fence (its home is outside the jail, so it IS stopped
   only if the jail is on — see below).

3. **Jail is opt-in / possibly not ubiquitous.** Fencing engages only when a
   session stage exists (no `--nofence`, non-empty root, factory wired). If a
   lane runs without a session fence, the worktree-only confinement is gone.
   The earlier note `internal/agent/fence_stage.go:65-72` records that "the
   jail never engaged in production" pre-#157 — so vigilance is warranted that
   every new lane mints a jail.

4. **Cleanup teardown is coupled to the session/lane, not to branch-landing.**
   `Close()` / `discardWorktree()` remove worktrees the *same process* created.
   A branch merged by an orchestrator's merge-back does not invoke the worktree
   author's Close(). Nothing connects "branch merged to main" -> "remove
   worktree + prune".

5. **No dedicated owner/agent whose job is hygiene.** Every effort today is
   either a tool primitive (create/remove), a warning hook, or developer-side
   skill guidance. There is no process that periodically reconciles
   `git worktree list` against `main`, prunes merge-backs, reclaims scratch,
   and reports what it could not safely delete.

## Improvement paths (idea options, ranked)

### Option A — Make closeout a real gate (smallest, lowest-risk)

Turn `pre-commit-worktree-closeout` from instructional to a two-tier gate:

- Tier 1 (block on `git push`): refuse a push while any linked worktree whose
  HEAD is an ancestor of `main` exists, OR any worktree older than N days is
  still registered. Message lists each path so a model can act.
- Tier 2 (self-heal, consent-gated): a `make graftree`-style helper that runs
  the safe subset that never loses data (prune a merged worktree only after
  verifying branch is on main, working tree clean, no live process).

This uses existing hooks; no new daemon components. It *forces* the trivial,
uncontroversial cleanup (merged + clean). It does not solve scratch placement.

### Option B — Fence-scratch-policy alignment (targeted at scratch rule)

Add to the per-session jail the *owner's* scratch policy as extra writable
roots, resolved from config:

- `repo/.scratch/` (the per-repo scratch),
- a configured big-scratch root (e.g. `/Volumes/tmp`),
- forbid `~` (already outside the jail, so already denied when jail is on).

Reuse the existing `extraRoots` mechanism in `CheckPathJailed`. This turns the
owner's scratch convention into fence policy so a model *can* write large data
to the sanctioned volume and *cannot* write it to the home dir. This is the
direct fix for the "working outside the tree" half of the complaint.

### Option C — A dedicated hygiene process/agent (most complete, most work)

A meept-managed worker whose only job is repo hygiene, run on an interval and
at certain lifecycle points (after each merge-back, on startup, on demand):

- reconcile `git worktree list` against `main` (merged-but-present, stale,
  detached); snapshot file sizes + liveness;
- prune what is provably safe per a strict predicate (branch on main, tree
  clean, no live process holding it) — else report;
- reclaim scratch: sweep `repo/.scratch/` and the session scratch root,
  classifying protected vs stale by age/liveness (reuse the 
  `meept-tmp-audit.py` classifier logic);
- publish findings to the bus / a TUI panel / a status page so the operator
  sees what is blocked on an explicit rule (e.g. "worktree non-empty + not on
  main = needs human merge decision");
- run with a fail-closed posture on the destructive subset, and a
  report-only posture on anything ambiguous (mirrors the existing
  Warn-and-continue degradation, but inverted for data-destroying actions).

A dedicated agent/process is the "dedicated process which handles this task
explicitly" the request asks for. It is also the most code and needs a home
(scheduler slot or employee/agent), a config block, tests, e2e coverage, and
a failure-hard + protected-source discipline.

### Option D — Audit/verification gate (cheap addition to A or C)

Add a `make worktree-audit` that is fail-on-output (repo-black) and wired into
`make lint`/`make test` so any merged-but-present or stale worktree turns CI
red. This is close to Option A-tier-1 but as a lint rather than a push gate —
gentler, explicitly non-destructive, and it makes the *presence* of the problem
visible in CI today.

### Recommended shape

A + B together, then C as a follow-on:

1. **A now**: closeout warning -> real push gate (block) + a consent-gated
   `make graftree` helper that prunes only provably-safe merged worktrees.
   Zero new daemon components; leverages existing hooks.
2. **B now**: feed the owner's scratch roots into the per-session jail
   `extraRoots` so the scratch rule is fence policy, not a convention.
3. **C later**: a dedicated hygiene worker that reconciles worktrees + scratch
   automatically and reports what it cannot safely delete. A is its manual
   precursor; C removes the need for the human to run A.

### Caveats / honest negatives

- Any *automatic deletion* is destructive; per the owner's consent rule it must
  be fail-closed and report-only on ambiguous cases. A genuine merged-but-dirty
  worktree (uncommitted work!) must never be auto-pruned.
- Pruning must re-check liveness (no live process in the worktree) before
  touching it — a "clean by git" tree may still host a running build/tests.
- Enforcement lands only where the fence is actually minted; audit that every
  session/job lane (chat, dispatch, step-job via `ComposeSessionFence`) arms
  the jail before trusting B.

## Evidence index (file:line)

- `internal/session/working_dir.go:43` precedence.
- `internal/security/fence.go:256` `CheckPathJailed`; `:331` jail+extra-roots.
- `internal/agent/fence_stage.go:188` `NewSessionFenceStage`;
  `:134` `sessionScratchRoot`; `:262` `ComposeSessionFence` (step-job lane).
- `.githooks/pre-commit-worktree-closeout:16` warning-only, `:57` exit 0.
- `internal/daemon/phase_worktree.go:29` provisioner.
- `internal/workspace/manager.go:342` `Close`.
- `internal/selfimprove/applier.go:662` `discardWorktree`.
- `.gitignore:133-135` scratch convention comment.
- `scripts/meept-tmp-audit.py` existing scratch audit/clean classifier.
