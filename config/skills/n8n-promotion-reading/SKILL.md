---
name: n8n-promotion-reading
description: "Read and act on n8n skill-to-workflow promotion plans from the operator side: what a pending promote_workflow plan shows (Preview section, promo-* Meta keys, pinned versionId), what approving does, and when the meept n8n CLI verbs (retry, retry-all, abandon, revoke-all) apply or refuse. Use when a plan in the approval list carries a promote_workflow action or promo-* Meta lines."
tags:
  - automation
  - n8n
  - operations
requires:
  - reasoning
# Deliberate asymmetry with n8n-workflows: NO requires-tools here. This
# skill guides the OPERATOR through CLI verbs (meept n8n ...), not MCP
# tools — it must stay loadable even when the n8n MCP catalog entry is
# disabled (that is exactly the outage state the skill teaches you to
# diagnose). n8n-workflows gates on n8n.search_workflows because running
# workflows is pointless without the tool.
risk_level: medium
examples:
  - "what does this promotion plan want me to approve?"
  - "the publish failed, do I retry or abandon?"
  - "n8n status says drift, what changed?"
  - "kill all the promoted workflows"
  - "why is this approved plan still not published?"
---

# n8n promotion reading

The operator-facing half of n8n promotion: a pending `promote_workflow`
plan plus five CLI verbs (`meept n8n status|retry <plan-id>|retry-all|
abandon <plan-id>|revoke-all`). Full subsystem detail:
`docs/workflows/n8n-promotion.md`.

## Plan anatomy

A pending promote plan is a normal plan file with extra parts:

- **Summary** (regular plan body): what the workflow will do and where it
  came from (the evolver proposal, named `evo-promote_workflow-<skill>-<seq>`).
- **`## Preview` section**, written by the preview sweeper once the dry
  run completes:
  - `### SDK code`: the n8n Workflow SDK TypeScript that will be created;
  - `### Assigned credentials`: what n8n auto-attached inside the
    promoter's sandbox project (or "none assigned");
  - `### Egress + graph scan findings`: the C6 policy scan output,
    informational here. A "WARNING: blocking findings present" line means
    publish will REFUSE this promotion until config or workflow changes;
  - the bounded dry-run trace (max 20 lines) from testing the inactive
    draft, with its execution id. The workflow was never published.
- **Meta `promo-*` keys** (machine state, stage authority):
  `promo-stage` (`none` | `created` | `tested` | `approved-unapplied` |
  `published` | `failed`), `promo-error` (which stage failed; the value
  grammar `publish:transient[:<episodeID>]` marks an outage hit after
  approval), `promo-wfid` (n8n workflow id), `promo-versionid` (the draft
  version the trace came from), `promo-execid` (dry-run execution id),
  `promo-applied` (RFC3339, set only after publish).

Stale-marker rule: after a transient failure that later succeeded,
`promo-error` keeps its old value; Meta lines are overwritten, never
deleted. Trust `promo-stage` (plus `promo-applied`), not `promo-error`,
as the truth of where a plan stands.

## Approve semantics

One affirmation (`meept plans approve <id>`) is the whole human step. It
pins the version: publish sends the `versionId` the trace was produced
from, never the current draft head. Two consequences:

- Later edits to the workflow in the n8n editor do NOT silently
  republish. The live version stops matching the approved version and the
  drift detector marks the registry row `drift`.
- Approving is idempotent: a second approve call changes nothing.

## The verbs, and when each applies

| Situation | Do |
|-----------|----|
| stage `none`/`created`, plan pending | `n8n retry <id>` runs one sweep pass now instead of waiting for the 5-minute tick |
| stage `tested`, pending approval | read `## Preview`, then `plans approve <id>`, the single affirmation |
| approved, stage `approved-unapplied`, `promo-error: publish:transient...` | n8n was down at publish time. The system already retried exactly ONCE per breaker episode automatically, and a boot/periodic recovery sweep re-drives strayed approvals even after a daemon crash — usually no action needed. If it stays parked once the instance is back: `n8n retry <id>` / `retry-all` |
| stage `failed` (terminal) | read the `## Promotion failed` section. `n8n retry <id>` REFUSES with the reason; validation, review-gate, or policy failures will fail identically every time. Fix the cause or `n8n abandon <id>` to retire |
| live workflow no longer wanted | `n8n abandon <id>` (unpublish + archive one, cancel plan) or `n8n revoke-all` (kill switch: unpublish every active registry row, per-item results, never aborts) |

A refusal is information, not a bug: terminal errors never auto-retry by
design, so the human decision is never silently consumed.

## Drift warnings

Registry status `drift` means the live version on the instance no longer
equals the approved version: someone edited the workflow in the n8n
editor after promotion. Nothing auto-remediates. Review the new version
in n8n, then either re-promote/re-approve to accept it, or roll back the
edit, or `abandon`/`revoke-all` to retire the automation.

## Status first

`meept n8n status` reports whether the subsystem is configured, the
breaker state, workflow counts, and registry tallies. Start there when a
promotion looks stuck; most "nothing happened" cases are the subsystem
being disabled (`[n8n].enabled` defaults to false) or the breaker open
after an outage.
