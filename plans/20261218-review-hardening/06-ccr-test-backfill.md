# Leaf 06: CCR Store Test Backfill - Implementation Leaf

> **For the implementing agent:** Write tests for EXISTING behavior. These
> must be GREEN against current code. Vacuity rule: after each test,
> prove activation — temporarily comment/break the behavior under test (or
> run the documented adversarial variant), confirm the test FAILS, restore,
> confirm GREEN. Record both runs in the report. Do NOT commit. No
> read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding I — internal/compress/ccr_store_sqlite.go has zero
  test call sites (audit grep: 'NewCCRStore' in *_test.go = none).
- **Dependencies:** none (test-backfill: exempt from RED gate rule;
  master Test Gate names this substitute verification)
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 70 | thinking full — activation proofs
- **Concurrency Group:** C

## Goal

Cover the CCR (compressed-content retrieval) SQLite store's real
semantics per its code: NewCCRStore open/migrate, Store with expires_at,
periodicCleanup TTL sweep (internal/compress/ccr_store_sqlite.go:124),
Retrieve unexpired-only (:215-229), plus concurrency (store used from
agent loop paths) and reopen-persistence (close/reopen rows survive).
One file: internal/compress/ccr_store_sqlite_test.go.

## Verified Anchors

- internal/compress/ccr_store_sqlite.go:31-45 — schema (expires_at)
- :124 — periodicCleanup; :215-229 — Retrieve expiry filter
- daemon.go:2130-2132 — wiring site (real DB path, compression.db)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Nothing public — coverage only. If tests reveal a real defect, report it;
the orchestrator files an issue (do NOT fix production code in this leaf).

### What This Leaf Consumes

- existing exported store API only

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | round-trip + reopen persistence | Create: internal/compress/ccr_store_sqlite_test.go | `go test ./internal/compress -run TestCCR -count=1` | n/a (backfill) | GREEN | |
| T2 | TTL: expired excluded, cleanup deletes, unexpired kept | same | same | n/a | GREEN | time-injected |
| T3 | activation proofs per test (break -> RED -> restore -> GREEN) | same | documented in report | n/a | recorded | |

## Self-Verification Checklist

- [ ] All tests green; activation proof for EACH (no tautology tests)
- [ ] No production file modified; no defect hidden (report any)
- [ ] fmt/lint

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Activation proofs:** per test, the broken-run failure line
3. **Defects found:** [none / list for issue filing]

## Review Checklist (For Review Agent)

- [ ] Proofs real (failure lines shown, not claimed)
- [ ] APPROVED or gaps
