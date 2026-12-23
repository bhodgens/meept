# Config Gates (C1+C7) - Test Gate Leaf

> **For the implementing agent:** You write TESTS ONLY. Tests must fail
> RED for missing-implementation reasons (undefined symbols). Do NOT
> commit - the orchestrator validates and commits gate tests. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. Write files once, never read back.

## Meta

- **Parent:** orchestrator.md (01-hygiene-config)
- **Scope:** RED unit tests pinning the C1 hygiene block and C7 knob disposition
- **Dependencies:** none
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Commit the failing tests that later leaves make pass. Every test fails
RED because the symbols/behavior do not exist yet - never because of a
compile error in the test file itself.

## Context

- internal/config/schema_hygiene.go - will hold HygieneConfig (does not exist yet)
- internal/config/schema_workflow.go:326-330 - the dormant knobs being dispositioned
- internal/config/schema_defaults.go:731 - existing default posture (WorktreeDir selfimprove row is a good style reference)

## Verified Anchors

- internal/config/schema_workflow.go:326-330 - WorktreePerPlan, WorktreeIsolationThreshold, MaxWorktreesPerProject, CleanupOrphanedWorktrees fields (grep-confirmed)
- internal/config/schema_defaults.go:731 - WorktreeDir default pattern (grep-confirmed)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Test files (RED):
- internal/config/hygiene_config_test.go
    TestHygieneConfigDefaults            - warn/unset-big-root/14d/roots-empty
    TestHygieneConfigValidation          - bad closeout_gate fails load named;
                                           negative ScratchMaxAgeDays rejected;
                                           tilde roots expanded
- internal/config/workflow_knob_test.go
    TestWorkflowKnobDeprecationWarns     - worktree_per_plan + threshold set
                                           -> load emits Warn naming hygiene
    TestMaxWorktreesPerProjectWired      - CreateWorktree refuses past limit,
                                           0 = unlimited (needs internal/project
                                           cooperation: RED via missing read)
```

### What This Leaf Consumes

- The parent's frozen [C1] struct shape (quote verbatim in test assertions)
- CreateWorktree signature as shipped (internal/project/worktree.go)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | Hygiene defaults test | Test: internal/config/hygiene_config_test.go | `go test ./internal/config/ -run TestHygieneConfigDefaults` | HygieneConfig type undefined | config loads with ruled defaults | Given default config; When loaded; Then CloseoutGate==warn, BigScratchRoot=="", ScratchMaxAgeDays==14, ScratchRoots empty |
| T2 | Hygiene validation tests | Modify: internal/config/hygiene_config_test.go | `go test ./internal/config/ -run TestHygieneConfigValidation` | HygieneConfig undefined | named errors on bad input | Given hygiene.closeout_gate:"bogus"; When load; Then named error. Given scratch_max_age_days:-1; When load; Then named error. Given "~/.meept/scratch2"; When load; Then field tilde-expanded |
| T3 | Knob deprecation warn test | Test: internal/config/workflow_knob_test.go | `go test ./internal/config/ -run TestWorkflowKnobDeprecationWarns` | no Warn emitted today | Warn names hygiene successor | Given worktree_per_plan:true; When load; Then one Warn naming hygiene |
| T4 | Max-worktrees wiring test | Modify: internal/config/workflow_knob_test.go | `go test ./internal/config/ -run TestMaxWorktreesPerProjectWired` | CreateWorktree ignores the field | creation refused past limit | Given max_worktrees_per_project=1 and 1 existing worktree; When CreateWorktree; Then named error. Given 0; When CreateWorktree; Then success |

## Self-Verification Checklist

- [ ] All four tests exist and fail with undefined-symbol errors, not syntax errors
- [ ] Assertions quote the [C1] defaults exactly
- [ ] No test file carries implementation code
- [ ] gofmt clean

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched: list
2. Verify command + output (RED evidence, last 20 lines)
3. Deviations

## Review Checklist (For Review Agent)

- [ ] RED reasons are undefined-symbol class
- [ ] Defaults asserted exactly per [C1]
- [ ] T4's Given/When/Then testable without a real git repo (store seam, not exec git)

## Notes

The RED gate files may need `//go:build gate_pending` build tags if the
repo's staticcheck gate compiles test files and the tests reference
not-yet-existing symbols - check how earlier trees in this repo did it
(grep `gate_pending` in internal/). Follow that precedent exactly.
