# Leaf 01: Project Missions Index - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (gate-backend-apis.md F1 rows, committed by the orchestrator) exist —
> make them pass. Do NOT delete, skip, weaken, or rewrite gate tests. Do
> NOT commit. Do NOT use read_file on existing source — search_files/cat.
> Write once and stop.

## Meta

- **Parent:** ../master.md
- **Scope:** OW-C1 — `project.missions` RPC + HTTP mirror: per-project
  index of goals/plans/tasks with rollups and ask counts.
- **Dependencies:** T-G1 (TESTS_VALIDATED); foundation tree leaves 03+05
  REVIEWED (C2 CostByGoal + C3 graph blocks reused)
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 110 | thinking full — join correctness critical
- **Concurrency Group:** A

## Goal

Register `project.missions` (internal/rpc/projects.go site) and
`GET /api/v1/projects/{id}/missions` (internal/comm/http project handler
group, api_handlers.go:2870+ region). Join path pinned by OW-C1: plans
WHERE project_id = ? → collect goal_ids from plans.goal_id (+ plans.task_id
→ tasks.goal_id); fetch goal/plan/task/step blocks via the SAME builder
foundation leaf 05 created for goal.graph (reuse — do not duplicate
serialization; if its builder is unexported, export a narrow internal
constructor in internal/rpc/goal_graph.go rather than copying code).
rollup = C2 CostByGoal per goal. asks = count of attention items for that
goal — but 02 owns attention.list, so here compute asks via the same
pinned source queries at SQL level (awaiting_approval tasks + StepRejected
steps + blocked pending tasks) OR return 0 with a TODO-free note and let
leaf 02 wire the badge path; decide at the seam, document in report, and
keep one count implementation when 02 lands (orchestrator will check the
drift). Unassigned bucket only in the project_id=="" all-scope call.

## Context

- internal/rpc/projects.go — existing project handler group + registration
- internal/plan/store_sqlite.go:80,104,164-171 — project_id indexed, '' normalized
- internal/task/store.go — tasks by goal ids query exists (goal_id col :173);
  add a by-ids batch read if none
- foundation C3 block shapes: plans/20261218-mission-control-foundation/
  master.md C3 (INLINED by orchestrator at dispatch)
- internal/comm/http/api_handlers.go:2870+ — project HTTP routes pattern

## Verified Anchors

- internal/rpc/projects.go:76-82 — RegisterHandler site
- internal/plan/store_sqlite.go:282 — planColumns includes project_id
- internal/task/store.go:173 — tasks.goal_id persisted column

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [OW-C1] result JSON exactly; RPC name `project.missions`; HTTP route
  `GET /api/v1/projects/{id}/missions` (id="" => all via /api/v1/projects/missions?
  use the same handler; match existing route-registration style in that mux).

### What This Leaf Consumes

- [C2] `CostByGoal(goalID string, since time.Time) ([]CostRollup, error)`
- [C3] graph block shapes (foundation owner)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Join builder + handler + registration | Modify: internal/rpc/projects.go (or new project_missions.go in same group) | `go test ./internal/rpc -run TestProjectMissions -count=1` | undefined | gate F1 GREEN | Given seeded 2-project data; When call p1; Then only p1 missions, keys verbatim |
| T2 | Unassigned bucket rule | same | gate T1 case | — | GREEN | Given goal with no project-linked plan; When all-scope; Then appears once under Unassigned; When p1; Then absent |
| T3 | HTTP mirror + docs row | Modify: internal/comm/http/api_handlers.go; docs/reference/http-api-complete.md | `go test ./internal/comm/http -run TestProjectMissionsRoute -count=1` (add minimal route test) | 404 | route live | Given HTTP client; When GET; Then same JSON as RPC |

## Self-Verification Checklist

- [ ] No serialization copy of foundation C3 (reuse verified by grep)
- [ ] asks decision documented; single-count rule flagged for leaf 02
- [ ] Gate tests untouched; rpc + http packages green; fmt/lint clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** last 20 lines
3. **Deviations:** [none / asks decision]

## Review Checklist (For Review Agent)

- [ ] OW-C1 keys byte-for-byte; SQL parameterized
- [ ] '' vs NULL normalization respected (store normalizes; WHERE = '' not IS NULL)
- [ ] APPROVED or gaps
