# Gate T-G1: Backend API Tests - Test Leaf

> **For the implementing agent:** TESTS ONLY. Fail RED for
> missing-implementation reasons. Do NOT commit. Do NOT use read_file on
> existing source — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing tests for OW-C1 (project.missions) and OW-C2
  (attention.list) in internal/rpc.
- **Dependencies:** none
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Concurrency Group:** W0

## Goal

Pin both new read endpoints as handler-level tests in internal/rpc,
matching the package's handler-test style (see intake_status_test.go,
goal-api gate pattern from the foundation tree's gate-goal-api.md — copy
harness shape, do not import it).

## Context

- internal/rpc/projects.go:69-82 — existing project.list/get registration
- internal/plan/store_sqlite.go:80,104 — plans.project_id indexed
- internal/task/task.go — awaiting_approval StateAwaitingApproval exists

## Verified Anchors

- internal/rpc/projects.go:76-82 — project handler registration site
- internal/plan/store_sqlite.go:164-171 — project_id normalization ('' not NULL)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Tests: `TestProjectMissions_ScopeAndJoin`,
`TestProjectMissions_UnassignedBucket`, `TestAttentionList_Sources`,
`TestAttentionList_ResolvePassthrough`.

### What This Leaf Consumes

- [OW-C1] exact JSON keys (project block, missions[].goal/plans/tasks/
  rollup/asks, attention[], "" = all)
- [OW-C2] exact item keys incl. deterministic id `att:<kind>:<subject_id>`
  and resolve{rpc,params}

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | project.missions returns only that project's missions; plans link drives goal set; Unassigned only in all-scope | Create: internal/rpc/project_missions_gate_test.go | `go test ./internal/rpc -run TestProjectMissions -count=1` | undefined handler | later GREEN | Given 2 projects w/ plans+goals+tasks; When project.missions(p1); Then p2 items absent, rollup/asks keys present |
| T2 | attention.list synthesizes 5 kinds from pinned sources; ids deterministic | Create: internal/rpc/attention_gate_test.go | `go test ./internal/rpc -run TestAttentionList -count=1` | undefined | later GREEN | Given awaiting_approval task + rejected step + blocked task; When list; Then item per source w/ correct kind + id |
| T3 | resolve passthrough shape: item.resolve.rpc names a real registered method | attention_gate_test.go | same | — | later GREEN | Given a task_approval item; Then resolve.rpc=="task.approve" + params include task id |

## Self-Verification Checklist

- [ ] Four pinned test names; keys asserted verbatim from OW-C1/C2
- [ ] Only *_test.go files; no stubs of handlers (undefined = correct RED)
- [ ] No skips

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** FAIL lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Matrix F1/F2 covered; no invented fields beyond contracts
- [ ] APPROVED or gaps
