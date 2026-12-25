# Live Acceptance (n8n CT 164) - Implementation Leaf

> **For the executing agent:** PARKED LEAF. Do not dispatch until the root
> tracking table shows every other leaf REVIEWED AND the ops tree
> `~/plans/n8n-lxc/master.md` integration test plan reads green with
> CT_IP filled in its C1 contract. Owner-gated ops steps run in the
> orchestrator session. Do NOT commit code; config-tier edits are user-
> tier files (outside git) — record them in the completion report.

## Meta

- **Parent:** ../master.md
- **Scope:** stand up instance-side config, replace placeholders, run the
  live matrix, prove fail-open and one-affirmation end to end.
- **Dependencies:** ALL leaves
- **Estimated Context:** 45K
- **Budget:** wall 45m | tool calls 120 | thinking full
- **Budget exceptions:** CT boot + publish activation polls are bounded
  waits (poll to deadline, never blind sleep)
- **Concurrency Group:** parked

## Goal

Convert the fake-proven engine into a live-proven capability, closing R1-R6
against the real n8n 2.x on bastion CT 164.

## Context

- Instance URL from ops tree C1: `http://<CT_IP>:5678`; MCP endpoint
  `/mcp-server/http`; GUI creds from ops leaf 04 (C3 of that tree —
  never paste into chat or files; owner supplies token via secrets store).
- Version check first: Settings > about or `GET /healthz` info; record
  exact version — everything below is version-contingent (2.33 per-client
  consent UI, 2.50 publicationStatus, 3.7 availableInMCP filter).

## Verified Anchors

- ~/plans/n8n-lxc/master.md C1 (contract values; CT_IP filled at its leaf 02)
- this tree master Notes (fat-credential warning re gala leaf 06)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Filled placeholders + a findings table appended to this document (the
  live-vs-fake contract delta list — the tree's durable payoff).

### What This Leaf Consumes

- [C2][C9][C10]; ops-tree GUI_LOGIN (human-in-the-loop steps only).

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | instance hardening | n8n UI/env (owner-gated) | see cells | - | member user `meept-promoter` created; N8N_BLOCKED_NODES env set (executeCommand + file nodes); CT restarted | |
| T2 | actuator connection | user-tier config + secrets store | `meept n8n status` | not configured | enabled, breaker closed, tools/list reachable | |
| T3 | agent connection | ~/.meept/mcp_servers.json5 replace placeholder URL; daemon restart (owner-gated) | daemon log `registered tool name=n8n.` lines | - | ONLY search/read/execute tools registered; builder tool names ABSENT | R4 |
| T4 | live promotion | n8n instance | `meept plans list` + approve + n8n UI check | - | one submitted promote proposal -> preview sections real (creds, egress, trace) -> ONE approve -> published with triggers active -> registry row | R3 |
| T5 | round trip | n8n workflow + bot | workflow with final node POST /api/v1/webhooks/<bot> | - | daemon log shows webhook trigger bot=... ; C10 fields arrive in prompt | R5 |
| T6 | fail-open live | - | stop n8n (`pct stop 164`), exercise: agent n8n tool call, pending preview tick, approve publish; start it back | - | agent: fast error result, turn continues; preview: skip+one log; publish: approved-unapplied; after restart: user retry succeeds | R1+R2 |
| T7 | contract delta table | this doc | - | - | every fake assumption that broke live, listed (e.g. SSE framing, field names) + follow-up issues filed | |

## Self-Verification Checklist

- [ ] nothing secret in files/commit (token via secrets store, GUI creds not pasted)
- [ ] gala's broad connection (ops leaf 06) still separate from both meept connections
- [ ] revoke-all dry-run tested (one workflow unpublishes, registry updated), re-publish after
- [ ] findings table written before reporting COMPLETE

**DO NOT COMMIT** code. Orchestrator records user-tier changes in the
tracking notes.

## Completion Report Format

1. State touched (instance config, user-tier files) 2. Cell outputs 3. Deltas + issues filed

## Review Checklist (For Review Agent)

- [ ] R1-R6 each have a named passing cell above
- [ ] blocked-nodes enforcement PROVEN (an SDK create with executeCommand
      actually refused/blocked live, not just fake)
- [ ] drift: manual editor change to the promoted workflow -> next drift
      cycle marks it (then restore)

## Notes

- If MCP per-client consent UI missing (version < 2.33): fallback = API
  key path (instance-level MCP accepts Bearer personal token —
  documented); scopes then cannot differ per client -> R4 degrades to
  allowlist-convention-only; FILE THE ISSUE, note the risk acceptance to
  the owner explicitly, do not silently ship.
