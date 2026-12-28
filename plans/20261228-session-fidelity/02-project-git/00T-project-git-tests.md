# 00T Project Git Binding Gate Tests - Test Leaf

> **You are the test implementer.** Write tests ONLY, no implementation. Tests must fail RED for missing-implementation reasons. Do NOT commit. Do NOT use read_file on existing source; use search_files or terminal cat.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Unit gate tests for branch 02 features F3a-F3d.
- **Dependencies:** none
- **Estimated Context:** 35K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Concurrency Group:** Gate
- **Audit references:** R2

## Goal

Author RED tests for project git-root resolution, git-URL identity, the new project git_root column, session detection_context git fields, cross-DB cleanup, and backfill.

## Context

- Targets: internal/project/{types,store,manager,manager_rebind,manager_branches}.go; internal/session/session.go (DetectionContext); new internal/session/store_project_git.go; internal/services/session_service.go; internal/rpc/projects.go.

## Verified Anchors

- internal/project/types.go:12-23 - Project fields (ID, Name, Mode, GitURL, Branch, LocalPath, Status, LastSync).
- internal/project/manager.go:581 - CreateOrResolve checks only absPath/.git; :588 RegisterLocal fallthrough; :201-264 DetectFromPath walks up.
- internal/project/store.go:270-278 - GetProjectByPath used for dedupe.
- internal/session/session.go:99-103 - DetectionContext{CWD, DetectedProjectID, CLIArgs}.
- internal/session/store_sqlite.go:2098-2114 - SetProject; projects.db vs sessions.db split (components_boot_session.go:55,529).
- internal/rpc/projects.go:187-214 - project.unregister.

## Interface Contracts (From Parent)

### What This Leaf Exposes
Tests only for C-B1/C-B2 shapes in ../orchestrator.md.

### What This Leaf Consumes
C-B1, C-B2.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Walk-up resolution tests | Create: internal/project/manager_git_gate_test.go | `go test ./internal/project/ -run 'TestGateGit' -count=1` | subdir registers ModeLocal / behavior missing | pass | Given git repo with session cwd at sub/dir; When CreateOrResolve/DetectFromPath; Then Mode=git, GitRoot=repo root, GitURL set, Branch set |
| T2 | git_url identity + normalization + migration tests | Modify: internal/project/manager_git_gate_test.go (or new) | `go test ./internal/project/ -run 'TestGateGitURL' -count=1` | dedupe by path | pass | Given remote URL variants (.git suffix/case); When NormalizeGitURL vs clones; Then same normalized id, one project row; migration adds git_root idempotently |
| T3 | Session git context tests | Create: internal/session/project_git_gate_test.go | `go test ./internal/session/ -run 'TestGateGitCtx' -count=1` | fields absent | pass | Given create with resolved project; Then detection_context has git_repo_root + git_branch; detached HEAD -> branch "" |
| T4 | Cleanup + backfill tests | Modify: internal/session/project_git_gate_test.go | `go test ./internal/session/ -run 'TestGateClear|TestGateBackfill' -count=1` | ClearProjectRef undefined / stale project_id | pass | Given project deleted; Then sessions project_id/project_path cleared; Backfill copies project git fields once; re-run no-op |

## Self-Verification Checklist

- [ ] Gate tests written; RED output captured (compile or assertion)
- [ ] Tests create temp git repos only (t.TempDir + git init; t.Skip if git missing)
- [ ] No source modified

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Features F3a-F3d covered 1:1
- [ ] Side effects isolated to t.TempDir fixtures

Output: APPROVED or gaps.

## Notes

Use `exec.Command("git", ...)` inside tests with t.TempDir; set user.name/email locally in fixture repos.
