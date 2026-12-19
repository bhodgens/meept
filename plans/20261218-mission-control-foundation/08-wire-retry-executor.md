# Leaf 08: Wire ExecuteWithRetry Into Tool Execution - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate test
> from gate-wiring exists — make F8 (retry half) green. Do NOT weaken
> gate tests. Do NOT commit. Explore with search_files/terminal cat.
> Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** C5 item 1 — route the agent loop's tool execution through
  Registry.ExecuteWithRetry (exists, zero production callers per audit).
- **Dependencies:** T-G4 (TESTS_VALIDATED)
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking full — call-site choice
- **Concurrency Group:** D

## Goal

Find every production call of `Registry.Execute(` (or the executor's tool
dispatch seam) on the agent-loop path and switch the per-call site to
`ExecuteWithRetry(ctx, name, args)` (internal/tools/registry.go:738),
keeping behavior identical for non-retryable tools (the policy table marks
file_write/shell non-retryable already). Audit caution: if the loop layer
already wraps retries in a way that would double-retry, gate the loop-side
path OFF for tools the registry owns the retry for — read both layers,
choose the single ownership point, document it in the report. The
registry-level gate (ExecGate C2) already applies inside Execute; confirm
ExecuteWithRetry preserves it (registry_gate_test.go pins must stay green).

## Context

- internal/tools/registry.go:738 — ExecuteWithRetry + policy table
- internal/agent/executor.go — tool dispatch site (runtime tool-call check
  ~:2455/:2512 area; find the Execute call site)
- e2e/suites/breakers — existing bounded-halt expectations (do not regress)

## Verified Anchors

- internal/tools/registry.go:738 — ExecuteWithRetry definition
- registry_gate_test.go: TestExecGateBlocksAndTypedError (guard)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [C5] "agent loop tool execution calls ExecuteWithRetry" — behavioral pin
  (gate T4-style static check or a test-double counter).

### What This Leaf Consumes

- existing ExecuteWithRetry policy table (unchanged)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Switch call site(s) | Modify: internal/agent/executor.go (call site per grep) | `go test ./internal/tools ./internal/agent -run 'TestExecGate|TestExecuteWithRetry|TestToolExec' -count=1` | zero callers | gate F8-green + pins green | Given retryable read-only tool failing once; When loop executes; Then retried per policy, side-effect tools not retried |
| T2 | Kill double-retry: loop-side retry stays for non-registry paths only; document boundary | same/loop file | `go test ./internal/agent -count=1` | — | green | Given flaky tool; Then total attempts == policy max, not policy x loop |

## Self-Verification Checklist

- [ ] static/behavioral caller pin GREEN; no other Execute( production sites changed
- [ ] breakers e2e expectations unmodified
- [ ] fmt/lint clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / boundary decision write-up]

## Review Checklist (For Review Agent)

- [ ] Exactly one retry-ownership layer per tool class
- [ ] Gate-blocked tools still blocked through retry path
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
