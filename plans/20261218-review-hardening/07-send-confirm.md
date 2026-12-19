# Leaf 07: Send Message Confirmation - Implementation Leaf

> **For the implementing agent:** Implement with TDD against gate G-SEC F5.
> Do NOT commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding E — outbound messaging approval gate.
- **Dependencies:** G-SEC (TESTS_VALIDATED)
- **Estimated Context:** 35K
- **Budget:** wall 12m | tool calls 45 | thinking low — seed + migration bump
- **Concurrency Group:** D

## Goal

Seed row internal/security/seed_rules.go:70: `send_message`
RequiresConfirmation true. Because seeds are immutable-flagged rows for
some classes, check the existing seed-upgrade path (how prior risk bumps
were migrated — grep seed migration/upsert logic in internal/security
store init); follow that exact mechanism so EXISTING databases update, not
just fresh installs. Risk level stays Medium (High would double-prompt
against install_package precedent — keep Medium+confirm, matching
file_delete's pattern :63). Docs row if seed table is documented
(docs/reference or AGENTS routing docs — check).

## Verified Anchors

- internal/security/seed_rules.go:63-74 (file_delete/install precedents)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- updated seed: send_message {RiskMedium, RequiresConfirmation:true}

### What This Leaf Consumes

- existing engine confirmation flow (engine.go:757-761 threshold)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | seed change + existing-db update path | internal/security/seed_rules.go (+store init if needed) | `go test ./internal/security -run 'TestSeedSendConfirmation|TestSeed' -count=1` | was RED | GREEN | upgrade case covered |

## Self-Verification Checklist

- [ ] Fresh + existing-db both end confirmed
- [ ] Existing seed tests green; fmt/lint

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Migration mechanism:** [how existing rows update]

## Review Checklist (For Review Agent)

- [ ] No unrelated seed rows churned
- [ ] APPROVED or gaps
