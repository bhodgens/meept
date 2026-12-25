# Usage Skills + Feature Doc - Implementation Leaf

> **For the implementing agent:** Author docs/skills per Part-5 skill
> pattern. Do NOT commit.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** `config/skills/n8n-workflows/` (agent usage skill) +
  `config/skills/n8n-promotion-reading/` (how to read/act on promotion
  plans) + docs/workflows/n8n-promotion.md final pass (created by 01/09;
  THIS leaf owns the user-facing sections: round-trip, reattempt UX,
  n8n-skills namespace note).
- **Dependencies:** 01-catalog-entry + branch 01 merged (cite real names)
- **Estimated Context:** 30K
- **Budget:** wall 25m | tool calls 50 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** H

## Goal

Make the capability usable. Skill 1 teaches agents the execute surface +
the "this is workflow-shaped work" recognition rule (escalate to the
evolver, don't hand-build — builders aren't yours). Skill 2 teaches the
operator UX: what a promotion plan shows (code, creds, egress, trace,
versionId), approve semantics (pinned publish), retry/retry-all/abandon/
revoke-all, and the fail-open states ("n8n unreachable since ..." —
inline work is the fallback, never stall).

## Context

- Skill authoring: mcp-catalog reference Part 5 (frontmatter: name,
  description with escalation triggers, tags, requires, risk_level,
  examples 4-6 feeding the capability index).
- Exact tool names: `n8n.<tool>` from the merged catalog + what the
  daemon log registers (n8n is disabled by default -> skill body states
  "verify registered with `n8n status`"; never promise unlisted tools).
- Pointer-skill convention: promotion output replaces the procedural
  skill body with a pointer (workflow id + run-via-n8n + drift note);
  skill 1 documents reading one.

## Verified Anchors

- config/skills/ existing example closest to tool-teaching (grep the
  web-browsing/computer-use frontmatter — copy shape)
- CLI verbs real: ./01-promotion-engine/09-bridge-cli.md (merged code)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Two skill dirs under config/skills/; feature-doc sections complete.

### What This Leaf Consumes

- [C3 matrix, C4 stages, C10] — describe, never re-freeze.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | n8n-workflows skill | Create: config/skills/n8n-workflows/SKILL.md | parse test (pattern from Part 5) | - | frontmatter complete; escalation ladder (skill-vs-workflow rule with counter-signals); down/fail-open behavior; round-trip (webhook wake payloads) | |
| T2 | promotion-reading skill | Create: config/skills/n8n-promotion-reading/SKILL.md | parse test | - | plan anatomy + the four CLI verbs + when a retry is futile (terminal) | |
| T3 | feature doc sections | Modify: docs/workflows/n8n-promotion.md | `make docs-check` | stale | round-trip diagram (text), security model summary, n8n-skills namespace distinction | |
| T4 | agents pointer | Modify: AGENTS.md (unique anchor patch!) | docs-check | - | one-line pointer row | |

## Self-Verification Checklist

- [ ] skill bodies <= reasonable size; examples present in frontmatter
- [ ] no invented tool names (cross-check catalog + branch-01 surface)
- [ ] AGENTS.md patched by anchor, never rewritten (shared-file hazard)
**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Parse-test output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] recognition rule matches C8 prompt text (no drift between what the
      evolver proposes and what agents are told to expect)
- [ ] fail-open described identically in skill + feature doc
- [ ] dslop pass: no em-dashes, plain-verbs style

## Notes

- Deployment (copy to ~/.meept/skills, daemon restart, count-delta
  verification in daemon log) = orchestrator at integration, owner-gated
  restart.
