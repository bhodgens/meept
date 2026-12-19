# Gate G-DUR: Durability + Audit Retention Tests - Test Leaf

> **For the implementing agent:** TESTS ONLY. RED for missing-implementation
> reasons. Do NOT commit. No read_file on existing source — search_files/
> cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing tests for HI-2 (degraded persistence signal / refuse
  boot) and audit chain retention (finding H).
- **Dependencies:** none
- **Estimated Context:** 30K
- **Budget:** wall 15m | tool calls 50 | thinking full
- **Concurrency Group:** W0

## Goal

Pin HI-2 and audit retention against existing package style:
internal/daemon has *_wiring_test.go patterns; internal/auditlog has
store_test.go + chain_test.go (TestAppend_ChainsSeqAndHashes).

## Verified Anchors

- internal/daemon/components.go:3495-3505 — silent memory fallback (Warn)
- internal/auditlog/store.go:20-31 — append-only, DELETE-blocking trigger
  open question
- config: schema.go session/persistence keys region (grep `Session` in
  schema.go for the owning struct)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Tests: `TestDegradedBoot_Refuses`, `TestDegradedBoot_SurfacesStatus`,
`TestAuditRetention_PruneBoundary`.

### What This Leaf Consumes

- [HI-2] `daemon.allow_in_memory` (default false), DegradedPersistence
  flag, status field `"persistence":"degraded"`
- retention (leaf 05): prune by age+count dual policy preserving chain
  head anchor digest (ExportDigest/anchor.go must keep verifying)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | SQLite init error + allow_in_memory=false -> boot returns error naming the failure | Create: internal/daemon/degraded_boot_gate_test.go | `go test ./internal/daemon -run TestDegradedBoot_Refuses -count=1` | undefined flag | later | Given forced-open-fail path; When build components; Then error, no memory fallback |
| T2 | allow_in_memory=true -> boots, status JSON has persistence=degraded | same | `-run TestDegradedBoot_SurfacesStatus` | field absent | later | Given flag set; Then status payload degraded |
| T3 | audit prune: rows older than retention AND beyond count cap removed; chain VerifyChain still passes on survivor set + head digest anchored | Create: internal/auditlog/retention_gate_test.go | `go test ./internal/auditlog -run TestAuditRetention -count=1` | no prune API today | later | Given 100 rows mixed ages; When prune(max_age 0s? use tiny window, keep N=10); Then 10 newest remain, VerifyChain ok |

## Self-Verification Checklist

- [ ] Three pinned names; only *_test.go created
- [ ] T3 asserts VerifyChain on PRUNED set (retention must not be
      silent-tamper — this distinguishes prune from breakage)
- [ ] No skips; write once

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** FAIL lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Tests pin HI-2 exactly; prune/chain-preservation semantics correct
- [ ] APPROVED or gaps
