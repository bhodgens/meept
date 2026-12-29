# 02 Project Git Binding - Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch node.
> Dispatch leaf implementers, review in-session, re-dispatch gaps, track completion.
> Do NOT implement code yourself. Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 3 leaf documents (00T gate + 2 implementation)
- **Scope:** Make a project a real git-repo directory: git-root resolution, git-URL identity, per-session git context, cross-DB cleanup.

## Goal

Meept's project record carries a directory (`local_path`) and git URL/branch, but the operational path never walks up for `.git`, dedupes by path not git URL, and sessions record no repo root or branch. This branch delivers: project resolution that walks up from any subdirectory to the git root, `git_root` stored on the project, normalized `git_url` as identity (dedupe/lookup), session creation recording `detection_context.git_repo_root` and `git_branch`, rebind verifying git, and project delete/unregister clearing dangling session references across DBs.

## Architecture

`internal/project` owns project identity/resolution. `CreateOrResolve` and `DetectFromPath` converge on one walk-up resolver reading `git rev-parse --show-toplevel` when `.git` is found; `RegisterLocal` probes git and upgrades to ModeGit. New project column `git_root` (additive via project store migrate). Session-side: `DetectionContext` gains `git_repo_root`/`git_branch` (JSON within the existing detection_context column, no sessions schema change); new file `internal/session/store_project_git.go` holds cross-DB cleanup helpers (ClearProjectRef) so this branch does NOT edit store_sqlite.go (owned by branch 03 in S2).

## Interface Contracts

### C-B1: Project resolution + identity (owner: 01-project-resolution-identity.md)

```
// internal/project/types.go
type Project struct {
    // existing fields unchanged ...
    GitRoot string `json:"git_root,omitempty"` // absolute repo root; == LocalPath unless LocalPath is a subdir
    // ModeGit requires GitURL non-empty; Branch is the project default branch (snapshot refreshed on probe/rebind)
}
// internal/project/manager.go
func (m *Manager) CreateOrResolve(ctx, absPath string) (*Project, error)
//   rule: walk up from absPath looking for .git (dir or file). If found: repoRoot = git rev-parse --show-toplevel;
//   lookup existing project by normalized git_url; if none -> RegisterGit(url, branch, repoRoot);
//   if found and LocalPath differs -> reuse existing row (identity is git_url).
//   If no .git: existing local-path behavior (ModeLocal, empty GitURL).
func (m *Manager) DetectFromPath(ctx, absPath string) (*Detection, error) // same walk-up resolver (single implementation)
func NormalizeGitURL(raw string) string // trim, strip .git suffix, lowercase scheme+host, keep path case
// store: GetProjectByGitURL(url string) (*Project, bool, error) using normalized column/index
// schema: additive column git_root TEXT NOT NULL DEFAULT ''; partial unique index on normalized git_url where git_url != ''
```

### C-B2: Session git context + cross-DB cleanup (owner: 02-session-git-context.md)

```
// internal/session/session.go
type DetectionContext struct {
    CWD              string `json:"cwd"`
    DetectedProjectID string `json:"detected_project_id"`
    CLIArgs          []string `json:"cli_args,omitempty"`
    GitRepoRoot      string `json:"git_repo_root,omitempty"`
    GitBranch        string `json:"git_branch,omitempty"`
}
// internal/session/store_project_git.go (NEW FILE; branch 02 must NOT edit store_sqlite.go/store.go)
func (s *SQLiteStore) ClearProjectRef(ctx context.Context, projectID string) (int, error)
//   UPDATE sessions SET project_id='', project_path='' WHERE project_id=?; returns rows; one tx; no error if 0 rows.
// internal/services: resolution fills DetectionContext.GitRepoRoot/GitBranch at create from the resolved project
//   (or live probe when no project: walk-up + rev-parse); detached HEAD -> GitBranch "".
// Backfill: idempotent one-shot helper BackfillSessionGitContext(ctx) copying project.GitRoot/Branch into sessions
//   with project_id set and empty detection_context git fields; called from daemon boot after stores open.
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-project-git-tests.md | leaf (test gate) | none | 35K | Gate |
| 01 | 01-project-resolution-identity.md | leaf | 00T validated | 60K | A |
| 02 | 02-session-git-context.md | leaf | 00T validated, 01 contracts | 60K | B |

Leaf 02 consumes C-B1 types (git_root field + resolver result) that leaf 01 implements; 02 may start in parallel only if it codes against C-B1 and touches disjoint files (internal/project vs internal/session+services+daemon). Default: run 02 after 01 REVIEWED to avoid compile break on the new field.

## Dispatch Protocol

### Phase 0: Test Gate
Dispatch 00T-project-git-tests.md. Validate in-session; delta protocol; commit; mark TESTS_VALIDATED.

### Phase 1: 01 (project resolution + identity)
One task. Context: full leaf + C-B1 + GC2 + no-commit/no-git-add rules + discovered-issue rule.

### Phase 2: 02 (session git context + cleanup + backfill)
After 01 REVIEWED. Context: full leaf + C-B2 + C-B1 signatures + branch 03 ownership note (do NOT edit store_sqlite.go or session.go Message/Title areas; DetectionContext in session.go IS yours).

### Phase 3: Review and Commit
In-session review; run leaf verify commands; stage exact files; commit; update tracking. Final integration per Integration Test Plan, then report COMPLETE.

## Review Checklist

- [ ] All leaf tasks implemented; verify commands green; gate tests untouched
- [ ] C-B1/C-B2 exact signatures and JSON keys
- [ ] Walk-up resolver is ONE implementation used by both CreateOrResolve and DetectFromPath
- [ ] git_url identity uses normalization; two clones of one remote collapse to one project
- [ ] Project delete/unregister clears sessions.project_id in the same operation (both DBs)
- [ ] Branch 02 touched neither store_sqlite.go nor store.go
- [ ] Backfill idempotent; no debug artifacts

## Coding Conventions

- Go 1.27+; gofmt; go vet clean.
- git invoked via existing exec helper pattern with context timeout; failures degrade to ModeLocal (never fail session create on missing git binary).
- Windows-safe path handling (filepath).
- Tests use temp git repos created via `git init` (skip if git absent via runtime check + t.Skip).

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|-------------|-------------|
| R2 | "project: associated git repo... a directory, preferably a git repo" | leaves 01-02 | 00T gate |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 00T-project-git-tests.md | COMPLETE | 1 | landed 26ca880f7 |
| 01-project-resolution-identity.md | COMPLETE | 1 | landed 26ca880f7 |
| 02-session-git-context.md | COMPLETE | 1 | landed 26ca880f7 |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-project-git-tests | 20m | 70 | full | none |
| 01-project-resolution-identity | 25m | 100 | full | internal/project suite (~2m) |
| 02-session-git-context | 25m | 100 | full | none |

Dispatch policy: one wave per phase; stall-watchdog default.

## Integration Test Plan

1. `go build ./... && go vet ./...` clean.
2. `go test ./internal/project/... ./internal/session/... ./internal/services/... -count=1` green.
3. Temp git repo: create session from a subdirectory 2 levels deep; assert project ModeGit, GitRoot == repo root, session detection_context.git_repo_root == root, git_branch == current branch.
4. Clone the same remote twice at two paths: both resolve to one project row.
5. Delete project via project RPC: sessions referencing it have project_id empty, no dangling ref.

## Test Gate

Test leaf: 00T-project-git-tests.md.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F3a | Walk-up git root resolution | C-B1 | TestCreateOrResolveWalkUp, TestDetectFromPathWalkUp | n/a | VALIDATED |
| F3b | git_url identity + git_root column | C-B1 | TestGitURLIdentityDedupe, TestProjectGitRootMigration | n/a | VALIDATED |
| F3c | Session detection_context git fields | C-B2 | TestSessionGitContextPopulated, TestDetachedHeadEmptyBranch | n/a | VALIDATED |
| F3d | Cross-DB project ref cleanup + backfill | C-B2 | TestClearProjectRef, TestBackfillSessionGitContext | n/a | VALIDATED |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty at authoring).

## Open Questions

- None blocking. Multi-repo projects remain out of scope (one project = one repo root).

## Frozen Documents

Leaf documents freeze at dispatch; corrections ride dispatch context as dated addenda.
