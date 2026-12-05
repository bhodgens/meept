# G-0 F6 Wire-Loss — Branch Orchestrator

> **For Hermes:** this branch closes the one red e2e gate
> (TestBatchedMaskingCadence). Sequential: G-00T -> G-01, then G-02
> (orchestrator-executed). Execute in the worktree
> .hermes/worktrees/context-engineering (branch plan/context-engineering).

## Coding Conventions

- Go stdlib + repo conventions per AGENTS.md; gofmt before staging.
- Probe/diagnostic logs removed before commit (grep MASKWIRE = 0).
- Never weaken gate assertions; never --no-verify with .go staged.

## Child Index

| child | doc | type | est context | deps |
|---|---|---|---|---|
| 00T wire probe | ./00T-wire-probe.md | leaf (diagnostic) | 40K | none |
| 01 fix | ./01-fix-wire-loss.md | leaf | 70K | 00T |
| 02 land | ./02-land.md | orchestrator-executed | 20K | 01 + 07-01 |

## Review Checklist (orchestrator, per leaf)

- [ ] Gate assertions unchanged (floor 100, n<1 batch shape, stability check)
- [ ] Zero MASKWIRE probe hits in the diff
- [ ] All leaf verify commands reported PASS with real output
- [ ] Interface contract unchanged (placeholder literal, policy struct)
- [ ] gofmt clean; go build ./... green
- [ ] No leaf-authored commits in git log

## Completion Tracking Table

| leaf | status | retries | notes |
|---|---|---|---|
| G-00T wire probe | REVIEWED | 0 | row S2 confirmed; evidence verified vs kept daemon.log |
| G-01 fix | REVIEWED | 0 | root cause: mustJSON HTML escaping (test-evidence channel), wire never lossy; suite_test.go fixed, gates green |
| G-02 land | PENDING | 0 | orchestrator-executed; waits on R1/R2 fix leaves |

## Integration Test Plan

1. `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run 'TestBatchedMaskingCadence|TestMaskedPlaceholderShape' -count=1` — PASS.
2. `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -count=1` — ok.
3. `go test -p 2 -count=1 -run 'TestMaskedSpanStability|TestMaskingFlagOffInert' ./internal/agent/` — ok.
4. `go build ./... && gofmt -l internal/ e2e/` — clean.

## Execution Budgets

| leaf | wall | calls | tier | exceptions |
|---|---|---|---|---|
| G-00T | 15m | 40 | low | none |
| G-01 | 25m | 80 | full | e2e suite run 5-8min (named) |
| G-02 | 20m | 60 | low | orchestrator-executed |

## Meta

- **Parent:** ../master.md
- **Scope:** identify and fix the hop where rewritten mask bytes are lost
  between internal/agent/loop_masking.go:197 and the fake LLM's recorded
  bodies (e2e/harness/fakellm.go:586).
- **Dependencies:** branches 01-06 landed; masking_test.go fixture fixes
  present in the worktree (floor 100, batch-shape n<1, stability check).

## Interface Contract (pinned — do not change)

- Placeholder literal: `<<<masked: N tokens>>>` (internal/agent/loop_masking.go:41).
  The gate greps this exact string in fake-recorded request bodies.
- Policy struct: llm.MaskingPolicyConfig{Enabled, KeepRecent,
  CadenceMultiplier, CachePriceRatio, BreakEven, MinSavingsFloorTokens};
  Decide at internal/llm/masking_policy.go:68. Frozen F6 overlay values:
  floor=100, ratio=0.5, K=1, K'=2, break_even=true.
- Rewrite site: runPromptMaskingPass writes msgs[c.index].Content in place
  (loop_masking.go:197); legacy lane calls it via
  maybeMaskObservations -> runPromptMaskingPass(*messages) (loop_masking.go:268).
- Gate tests: TestBatchedMaskingCadence + TestMaskedPlaceholderShape in
  e2e/suites/context-engineering/masking_test.go. Assertions MUST NOT be
  weakened; the wire must carry the bytes.

## Interface Contracts

See ../master.md "Interface Contracts" — pinned verbatim for this branch:
placeholder literal `<<<masked: N tokens>>>`, policy struct
llm.MaskingPolicyConfig with F6 overlay values, frozen gate assertions,
flag-off byte-identity constraint.

## Evidence Baseline (verified 2026-12-04)

1. All 5 decisions log should_mask=true, reason=break_even_ok, candidates
   1..5 (kept daemon.log, dirs meept-e2e-328700039 / meept-e2e-3402718708).
2. Decisions align 1:1 with iterations 3-7 thinking dispatches
   (timestamp diff = zero vs Publishing progress event iteration=N stage=thinking).
3. Fake bodies carry zero `<<<masked:` occurrences (grep -c 'masked' -> 0
   on every kept daemon.log; fake records bodies verbatim at
   fakellm.go:586 from the HTTP wire).
4. Unit rewrite passes: TestMaskedSpanStability (internal/agent/loop_test.go:1858).
5. Daemon runs the LEGACY lane (append_only_prompt absent from overlay;
   messages re-rendered per iteration at loop.go:6823 GetWindowedMessages).
6. Suspects: S1 firewall rebuild (context_firewall.go:543
   processMessages; callers at :543/:566/:589 pass chatOpts.frozenPrompt),
   S2 ProviderManager passthrough (provider_manager.go:630, entry.Chatter.Chat
   at :760), S3 slice mismatch (masking target vs chatWithFailoverRaw
   argument at loop.go:7097; re-assignments of `messages` between :6579
   and dispatch: :6599 prefill, :6666/:6668 hook pending, :6674 few-shot,
   :6716 transform clone, :6783 PII MaskOutboundScoped, :6823 overflow fallback).

## Dispatch Protocol

1. Dispatch G-00T (diagnostic only). On return, read the decision-table
   row from its report.
2. Dispatch G-01 with the confirmed hop pinned in the brief.
3. Review in-session: run the gate pair + unit pins; grep the diff for
   MASKWIRE (zero required).
4. G-02: orchestrator stages and commits; update tracking.

## Completion Tracking Table

| leaf | status | retries | notes |
|---|---|---|---|
| G-00T wire probe | REVIEWED | 0 | row S2 confirmed; evidence verified vs kept daemon.log |
| G-01 fix | REVIEWED | 0 | root cause: mustJSON HTML escaping (test-evidence channel), wire never lossy; suite_test.go fixed, gates green |
| G-02 land | PENDING | 0 | orchestrator-executed; waits on R1/R2 fix leaves |

## Execution Budgets

| leaf | wall | calls | tier | exceptions |
|---|---|---|---|---|
| G-00T | 15m | 40 | low | none |
| G-01 | 25m | 80 | full | e2e suite run 5-8min (named) |
| G-02 | 20m | 60 | low | orchestrator-executed |

## Integration Test Plan

1. `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run 'TestBatchedMaskingCadence|TestMaskedPlaceholderShape' -count=1` — PASS.
2. `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -count=1` — ok.
3. `go test -p 2 -count=1 -run 'TestMaskedSpanStability|TestMaskingFlagOffInert' ./internal/agent/` — ok.
4. `go build ./... && gofmt -l internal/ e2e/` — clean.

## Test Gate

| feature | unit test | e2e test | status |
|---|---|---|---|
| rewrite reaches dispatch | TestMaskedSpanStability | TestBatchedMaskingCadence | VALIDATED (e2e RED = this gap) |
| placeholder shape | TestMaskedSpanStability | TestMaskedPlaceholderShape | VALIDATED |
| flag-off byte-identical | TestMaskingFlagOffInert | TestFlagOffByteIdentical | VALIDATED |
