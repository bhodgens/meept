# Swarm State Store, Plan Schema, and Config - Implementation Leaf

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
- **Scope:** internal/swarm package foundation: Plan type + validation, file-based Store (.swarm/ layout), LegRecord/State types, [swarm] config schema with enabled=false default.
- **Dependencies:** none
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** A (file-disjoint from 00T: this leaf never edits *_test.go files under internal/swarm/)
- **Issues:** bhodgens/meept#481 (epic #480)
- **Audit references:** plans/20261227-swarm-agent/master.md contracts C1, C2, C6-config

## Goal

Create package internal/swarm with the persistence layer every other swarm
leaf builds on: the SwarmPlan struct with validation, the .swarm/ directory
store (plan.json, state.json, history.jsonl, best/), and the daemon config
schema. No loop, no LLM calls, no RPC in this leaf.

## Context

Meept is a Go monorepo (module github.com/bhodgens/meept). New internal
packages follow the new-package commit checklist; the ORCHESTRATOR handles
path_map/allowlist entries - you only create the package and its tests.
Store design mirrors nanoclimb's host-state discipline: state lives in the
target workspace under .swarm/, workers never see it. Atomic writes matter:
PromoteBest and SaveState must not leave torn files on crash.

- internal/config/schema_n8n.go - the precedent for a feature config
  schema file with a dark-by-default Enabled flag; follow its structure.
- internal/employee/goal.go - precedent for guarded-ALTER SQLite stores,
  NOT needed here (swarm state is file-based by contract C2 - do NOT add SQL).

## Verified Anchors

- internal/config/schema_n8n.go - [n8n schema struct + Enabled default false] - copy the dark-default struct pattern (grep-confirmed at authoring: `type.*N8n\|Enabled.*bool` present)
- internal/config/schema.go - [Config root struct where sub-schema fields attach] - the [swarm] field attaches here the same way [n8n] does
- plans/20261227-swarm-agent/master.md - contracts C1/C2 - the exact JSON field names

## Interface Contracts (From Parent)

### What This Leaf Exposes

Exactly contracts C1 and C2 from master.md:

```
type Direction string; type Plan struct{...}; func ParsePlan(data []byte) (*Plan, error)
func (p *Plan) IsBetter(candidate, incumbent float64) bool
type LegRecord struct{...}; type State struct{...}
type Store struct{...}; func OpenStore(root string) (*Store, error)
Store: LoadPlan/WritePlan/LoadState/SaveState/AppendHistory/PromoteBest/LoadBest
Config: internal/config/schema_swarm.go -> SwarmConfig{Enabled bool, DefaultWorkers int, LegBudgetUSD int, PlateauThreshold int} attached to the root config as `swarm`
```

Config field names MUST be: `enabled`, `default_workers`, `leg_budget_usd`,
`plateau_threshold`. Defaults: enabled=false, default_workers=4,
leg_budget_usd=45, plateau_threshold=80.

### What This Leaf Consumes

- stdlib only (encoding/json, os, path/filepath, time, fmt, math)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Plan type + ParsePlan validation | Create: internal/swarm/plan.go | `go test ./internal/swarm/ -run TestParsePlan -count=1` | ParsePlan undefined | rejects empty keep, empty eval, zero budgets, non-finite baseline; accepts a valid plan; JSON field names match C1 exactly | Given a plan.json with keep=[]; When ParsePlan; Then error mentions "keep" |
| T2 | Direction.IsBetter with epsilon | Create: internal/swarm/plan.go (same file) | `go test ./internal/swarm/ -run TestIsBetter -count=1` | IsBetter undefined | minimize: 899.5 < 900 true, 900.0000000001 vs 900 false (epsilon 1e-9); maximize mirrored; NaN never better | Given direction=minimize, candidate=900.0000000001, incumbent=900; When IsBetter; Then false |
| T3 | Store open/load/save/promote/history | Create: internal/swarm/state.go | `go test ./internal/swarm/ -run TestStore -count=1` | Store/OpenStore undefined | OpenStore creates .swarm/{plan.json,state.json,history.jsonl,best/}; SaveState->LoadState round-trips; AppendHistory appends one JSON line per record; PromoteBest writes keep files atomically (temp+rename) into best/; LoadBest returns files + score | Given a Store with state {incumbent_score:900}; When SaveState then LoadState; Then score==900 and no .tmp residue in .swarm/ |
| T4 | SwarmConfig schema, dark default | Create: internal/config/schema_swarm.go; Modify: internal/config/schema.go (attach field) | `go test ./internal/config/ -run TestSwarmConfig -count=1` | TestSwarmConfig undefined / compile error | [swarm] block parses; zero value + defaults give enabled=false; fields named per contract | Given config json5 with no [swarm] section; When resolved; Then swarm.Enabled==false and DefaultWorkers==4 |

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] Interface contracts satisfied exactly (JSON tags byte-identical to C1/C2)
- [ ] All files at exact specified paths
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep - no loop, no LLM, no RPC code in this leaf

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; gate tests untouched and GREEN
- [ ] Contracts C1/C2 match exactly (field names, types, defaults)
- [ ] PromoteBest + SaveState are atomic (temp file + rename; no torn writes)
- [ ] No scope creep; no debug artifacts; no line-number corruption
- [ ] Config default enabled=false (F9 stays honest)

Output: APPROVED or specific gaps with file + line references.

## Notes

- .swarm/ layout is a CONTRACT: later leaves and the docs assume
  {plan.json,state.json,history.jsonl,best/,scratch/}. scratch/ is created
  by OpenStore but owned by later leaves.
- history.jsonl is append-only; never rewrite it (nanoclimb parity, audit
  value).
- Guard every file write against partial failure; the swarm runs for hours.
