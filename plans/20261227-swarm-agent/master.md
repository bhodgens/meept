# Swarm Research Agent (nanoclimb-pattern) - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work,
> (3) re-dispatch if incomplete, (4) track completion.
> Do NOT implement code yourself. All implementation happens in leaf agents.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 6 documents under this node (00T test gate + 5 leaves)
- **Scope:** Add a swarm research agent engine to meept: clean-reset relay legs with a referee, greedy global-best sharing, numeric stretch targets, and a shared budget pool, fronted by a routable agent surface. Dark by default.

## Goal

Port the nanoclimb (github.com/paradigmxyz/nanoclimb, commit bd6ecb14) relay/swarm
pattern into meept as a daemon-side engine plus a thin agent surface. Meept users
hand the swarm a goal with an objective numeric evaluator (a command that prints
a score). The engine runs K short-lived worker legs against wiped workspace
copies, inheriting ONLY the current best verified artifact. A stateless LLM
referee decides when a leg is locked into local tuning and fires a reset. On
reset, a stateless stretch-target call emits one concrete numeric target.
Improvements are re-verified by the host on a clean tree and promoted globally,
including mid-leg. The whole feature ships behind `[swarm] enabled=false`.

Source of truth for the pattern: the review in this session and the clone at
/Volumes/tmp/nanoclimb-review (key files: src/runner.rs, src/referee.rs,
src/plan.rs, src/eval.rs). Meept adaptation decisions from the review:
agent type is the interface, engine lives beside the delegate machinery.

## Architecture

New Go package `internal/swarm` owns the engine: plan parse/validate, file-based
state (.swarm/ in the target workspace), host-side eval runner, referee,
stretch-target generation, and the worker-slot loop. The package takes LLM
completion and child-spawn behavior via injected interfaces (no imports from
internal/agent or internal/employee; the daemon wires them, mirroring the
employee_service_adapter / n8n_bridge precedent). Worker legs are meept
delegate spawns in Mode "spawn" with task-scope briefs - fork is forbidden
here because context amnesia is the mechanism. Host-side verification is the
trust boundary: workers never score themselves and never write .swarm/.
RPC + CLI surfaces land in the daemon layer; a swarm-researcher roster agent
(AGENT.md frontmatter, intents) makes the capability routable.

## Interface Contracts

### C1: SwarmPlan

```
// internal/swarm/plan.go
type Direction string // "minimize" | "maximize"

type Plan struct {
    Goal           string    `json:"goal"`
    Keep           []string  `json:"keep"`            // submission files preserved across legs
    EvalCommand    string    `json:"eval_command"`
    Direction      Direction `json:"direction"`
    Unit           string    `json:"unit,omitempty"`
    BaselineScore  float64   `json:"baseline_score"`
    LegBudgetCents int64     `json:"leg_budget_cents"`
    TotalBudgetCents int64   `json:"total_budget_cents"` // hot-editable mid-run
    EvalTimeoutSecs int      `json:"eval_timeout_secs"`
}

func ParsePlan(data []byte) (*Plan, error)          // validates: keep non-empty, eval non-empty, budgets > 0, finite baseline
func (p *Plan) IsBetter(candidate, incumbent float64) bool  // direction-aware, epsilon 1e-9
// Owner: 01-swarm-state.md
// Consumers: 02-swarm-eval.md, 03-swarm-referee.md, 04-swarm-loop.md
```

### C2: SwarmState + file store

```
// internal/swarm/state.go
type State struct {
    IncumbentScore float64      `json:"incumbent_score"`
    IncumbentLeg   int          `json:"incumbent_leg,omitempty"`
    CompletedLegs  []LegRecord  `json:"completed_legs"`
    ConsecStalls   int          `json:"consecutive_stalls"` // pool-level stalled waves
}

type LegRecord struct {
    Leg          int     `json:"leg"`
    Slot         int     `json:"slot"`
    StartScore   float64 `json:"start_score"`
    EndScore     float64 `json:"end_score"`
    StopReason   string  `json:"stop_reason"` // "reset" | "budget" | "error" | "drain"
    SpentCents   int64   `json:"spent_cents"`
    CompletedAt  time.Time `json:"completed_at"`
}

type Store struct{ /* root: <workspace>/.swarm */ }
func OpenStore(root string) (*Store, error)
func (s *Store) LoadPlan() (*Plan, error); func (s *Store) WritePlan(*Plan) error
func (s *Store) LoadState() (*State, error); func (s *Store) SaveState(*State) error
func (s *Store) AppendHistory(rec LegRecord) error        // history.jsonl, append-only
func (s *Store) PromoteBest(files map[string][]byte) error // atomic write into .swarm/best/
func (s *Store) LoadBest() (map[string][]byte, float64, error)
// Layout: .swarm/{plan.json,state.json,history.jsonl,best/,scratch/} - .swarm/ is
// ALWAYS excluded from worker workspaces (worker copies contain only base repo + keep files).
// Owner: 01-swarm-state.md
// Consumers: 02, 03, 04, 05
```

### C3: Eval runner + verified promotion

```
// internal/swarm/eval.go
type EvalResult struct {
    Score    float64
    Output   string // bounded tail
    Duration time.Duration
}

type Runner struct{ /* eval cmd, timeout, keep files */ }
func NewRunner(plan *Plan) *Runner
func (r *Runner) EvaluateDir(dir string) (*EvalResult, error)
    // copies dir to throwaway scratch, copies keep files from candidate,
    // runs EvalCommand with cwd=scratch, parses score from output.
    // Score syntax: first line matching `SWARM_SCORE: <number>` wins; else last
    // finite float on stdout. Returns error when no score parses.
func (r *Runner) VerifyCandidate(candidateDir string, incumbent float64, promote func(map[string][]byte, float64) error) (bool, *EvalResult)
    // evaluate on a clean copy; when IsBetter(score, incumbent) call promote and return true.
// Owner: 02-swarm-eval.md
// Consumers: 04-swarm-loop.md
```

### C4: Referee + stretch targets

```
// internal/swarm/referee.go
type CompletionFunc func(ctx context.Context, systemPrompt, userPrompt string) (string, error) // stateless single call

type RefereeVerdict struct {
    PlateauScore int    `json:"plateau_score"` // 0..100
    Decision     string `json:"decision"`      // "CONTINUE" | "RESET"
    Reason       string `json:"reason"`
}

type Referee struct{ /* complete CompletionFunc, threshold (default 80) */ }
func (r *Referee) Check(ctx context.Context, in RefereeInput) (*RefereeVerdict, error)
type RefereeInput struct {
    Goal string; KeepFiles []string; Direction Direction; Baseline, StartScore, BestScore float64
    EvalEvents []EvalEvent; RecentSteps []string; ElapsedSecs float64
}
// Prompt encodes BOTH gates: (1) past initial build-and-test, (2) locked into
// local tuning on a frozen architecture. RESET only when decision==RESET AND
// plateau>=threshold. Prompt line "choose CONTINUE whenever there is
// reasonable doubt" is CONTRACT - keep it verbatim.

func (r *Referee) StretchTarget(ctx context.Context, scores []float64, best float64, tier Tier) (float64, error)
type Tier string // "tight" | "medium" | "bold"
// Output: ONE concrete number, zero algorithmic prose (stateless prompt).
// Tier semantics: tight ~1.5-3%, medium ~4-6%, bold ~8-12% steps; fallback on
// parse failure = mechanical step of the given % toward the direction.
// Owner: 03-swarm-referee.md
// Consumers: 04-swarm-loop.md
```

### C5: Loop

```
// internal/swarm/loop.go
type Spawner interface {
    // Run one worker leg: fresh wiped workspace (base repo + keep files ONLY,
    // no .git/.swarm/ledgers/agent-home), task-scope brief with goal + start
    // score + stretch target + eval shim instructions. Returns leg spend.
    SpawnLeg(ctx context.Context, req LegRequest) (LegOutcome, error)
}
type LegRequest struct {
    Leg, Slot int; Goal string; KeepFiles []string
    StartScore float64; Target *float64 // nil = unhinted first leg
    WorkDir string; EvalShimPath string; BudgetCents int64
}
type LegOutcome struct {
    SessionID string; StopReason string; SpentCents int64; EndScore float64
}

type Options struct {
    Workers int; Legs int; Plan *Plan
    RefereeEnabled bool; PlateauThreshold int // default 80, never lowers on stalls
    StaleGenSeeding bool // R7 hedge, default OFF
}
func (o *Loop) Run(ctx context.Context) (*State, error)
// Greedy mode: every slot's leg seeds from Store.LoadBest; mid-leg promotion is
// OPTIONAL in v1 (poll per completed leg is the minimum; see leaf 04 T4 note).
// Tier portfolio across slots: tight/medium/bold cycling per selectTier;
// step down to tight after >=2 consecutive stalled waves.
// Owner: 04-swarm-loop.md
// Consumers: 05-swarm-surface.md
```

### C6: RPC + CLI surface

```
// daemon RPC (internal/daemon/swarm_rpc.go, server.RegisterHandler pattern):
swarm.start  params: {workspace: string, goal?: string, workers?: int, budget_cents?: int64}
              -> {plan_path, baseline_score, status}
swarm.status params: {workspace: string}
              -> {state: State, plan: Plan, running: bool}
swarm.stop   params: {workspace: string} -> {stopped: bool}
// CLI (cmd/meept/agents_cmd.go or new swarm_cmd.go):
meept swarm init --keep <file> --eval "<cmd>" --min|--max [--unit u] [--budget-usd N] "<GOAL>"
meept swarm run  [--workers N] [--budget-usd N] [--legs N]
meept swarm status ; meept swarm eval [--best]
// Config: internal/config/schema_swarm.go -> [swarm] { enabled=false, default_workers=4, leg_budget_usd=45, plateau_threshold=80 }
// Owner: 05-swarm-surface.md
// Consumers: docs
```

### C7: Wiring seams (daemon-side)

```
// internal/daemon/swarm_wiring.go: constructs the Loop with:
//   - CompletionFunc backed by the daemon's LLM client (referee model)
//   - Spawner backed by internal/agent delegate Mode:"spawn" (task scope, NEVER fork)
//   - runner.NewRunner from the plan
// Gated: only wired when cfg.Swarm.Enabled. Not wired = surfaces return a
// clear "swarm disabled" error, never a silent no-op.
// Owner: 05-swarm-surface.md (wiring) + 04 (interfaces already in C5)
```

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-swarm-tests.md | leaf (test gate) | none | 40K | A |
| 01 | 01-swarm-state.md | leaf | none | 60K | A |
| 02 | 02-swarm-eval.md | leaf | 01 contract C1/C2 | 65K | B |
| 03 | 03-swarm-referee.md | leaf | 01 contract C1 | 55K | B |
| 04 | 04-swarm-loop.md | leaf | 02, 03 | 85K | C |
| 05 | 05-swarm-surface.md | leaf | 04 | 70K | D |

Same-letter children dispatch together. 00T + 01 share group A but touch
disjoint files (00T writes only test files under internal/swarm/ with _test
suffixes; 01 owns non-test files) - file-disjoint, safe to run in one wave.

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T-swarm-tests.md first: tests only, fail RED for
missing-implementation reasons. Validate in-session against the Test Gate
matrix below; on delta, the LESSER artifact updates to the GREATER. Commit
gate tests, set 00T COMPLETE. Implementation dispatches only after
TESTS_VALIDATED.

### Phase 1: Dispatch Group A (00T + 01 together)

Dispatch via `delegate_task`, one wave. Context per child: full leaf text +
this orchestrator's C-contracts + coding conventions + verified anchors +
the no-commit / no-git-add / no-read_file / write-once-and-stop rules +
the discovered-issue reporting rule (implementer lists every NEW problem
found, with evidence; orchestrator files each as a GitHub issue at
discovery).

### Phase 2: Groups B, C, D in order

- Group B (02 + 03) after 01 reaches REVIEWED. File-disjoint: 02 owns
  internal/swarm/eval.go, 03 owns internal/swarm/referee.go. Both are
  same-package leaves - briefs must pin "do not touch files owned by the
  sibling leaf" per the same-package concurrency rule.
- Group C (04) after 02 and 03 REVIEWED.
- Group D (05) after 04 REVIEWED.

### Phase 3: Review and Commit Each Child

Orchestrator reviews in-session (never a delegated reviewer): read the
changed files, verify contract fields EXACTLY, run the leaf verify commands,
grep for debug artifacts and line-number corruption. Pass: stage ONLY the
leaf's files, commit with leaf id in the message, update the tracking table.
Fail: re-dispatch with findings, max 3 cycles, then escalate.

### Phase 4: Integration Review

After 05 REVIEWED: run `go build ./...`, `go vet ./...`, the full swarm
package suite, and `make docs-check` (05 regenerates docs; the gate is hard
CI). Verify end-to-end: init a plan on examples/toy-schedule from the
nanoclimb clone, run 2 legs with workers=2 against a stub Spawner in tests,
and confirm history.jsonl + promotion behave per contract. Commit
integration fixes, set all children COMPLETE.

## Review Checklist

The orchestrator (main model) verifies each child in-session:

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (exact JSON field names, signatures, paths)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
      (any such diff = automatic NEEDS_FIXES)
- [ ] Tests written and passing (TDD followed)
- [ ] Code follows project conventions
- [ ] No scope creep; no obvious bugs or security issues
- [ ] No debug artifacts (print debugging, TODOs, placeholders,
      commented-out code)
- [ ] No line-number corruption (`     N|` prefixes) in source files
- [ ] Swarm-specific: workers NEVER read or write .swarm/ directly; all
      scoring flows through the host runner

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- **Language:** Go 1.27+ (go.mod governs; never pin a toolchain by hand)
- **Naming:** exported types get doc comments; swarm domain words follow
  nanoclimb naming (leg, slot, incumbent, promotion, referee, tier)
- **Error handling:** wrap with `fmt.Errorf("swarm <context>: %w", err)`; return early
- **Testing:** table-driven, `*_test.go` beside source, no golden files unless contract-pinned
- **JSON:** exact field names from contracts C1-C6 - paraphrasing a field name is a review failure
- **Config:** durations as seconds ints (avoid the config-json5 duration landmine); budgets in cents (int64)
- **Formatting:** gofmt + go vet clean before reporting
- **Gate note:** new package internal/swarm needs path_map/allowlist entries
  in the same commit as the code (new-package commit checklist) - orchestrator
  handles this at 01's commit, not the leaf agent

## Requirement Traceability

| Req | Source (user words, verbatim when possible) | Plan element | Verified by |
|-----|---------------------------------------------|--------------|-------------|
| R1 | "create a new 'agent' type, a swarm, specifically for research" | 04 Loop + 05 agent surface | Test Gate F1, F6 |
| R2 | "clean-reset relay legs, only best artifact inherited" | 04 T2 staging via C5 Spawner | F2 |
| R3 | "referee-gated resets... stateless, CONTINUE on doubt" | 03 referee (C4 verbatim prompt line) | F3 |
| R4 | "numeric stretch targets, zero algorithmic prose" | 03 StretchTarget tiers | F4 |
| R5 | "greedy global-best sharing... host re-verifies, promotes" | 02 VerifyCandidate + 04 greedy seeding | F5 |
| R6 | "shared budget pool, per-leg caps, hot-editable ceiling" | 01 Plan.TotalBudgetCents + 04 pool | F6 |
| R7 | "stale-generation seeding hedge behind a flag" | 04 Options.StaleGenSeeding (default OFF) | F7 |
| R8 | "chat/CLI surface to start, status, stop" | 05 C6 RPC + CLI | F8 |
| R9 | "dark by default - [swarm] enabled=false" | 01 config schema C6 | F9 |

Deferred: mid-leg live promotion (nanoclimb WorkerEvalServer IPC) is OUT of
v1 scope - legs promote at completion; a T4 note in leaf 04 records the
extension seam. Web/GUI dashboard surfaces are deferred (RPC is the contract).

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|--------------|
| 00T-swarm-tests.md | PENDING | 0 | |
| 01-swarm-state.md | PENDING | 0 | |
| 02-swarm-eval.md | PENDING | 0 | |
| 03-swarm-referee.md | PENDING | 0 | |
| 04-swarm-loop.md | PENDING | 0 | |
| 05-swarm-surface.md | PENDING | 0 | |

Status values: PENDING | TESTS_IN_PROGRESS | TESTS_VALIDATED | IN_PROGRESS |
IMPLEMENTED | REVIEWED | COMPLETE | BLOCKED

Gate rule: implementation children stay PENDING until 00T reaches TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T-swarm-tests | 20m | 60 | full | none |
| 01-swarm-state | 25m | 80 | full | none |
| 02-swarm-eval | 25m | 90 | full | none |
| 03-swarm-referee | 20m | 70 | full | none |
| 04-swarm-loop | 35m | 140 | full | full internal/swarm suite run (~5m, bounded) |
| 05-swarm-surface | 30m | 110 | full | `make docs-check` + `make graphs` regen (~5m, bounded) |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves. Children run under the no-progress
stall watchdog; the declared suite runs above are named gate exceptions.

## Integration Test Plan

1. `go build ./... && go vet ./...` - clean.
2. `go test ./internal/swarm/... -count=1` - all GREEN including gate tests.
3. Contract round-trip test: write a plan.json, ParsePlan, edit
   TotalBudgetCents, reload - hot-edit path per C1.
4. Simulated swarm (test Spawner + stub CompletionFunc): 3 legs, workers=2,
   worker returns a better artifact on leg 2 - assert Store.LoadBest returns
   the new score, history has 3 LegRecords, promotion only after host
   re-verification.
5. Referee prompt contract test: assert the CONTINUE-on-doubt line and both
   gate questions appear verbatim in the built prompt.
6. `make docs-check` after 05 - RED without regenerated docs, GREEN after.
7. Live smoke (owner-gated, NOT in CI): `meept swarm init` on the bundled
   toy example, `meept swarm run --workers 2 --legs 2` with a real model.

## Test Gate

Test leaves: 00T-swarm-tests.md - dispatched in Phase 0, validated by the
control agent (orchestrator, in-session).

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | Loop runs K worker legs and drains | 04 Tasks T1-T3 | TestLoopRunDrains / TestLoopSlotConcurrency | n/a - daemon E2E deferred (RPC surface is v1 contract) | PENDING |
| F2 | Leg workspace wiped; only keep files present | 04 T2 | TestLegWorkspaceAmnesia | n/a | PENDING |
| F3 | Referee verdict JSON parse + threshold gate | 03 T1-T2 | TestRefereeParse / TestRefereeThreshold | n/a | PENDING |
| F4 | Stretch target tiers + parse fallback | 03 T3 | TestStretchTiers / TestStretchFallback | n/a | PENDING |
| F5 | Eval score parse + verified promotion only on better | 02 T1-T3 | TestScoreParse / TestVerifyCandidateRejectsWorse | n/a | PENDING |
| F6 | Budget pool stops new legs at total budget | 01 T3 + 04 T4 | TestBudgetPool / TestHotBudgetEdit | n/a | PENDING |
| F7 | StaleGenSeeding flag default OFF and inert when off | 04 T5 | TestStaleGenDefaultOff | n/a | PENDING |
| F8 | swarm.start/status/stop RPC shapes match C6 | 05 T1 | TestSwarmRPCShapes | n/a (see Integration Plan #7) | PENDING |
| F9 | Config defaults: enabled=false | 01 T4 | TestSwarmConfigDarkDefault | n/a | PENDING |

Statuses: PENDING | DELTA (mismatch, resolution in progress) | VALIDATED

Delta log: (empty at authoring)

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- nanoclimb reference clone: /Volumes/tmp/nanoclimb-review (commit bd6ecb14,
  Apache-2.0/MIT dual license). License note: meept READS the pattern; no code
  is copied - GPL/AGPL vendoring rules do not trigger on Apache/MIT anyway,
  but this tree ports MECHANICS, not source. Leaf briefs must not instruct
  agents to open the clone except where a leaf explicitly lists a reference
  file to read for semantics.
- nanoclimb's constants (80 plateau bar, 12m wall interval, +5% context
  trigger, tier percentages) are TUNED VALUES from their empirical runs.
  Meept ships them as config defaults, not hard-coded constants, and the
  first live campaign re-tunes. Do not freeze them in package logic.
- The referee and stretch calls are STATELESS single completions. Injected
  CompletionFunc keeps internal/swarm free of daemon imports (employee
  package precedent: no agent->employee import cycles).
- Known nanoclimb failure mode carried into design: greedy best-only sharing
  can discard a higher-ceiling architecture. R7 (stale-generation seeding) is
  the hedge; default OFF until measured.
- Multi-leg wall time: legs run sequentially per slot in v1 (slot goroutine
  runs its leg, returns, acquires next). True concurrent in-flight legs with
  mid-leg IPC promotion is the deferred v2 seam (see Requirement Traceability).
- GitHub issues: epic + one issue per leaf, filed at authoring; numbers
  recorded in each leaf's Meta (Issues field) and here:
  - Epic: #480 - [swarm] swarm research agent type (tracking epic)
  - 00T/01: #481 - [swarm 01] state store + plan schema + config
  - 02: #482 - [swarm 02] host-side eval runner + verified promotion
  - 03: #483 - [swarm 03] Two-Gate referee + numeric stretch targets
  - 04: #484 - [swarm 04] swarm research loop (relay legs, greedy seeding, budget pool)
  - 05: #485 - [swarm 05] RPC/CLI surface + swarm-researcher agent + docs
