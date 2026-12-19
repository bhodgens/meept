# Leaf 16: Transport Context Propagation - Implementation Leaf

> **For the implementing agent:** Implement with TDD. This is a
> behavior-PRESERVING refactor: existing suites are the gate; add
> propagation pins. Do NOT commit. No read_file — search_files/cat.
> Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding O1 — internal/transport is ctx-thin (audit: 3
  ctx-taking funcs across 97 exported; only client.go/http_client.go/
  rpc_adapter.go mention ctx).
- **Dependencies:** none (transport files owned exclusively here)
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 130 | thinking full — parity-critical
- **Concurrency Group:** G2

## Goal

Thread context.Context through internal/transport's request/response
paths WITHOUT changing behavior:
1. Audit live shape first: list exported funcs, mark which create
   connections, block on IO, or spawn goroutines (the ctx-worthy ones).
2. Add ctx params to exported funcs lacking it; internal/transport
   consumers (internal/rpc proxy, comm) pass theirs — consumer call-site
   updates stay in transport + direct importers only (grep importers;
   the audit says sdk/ and menubar hit HTTP not this Go pkg — verify).
3. Goroutine spawns inside transport get ctx roots (replace
   context.Background() sites in-package).
4. Breaking-change rule: exported signature changes = report as
   BREAKING list for orchestrator review BEFORE commit; prefer additive
   (WithCtx options or new ctx variants + deprecation comments) when any
   external consumer exists in-repo; sdk/dart + TUI are out-of-Go — fine.
5. No lint config changes here (leaf 17).

## Verified Anchors

- internal/transport/{client.go,http_client.go,rpc_adapter.go} ctx sites;
  package files (count via `grep -l func internal/transport/*.go`)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- ctx-aware exported surface (list in report; orchestrator reviews
  breaking deltas)

### What This Leaf Consumes

- existing dial/read/write internals

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | inventory + ctx threading (additive-first) | internal/transport/*.go | `go test ./internal/transport -count=1` (declared bounded) | n/a | GREEN + same tests as before | |
| T2 | cancellation pin tests (ctx cancel mid-request returns promptly) | new *_test.go | `-run TestCancel` | — | GREEN | |

## Self-Verification Checklist

- [ ] tests/context_propagation_test.go green; consumer packages compile
- [ ] BREAKING list accurate (or empty)
- [ ] fmt/lint; zero behavior assertions changed

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tails
3. **BREAKING exported changes:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Parity: test count/names before == after (no dropped coverage)
- [ ] APPROVED or gaps
