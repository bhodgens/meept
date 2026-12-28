# Task Evidence Surfaces - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Implement C-F3: `meept task get` prints step evidence/claims/verdict/park reason; ensure wire carries these fields.
- **Dependencies:** 01 REVIEWED
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 70 | thinking full
- **Concurrency Group:** B
- **Audit references:** R6

## Goal

Make the already-wired task evidence machinery visible: `meept task get` shows per-step Evidence[], Claims[], ReviewVerdict/ReviewReason/ReviewAt, Validated/ValidationError, unreviewed status, and the strict-completion block reason when the task is parked. Ensure HTTP/RPC task get includes these step fields.

## Context

- Persisted fields: TaskStep.Evidence/Claims/Validated/ValidationError (step.go:228-235), JSON columns step.go:552,635, decode :1688; ReviewVerdict/ReviewReason/ReviewAt :259-264; gate logic tactical.go:3697; task.go:143-169.
- Wire: task registry wire / HTTP task get handler; cmd/meept/task.go currently shows none of these.

## Verified Anchors

- internal/task/step.go:228-235,259-264,552,635,1688; internal/task/task.go:143-169; internal/agent/tactical.go:3697; internal/task/registry.go:755-790,1278.
- cmd/meept/task.go; internal/comm/http/api_handlers.go task get handler.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- CLI display of the fields; wire fields present on task steps (add any missing: evidence, claims, review_verdict, review_reason, review_at, validated, validation_error).
- Park/block reason computed from task state + unreviewed/evidence state (mirror strictCompletionBlock rules in display text only).

### What This Leaf Consumes
- C-F3; existing persisted fields.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Ensure task get wire (HTTP + RPC/registry) carries all step evidence fields | Modify: internal/task/registry.go wire struct, internal/comm/http task handler if it maps fields | `go test ./internal/comm/http/ ./internal/task/ -run 'TestGateTaskEvidence' -count=1` | fields absent on wire | pass | Given step with evidence; Then JSON includes arrays/strings |
| T2 | CLI `meept task get` renders steps with evidence summary, claims, verdict/reason, validation error, unreviewed marker, and block reason; --json passthrough | Modify: cmd/meept/task.go (+ test) | `go test ./cmd/meept/ -run 'TestGateTaskEvidence' -count=1` | display missing | pass | Given fixture task; Then all fields printed; blocked task shows reason |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `go test ./cmd/meept/ ./internal/task/ ./internal/comm/http/ -count=1` green
- [ ] No gate logic change (display only); docs regenerated if wire changed; `make docs-check`

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-F3 exact; no new gating logic introduced; existing JSON field names preserved (additive only)
- [ ] Block reason matches strictCompletionBlock conditions

Output: APPROVED or gaps.

## Notes

Truncate very long evidence values in human output (e.g. 200 chars) with --json full.
