# Leaf 05: Audit Chain Retention - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (G-DUR F4) exist — make them pass. Do NOT weaken tests. Do NOT commit.
> No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding H — bounded audit_log_chain growth without breaking
  hash-chain verification.
- **Dependencies:** G-DUR (TESTS_VALIDATED)
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 80 | thinking full — retention policy edges
- **Concurrency Group:** C

## Goal

The auditlog store is INSERT-only (chain.go VerifyChain walks by seq; a
DELETE in the middle breaks link-hash continuity by construction).
Correct prune design: PRUNE-FROM-HEAD-RESTART.

1. New method `Store.Prune(ctx, policy RetentionPolicy) (PruneReport, error)`
   (internal/auditlog/store.go): delete rows older than MaxAge AND beyond
   KeepLast N (dual policy, config `auditlog.retention_days` default 90 +
   `auditlog.keep_last` default 10000; before deleting, append a
   checkpoint record: {type:"chain_checkpoint", seq_at, head_hash,
   count_pruned} that becomes the new chain anchor (prev_hash of the next
   append references it — keep VerifyChain walking the LIVE rows and
   validating the checkpoint bridge).
2. VerifyChain update: recognize a checkpoint head — chain is valid if
   live rows link to the checkpoint's recorded head_hash (one-link bridge),
   not the original genesis. Do NOT weaken tamper detection: any mismatch
   still fails.
3. ExportDigest/AnchorJob (anchor.go): unchanged semantics — digest now
   covers live head; add checkpoint inclusion in digest payload.
4. Background loop: reuse the metrics retention pattern (spill_retention
   style daily loop) started in daemon wiring; nil-safe when disabled
   (retention_days<=0 = never prune).

## Context

- internal/auditlog/{store.go,chain.go,canonical.go,anchor.go} + tests
  (TestAppend_ChainsSeqAndHashes, TestVerifyChain_DetectsTamperAndLinkBreak)
- Config schema: auditlog section (grep; create if absent, HOT-file rules)

## Verified Anchors

- store.go:31 — DELETE-blocking note ("deferred open question" may have
  landed since the audit — re-check before writing the trigger workaround)
- chain.go:26,60 — VerifyChain walk

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `Prune(ctx, RetentionPolicy{MaxAge, KeepLast}) (PruneReport, error)`,
  checkpoint record type, status not required.

### What This Leaf Consumes

- existing canonical JSON hashing (checkpoint rows use the same hashing)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Prune + checkpoint + VerifyChain bridge | internal/auditlog/*.go + schema | `go test ./internal/auditlog -run 'TestAuditRetention|TestVerifyChain|TestAppend_Chains' -count=1` | no Prune API | GREEN | existing chain tests unmodified+green |
| T2 | daily loop + config | internal/daemon wiring + schema.go | same | — | GREEN | disabled default-safe |

## Self-Verification Checklist

- [ ] Tamper detection still fails on edited survivors (add one assert if
      gate didn't pin it)
- [ ] Prune is idempotent; zero rows deleted when policy says keep-all
- [ ] fmt/lint; full internal/auditlog package green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Open-question status:** did store.go:31 trigger question land?

## Review Checklist (For Review Agent)

- [ ] Bridge logic cannot mask a break (try one adversarial case in review)
- [ ] APPROVED or gaps
