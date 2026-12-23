# Jail Gates (C2+C3+C6) - Test Gate Leaf

> **For the implementing agent:** TESTS ONLY. Tests must fail RED for
> missing-implementation reasons. Do NOT commit. Do NOT use read_file on
> existing sources. Write files once, never read back.

## Meta

- **Parent:** orchestrator.md (02-scratch-policy)
- **Scope:** RED tests pinning sessionExtraRoots, unbound writes-only jail, project scratch override
- **Dependencies:** branch 01 landed (HygieneConfig exists)
- **Estimated Context:** 50K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

Commit failing tests that make the jail-policy semantics unambiguous:
resolution order, override precedence, the unbound asymmetry (both
directions), and the override store/RPC contract.

## Context

- internal/agent/fence_stage.go - sessionScratchRoot today; sessionExtraRoots lands beside it
- internal/security/fence.go:256 - CheckPathJailed (the jail gate body)
- internal/project/ - the store gaining scratch_path
- The ruling: unbound sessions jail WRITES ONLY

## Verified Anchors

- internal/agent/fence_stage.go:126-153 - sessionScratchAllowSet + sessionScratchRoot (grep-confirmed)
- internal/agent/fence_stage.go:188-199 - NewSessionFenceStage + jailedFenceStage wiring (grep-confirmed)
- internal/security/fence.go:256-262 - CheckPathJailed entry (grep-confirmed)
- internal/security/fence.go:292-355 - checkPath jail branch (grep-confirmed)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
Test files (RED):
- internal/agent/session_extra_roots_test.go
    TestSessionExtraRootsOrderAndDedupe   - order: session scratch, config
                                            roots, big root, repo scratch
    TestSessionExtraRootsOverrideReplaces - override set -> derived repo
                                            scratch absent, override present
- internal/agent/unbound_jail_test.go
    TestUnboundJailWriteDeniedOutsideRoots
    TestUnboundJailReadAllowedAnywhere    - the asymmetry, both directions
- internal/project/project_scratch_override_test.go
    TestProjectScratchOverrideRoundTrip   - set/get/clear via store seam
- internal/rpc/project_scratch_rpc_test.go
    TestProjectScratchSetRPC              - handler contract
```

### What This Leaf Consumes

- [C2] signature verbatim
- [C3] posture description verbatim
- [C6] RPC + store shapes verbatim

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | Resolution order + dedupe | Test: internal/agent/session_extra_roots_test.go | `go test ./internal/agent/ -run TestSessionExtraRootsOrderAndDedupe` | sessionExtraRoots undefined | ordered, deduped, override replaces | Given hygiene roots [a,b] + big root + no override; When resolve; Then [scratch/<id>, a, b, big, <project>/.scratch] deduped. Given override; Then derived repo scratch absent |
| T2 | Unbound asymmetry | Test: internal/agent/unbound_jail_test.go | `go test ./internal/agent/ -run TestUnboundJail` | writes-only stage missing | write denied / read allowed | Given unbound session (no worktree, no project); When CheckPath write outside scratch; Then denied naming roots. When CheckPath read of home file; Then allowed |
| T3 | Override store round-trip | Test: internal/project/project_scratch_override_test.go | `go test ./internal/project/ -run TestProjectScratchOverrideRoundTrip` | column/handler missing | round-trip green | Given project row; When SetScratchPath("p") then Get; Then "p". Clear; Then "" |
| T4 | RPC contract | Test: internal/rpc/project_scratch_rpc_test.go | `go test ./internal/rpc/ -run TestProjectScratchSetRPC` | handler unregistered | RPC green | Given registered handler; When project.scratch.set; Then store updated |

## Self-Verification Checklist

- [ ] All tests RED via undefined symbols
- [ ] Both asymmetry directions pinned
- [ ] gofmt clean

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched
2. Verify command + RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] RED class correct
- [ ] Asymmetry pinned both directions (T2's two tests)
- [ ] No implementation code in test files

## Notes

Follow the gate_pending build-tag precedent (grep `gate_pending` in
internal/) if staticcheck gates compile these files.
