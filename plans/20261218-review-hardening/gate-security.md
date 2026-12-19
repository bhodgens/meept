# Gate G-SEC: Enforcement Gap Tests - Test Leaf

> **For the implementing agent:** TESTS ONLY. RED where enforcement is
> missing today; GREEN-with-assertion where the fix is a seed/config bump
> (say which in report). Do NOT commit. No read_file — search_files/cat.
> Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Failing tests for findings E (send_message confirmation),
  F (AllowedUIDs enforcement), G (injection quarantine beyond warn-only).
- **Dependencies:** none
- **Estimated Context:** 35K
- **Budget:** wall 20m | tool calls 60 | thinking full
- **Concurrency Group:** W0

## Goal

Pin three security enforcement behaviors in their packages:
internal/security (seed table), internal/rpc (server accept path),
internal/agent (orchestrator injection hook site).

## Verified Anchors

- internal/security/seed_rules.go:70 — send_message RequiresConfirmation:false
- internal/rpc/server.go:176-181 — AllowedUIDs "logged but never rejected"
  doc admits the gap
- internal/agent/orchestrator.go — DetectInjection warn-only (audit cited
  :188-199 region)

## Interface Contracts (From Parent)

### What This Leaf Exposes

Tests: `TestSeedSendConfirmation`, `TestAllowedUIDs_Rejects`,
`TestInjectionQuarantine_HighConfidence` (+ `_WarnOnlyLow` pin for the
two-tier policy leaf 09 ships).

### What This Leaf Consumes

- leaf 07: seed bump + existing-seed migration update
- leaf 08: config rpc.allowed_uids_enforce (or reject-by-default when
  AllowedUIDs non-empty; contract decision in leaf 08, pin reject here)
- leaf 09: quarantine mode for high-confidence injection findings

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | seed row send_message has RequiresConfirmation true; engine decision for send_message = confirm | Create: internal/security/send_confirm_gate_test.go | `go test ./internal/security -run TestSeedSendConfirmation -count=1` | assertion fails today | later | Given seed load; Then row flagged |
| T2 | server rejects peer UID not in AllowedUIDs (test hook injectable fake uid) | Create: internal/rpc/allowed_uids_gate_test.go | `go test ./internal/rpc -run TestAllowedUIDs -count=1` | never rejects today | later | Given ACL [1000], peer 1001; Then connection refused + counter metric |
| T3 | high-confidence injection finding quarantined (content withheld from context, operator signoff path) under enforce mode; low-confidence warns (pin) | Create: internal/agent/injection_quarantine_gate_test.go | `go test ./internal/agent -run TestInjectionQuarantine -count=1` | warn-only today | later | Given forged-marker payload flagged high; Then not injected raw; Given medium; Then warn passthrough |

## Self-Verification Checklist

- [ ] Four pinned names; T2 uses existing peercred test hooks (search how
      acp peercred tests fake credentials)
- [ ] No production edits; only *_test.go
- [ ] RED/GREEN classification stated per test in report

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** FAIL lines + classification
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Tests fail for enforcement-absence, not harness errors
- [ ] APPROVED or gaps
