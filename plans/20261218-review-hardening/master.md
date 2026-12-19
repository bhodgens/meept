# Review Hardening - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.
> Full operational detail: skill `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 5 gate leaves + 18 implementation leaves
- **Scope:** The P1/P2 findings from the 2026-12-18 readiness review
  (deleg_46fc5442) that the mission-control-foundation and overwatch trees
  do NOT cover: completion-integrity holes, silent durability degradation,
  security enforcement gaps, routing/state-model weaknesses, intake seam,
  Go health, docs drift.
- **Audit anchors:** every leaf cites file:line from the five audit
  transcripts under ~/.hermes/cache/delegation/live/deleg_46fc5442/.

## Goal

Close the residual gap between what meept claims (README: deterministic,
observable, does-not-trust-agent-honesty) and what the code enforces.
Three P1 items first: self-report completion paths (A), silent in-memory
durability fallback (B), missing registry-layer tool timeout (C). Then the
P2 set (D-N, P). Item O splits: transport context propagation (leaf 16) +
contextcheck trial (leaf 17); the god-file refactor is deferred with an
owner decision logged in Open Questions.

## Architecture

No new subsystems. Every change is a tightening of an existing seam:
task/agent completion gates, daemon boot wiring, internal/security +
internal/rpc enforcement points, internal/llm provider/quality tables,
internal/task state enum, internal/queue claim policy, internal/intake
poller seam, internal/transport ctx threading, docs. Config flags gate
behavior changes so operators can revert without a rebuild.

## Interface Contracts

### HI-1: Strict completion semantics (owner: 01, 02; gate: gate-integrity)

```
config: agent.completion_strict (bool, default true; schema.go + doc row)
Decision (pinned):
 D1 review-disabled path (internal/agent/tactical.go:2290-2296): step is
    stamped step.Unreviewed=true (new persisted step column, migrate step
    number appended) + tool-evidence requirement unchanged; with
    completion_strict=true a task with any Unreviewed step lacking
    Evidence rows CANNOT reach StateCompleted via the completion check
    (tactical.go:2412-2501 gains the check).
 D2 needs_info force-complete (tactical.go:2618-2626): step -> terminal
    StepNeedsInfo state (add to step lifecycle enum :145-154); task moves
    to StateAwaitingApproval (exists) instead of silent completion.
 D3 CompleteJob count-only auto-complete (internal/task/registry.go:672+):
    under completion_strict, auto-complete additionally requires
    task.AllStepsHaveTerminalEvidence() helper (new, internal/task).
Strict=false restores today's behavior exactly (rollback flag).
```

### HI-2: Durability degraded signal (owner: 04; gate: gate-durability)

```
type DegradedFlag: internal/daemon sets c.DegradedPersistence=true when
session SQLite create fails; boot logs ERROR (not Warn); status surfaces:
RPC status + GET /api/v1/status gain "persistence":"degraded";
config daemon.allow_in_memory (default false) -> boot FAILS when SQLite
init errors unless flag set. (components.go:3495-3505 seam.)
```

### HI-3: Registry tool timeout (owner: 03; gate: gate-integrity)

```
internal/tools/registry.go: Execute path wraps tool.Execute with
context.WithTimeout(ctx, perToolTimeout(tool)) when the tool declares no
self-timeout; default tools.default_timeout_secs (schema config, 120s);
typed ErrToolTimeout surfaces as normalized tool error (errcls
IsTimeout=true). MCP CallTool exempt (has own read ctx).
```

### HI-4: Blocked task state (owner: 12; gate: gate-routing-state)

```
internal/task/task.go enum gains StateBlocked (terminal? NO — non-terminal:
blocked -> executing|cancelled|failed legal; edges from pending/planning ->
blocked allowed; taskTransitions updated + validateTaskStateString set).
DependsOn cascade (tactical FailBlockedDependents) sets StateBlocked
instead of leaving pending-with-unmet-deps; metrics Blocked bool reads the
state. C3 graph JSON stays enum-strings (foundation contract unaffected —
string passthrough, clients render it).
```

### HI-5: Hard claim mode (owner: 13; gate: gate-routing-state)

```
config queue.hard_claims (bool, default false = today's soft behavior).
true: ClaimNextForAgent serves ONLY jobs with AgentID==claiming agent or
AgentID=="" (wildcard jobs stay open to all); WithAgentID doc updated.
```

### HI-6: Poller seam (owner: 15; gate: gate-intake)

```
internal/intake/poller.go: export the existing Poller interface (github.go
:3 calls it "the first Poller implementation" — promote it to named
interface file) + config-driven registry list intake.sources
([{kind:"github",repo:...},{kind:"webhook",...}]) + one non-GitHub
built-in source: webhook POST /api/v1/intake/events feeding the same
Projector.EnsureProjectionWithSteps path (projector.go:144).
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| G-INT | gate-integrity.md | leaf (gate) | none | 40K | W0 |
| G-DUR | gate-durability.md | leaf (gate) | none | 30K | W0 |
| G-SEC | gate-security.md | leaf (gate) | none | 35K | W0 |
| G-RTS | gate-routing-state.md | leaf (gate) | none | 45K | W0 |
| G-INTK | gate-intake.md | leaf (gate) | none | 25K | W0 |
| 01 | 01-selfreport-paths.md | leaf | G-INT | 70K | A |
| 02 | 02-completejob-evidence.md | leaf | G-INT, 01 | 45K | A2 |
| 03 | 03-registry-timeout.md | leaf | G-INT | 45K | B |
| 04 | 04-session-fallback-signal.md | leaf | G-DUR | 50K | C |
| 05 | 05-audit-retention.md | leaf | G-DUR | 45K | C |
| 06 | 06-ccr-test-backfill.md | leaf | none (test-backfill) | 45K | C |
| 07 | 07-send-confirm.md | leaf | G-SEC | 35K | D |
| 08 | 08-alloweduids-enforce.md | leaf | G-SEC | 40K | D |
| 09 | 09-injection-enforce.md | leaf | G-SEC | 55K | D |
| 10 | 10-vllm-providers.md | leaf | G-RTS | 45K | E |
| 11 | 11-unrated-quality.md | leaf | G-RTS | 40K | E |
| 12 | 12-blocked-state.md | leaf | G-RTS, 02 | 60K | E2 |
| 13 | 13-hard-claims.md | leaf | G-RTS | 45K | E |
| 14 | 14-checkpoint-spike.md | leaf (spike) | none | 55K | F |
| 15 | 15-intake-seam.md | leaf | G-INTK | 60K | G |
| 16 | 16-transport-ctx.md | leaf | none | 70K | G2 |
| 17 | 17-contextcheck-trial.md | leaf | 16 | 40K | H |
| 18 | 18-doc-drift.md | leaf | none | 45K | H |

## Dispatch Protocol

Phase 0 — Test Gate: dispatch G-INT, G-DUR, G-SEC, G-RTS, G-INTK in one
call (file-disjoint *_test.go across packages). Leaf 06 is a
test-backfill: exempt from RED-for-missing-impl rule (implementation
exists; tests must be GREEN and honest — vacuity check: kill each TTL /
expiry behavior comment temporarily, confirm the test dies; record the
activation proof in report). Validate gates in-session vs matrix, commit,
TESTS_VALIDATED.

Phase 1 — Wave A-E parallel across branches (group letters = file
ownership): 01,03,04,05,06,07,08,09,10,11,13,14,15,18 minus same-package
clashes: dispatch order W1 = 01,03,04,05,06,07,10 (cap-fill, disjoint
files); W2 = 02 (after 01 — both tactical/registry task-integrity files,
serialized), 08,09,11,13,14,15,18; W3 = 12 (after 02; touches task
transitions + depends on completion checks settled), 16 (transport, any
time after W0 — file-disjoint), then 17 after 16.

Gate rule: impl leaves stay PENDING until their branch gate is
TESTS_VALIDATED. 06/14/16/17/18 have no gate rows; their verification is
named per-leaf (matrix substitutes column).

Review each return in-session; pass -> commit exact files; max 3
iterations.

File-serialization overrides: internal/task written 02 -> 12 (pinned);
internal/agent/tactical.go written by 01 ONLY (02 uses registry.go +
task helper file; spike 14 writes docs only); config/schema.go touched by
01 (flag), 03 (timeout), 04 (allow flag), 12 (state strings only via
task pkg), 13, 15 — schema.go is HOT: schedule schema edits SEQUENTIALLY
in order 01, 03, 04, 13, 15 (each after previous REVIEWED); every leaf
re-reads schema.go fresh (pitfall-19).

## Review Checklist

Orchestrator (main model) verifies each child in-session:

- [ ] All leaf tasks implemented; contracts HI-1..6 exact
- [ ] Gate tests GREEN, gate files unmodified (diff = NEEDS_FIXES)
- [ ] Behavior-change leaves ship a config flag with documented default
- [ ] Existing pinned tests (transitions_test, h5/stale-completion pins,
      quota/breakers e2e inventories) still green — no weakening
- [ ] Go conventions: ctx-first, %w, slog, table-driven, migrate registry
      for schema changes
- [ ] No debug artifacts; no line-number corruption
- [ ] pitfall-49: enforcement paths have callers + tests (grep)

Output: APPROVED or specific gaps.

## Coding Conventions

- **Go:** go.mod toolchain; internal/migrate registry for any column/state
  persistence change; errcls for new error classes; slog fields
  snake_case.
- **Config:** every new key in internal/config/schema.go with default +
  Validate() coverage + docs/reference row.
- **Tests:** table-driven; `go test ./internal/<pkg> -run '<p>' -count=1`;
  behavior-preserving refactors (16) prove parity via existing suites
  first.
- **Flags:** strictness changes default ON only where a rollback flag
  exists; document in docs/features.md.

## Requirement Traceability

| Req | Source (audit finding) | Plan element | Verified by |
|-----|------------------------|--------------|-------------|
| R-A | Self-report paths (tactical :2290/:2618, registry :672) | 01, 02 / HI-1 | G-INT TestStrictCompletion_* |
| R-B | Silent in-memory fallback (components.go:3495) | 04 / HI-2 | G-DUR TestDegradedPersistence_* |
| R-C | No registry tool timeout | 03 / HI-3 | G-INT TestRegistryTimeout_* |
| R-D | 'blocked' not a TaskState | 12 / HI-4 | G-RTS TestBlockedState_* |
| R-E | send_message confirmation-free seed | 07 | G-SEC TestSeedConfirmation_* |
| R-F | AllowedUIDs logged-never-enforced | 08 | G-SEC TestAllowedUIDs_* |
| R-G | Injection detection warn-only | 09 | G-SEC TestInjectionEnforce_* |
| R-H | Audit chain unbounded, no prune | 05 | G-DUR TestAuditRetention_* |
| R-I | CCR store zero test sites | 06 | test-backfill activation proofs |
| R-J | vLLM/llama-server not first-class | 10 | G-RTS TestLocalProvidersFirstClass |
| R-K | Unrated models silently lose quality routing | 11 | G-RTS TestUnratedPolicy_* |
| R-L | No generic mid-mission checkpoint/resume | 14 (spike -> decision) | design doc + verdict |
| R-M | Soft assignment: any worker claims any job | 13 / HI-5 | G-RTS TestHardClaimMode |
| R-N | Intake GitHub-specific | 15 / HI-6 | G-INTK TestPollerSeam_* |
| R-O1 | transport ctx-thin (3/97) | 16 | existing suite parity + propagation test |
| R-O2 | contextcheck disabled | 17 | trial report + per-package enable |
| R-O3 | 20 god files >3k lines | DEFERRED — owner decision (Open Q1); recommend gh issue | n/a |
| R-P | docs/reference drift beyond foundation-11 scope | 18 | cross-ref sweep |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| G-INT | PENDING | 0 | |
| G-DUR | PENDING | 0 | |
| G-SEC | PENDING | 0 | |
| G-RTS | PENDING | 0 | |
| G-INTK | PENDING | 0 | |
| 01 | PENDING | 0 | |
| 02 | PENDING | 0 | |
| 03 | PENDING | 0 | |
| 04 | PENDING | 0 | |
| 05 | PENDING | 0 | |
| 06 | PENDING | 0 | |
| 07 | PENDING | 0 | |
| 08 | PENDING | 0 | |
| 09 | PENDING | 0 | |
| 10 | PENDING | 0 | |
| 11 | PENDING | 0 | |
| 12 | PENDING | 0 | |
| 13 | PENDING | 0 | |
| 14 | PENDING | 0 | |
| 15 | PENDING | 0 | |
| 16 | PENDING | 0 | |
| 17 | PENDING | 0 | |
| 18 | PENDING | 0 | |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| G-INT | 25m | 70 | full | none |
| G-DUR | 15m | 50 | full | none |
| G-SEC | 20m | 60 | full | none |
| G-RTS | 25m | 70 | full | none |
| G-INTK | 12m | 40 | low | none |
| 01 | 30m | 130 | full | none |
| 02 | 20m | 80 | full | none |
| 03 | 20m | 80 | low — HI-3 mechanical | none |
| 04 | 20m | 80 | low — HI-2 mechanical | none |
| 05 | 20m | 80 | full — retention policy edge cases | none |
| 06 | 20m | 70 | full — activation proofs | none |
| 07 | 12m | 45 | low — seed + bump migration | none |
| 08 | 15m | 55 | full — accept-path rejection | none |
| 09 | 25m | 100 | full | none |
| 10 | 20m | 80 | low — catalog entries per HI | none |
| 11 | 20m | 70 | full | none |
| 12 | 25m | 110 | full — vocabulary sweep | none |
| 13 | 20m | 80 | full — claim SQL edges | none |
| 14 | 30m | 90 | full — spike | none |
| 15 | 25m | 100 | full | none |
| 16 | 30m | 130 | full — parity-critical | full-package `go test ./internal/transport -count=1` |
| 17 | 15m | 50 | low | golangci run (~5m) |
| 18 | 20m | 70 | low — mechanical doc sweep | none |

Dispatch policy: one delegate_task call per wave, tasks[] sized to the
cap over file-disjoint leaves; low-tier briefs open with the MECHANICAL
LEAF line.

## Integration Test Plan

1. `make build` + `make test` (bounded sweep ~20m, the integration gate).
2. Strict-mode behavior: scripted task with review disabled -> task does
   NOT complete without evidence (strict=true); completes with
   completion_strict=false.
3. Boot with corrupted sessions.db path -> daemon refuses unless
   daemon.allow_in_memory; /api/v1/status shows degraded when set.
4. Fake hung tool -> registry timeout fires before watchdog.
5. e2e/suites/breakers + state-restart + task-approval still green.
6. `gofmt -l` + `make lint` clean; contextcheck trial report committed.

## Test Gate

Test leaves: G-INT, G-DUR, G-SEC, G-RTS, G-INTK — dispatched Phase 0,
validated by the control agent in-session.

| # | Feature | Source | Unit tests | E2E | Status |
|---|---------|--------|-----------|-----|--------|
| F1 | strict completion (D1/D2/D3) | 01, 02 / HI-1 | G-INT TestStrictCompletion_Unreviewed/NeedsInfo/CountOnly | integration 2 | PENDING |
| F2 | registry timeout | 03 / HI-3 | G-INT TestRegistryTimeout_Fires/PerToolOverride/MCPExempt | integration 4 | PENDING |
| F3 | degraded persistence | 04 / HI-2 | G-DUR TestDegradedBoot_Refuses/SurfacesStatus | integration 3 | PENDING |
| F4 | audit retention | 05 / HI-3-adjacent | G-DUR TestAuditRetention_PruneBoundary | n/a | PENDING |
| F5 | send_message confirm | 07 | G-SEC TestSeedSendConfirmation | n/a | PENDING |
| F6 | AllowedUIDs enforce | 08 | G-SEC TestAllowedUIDs_Rejects | n/a | PENDING |
| F7 | injection enforce | 09 | G-SEC TestInjectionQuarantine_* | n/a | PENDING |
| F8 | local providers | 10 | G-RTS TestVLLMLlamaFirstClass | n/a | PENDING |
| F9 | unrated policy | 11 | G-RTS TestUnrated_* | n/a | PENDING |
| F10 | blocked state | 12 / HI-4 | G-RTS TestBlockedState_Legal/Illegal | state-restart suite | PENDING |
| F11 | hard claims | 13 / HI-5 | G-RTS TestHardClaim_* | n/a | PENDING |
| F12 | poller seam | 15 / HI-6 | G-INTK TestPollerWebhook_* | n/a | PENDING |
| — | test-backfill 06; spikes 14; refactors 16-18 | | substitute: activation proofs / design verdict / existing-suite parity / cross-ref grep | | n/a |

Statuses: PENDING | DELTA | VALIDATED. Delta log: (empty)

## Dispatch Addenda (dated)

### A1 — 2026-12-19: gate placement + tag protocol (inherited from foundation execution)

1. Test-tier rule (root AGENTS.md): no new unit test files for new
   features; hermetic e2e tier instead (docs/workflows/e2e-testing.md).
   Gate-leaf doc file paths naming internal/*_gate_test.go are OVERRIDDEN:
   - G-INT -> e2e/suites/harden-completion/ (HI-1 + HI-3)
   - G-DUR -> e2e/suites/harden-durability/ (HI-2 + audit retention)
   - G-SEC -> e2e/suites/harden-security/ (E/F/G)
   - G-RTS -> e2e/suites/harden-routing/ (HI-4/HI-5/J/K)
   - G-INTK -> e2e/suites/harden-intake/ (HI-6)
2. RED gates must NOT be committed uncompilable: the pre-commit U1000
   staticcheck lane loads tagged test packages. Every gate file carries
   `//go:build e2e && harden_<area>_pending` (line 1, before package).
   Impl leaves lift ONLY their own ` && harden_<area>_pending` token.
   Each suite dir gets a docs-only doc.go (package clause + note) so the
   analyzer lane loads it. Manifest registration (suites + path_map) is
   ORCHESTRATOR-owned at gate commit — leaves never edit e2e/manifest.json.
3. Module-internal assertions (transition tables, EffectiveModel-style)
   work fine from e2e suite packages — suites import internal/... directly
   (precedent: foundation mission-reopen T-G3 suite).
4. Shared helpers inside a suite that split-lands across leaves: put
   helpers in their own *_test.go with the pending tag, or duplicate;
   decide at gate validation, record in tracking (foundation precedent:
   mission-reopen split reopen_gate/verifier_gate/helpers).
5. Disk: /Volumes/tmp runs hot (99% observed 2026-12-19). Scratch under
   $TMPDIR per session; test runs may need GOTMPDIR/GOCACHE redirected.

## Open Questions

1. R-O3 god files (agent/loop.go 13.7k lines, daemon/components.go 13k,
   config/schema.go 7.9k): split campaign is large and cross-cutting.
   RESOLVED 2026-12-18 (owner): deferred to dedicated tree — tracked as
   bhodgens/meept#251 with prerequisites + revisit measures. Not in this
   tree.
2. HI-1 strict default. RESOLVED 2026-12-18 (owner ruling: "true"):
   agent.completion_strict defaults true — tasks with unreviewed,
   evidence-less steps cannot complete. The false side stays fully pinned
   by G-INT regression cases (old behavior preserved for rollback).
   Release note row required at leaf 01 commit time (behavior change for
   existing installs).
3. 05 audit retention: prune-by-age vs prune-by-count vs export-then-prune;
   tree specifies age+count dual policy with anchor digest preserved —
   adjust at gate validation if the auditlog open-question trigger
   (store.go:31) landed meanwhile.
4. 14 spike verdict gates a follow-on tree; no impl promised.

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- Sibling-session check before wave 1 (`git worktree list`); isolation
  worktree mandatory; schema.go serialization order is the tree's tightest
  constraint — do not parallelize around it.
- 12 depends on 02 because both touch internal/task completion semantics;
  keep the order pinned even if waves allow otherwise.
- 16 (transport ctx) must not change public behavior; if any exported
  signature must gain ctx, list it as a breaking-change note for the
  orchestrator to review before commit.
