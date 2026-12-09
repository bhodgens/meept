# Shipped Defaults + Operator Stanzas - Implementation Leaf

> **For the implementing agent:** MECHANICAL LEAF: minimal deliberation;
> pinned contracts only. Do NOT touch ~/.meept (operator home) — emit
> snippets in the report. Do NOT commit. Write once.

## Meta
- **Parent:** ../master.md
- **Scope:** C4 shipped defaults + documentation of the operator enablement stanza + the policy preamble string as a Go default constant.
- **Dependencies:** 04 (fields exist)
- **Estimated Context:** 50K
- **Budget:** wall 20m | tool calls 80 | thinking low
- **Concurrency Group:** D

## Goal
The tree's "permissive by default" ruling ships: `config/meept.json5`
template gets the supervisor block commented-on/off exactly matching the
owner's stated policy, and the policy preamble (state text + question +
criteria) exists as ONE pinned Go constant consumed by the wiring, so
calibration (07) tunes a string in code, not vibes across files.

## Context
- `config/meept.json5` — [voice] block (grep supervisor_)
- 04 report — field names, reason strings
- master C4 — preamble VERBATIM source (the ruling text)
- threshold default: 0.5 PLACEHOLDER (07 replaces the constant with the calibrated number before enablement; shipped default stays supervisor_enabled=false until the owner flips it)

## Verified Anchors
- config/meept.json5 supervisor block lines (grep at exec)
- 04's SupervisorConfig fields

## Interface Contracts (From Parent)
Exposes: `defaultSupervisorPolicy` constant (exact string), commented
template keys with one-line explanations. Consumes: C4, 04 report.

## Tasks
| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------------|
| T1 | policy constant | Modify: internal/voice/supervisor.go (const + consumed as state preamble in decide path) | go test ./internal/voice/ -run TestSupervisor -count=1 | existing green must STAY | green | Given decide; Then body state carries the preamble verbatim |
| T2 | template defaults | Modify: config/meept.json5 | grep + `make sync-config` not needed | — | keys documented, disabled by default | — |
| T3 | report stanzas | report only | — | — | ~/.meept voice block + models.json5 d1-local provider stanza (from 02 snippet + threshold/fail_open keys) | — |

## Self-Verification Checklist
- [ ] supervisor ships DISABLED (owner flips after seeing 07 calibration)
- [ ] vulgarity/self-PII explicitly mentioned as ALLOWED in the preamble text
**DO NOT COMMIT.**

## Completion Report Format
1. files 2. test tails 3. operator stanza blocks (copy-paste ready)

## Review Checklist (For Review Agent)
- [ ] preamble == C4 ruling text verbatim
- [ ] template diff is comments/defaults only

Output: APPROVED or gaps.

## Notes
Worktree per master.
