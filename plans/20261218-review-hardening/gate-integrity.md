# Gate G-INT: Completion Integrity + Timeout Tests - Test Leaf

> **For the implementing agent:** TESTS ONLY. RED for missing-implementation
> reasons. Do NOT commit. No read_file on existing source — search_files/
> cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing tests for HI-1 (strict completion, three paths) and
  HI-3 (registry tool timeout).
- **Dependencies:** none
- **Estimated Context:** 40K
- **Budget:** wall 25m | tool calls 70 | thinking full
- **Concurrency Group:** W0

## Goal

Pin HI-1 and HI-3 as package tests. Study first:
internal/agent/tactical_h5_completion_guard_test.go,
tactical_stale_completion_test.go, tactical_completion_test.go (existing
completion-pin style), internal/tools/registry_gate_test.go (ExecGate pin
style). New tests live alongside; do not modify existing pins.

## Verified Anchors

- internal/agent/tactical.go:2290-2296 — review-disabled terminalize path
- internal/agent/tactical.go:2618-2626 — needs_info force-complete
- internal/task/registry.go:672+ — CompleteJob count-only auto-complete
- internal/tools/registry.go:738-796 — Execute/ExecuteWithRetry, ctx.Done select

## Interface Contracts (From Parent)

### What This Leaf Exposes

Tests: `TestStrictCompletion_Unreviewed`, `TestStrictCompletion_NeedsInfo`,
`TestStrictCompletion_CountOnly`, `TestRegistryTimeout_Fires`,
`TestRegistryTimeout_PerToolOverride`, `TestRegistryTimeout_MCPExempt`.

### What This Leaf Consumes

- [HI-1] config `agent.completion_strict`, step `Unreviewed` flag,
  `StepNeedsInfo` state, `AllStepsHaveTerminalEvidence()` helper
- [HI-3] `tools.default_timeout_secs` config, ErrToolTimeout, per-tool
  timeout resolution

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | D1: strict=true blocks completion of review-disabled unreviewed step lacking evidence; strict=false passes (pin today's behavior) | Create: internal/agent/strict_completion_gate_test.go | `go test ./internal/agent -run TestStrictCompletion_Unreviewed -count=1` | undefined flag/field | later GREEN | Given step completed w/o evidence; When task completion check; Then blocked under strict |
| T2 | D2: needs_info -> StepNeedsInfo + task StateAwaitingApproval, never silent complete | same file | `-run TestStrictCompletion_NeedsInfo` | undefined state | later | Given ReviewNeedsInfo result; Then step needs-info, task awaiting |
| T3 | D3: count-only CompleteJob refuses completed without evidence under strict | Create: internal/task/completejob_gate_test.go | `go test ./internal/task -run TestStrictCompletion_CountOnly -count=1` | undefined helper | later | Given all jobs done, zero evidence rows; Then no StateCompleted under strict |
| T4 | registry timeout: fake tool that blocks on ctx only, times out typed; per-tool override honored; MCP-shaped tool exempt | Create: internal/tools/registry_timeout_gate_test.go | `go test ./internal/tools -run TestRegistryTimeout -count=1` | no wrapper today (assertion fails) | later | Given 50ms timeout + 5s tool; Then ErrToolTimeout <100ms slack |

## Self-Verification Checklist

- [ ] Six pinned test names present; strict=false cases pin CURRENT
      behavior (regression safety)
- [ ] Only *_test.go; existing pins untouched; no skips

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** FAIL lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] RED reasons == HI-1/HI-3 missing pieces only
- [ ] No weakened assertions vs existing h5/stale-completion pins
- [ ] APPROVED or gaps
