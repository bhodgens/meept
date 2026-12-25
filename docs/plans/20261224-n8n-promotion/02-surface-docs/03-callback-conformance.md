# Callback Conformance Test (n8n -> meept webhook) - Implementation Leaf

> **For the implementing agent:** Test-only leaf. Do NOT commit.

## Meta

- **Parent:** ./orchestrator.md
- **Scope:** e2e/suite test proving a C10-shaped POST to the employee
  webhook trigger route behaves as documented (202, bot fires, body lands
  as prompt, caps hold).
- **Dependencies:** none
- **Estimated Context:** 25K
- **Budget:** wall 15m | tool calls 40 | thinking low
- **Budget exceptions:** none
- **Concurrency Group:** G

## Goal

Pin the round-trip's inbound half BEFORE the live instance exists, so
leaf 03's live cell compares against a known-good baseline instead of
discovering webhook semantics under time pressure.

## Context

- Route: internal/employee/webhook_trigger.go — POST /api/v1/webhooks/{id},
  id = bot id, requires enabled webhook trigger on the bot def; 1MiB cap
  (413), in-flight cap 8 (503+Retry-After), 202 then detached round,
  raw body -> Trigger prompt map (source "webhook").
- Existing e2e fixture patterns for bots/managers: grep e2e/suites for a
  webhook or bot-trigger suite first; pick the closest harness (scratch
  daemon vs in-process manager) and follow it. Manifest row goes in the
  SAME commit as this leaf's files (e2e new-suite census — the manifest
  comment requires suite files mapped; coordinate path with existing
  suites to avoid an ownership clash with 01-client's manifest edit:
  THIS leaf edits only the suites[] entry area, 01-client owns path_map —
  if one file must carry both, sequence after 01-client and rebase note).

## Verified Anchors

- internal/employee/webhook_trigger.go:19-34 (constants)
- internal/comm/http/server.go (~2022 mount; auth chain — the test runs
  with RequireAuth both on and off)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- Named test cases reused (by name) in live-acceptance: `CallbackBasic`,
  `CallbackOversize`, `CallbackBurst`.

### What This Leaf Consumes

- [C10]

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | basic | Create: e2e/suites/<chosen>/n8n_callback_test.go | `go test -tags e2e ./e2e/suites/<chosen>/ -run TestCallbackBasic` | missing | C10 JSON body -> 202; bot round observed with prompt == exact body string; source webhook | |
| T2 | oversize + burst | same file | `... -run 'CallbackOversize|CallbackBurst'` | missing | >1MiB -> 413; 9 concurrent with stubbed slow round -> eight 202 + one 503 Retry-After 5 | caps proven |
| T3 | auth posture | same file | `... -run CallbackAuth` | missing | RequireAuth on: no token -> 401; token -> 202 (documents the credential n8n must carry live) | |

## Self-Verification Checklist

- [ ] no sleeps-as-sync (poll with deadline)
- [ ] suite name + manifest row added in-leaf
- [ ] test comments label the raw-body-as-prompt pin as security-relevant (dated)
**DO NOT COMMIT.**

## Completion Report Format

1. Files touched 2. Verify output 3. Deviations

## Review Checklist (For Review Agent)

- [ ] assertions match CURRENT code, not aspirational parsing (this is a
      conformance pin, not a feature test)
- [ ] manifest census green (`scripts/e2e-affected.sh` logic)

## Notes

- If the chosen suite's harness can't enable bot webhook triggers, report
  as deviation with the fixture gap — orchestrator decides, don't invent.
