# Project Resolution + Identity - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-B1 in internal/project.
- **Dependencies:** 00T validated
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** A
- **Audit references:** R2

## Goal

Make project resolution git-aware and git-url-identified: one walk-up resolver used by CreateOrResolve and DetectFromPath, a `git_root` column, normalized `git_url` dedupe/lookup, RegisterLocal probing git, and rebind/branch refresh verifying the repo.

## Context

- All project storage/logic is internal/project. Docs intent: docs/workflows/project-context.md:26,37-44,69,77-79.
- Existing behavior: CreateOrResolve checks absPath/.git only; DetectFromPath walks up; dedupe by local_path.

## Verified Anchors

- internal/project/types.go:12-23; store.go:76-88 (projects DDL), :101-111 project_worktrees, :270-278 GetProjectByPath, :257-267 DeleteProject.
- internal/project/manager.go:114,134,147-182,201-264,581,588,655; manager_rebind.go:33-92; manager_branches.go:18-101.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- C-B1 exact: Project.GitRoot; NormalizeGitURL; CreateOrResolve/DetectFromPath shared walk-up; GetProjectByGitURL; additive git_root column + partial unique index on normalized git_url where non-empty.

### What This Leaf Consumes
- master GC1/GC2 (timestamps/create semantics only if touching LastSync).
- internal/session DetectionContext type from branch sibling leaf 02 (signature only, do not edit session files).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add git_root column + migration; GetProjectByGitURL; normalized git_url stored + partial unique index | Modify: internal/project/types.go, store.go | `go test ./internal/project/ -run 'TestGateGitURL|TestProjectGitRoot' -count=1` | column/lookup missing | pass | Given migrate on fresh/legacy db; Then column exists; duplicate normalized url is rejected/merged per resolver; re-open no-op |
| T2 | Implement single walk-up resolver (git rev-parse --show-toplevel + symbolic-ref --short HEAD) and use it in CreateOrResolve + DetectFromPath; RegisterLocal probes git and upgrades Mode; rebind verifies git repo and refreshes git_url/branch/git_root; CheckoutBranch keeps behavior | Modify: internal/project/manager.go, manager_rebind.go, manager_branches.go | `go test ./internal/project/ -run 'TestGateGit|TestResolve|TestRebind' -count=1` | subdir resolves ModeLocal | pass | Given cwd subdir of git repo; Then ModeGit, GitRoot root, Branch current; given non-git dir; Then ModeLocal as before; rebind to non-repo errors or ModeLocal per existing contract with refreshed fields |
| T3 | Backfill existing project rows: git_root = local_path (or probe when .git present under local_path); git_url normalized; idempotent | Modify: internal/project/store.go (migration block) or manager | `go test ./internal/project/ -run 'TestProjectGitRootMigration' -count=1` | legacy rows empty | pass | Given legacy ModeGit rows with empty git_root; When migrate; Then git_root populated without changing IDs; re-run no-op |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./internal/project/... -count=1` green
- [ ] One resolver implementation (grep for `rev-parse` shows one helper)
- [ ] git failures degrade safely (no panic; ModeLocal fallback)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-B1 exact; normalization rules implemented and tested
- [ ] CreateOrResolve and DetectFromPath share the resolver
- [ ] Migration idempotent on legacy data

Output: APPROVED or gaps.

## Notes

Do not change project row IDs on dedupe; merging duplicates picks the oldest row and repoints project_worktrees within projects.db.
