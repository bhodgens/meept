---
title: Auditlog
---

# Auditlog

## Overview
Hash-chained record of tool-gate decisions (allow/deny/confirm) written by
the security engine. Retention now prunes old rows safely.

## Retention (leaf 05, finding H)
Config section `auditlog` in `internal/config/schema.go`:

- `retention_days` (default 90): rows older than this are prune-eligible.
- `keep_last` (default 10000): this many newest rows always survive.

A row is deleted only when BOTH policies agree (older than
`retention_days` AND beyond the newest `keep_last`). `retention_days <= 0`
disables pruning (the daemon loop still runs, cheap no-op).

`Store.Prune(ctx, RetentionPolicy)` (internal/auditlog/prune.go) performs
one sweep and returns a `PruneReport` (deleted count, boundary seq/hash).
Before deleting, it writes a `chain_checkpoint` anchor record
(`seq_at`, `head_hash`, `count_pruned`, `floor_after` — the lowest
surviving original seq, the pin VerifyChain uses; payload hashed via the
same CanonicalJSON/HashRecord path as normal rows) so `VerifyChain`
pruned tail: verification resumes from the checkpoint hash instead of
reporting the missing head as tampering. A post-prune tamper inside kept
rows still fails at the exact seq.

The daemon starts a daily `RetentionLoop` against the shared tool-gate
audit store at startup (daemon.go, same async pattern as the spill
sweep). Degraded (nil) stores return immediately.

## Related
- e2e oracle: e2e/suites/harden-durability/retention_gate_test.go
- Unit tests: internal/auditlog/*_test.go
