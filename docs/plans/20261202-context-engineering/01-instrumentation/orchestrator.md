# Cache Instrumentation — Branch Orchestrator

> **For the executing agent:** You are the orchestrator for this branch node.
> Dispatch implementation agents, review in-session, re-dispatch if
> incomplete, track completion. Do NOT implement code yourself.
> Skill: `hierarchical-plan-execution`. Root: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 2 leaves (01-cache-stats.md, 02-live-surface.md)
- **Scope:** M0 cache instrumentation — per-call cached/creation/output
  token capture verified end-to-end, per-session stats + break detector
  helpers (C1), and a live metrics surface for hit rate.

## Goal

Every later branch judges itself against cache-hit telemetry (root R1/R2:
verify optimizations by hit rate, not token counts). Today the columns
exist (`llm_calls.tokens_cached` internal/metrics/store.go:271,
`cache_creation_tokens` :273) and OpenAI-compatible + Anthropic parsing
fills `TokenUsage.CachedTokens/CacheCreationTokens` (models.go:168-175;
client.go:2899-2902; anthropic.go:1610) — this branch verifies the parse
paths cover streaming + non-streaming on both clients, adds the C1 store
helpers, and exposes per-session hit rate on the existing metrics live
surface.

## Architecture

C1 helpers are pure SQL over existing columns (no migration). Gap
verification is read-only first: grep every `TokenUsage{` construction in
client.go/anthropic.go and confirm CachedTokens/CacheCreationTokens are
filled on each path (streaming final-chunk usage, non-streaming parse,
codex client). Any gap found becomes the leaf's second task. The live
surface extends the existing metrics HTTP handler; no new bus topics.

## Interface Contracts

### C1: Cache telemetry read helpers

Verbatim from ../master.md C1. Owner: 01-cache-stats.md. Consumers: 03
branch (C4 inputs), 06 branch (verify_via), 02-live-surface.md.

Child Index note: the streaming-path parse verification MUST also cover
`chunk.Usage.PromptTokensDetails.CachedTokens` (client.go:3815 region)
and the codex client's usage extraction — grep `CachedTokens` across
internal/llm/ and enumerate every site; each site names its test evidence.

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-cache-stats.md | leaf | none | 60K | A |
| 02 | 02-live-surface.md | leaf | 01 | 40K | B |

## Dispatch Protocol

1. Wave A: dispatch 01-cache-stats.md. Gate tests already exist RED
   (root 00T telemetry_test.go: TestTelemetryTokensRecorded,
   TestSessionCacheStats, TestDetectCacheBreak). Brief: make them pass;
   do NOT edit gate tests.
2. Review in-session (run the three named tests + `go build ./internal/metrics/ ./internal/llm/`); stage exact paths; commit; status REVIEWED.
3. Wave B: dispatch 02-live-surface.md. Review same way (its verification
   is an RPC/HTTP smoke in the e2e suite? No — its e2e evidence is covered
   by TestTelemetryTokensRecorded; live surface asserts via unit pin in an
   EXISTING handler test file + go vet).
4. Report COMPLETE to root.

## Review Checklist

- [ ] Both leaves' tasks implemented; gate tests untouched
- [ ] C1 signatures exact (names, types, receiver on *Store)
- [ ] Parse-gap report present (site list + fill evidence per site)
- [ ] No new migration needed (columns exist); if a leaf added one, STOP
      and escalate — that contradicts the inventory
- [ ] No new unit test files (assertions in existing _test.go only)

## Coding Conventions

Verbatim from ../master.md Coding Conventions.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R1 | avoid compaction... most optimal | C1 helpers = the measurement base | TestSessionCacheStats, TestDetectCacheBreak |
| F1/F2 | root Test Gate | 01-cache-stats T1-T3 | telemetry_test.go |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-cache-stats | VALIDATED | 1 | 66ade4d6e: C1 helpers + cache_creation_tokens parse closure; F1/F2 GREEN in-session; orchestrator fixed missing db tags on CacheStats |
| 02-live-surface | VALIDATED | 1 | db71c2139: ?session= cache block; orchestrator review fixed dead production chain (wrapper+ReadOnlyStore lacked SessionCacheStats) |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-cache-stats | 15m | 60 | full | none |
| 02-live-surface | 15m | 50 | low | none |

Dispatch policy: per root master.md (stall watchdog, steer 1.5x, audit 2x).

## Integration Test Plan

`go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run
TestTelemetryTokensRecorded|TestSessionCacheStats|TestDetectCacheBreak
-count=1` green; `go build ./...` clean; branch COMPLETE reported to root.

## Test Gate

Branch rows live in ../master.md Test Gate (F1, F2). Branch-local deltas:
none expected. Delta log: (empty).

## Frozen Documents

Leaf docs freeze at dispatch; corrections ride dispatch context.

## Notes

- metrics.db is opened by the daemon once (token-cache coordinator
  receives the real store — context-reduction feature map P2); helpers
  must not open a second handle in production paths (tests may).
- SessionID is "" on unknown-session calls (LLMCallRecord field comment,
  store.go:859 region) — helpers treat "" as "no session", ok=false.
