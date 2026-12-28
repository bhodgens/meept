# Live Acceptance (real n8n instance) - Implementation Leaf

> **For the executing agent:** Do not dispatch until the root tracking
> table shows every other leaf REVIEWED. Owner-gated steps run in the
> orchestrator session. Do NOT commit code; config-tier edits are user-
> tier files (outside git) — record them in the completion report.
> This leaf is ENVIRONMENT-NEUTRAL: it states capabilities and
> verifiable outcomes, never a specific host, hypervisor, or shell
> route. Where a step needs operator-side action (stopping a service,
> creating a user), it names the requirement and lets the environment
> supply the mechanism.

## Meta

- **Parent:** ../master.md
- **Scope:** point the engine at a real n8n instance, run the live
  matrix, prove fail-open and one-affirmation end to end.
- **Dependencies:** ALL leaves
- **Estimated Context:** 45K
- **Budget:** wall 45m | tool calls 120 | thinking full
- **Budget exceptions:** instance boot/restart waits are bounded polls
  (poll to deadline, never blind sleep)
- **Concurrency Group:** on demand

## Inputs (fill from YOUR environment — nothing here ships in the repo)

```
N8N_URL        = http://<your-n8n-host>:<port>   # any reachable instance
ADMIN_ACCESS   = an n8n owner/admin session for setup steps (GUI or API)
PROMOTER_TOKEN = API key for the dedicated member user (T1 creates it)
SERVICE_STOP   = the mechanism that pauses the n8n service in your
                 environment (service mgr, container stop, VM stop,
                 or a firewall block — anything that yields real
                 connection failures)
DAEMON_API_KEY = the meept dev/production key for webhook callbacks
```

Prerequisite (any means): n8n >= 2.12 (Workflow SDK MCP tools). Feature
contingencies verified IN-CASE, not assumed: per-client consent UI
(>=2.33), publicationStatus (>=2.50), availableInMCP search filter
(>=3.7.0). Record the exact version at T0; it belongs in the findings
table, never in repo files.

## Goal

Convert the fake-proven engine into a live-proven capability, closing
R1-R6 against a real n8n instance.

## Verified Anchors

- this tree master.md C2/C9/C10 + Notes (sandbox user, fat-credential warning)
- docs/workflows/n8n-promotion.md (subsystem map + security model the
  cells verify against)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- A findings table appended to this document (the live-vs-fake contract
  delta list — the tree's durable payoff), plus the recorded instance
  version.

### What This Leaf Consumes

- [C2][C9][C10]; the Inputs block above.

## Tasks

| Task ID | Objective | Files | Verify | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|--------|------------|------------|-----------------|
| T0 | record facts | findings table | `GET {N8N_URL}/healthz` + version via admin session or the MCP handshake | instance unreachable | healthz ok; exact version recorded IN THE FINDINGS TABLE ONLY | Given inputs filled; When probed; Then version + feature-flag presence documented |
| T1 | instance hardening | n8n admin surface (owner-gated) | see cells | - | member user `meept-promoter` exists; blocked-node policy set (Execute Command + local file nodes) via the instance's own mechanism; only deliberately-seeded credentials live in its project | |
| T2 | actuator connection | user-tier `~/.meept/meept.json5` [n8n] block + token file | `meept n8n status` | not configured | enabled, breaker closed, tools/list reachable | |
| T3 | agent connection | user-tier `~/.meept/mcp_servers.json5`: set url to {N8N_URL}/mcp-server/http, enabled true; daemon restart (owner-gated) | daemon log `registered tool name=n8n.` lines | - | ONLY search/read/execute tools registered; builder tool names ABSENT | R4 |
| T4 | live promotion | n8n instance | `meept plans list` + approve + instance check | - | one promote plan -> preview sections real (creds, egress, trace) -> ONE approve -> published with triggers active -> registry row | R3 |
| T5 | round trip | n8n workflow + bot | workflow with final node POST {DAEMON_URL}/api/v1/webhooks/<bot-id> with the C10 envelope + bearer key | - | daemon log shows webhook trigger bot=... ; C10 fields arrive in prompt | R5. NOTE: DAEMON_URL must be reachable FROM the n8n host; a loopback-only daemon bind requires either co-location or an operator-chosen exposure — record which topology was used |
| T6 | fail-open live | - | pause the n8n service via SERVICE_STOP; exercise: agent n8n tool call, pending preview tick, approve during outage; restore service | - | agent: fast error result, turn continues; preview: skip + one episode log; publish: approved-unapplied (never failed); after restore: recovery sweep or user retry lands it | R1+R2 |
| T7 | contract delta table | this doc | - | - | every fake assumption that differed live, listed + follow-up issues filed | |

## Self-Verification Checklist

- [ ] nothing secret in files/commit (tokens via secrets store/files with
      paths reported; admin creds never pasted anywhere)
- [ ] no environment-specific host/path/commands written into repo files
      (this leaf's Inputs block is a template; filled values live ONLY in
      the user-tier config + your session)
- [ ] the broad/admin connection stays separate from both meept connections
- [ ] revoke-all dry-run tested (one workflow unpublishes, registry
      updated), re-publish after
- [ ] findings table written before reporting COMPLETE

**DO NOT COMMIT** code. Orchestrator records user-tier changes in the
tracking notes.

## Completion Report Format

1. State touched (instance config, user-tier files) 2. Cell outputs
3. Deltas + issues filed

## Review Checklist (For Review Agent)

- [ ] R1-R6 each have a named passing cell above
- [ ] blocked-node enforcement PROVEN (a promotion containing an
      execute-command node actually refused/blocked live, not just fake)
- [ ] drift: manual editor change to the promoted workflow -> next drift
      cycle marks it (then restore)
- [ ] report contains zero environment leakage (no hostname, no ssh, no
      hypervisor commands in any committed/repo artifact)

## Notes

- If the instance predates per-client consent (version < 2.33): the MCP
  connection is a personal token; scopes cannot differ per client -> R4
  relies on the catalog `denied_tools` engine enforcement (already code-
  level since a3255bdc2) — FILE the version note, do not silently ship.
- Execution log 2026-12-27/28 (first live run, single operator lab):
  T0-T4 + T5-out + T5-in-handoff passed; findings: `$workflow.versionId`
  resolves null at runtime (C10 version field needs another source);
  real n8n matched the fake on all six modeled traps; phantom-approved
  precondition bug found + fixed (approved-family allow-set); topology
  note — n8n POSTs to 127.0.0.1 land in the instance's own netns.
