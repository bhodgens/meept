# Leaf 11: Publish compress.saved + Docs Corrections - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate test
> from 00T-gate-wiring exists — make F8 (compress + docs half) green. Do
> NOT weaken gate tests. Do NOT commit. Explore with search_files/terminal
> cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** C5 item 4 — publish the bus topic the metrics collector
  already listens to, plus docs/reference corrections found by the audit.
- **Dependencies:** T-G4 (TESTS_VALIDATED)
- **Estimated Context:** 35K
- **Budget:** wall 15m | tool calls 50 | thinking low — topic publish + doc edits
- **Concurrency Group:** D

## Goal

Two closes:

1. The collector listens on bus topic `compress.saved`
   (internal/metrics/collector.go:262) and emits `compression.tokens_saved`
   (:320) — no publisher exists. Where the agent loop reads
   contextFirewall stats (internal/agent/loop.go:4555-4561 region exposes
   CompressionTokensSaved), publish once per turn-end (not per message) on
   the typed topic pattern (internal/bus/topic.go PublishT) payload
   `{"tokens_saved":N,"session_id":S}` — key names pinned by C5 and read by
   collector.go; verify its field parsing before writing.
2. docs/reference/metrics.md corrections (audit: documents non-existent
   tables `tool_executions`/`llm_requests` at :42-44, a config key
   `enable_cost_tracking` with zero repo hits (:34), metric name
   `tokens_by_agent` absent (:124)); docs/reference/logging.md shows JSON
   handler as default while code defaults TextHandler (daemon.go:231) and
   omits trace_id/turn_id fields. Edit ONLY the false claims; keep doc
   structure; cross-check every replacement claim with grep before writing
   it into the doc (pitfall-21).

## Context

- internal/metrics/collector.go:262,315-321 — listener payload expectations
- internal/agent/loop.go:4555-4561 — stats source (file also edited by
  leaf 08 — serialize AFTER 08 REVIEWED if the hunks overlap; orchestrator
  checks diff)
- internal/bus/topic.go — PublishT/SubscribeT generic topics

## Verified Anchors

- internal/metrics/collector.go:262 — `case "compress.saved":`
- internal/agent/loop.go:4555-4561 — compression_tokens_saved stat
- docs/reference/metrics.md:34,42-44,124 — false claims (audit-verified)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [C5] topic `compress.saved` published with pinned payload.

### What This Leaf Consumes

- bus PublishT (existing)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | publish at turn end when tokensSaved > 0 and bus wired (nil bus = skip) | Modify: internal/agent/loop.go (turn-terminal site) | `go test ./internal/agent -run TestCompressSavedPublished -count=1` | topic unpublished | gate GREEN | Given stats w/ saved=100 + test bus subscriber; When turn ends; Then payload keys match collector parse |
| T2 | metrics.md corrections | Modify: docs/reference/metrics.md | grep each new claim resolves | — | doc true | Given tool_executions line; After edit; Then only real tables named |
| T3 | logging.md corrections | Modify: docs/reference/logging.md | same | — | doc true | Handler default + trace_id/turn_id fields stated |

## Self-Verification Checklist

- [ ] Publisher key names match collector.go parsing EXACTLY (read it first)
- [ ] No publish flood: once per turn, zero-value suppressed
- [ ] Doc edits contain zero grep-failing claims
- [ ] fmt/lint + agent package tests green

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Payload contract round-trips (collector metric row appears in test)
- [ ] Doc diff touches only the four flagged claims
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
