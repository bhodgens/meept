# Swarm Research Loop (Relay Legs, Greedy Seeding, Budget Pool) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch runs a tests-first gate:
> the failing tests ALREADY EXIST and are committed - your job is to make
> them pass; do NOT delete, skip, weaken, or rewrite any gate test (report
> suspected-wrong gate tests to the orchestrator instead). Do NOT commit -
> the orchestrator handles all git operations after review. Do NOT use
> read_file on existing source files - explore with search_files or terminal
> cat. After writing a file, do NOT read it back - write once and stop.
> Report what you built, files touched, and any deviations.

## Meta

- **Parent:** ../master.md
- **Scope:** internal/swarm/loop.go: the worker-slot research loop - leg acquisition, greedy global-best seeding, tier portfolio, budget pool with hot-editable ceiling, and the workspace-amnesia staging contract enforced through the Spawner interface.
- **Dependencies:** leaves 01 (Store/State), 02 (Runner), 03 (Referee) - all coded against contracts; leaf 04 integrates them.
- **Estimated Context:** 85K
- **Budget:** wall 35m | tool calls 140 | thinking full
- **Budget exceptions:** full internal/swarm suite run (`go test ./internal/swarm/... -count=1`, ~5m bounded) - a declared bounded sweep the stall watchdog must read as progress
- **Concurrency Group:** C
- **Issues:** bhodgens/meept#484 (epic #480)
- **Audit references:** master.md contract C5; Requirements R1, R2, R5, R6, R7

## Goal

The loop is the swarm: K slots, each running short-lived relay legs. Every
leg seeds from the current global best artifact, gets a stretch target from
the tier portfolio, runs to completion (or budget), and its end state is
recorded. The loop owns the budget pool (no new leg spawns past the total
ceiling) and the reset policy (referee verdicts arrive via the Spawner's
LegOutcome in v1 - the daemon-side Spawner runs the referee cadence inside
the leg; leaf 04 consumes stop reasons, it does not stream referee checks).

## Context

Worker legs are delegated to a Spawner interface (contract C5) - the loop
NEVER talks to the agent layer directly (daemon wiring is leaf 05's C7).
Greedy mode: every leg's LegRequest carries StartScore + the keep files from
Store.LoadBest at ACQUISITION time. Legs run concurrently per slot
(goroutine per slot), sequentially per slot.

- internal/swarm/{plan,state,eval,referee}.go - leaves 01-03, all contract-stable
- The amnesia rule: LegRequest.WorkDir is STAGED FRESH per leg by the
  Spawner implementation; the LOOP asserts the contract by including
  KeepFiles + StartScore and never passing ledgers/history into LegRequest.
  A test proves the LegRequest shape carries no history fields.

## Verified Anchors

- internal/swarm/state.go - [Store.LoadBest, State.IncumbentScore, State.ConsecStalls, AppendHistory] - loop inputs/outputs (contracts C1/C2)
- internal/swarm/referee.go - [Tier, Referee.StretchTarget, EvalEvent] - target generation (contract C4)
- internal/swarm/eval.go - [Runner.VerifyCandidate] - host verification at leg completion (contract C3)
- plans/20261227-swarm-agent/master.md - contract C5 - exact LegRequest/LegOutcome/Options shapes

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
type Spawner interface{ SpawnLeg(ctx context.Context, req LegRequest) (LegOutcome, error) }
type LegRequest struct{ Leg, Slot int; Goal string; KeepFiles []string; StartScore float64; Target *float64; WorkDir string; EvalShimPath string; BudgetCents int64 }
type LegOutcome struct{ SessionID string; StopReason string; SpentCents int64; EndScore float64 }
type Options struct{ Workers int; Legs int; Plan *Plan; RefereeEnabled bool; PlateauThreshold int; StaleGenSeeding bool }
func NewLoop(store *Store, runner *Runner, ref *Referee, spawner Spawner, opts Options) *Loop
func (o *Loop) Run(ctx context.Context) (*State, error)
func (o *Loop) SetTotalBudget(cents int64) // hot-edit: takes effect at next leg acquisition
func SelectTier(slot, leg int, consecStalls int, parallel bool) Tier // exported for tier tests
```

### What This Leaf Consumes

- C2 Store - LoadBest/SaveState/AppendHistory - leaf 01
- C3 Runner.VerifyCandidate - leaf 02
- C4 Referee.StretchTarget - leaf 03

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Loop runs to drain | Create: internal/spawn... internal/swarm/loop.go + loop_budgets.go | `go test ./internal/swarm/ -run TestLoopRunDrains -count=1` | Loop undefined | With Workers=2, Legs=4, a stub Spawner returning fixed outcomes: Run returns after exactly 4 legs, State.CompletedLegs has 4 LegRecords, history.jsonl has 4 lines, state persisted | Given 4 legs workers=2; When Run; Then 4 records, stop reasons drained into state |
| T2 | Greedy seeding + tier portfolio | Create: internal/swarm/loop.go | `go test ./internal/swarm/ -run TestLoopGreedySeeding -count=1` | no seeding test | Stub Spawner records LegRequests: every leg after the first carries LoadBest score as StartScore; SelectTier cycles tight/medium/bold across slots when parallel and steps to tight when ConsecStalls>=2; first-ever leg target is nil (unhinted) | Given workers=3 legs 1-3; When inspect recorded targets; Then tiers are a 3-way portfolio and leg 1 target is nil |
| T3 | Leg completion: host verification + promotion | Create: internal/swarm/loop.go | `go test ./internal/swarm/ -run TestLoopPromotion -count=1` | no promotion test | On LegOutcome with EndScore better than incumbent: VerifyCandidate runs, on success Store.PromoteBest + SaveState + ConsecStalls=0; on worse: incumbent unchanged, ConsecStalls++ | Given leg 2 outcome EndScore=880 vs incumbent 900; When leg completes; Then incumbent becomes 880 and stall count resets |
| T4 | Budget pool + hot edit | Create: internal/swarm/loop_budgets.go | `go test ./internal/swarm/ -run TestBudgetPool -count=1 -run 'TestBudgetPool|TestHotBudgetEdit'` | budget pool missing | Pool tracks committed+spent cents across slots; no new leg acquires when total ceiling - spent < min-leg reserve; SetTotalBudget mid-run takes effect at next acquisition (stub asserts a leg was refused before, granted after) | Given ceiling 1000, spent 950; When acquire; Then refused; SetTotalBudget(2000); When acquire; Then granted |
| T5 | Stale-generation hedge, default OFF | Create: internal/swarm/loop.go | `go test ./internal/swarm/ -run TestStaleGenDefaultOff -count=1` | no flag test | Options zero value has StaleGenSeeding==false; when false, every LegRequest seeds from current LoadBest (asserted via stub); when true, every Nth leg (N=4) seeds from the PREVIOUS generation's best (store keeps per-generation copies under .swarm/best/gen-XX/ - add Store.SaveGenerationBest + LoadGenerationBest in this leaf; store file edits limited to state.go append-only additions) | Given flag false; When 6 legs; Then all seed from current best. Flag true -> leg 4 seeds from gen-1 best |
| T6 | LegRequest amnesia shape | Create: internal/swarm/loop.go (assert in tests) | `go test ./internal/swarm/ -run TestLegRequestAmnesia -count=1` | no test | LegRequest JSON marshal contains NO keys for history/ledger/memory/session-context (only contract C5 fields); loop passes no State object into LegRequest | Given a LegRequest; When json.Marshal; Then keys == {leg,slot,goal,keep_files,start_score,target,work_dir,eval_shim_path,budget_cents} |

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] Interface contracts satisfied exactly (C5 shapes)
- [ ] All files at exact specified paths
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep - no RPC, no daemon wiring, no CLI in this leaf

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; gate tests untouched and GREEN
- [ ] Contract C5 exact: LegRequest/LegOutcome/Options field names
- [ ] Greedy seeding uses LoadBest at ACQUISITION (not stale closure reads)
- [ ] Budget pool refuses, never goes negative; hot edit honored
- [ ] StaleGenSeeding default false and inert when false
- [ ] No scope creep; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- EXTENSION SEAM (record in code comment at the leg-completion site, do not
  implement): nanoclimb promotes MID-LEG via a host eval IPC server
  (src/eval.rs WorkerEvalServer). v1 promotes at leg completion. The
  Spawner interface is the seam - a v2 Spawner can report mid-leg events.
- Referee cadence INSIDE a live leg (context-window / wall-clock triggers)
  is owned by the daemon Spawner implementation (leaf 05's wiring), not by
  the loop. The loop only consumes stop reasons. Keep it that way: the
  loop stays model-free except for stretch targets via Referee.
- Goroutine discipline: one goroutine per slot; shared state guarded by a
  mutex; never share Store pointers across goroutines without the lock.
- Float comparisons always via Plan.IsBetter (epsilon), never raw <.
