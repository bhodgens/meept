# Session Git Context + Cross-DB Cleanup - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-B2: DetectionContext git fields, create-path population, project-delete cleanup, boot backfill.
- **Dependencies:** 00T validated, 01 REVIEWED (consumes C-B1)
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 100 | thinking full
- **Concurrency Group:** B
- **Audit references:** R2

## Goal

Record git_repo_root and git_branch on every session (detection_context JSON), keep working-dir precedence intact, clear dangling project refs when a project is deleted/unregistered, and backfill existing sessions at boot.

## Context

- DetectionContext lives in internal/session/session.go:99-103; create flows through internal/services/session_service.go:125-176 and session.go:2229-2307; working dir precedence internal/session/working_dir.go:43-57.
- IMPORTANT (S2 file ownership): this branch runs concurrently with branch 03. You own internal/session/session.go and a NEW file internal/session/store_project_git.go. You must NOT edit internal/session/store_sqlite.go or internal/session/store.go.

## Verified Anchors

- internal/session/session.go:99-103 DetectionContext; :2229,2264-2307 create binding; :2249-2259 ErrNoWorkingDir.
- internal/session/working_dir.go:43-57 precedence.
- internal/session/store_upsert.go:30-54 ensure row (do not edit; sibling ownership note: if needed, call from new file).
- internal/rpc/projects.go:187-214 unregister; internal/project/store.go:257-267 DeleteProject.
- internal/daemon/components_boot_session.go:55,63 - session store boot; daemon boot point for backfill.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- DetectionContext.GitRepoRoot + GitBranch JSON fields (C-B2).
- (*SQLiteStore).ClearProjectRef(ctx, projectID) (int, error) in NEW internal/session/store_project_git.go.
- services.BackfillSessionGitContext(ctx) (int, error) idempotent.

### What This Leaf Consumes
- C-B1: project.GitRoot, resolver result, NormalizeGitURL.
- master GC2 CreateParams.DetectionContext.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Add DetectionContext git fields; populate at create from resolved project (or live walk-up when unbound); detached HEAD -> ""; use branch from project/probe | Modify: internal/session/session.go, internal/services/session_service.go | `go test ./internal/session/ ./internal/services/ -run 'TestGateGitCtx' -count=1` | fields absent / not populated | pass | Given create in git repo; Then JSON has git_repo_root + git_branch; Given unbound cwd inside repo; Then live probe fills fields |
| T2 | Cross-DB cleanup: ClearProjectRef in new store_project_git.go; call from project.unregister RPC and DeleteProject callers (daemon/service layer where both stores are reachable, not inside projects.db code) | Modify: Create internal/session/store_project_git.go; Modify internal/rpc/projects.go, internal/services/session_service.go (or daemon wiring) | `go test ./internal/session/ -run 'TestGateClear' -count=1` | ClearProjectRef undefined | pass | Given sessions referencing project P; When P deleted/unregistered; Then project_id and project_path empty in one tx; 0-row delete is nil error |
| T3 | BackfillSessionGitContext: for sessions with project_id set and empty detection_context git fields, copy project.GitRoot + Branch; idempotent; wire call at daemon boot after stores open | Modify: internal/services/session_service.go, internal/daemon/components_boot_session.go | `go test ./internal/services/ -run 'TestGateBackfill' -count=1` && `go build ./...` | backfill missing / not invoked | pass | Given legacy sessions; When boot; Then fields filled once; second run returns 0 changed |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] store_sqlite.go and store.go untouched (git diff proves)
- [ ] `go build ./... && go vet ./...` clean
- [ ] Working-dir precedence tests still green (`go test ./internal/session/ -run TestWorkingDir -count=1`)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-B2 exact JSON keys and signatures
- [ ] Cleanup invoked at both unregister RPC and any direct DeleteProject call path
- [ ] Backfill idempotent and wired at boot

Output: APPROVED or gaps.

## Notes

ClearProjectRef uses dynamic SQL on the sessions table directly (own file); do not add new columns.
