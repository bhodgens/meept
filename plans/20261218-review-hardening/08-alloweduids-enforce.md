# Leaf 08: AllowedUIDs Enforcement - Implementation Leaf

> **For the implementing agent:** Implement with TDD against gate G-SEC F6.
> Do NOT commit. No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** Finding F — internal/rpc AllowedUIDs rejects instead of logs.
- **Dependencies:** G-SEC (TESTS_VALIDATED)
- **Estimated Context:** 40K
- **Budget:** wall 15m | tool calls 55 | thinking full — accept-path rejection
- **Concurrency Group:** D

## Goal

server.go:176-181: when AllowedUIDs non-empty AND config
`rpc.enforce_allowed_uids` true (schema.go bool default TRUE —
non-empty list means intent; document), reject the connection at the
peercred accept stage (fail-closed: unreadable creds already reject on
unsupported platforms — same path), increment a metric
rpc.uid_rejected (metrics_live tags), keep Debug log. Empty list = today
exactly. Update the struct doc comment (remove "never rejected").
Testability: the peercred read must sit behind the same seam the existing
peercred tests fake (check acp/server test hooks); if none, extract a
`func (s *Server) checkPeerCred(conn) error` unit-testable helper.

## Verified Anchors

- internal/rpc/server.go:28-46 (peercred fail-closed precedent), :178-181

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [HI-SEC-F] enforced AllowedUIDs + rpc.uid_rejected metric name

### What This Leaf Consumes

- existing kernel peercred plumbing

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | reject at accept + metric + config | internal/rpc/server.go, schema.go, docs | `go test ./internal/rpc -run 'TestAllowedUIDs|TestPeerCred' -count=1` | was RED | GREEN | empty-list unchanged pin |

## Self-Verification Checklist

- [ ] No rejection when list empty (pin); no panic on unreadable creds
- [ ] fmt/lint; rpc package green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Deviation:** none, or list

## Review Checklist (For Review Agent)

- [ ] Reject happens BEFORE handler dispatch (no work executed)
- [ ] APPROVED or gaps
