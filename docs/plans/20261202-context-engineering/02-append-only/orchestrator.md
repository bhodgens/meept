# Append-Only Turn Prompt — Branch Orchestrator

> **For the executing agent:** orchestrator for this branch. Dispatch,
> review in-session, re-dispatch, track. Do NOT implement code yourself.
> Root: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 3 leaves (01-frozen-option.md, 02-turn-snapshot.md, 03-frozen-lanes.md)
- **Scope:** M1 — render the turn prompt once (iteration 1), append-only
  for iterations 2..N; firewall bypass option (C2) + snapshot (C3) +
  frozen hook lanes.

## Goal

Multi-iteration turns currently re-render (TruncateByTokens loop.go:6073 +
GetWindowedMessages loop.go:6086) every iteration, so the provider prefix
cache misses on every iteration after the first. This branch freezes the
iteration-1 render into a snapshot (C3), appends only new messages for
later iterations, passes the snapshot through a firewall bypass (C2), and
pins which prompt lanes may run per-iteration vs once-per-turn. Overflow
falls back to the legacy re-render (correctness beats stability).
Opt-in via [agent.append_only_prompt] (C7); flag-off byte-identical.

## Architecture

```
iteration 1: legacy render (unchanged code path) -> freezeTurnPrompt(snapshot, sha)
iteration 2..N: appendTurnMessages(new msgs) -> chat with WithFrozenPrompt(true)
  -> ContextFirewall.processMessages early-returns (except oversized-system bound)
overflow check before each call: ValidateContextSize on snapshot
  -> would overflow + fallback rerender -> legacy path for rest of turn
```

Loop edits live in reasoningCycle between the render point (loop.go:6086)
and chatOpts assembly (loop.go:6237). All behavior behind
`agent.append_only_prompt.enabled` (default false).

## Interface Contracts

C2 (WithFrozenPrompt) and C3 (snapshot methods) verbatim in ../master.md.
Owner/consumer split: 01 owns C2 (internal/llm); 02 owns C3 + the loop
integration (internal/agent); 03 owns lane discipline (which lanes run
once) and consumes both.

Cross-leaf file ownership (STRICT):
- 01: internal/llm/client.go (chatOptions + WithFrozenPrompt),
  internal/llm/context_firewall.go (bypass check ONLY), new small file
  internal/llm/frozen_prompt.go for the option.
- 02: internal/agent/loop.go (snapshot fields + freeze/append + overflow
  check), internal/agent/loop_snapshot.go (new, C3 methods).
- 03: internal/agent/loop.go hook-lane guards ONLY (transforms/PII/vision
  once-per-turn), internal/agent/loop.go cloneMessagesForTransform region.
  03 dispatches strictly AFTER 02 (same file, sequential waves).

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-frozen-option.md | leaf | none | 40K | A |
| 02 | 02-turn-snapshot.md | leaf | 01 | 70K | B (after 01) |
| 03 | 03-frozen-lanes.md | leaf | 02 | 60K | C (after 02) |

## Dispatch Protocol

1. Wave A: 01-frozen-option.md (file-disjoint from everything else in the
   tree at this point). Review: gate TestFirewallFrozenBypass GREEN +
   `go build ./internal/llm/` + flagoff untouched. Commit.
2. Wave B: 02-turn-snapshot.md. Review: TestTurnPrefixByteStable +
   TestOverflowFallbackRerender GREEN; `go test -p 2 ./internal/agent/`
   (declare ~130s; gate exception). Commit.
3. Wave C: 03-frozen-lanes.md. Review: TestLanesFrozenAfterIteration1
   GREEN; full package. Commit. Report COMPLETE to root.

## Review Checklist

- [ ] Contracts C2/C3 exact; chatOptions.frozenPrompt default false
- [ ] Flag-off: append_only disabled => byte-identical requests
      (flagoff_test.go stays GREEN)
- [ ] boundOversizedSystemMessages still runs under bypass (safety)
- [ ] No gate-test edits; no new unit test files; loop.go hunks minimal
- [ ] reasoning strip semantics unchanged (strip happens at append, not render)

## Coding Conventions

Verbatim from ../master.md Coding Conventions.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R1 | avoid compaction... low/no resolution loss | append-only prompt (ObsDrop 98-99% reuse baseline) | TestTurnPrefixByteStable |
| F3/F4/F5 | root Test Gate | 02 T2-T3, 01 T1, 03 T1 | e2e suite |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-frozen-option | VALIDATED | 1 | landed in fcb557581 (combined with 02-02 per wire-then-land); pins green |
| 02-turn-snapshot | VALIDATED | 1 | landed in fcb557581; orchestrator dropped production-unused exported probe (deadcode) |
| 03-frozen-lanes | VALIDATED | 1 | d1490704d; orchestrator review caught hook-prepend unmasked-tail bug -> snapshot-tail append per leaf 02-02 checklist |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-frozen-option | 10m | 40 | low | none |
| 02-turn-snapshot | 25m | 100 | full | `go test -p 2 ./internal/agent/` ~130s |
| 03-frozen-lanes | 25m | 100 | full | same |

Dispatch policy per root master.md.

## Integration Test Plan

Root Integration Test Plan commands scoped to internal/agent/ +
internal/llm/ + the e2e suite rows F3-F5; flagoff GREEN.

## Test Gate

Root matrix rows F3, F4, F5. Delta log: (empty).

## Frozen Documents

Leaf docs freeze at dispatch; corrections ride dispatch context.

## Notes

- The frozen snapshot is per-TURN state: cleared at turn start and at turn
  end (no cross-turn reuse — next turn re-renders from scratch with fresh
  memory injection).
- Prefill retry stash (loop.go:6095-6101) appends a transient assistant
  message — under frozen mode it still appends (append-only is fine); the
  hook-message PREPEND lane (loop.go:6113-6153) is the one lane 03 must
  convert to first-iteration-only or snapshot-prepend-with-hash-update;
  its recommendation: run once at freeze time (iteration 1), appended into
  the snapshot in position.
- memory snapshot freezing (FreezeMemorySnapshot, conversation.go:1118)
  already exists and is default-on — reference it, do not duplicate it.
