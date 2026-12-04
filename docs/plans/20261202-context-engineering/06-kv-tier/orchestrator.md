# KV Tier — Branch Orchestrator

> **For the executing agent:** orchestrator for this branch. Dispatch,
> review in-session, re-dispatch, track. Do NOT implement code yourself.
> Root: ../master.md.

## Meta

- **Role:** Branch
- **Parent:** ../master.md
- **Children:** 3 leaves (01-slot-rewarm.md, 02-obsdrop-profile.md,
  03-akv-client.md)
- **Scope:** M6 — llama.cpp slot erase + re-Warm on prefix publish (C9),
  ObsDrop vLLM runtime profile (opt-in), AKV payload fields + capability
  probe (C10).

## Goal

True KV-level observation dropping needs engine cooperation the HTTP
surface does not expose (report section 3 M6): llama.cpp offers only
full-slot erase; vLLM gains ObsDrop via a pip-installed plugin. This
branch ships the honest v1: (1) erase+Warm — on prefix publish, erase the
session's llama slot and immediately Warm the new prefix through the
existing Warm lane, converting a stale cache into a useful one, verified
via TTFT deltas; (2) an ObsDrop runtime profile (models.json5/docs)
opting a vLLM endpoint into the plugin contract; (3) AKV-style
drop_message/reposition payload fields sent ONLY after a capability probe
proves the server honors them (AKV echoes drop_skipped_tokens/repos_tokens
in usage; strict servers 400 — both are "capability off" outcomes).

## Architecture

C9 (leaf 01): RuntimeManager gains SlotInfo/EraseSlot beside
TeardownBaseURL (teardown.go:130 exemplar, llamaServerEraseRoute :50 —
parameterized by slot id); RewindAndWarm composes erase + Warm (warm.go:146).
The publish hook from branch 04 (SetBlockSink seam region) triggers
rewind when the endpoint is llama-tier. C10 (leaf 03): chatOptions AKV
fields + probe + serialization gating; disabled by default. Leaf 02 is
docs/profile only (no code path changes beyond profile plumbing).

Cross-branch serialization: leaf 03 edits internal/llm/client.go —
dispatch AFTER branch 02 (02-01 owns the client.go option hunk) and
coordinate with root if branch 05 is mid-loop.go (leaf 03 does not touch
loop.go — safe).

## Interface Contracts

C9 and C10 verbatim in ../master.md.

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-slot-rewarm.md | leaf | branch 04 (publish seam) | 70K | A |
| 02 | 02-obsdrop-profile.md | leaf | 01 (profile references rewind docs) | 40K | B |
| 03 | 03-akv-client.md | leaf | branch 02 done (client.go), 01 (telemetry verify pattern) | 70K | C |

## Dispatch Protocol

Wave A: 01. Wave B: 02. Wave C: 03. Reviews in-session with named gate
tests; commits per leaf; report COMPLETE to root.

## Review Checklist

- [ ] C9 signatures exact; erase route parameterized (no hardcoded slot 0
      on the new path; legacy teardown route untouched)
- [ ] Rewind verified via TTFT (gate F17 with fake /slots + Warm recording)
- [ ] Profile opt-in only; flag-off byte-identical (gate F18)
- [ ] AKV fields never constructed when disabled (gate F19); probe handles
      BOTH strict-400 and lenient-silent outcomes; probe result cached
      per session
- [ ] No secrets/key material logged; no gate edits; deadcode clean

## Coding Conventions

Verbatim from ../master.md Coding Conventions.

## Requirement Traceability

| Req | Source | Plan element | Verified by |
|-----|--------|--------------|-------------|
| R1 | cache/context engineering | KV tier completes the local-serving half of the design | F17-F19 |
| R3 | do not omit | AKV client in-tree (06-03), ObsDrop profile (06-02) | same |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-slot-rewarm | VALIDATED | 1 | route at ROOT; rewindWarm via dispatchWarm (zero side effects), synchronous bounded ctx (reported deviation) |
| 02-obsdrop-profile | VALIDATED | 1 | contract/docs only; K in [1,64] validation; NEVER-install framing |
| 03-akv-client | VALIDATED | 1 | SetAKVConfig client-level; probe retry-once survives turn; LRU 256; orchestrator fixes: ignored errors, WithAKV dropped (setter canonical), akvIndexMapping wired |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-slot-rewarm | 25m | 100 | full | none |
| 02-obsdrop-profile | 15m | 60 | low | none |
| 03-akv-client | 25m | 100 | full | none |

Dispatch policy per root master.md.

## Integration Test Plan

Root commands scoped to internal/llm/, internal/daemon/, e2e rows
F17-F19; flagoff GREEN; rewind + Warm both observed on the recorded
upstream requests in one scenario.

## Test Gate

Root rows F17, F18, F19. Delta log: (empty).

## Frozen Documents

Leaf docs freeze at dispatch; corrections ride dispatch context.

## Notes

- Slot discovery: llama.cpp /slots GET is documented at teardown.go:34
  region; slots are LRU — v1 assumes single-session-per-slot (slot_gate.go
  approximates isolation). Rewind targets the session's endpoint via the
  same resolution TeardownBaseURL uses.
- The AKV protocol (from the paper's repo): request gains OPTIONAL
  top-level drop_message {"<trigger_idx>": [dropped_idx...]} and
  reposition [trigger_idx...]; zero-based message indices over the FULL
  history; drop executes before reposition at the same boundary; response
  usage.prompt_tokens_details gains cached_tokens, drop_skipped_tokens,
  repos_tokens. The client NEVER removes messages from the request.
