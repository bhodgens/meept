# Gate: Supervisor Decide-Seam Tests (TEST GATE)

> **For the implementing agent:** Tests only. Fake deciders/fakes servers,
> no live model. RED for missing-implementation reasons. Do NOT commit.

## Meta
- **Parent:** ../master.md
- **Scope:** Gate C3 (SupervisorDecider probability path + fail-open posture) plus the byte-identity pin that text-chatter supervisors behave EXACTLY as today.
- **Dependencies:** none (authored from pinned C3/C4)
- **Estimated Context:** 55K
- **Budget:** wall 25m | tool calls 90 | thinking full
- **Concurrency Group:** T

## Goal
Pin before implementation:
1. chatter implementing `SupervisorDecider` -> verdict Allowed = p >= threshold; reason `decision:pass` / `decision:low-p` (exact strings in C3 leaf report; gate asserts prefix `decision:`).
2. `supervisor_fail_open=true` + DecideSpeak error -> Allowed:true, reason `failopen`.
3. `supervisor_fail_open=false` (default) + error -> today's pinned deny behavior UNCHANGED (assert against existing pins in `internal/voice/supervisor_test.go`).
4. text-shaped chatter (no SupervisorDecider) -> existing Ask path byte-identical (all current supervisor tests still pass untouched).
5. never-pattern short-circuit stays BEFORE any model call (existing pin order preserved).

## Context
- `internal/voice/supervisor.go` — Check :165, verdicts/reasons (:157-244), SupervisorChatter :46
- `internal/voice/supervisor_test.go` — existing pins (READ; append)
- `internal/daemon/components.go` voice-supervisor-llm construction (no edits here; seam shape only)

## Verified Anchors
- `internal/voice/supervisor.go:40-47` (Supervisor/SupervisorChatter), `:157-244` (Check order)
- master C3/C4 verbatim

## Interface Contracts (From Parent)
Consumes C3, C4. Exposes `TestSupervisorDecideProbability`,
`TestSupervisorFailOpen`, `TestSupervisorTextPathByteIdentical`.

## Tasks
| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | probability + fail-open + byte-identity | Modify: internal/voice/supervisor_test.go | `go test ./internal/voice/ -run 'TestSupervisor' -count=1` | compile-error-free: SupervisorDecider absent -> skip via build-safe interface assertion; RED must come from assertions on the new API surface (declare the interface in the TEST file to prove Check() does not honor it yet) | green after 04 | Given fake decider p=0.9 thr=0.35; Then Allowed, reason decision:pass; p=0.1 -> denied decision:low-p |

## Self-Verification Checklist
- [ ] Existing supervisor tests untouched and still green
- [ ] RED at assertion level on current binary
**DO NOT COMMIT.**

## Completion Report Format
1. Files touched 2. RED tail 3. Deviations

## Review Checklist (For Review Agent)
- [ ] Pins 3-5 genuinely assert byte-identity (no silent weakening)

Output: APPROVED or gaps with file:line.

## Notes
Worktree per master. Declaring SupervisorDecider in the test file (to force
assertion-level RED) is intentional; leaf 04 moves the interface to package
source and deletes the test-local copy — gate test names stay.
