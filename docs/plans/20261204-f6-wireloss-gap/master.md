# Context-Engineering Gap: F6 Mask Rewrite Wire-Loss — Gap Plan

> **For Hermes:** Use hierarchical-plan-execution to implement. This is a
> single-branch gap tree (master + 1 branch + 3 leaves + 1 test leaf) scoped
> to the one remaining red e2e gate (TestBatchedMaskingCadence) plus branch 07.
> Execute in the existing worktree .hermes/worktrees/context-engineering
> (branch plan/context-engineering).

## Meta

- **Date:** 2026-12-04
- **Parent plan:** docs/plans/20261202-context-engineering/master.md
- **Trigger:** F6 gate RED — mask decisions fire but placeholders never
  reach the fake LLM's recorded bodies.
- **Scope:** close the F6 wire-loss gap; land branch 07; amend master.

## Architecture Overview

Single gap branch (G-0) closes the one red e2e gate. Diagnostic leaf
(G-00T) isolates the loss hop, fix leaf (G-01) repairs it, landing step
(G-02) is orchestrator-executed. Branch 07 (guardrails + docs) dispatches
its pre-authored leaf afterward. Tree: master.md + G-0 branch (3 leaves)
+ 07 branch (1 pre-authored leaf).

## Dispatch Protocol

For each child document, in order:

1. **Dispatch Implementation Agent** via delegate_task:
   `tasks: [{goal: <one-line imperative>, context: <full leaf brief:
   leaf path, pinned contracts, do-not-commit, exact verify commands>}]`
2. Include the Interface Contract section verbatim in the context.
3. Include: "Do NOT commit. Do NOT run git add. Write code, run tests,
   report results only. The orchestrator handles all git operations."
4. **Review in-session** (main model, NOT a delegated subagent): read the
   changed files, verify the contract, run the leaf's verify commands.
5. **Re-dispatch** with specific feedback if gaps; max 3 iterations.
6. **Commit** (orchestrator only) after review passes: stage the leaf's
   exact file paths, descriptive message referencing the leaf.
7. **Record status** in the Completion Tracking Table. The parent
   determines completion — never the child.

Concurrency: G-00T -> G-01 -> G-02 are strictly sequential. 07-01 may
dispatch in parallel with G-01 (file-disjoint: branch 07 touches docs
and guardrail config only). G-02 waits for both.

## Child Index

| child | doc | type | est context | deps |
|---|---|---|---|---|
| G-0 | ./g0-wireloss/ (branch) | branch | — | none |
| 07 | ../20261202-context-engineering/07-guardrails-docs/ | branch | — | G-0 |

## Coding Conventions

- Go stdlib + repo conventions per AGENTS.md; gofmt before staging.
- Probe/diagnostic logs MUST be removed before commit (grep MASKWIRE).
- Never weaken gate-test assertions to make tests pass.
- Never use --no-verify when .go files are staged.

## Review Checklist (orchestrator, per leaf)

- [ ] Gate-test assertions untouched (diff masking_test.go against the
      committed baseline intent: floor 100, n<1 batch shape, stability check).
- [ ] No probe logs, TODOs, debug artifacts in the diff (grep MASKWIRE).
- [ ] Leaf verify commands all reported PASS with real output.
- [ ] Interface Contract (placeholder literal, policy struct) unchanged.
- [ ] gofmt clean; go build ./... green.
- [ ] Do-not-commit rule honored (no leaf-authored commits in git log).

## Completion Tracking Table

| node | status | retries | notes |
|---|---|---|---|
| G-0/g0-wireloss | COMPLETE | 0 | blocks plan completion |
| G-00T wire probe | REVIEWED | 0 | row S2 confirmed (provider/serialization loss); evidence independently verified in kept dir meept-e2e-2596386767; probe index-cap trap amended into leaf |
| G-01 fix | REVIEWED | 0 | root cause: mustJSON HTML-escaping hid placeholder bytes from the test's grep; wire was never lossy. Fix: suite_test.go SetEscapeHTML(false). Gates re-verified in-session. Provider chain confirmed verbatim passthrough |
| G-02 land | COMPLETE | 0 | orchestrator-executed; two hooks-green commits (fix + docs); master amended; NEXT-STEPS blocker removed |
| 07-guardrails-docs | COMPLETE | 0 | T1-T5 landed; tripwire GREEN; report append-only verified; branch-03 doc gap closed in rollup |
| R1 digest wiring (fix) | REVIEWED | 0 | TestSourceDigestAtEntry PASS; verified in-session |
| R2 AKV probe 400 (fix) | REVIEWED | 0 | client.go streaming outcome-B + resolver.go request-fault guard; fixture repaired to strict-server semantics + session-scope assertions (orchestrator deltas); PASS x2 determinism runs |
| master amendments | COMPLETE | 0 | F6 + F8 rows GREEN; NEXT-STEPS resolution record |

## Integration Test Plan

1. F6 gate pair: `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run 'TestBatchedMaskingCadence|TestMaskedPlaceholderShape' -count=1` — expect PASS.
2. Full context-eng gate suite: `go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -count=1` — expect ok.
3. Unit pins: `go test -p 2 -count=1 -run 'TestMaskedSpanStability|TestMaskingFlagOffInert|TestAKV|TestSlotInfo|TestKVRewind' ./internal/agent/ ./internal/llm/` — expect ok.
4. Flag-off byte-identity: TestMaskingFlagOffInert must stay green (no regression on the disabled path).
5. Build + fmt: `go build ./... && gofmt -l internal/ e2e/` — expect clean.
6. Merge gate (primary checkout, after worktree merge): re-run items 1-5 scoped to the merged diff.

## Test Gate

| feature | unit test | e2e test | status |
|---|---|---|---|
| mask rewrite reaches dispatch | TestMaskedSpanStability | TestBatchedMaskingCadence | VALIDATED (gate exists, e2e RED = gap) |
| placeholder shape | (covered by unit) | TestMaskedPlaceholderShape | VALIDATED |
| flag-off byte-identical | TestMaskingFlagOffInert | TestFlagOffByteIdentical | VALIDATED (green) |
| post-mask stability | (covered by gate) | stability check in F6 | VALIDATED (new assertion) |

## Execution Budgets

| leaf | wall | calls | tier | exceptions |
|---|---|---|---|---|
| G-00T wire probe | 15m | 40 | low | none |
| G-01 fix | 25m | 80 | full | e2e suite run 5-8min (named) |
| G-02 land | 20m | 60 | low | orchestrator-executed |
| 07-01 guardrails+docs | 20m | 70 | low | none |

## Interface Contracts

- Placeholder literal: `<<<masked: N tokens>>>` (internal/agent/loop_masking.go:41);
  the gate greps this exact string in fake-recorded bodies.
- Policy: llm.MaskingPolicyConfig (internal/llm/masking_policy.go:68 Decide);
  F6 overlay frozen at floor=100, ratio=0.5, K=1, K'=2, break_even=true.
- Gate tests: TestBatchedMaskingCadence + TestMaskedPlaceholderShape
  (e2e/suites/context-engineering/masking_test.go) — assertions frozen.
- Fix constraint: flag-off byte-identity preserved
  (TestMaskingFlagOffInert, TestFlagOffByteIdentical stay green).

## Gap Statement

Branch 06 + masking wiring landed (registry/components/loop). Policy layer
verified green at unit level. E2E shows decisions fire (5x should_mask=true,
candidates 1..5) but the fake's recorded bodies carry zero placeholders.
The loss is between loop_masking.go:197 (rewrite) and fakellm.go:586
(handleCompletions records the body).

## Verified Facts (evidence)

1. Config plumbing green: RegistryConfig.PromptMasking ->
   createLoop -> WithPromptMaskingConfig (registry.go:441, registry.go:835,
   components.go:4472).
2. Policy green: all 5 decisions should_mask=true, break_even_ok,
   candidates 1..5, at iterations 3-7 thinking dispatches.
3. Fixture fixed: floor 500->100 + batch-shape assertion + post-mask
   stability check (masking_test.go, uncommitted).
4. Legacy lane confirmed: daemon runs append-only OFF; messages rebuilt
   per iteration at loop.go:6823 GetWindowedMessages.
5. Unit rewrite green: TestMaskedSpanStability passes (rewrite works
   inside the loop on a local slice).
6. Kept evidence dirs: meept-e2e-328700039, meept-e2e-3402718708
   (MEEPT_E2E_KEEP=1).

## Suspect List (ordered)

- S1: ContextFirewall.processMessages rebuild
  (internal/llm/context_firewall.go:543) returns a DIFFERENT slice built
  from conversation state, discarding the rewritten view.
- S2: ProviderManager.Chat passthrough mutates or re-renders messages
  (internal/llm/provider_manager.go:630, entry.Chatter.Chat at :760).
- S3: The rewrite lands on a slice that is not the one dispatched
  (selectionRun or a second GetWindowedMessages path between :6579 and
  the chat call at loop.go:7097).

## Interface Contract (pinned)

- Placeholder literal: `<<<masked: N tokens>>>` (loop_masking.go:41).
  Test greps this exact string in fake-recorded bodies.
- Policy: llm.MaskingPolicyConfig{Enabled, KeepRecent, CadenceMultiplier,
  CachePriceRatio, BreakEven, MinSavingsFloorTokens} (masking_policy.go:68
  Decide). Frozen: floor 100, ratio 0.5, K=1, K'=2 in the F6 overlay.
- Gate test: TestBatchedMaskingCadence + TestMaskedPlaceholderShape in
  e2e/suites/context-engineering/masking_test.go. Do NOT weaken
  assertions to pass; the wire must carry the bytes.

## Execution Budgets

| leaf | wall | calls | tier | exceptions |
|---|---|---|---|---|
| G-00T wire probe | 15m | 40 | low | none |
| G-01 fix | 25m | 80 | full | e2e suite run 5-8min (named) |
| G-02 verify+land | 20m | 60 | low | make test sweep not required |
| 07-01 guardrails+docs | 20m | 70 | low | none |

Dispatch policy: children run under the no-progress stall watchdog; the
G-01 e2e suite run is the only declared long sweep.

---

## Branch: G-0 F6 wire-loss (blocks everything)

### Leaf G-00T: wire-probe (test-gate style, diagnostic)

**Objective:** identify WHERE the rewritten bytes are lost between
loop_masking.go:197 and fakellm.go:586.

**Files:**
- Modify: internal/agent/loop_masking.go (probe log at :197, removed after)
- Modify: internal/llm/context_firewall.go (probe log at processMessages
  entry+exit, removed after)

**Steps:**
1. At loop_masking.go:197, after the rewrite loop, log one line:
   `l.logger.Info("MASKWIRE rewritten", "idx", c.index, "head",
   truncate(msgs[c.index].Content, 80))` for the FIRST candidate only.
2. In context_firewall.go processMessages, log entry len(messages) and
   exit len(processed) plus whether msg contents changed
   (compare pointer/first-100-chars of the tool-role messages).
3. Same probe after cloneMessagesForTransform (loop.go:6716) and after
   PII lane (:6783) - log len(messages) only.
4. Run: MEEPT_E2E_KEEP=1 go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run TestBatchedMaskingCadence -count=1
5. Grep kept daemon.log for MASKWIRE. Decision table:
   - "rewritten shows placeholder" + firewall exit shows original ->
     loss INSIDE firewall (S1 confirmed).
   - "rewritten shows placeholder" + firewall exit shows placeholder
     + fake body clean -> loss in ProviderManager/serialization (S2).
   - "rewritten shows original" -> wrong slice dispatched (S3).
6. Report the decision-table row. Do NOT fix in this leaf.

**Verify:** daemon.log contains exactly one MASKWIRE line per masking
decision; report names the failing hop.

### Leaf G-01: fix the wire-loss (implementation)

**Objective:** make the fake-recorded bodies carry `<<<masked:` bytes
for every dispatch after the first mask event.

**Files:**
- Modify: the hop identified by G-00T (likely context_firewall.go or
  loop.go messages assembly)
- Test: e2e/suites/context-engineering/masking_test.go (gate - do NOT
  weaken; already amended: floor 100, batch-shape n<1, stability check)

**Steps:**
1. Apply the minimal fix per G-00T's decision row:
   - S1 firewall rebuild: processMessages must not re-source messages
     from conversation state; it operates on the caller's slice only.
     If a rebuild is required for compaction, thread the rewritten
     bytes through (compact the CALLER's list, not a fresh render).
   - S2 provider path: inspect ProviderManager.Chat for message
     re-rendering; messages must pass by reference to entry.Chatter.Chat.
   - S3 slice mismatch: ensure the slice masked at loop_masking.go:268
     (runPromptMaskingPass(*messages)) is the same slice passed to
     chatWithFailoverRaw at loop.go:7097; if selectionRun or the
     overflow fallback re-renders AFTER masking, move maybeMaskObservations
     after the LAST re-assignment of messages (currently :6579 sits before
     prefill/hook/PII lanes - verify none of them re-source from conv).
2. Run the gate:
   go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -run 'TestBatchedMaskingCadence|TestMaskedPlaceholderShape' -count=1 -v
   Expected: both PASS.
3. Run unit pins: go test -p 2 -count=1 -run 'TestMaskedSpanStability|TestMaskingFlagOffInert' ./internal/agent/
   Expected: PASS (flag-off byte-identical preserved).
4. Run full gate suite:
   go test -p 2 -tags e2e ./e2e/suites/context-engineering/ -count=1
   Expected: ok (F17-F19 + all context-eng gates).
5. Remove ALL probe logs from G-00T. gofmt. go build ./...
6. Report: root cause (one sentence), files changed, all test outputs.

**Verify:** gate suite ok; zero MASKWIRE/grep hits in diff; gofmt clean.

### Leaf G-02: land (orchestrator-executed, not dispatched)

**Objective:** commit the gap fix in the worktree; amend master.

**Steps (orchestrator in-session):**
1. Stage exactly: masking_test.go, loop_masking.go (probe removed),
   the hop file(s) from G-01, registry.go, components.go, loop.go
   (wiring), akv_client.go (post-with-option shape).
2. Run pre-commit-errors (MEEPT_PARALLEL_HOOKS=0) - must pass without
   --no-verify (Go files staged).
3. Commit: "fix(context-eng): F6 mask rewrite reaches dispatch view (gap G-0)"
4. Amend master.md tracking: branch 03 e2e row gate-GREEN note.
5. NEXT-STEPS.md: delete the F6 blocker section (resolved).

## Branch: 07-guardrails-docs (pre-existing, unblocks plan completion)

### Leaf 07-01: guardrails + docs (exists at
docs/plans/20261202-context-engineering/07-guardrails-docs/01-guardrails-docs.md)

Dispatch as-is after G-0 lands. Wall 20m, tier low. Do NOT re-author.

## Master amendments (after both branches COMPLETE)

1. master.md: branch 07 COMPLETE; F6 gate note GREEN.
2. Worktree merge: per isolation policy - every leaf REVIEWED, gates
   green, then merge plan/context-engineering to main in the primary
   checkout, re-run gate set on the merged diff.
3. Delete NEXT-STEPS.md blocker section (superseded by master note).
