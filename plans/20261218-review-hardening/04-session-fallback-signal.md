# Leaf 04: Session Fallback Degraded Signal - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (G-DUR F3) exist — make them pass. Do NOT weaken tests. Do NOT commit.
> No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** HI-2 — refuse or loudly signal in-memory session fallback.
- **Dependencies:** G-DUR (TESTS_VALIDATED)
- **Estimated Context:** 50K
- **Budget:** wall 20m | tool calls 80 | thinking low — mechanical per HI-2
- **Concurrency Group:** C

## Goal

MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts.
At internal/daemon/components.go:3495-3505: when NewSQLiteStore fails,
read config `daemon.allow_in_memory` (schema.go bool default false):
false -> return the error (boot fails, message names the failed path +
fix); true -> set Components.DegradedPersistence=true, log ERROR (not
Warn), and surface `"persistence": "degraded"` in the status RPC +
GET /api/v1/status payload (find the existing status struct; add the
field). Same treatment for the memory DualStore local.db failure path if
it has an analogous silent fallback (grep nearby NewMemory/MemoryStore
uses in components.go; note findings in report).

## Context

- internal/daemon/components.go:3490-3505 — session store wiring
- internal/rpc + internal/comm/http status surfaces (server.go:682 region
  assembles status)

## Verified Anchors

- components.go:3499-3501 — the Warn-only fallback (audit-verified)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [HI-2] `daemon.allow_in_memory`, DegradedPersistence field, status key

### What This Leaf Consumes

- existing boot error-propagation path (daemon.go Run returns build errors)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | refuse path + flag + status field | internal/daemon/components.go, internal/config/schema.go, status surfaces, docs row | `go test ./internal/daemon -run TestDegradedBoot -count=1` + `-run TestStatus` rpc/http pkg if touched | was RED | GREEN | |

## Self-Verification Checklist

- [ ] Default false breaks boot on forced SQLite failure (T1 case)
- [ ] degraded status visible WITHOUT setting the flag off (flag + status
      both asserted)
- [ ] fmt/lint; daemon package tests green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Other silent fallbacks found:** [none / list]

## Review Checklist (For Review Agent)

- [ ] No other boot path can degrade to memory silently (spot-check report)
- [ ] APPROVED or gaps
