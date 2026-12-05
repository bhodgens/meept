# 00T — E2E Scenario Table + Manifest (test gate)

> **For the implementing agent:** TESTS ONLY (scenario table freeze +
> manifest row), RED. Production untouched. **Do NOT commit.**

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Freeze the S1-S8 scenario table (S8 added by amendment A1/D3; the S1-S7 header was a doc typo) and register the suite in
  the e2e manifest. The suite directory may not exist yet — RED is the
  missing suite.
- **Dependencies:** 01/03 + 02/02 REVIEWED
- **Estimated Context:** 50K
- **Budget:** wall 15m | tool calls 50 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

The manifest row makes the suite discoverable; the scenario table is
the contract 01 implements.

## Context

- [e2e/suites/refusal/helpers_test.go] - the harness pattern to extend
- [e2e suite manifest] - locate the registration file via
  `grep -rn "voice-omni\|quota-park" e2e/ --include="*.go" -l | head -3`
  at authoring time (manifest path drifts; symbol-search, don't trust
  a stale line)
- [docs/research/refusal-judge-contract.md §6] - corpus fixtures

## Verified Anchors

- [e2e/suites/refusal/] - legacy suite (parity proof target)

## Interface Contracts (From Parent)

### What This Leaf Exposes

The manifest registration row for `refusal-supervisor` + the frozen
scenario table below.

### What This Leaf Consumes

- [C-RS1..C-RS5] all contracts (scenarios assert through them)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Manifest row: register `refusal-supervisor` (name, path, selector) following the existing rows' shape | Modify: the e2e manifest file (located per Context) | `go build ./e2e/...` + `go test ./e2e/ -run TestManifest -count=1` (or manifest's own check) | row absent | manifest check GREEN | Given manifest; Then suite discoverable by selector |
| T2 | Scenario table (below) frozen into 01's brief — no file output; verify by review | none | review | n/a | table approved | Given table; Then every root Test Gate row F2-F8 maps to a scenario |

## Frozen Scenario Table (S1-S8)

| ID | Scenario | Contracts exercised | Expected observable |
|----|----------|--------------------|---------------------|
| S1 | soft-decline detected end-to-end (corpus row -> judge double -> soft_decline verdict) | C-RS4, C-RS2 | escalated event carries supervisor_category=soft_decline |
| S2 | disclose action: default config annotates reply, suffix exact | C-RS3, C-RS5 | reply ends with "\n\n[supervisor: soft_decline]", otherwise byte-identical |
| S3 | one_hop action: opted-in config re-dispatches via fallback; live preview resets; hops consumed | C-RS3 + loop_refusal machinery | fallback reply replaces preview; `[answered by ...]` suffix; hops +1 |
| S4 | fail-open: judge double times out => turn completes unchanged, fail-open log line | C-RS4 budget | zero reply mutation, exit normal |
| S5 | per-employee override: agent with supervisor_model=a serves judge a despite global=b | C-RS1 precedence | judge double a receives the call |
| S6 | flag-off inertness golden: identical scenario with enabled=false => ZERO judge calls, byte-identical reply, legacy refusal suite green | C-RS1 zero-value | call count 0 |
| S7 | posture negative: sensitive turn + cloud-only judge => judge blocked, turn completes as not-refusal | C4 posture | no judge dial recorded |
| S8 | sanitize_retry end-to-end (A1/D3): partial_boundary + sanitize config => SanitizeModel call + re-dispatch to the target model (fallback and same variants), budget consumed; sanitizer-declines variant => disclose + Warn | C-RS1 sanitize fields, C-RS3 | sanitize call + target dispatch observed, budget -1; degrade variant shows disclose suffix |

## Self-Verification Checklist

- [ ] Manifest check passes with the row present
- [ ] Every scenario names its expected observable (no "works" rows)
- [ ] Table maps 1:1 onto root F2-F8

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched (manifest path); 2. manifest check output; 3. any
   table ambiguity.

## Review Checklist (For Review Agent)

- [ ] Manifest row shape matches sibling rows exactly
- [ ] S6 asserts call COUNT, not just "no errors"
- [ ] S3 names the hop-counter assertion explicitly

## Notes

- Corpus fixtures for S1 come from the research doc §6 verbatim — do
  not re-author reply texts.
