# Swarm RPC/CLI Surface, Agent Type, and Daemon Wiring - Implementation Leaf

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
- **Scope:** daemon wiring (C7), swarm.start/status/stop RPC, `meept swarm` CLI, docs (agents/README + docs/workflows/swarm-research.md), and regenerated generated-docs gates.
- **Dependencies:** leaf 04 (Loop) - coded against contract C5/C6.
- **Estimated Context:** 70K
- **Budget:** wall 30m | tool calls 110 | thinking full
- **Budget exceptions:** `make docs-generate` + `make graphs` regen runs (~5m bounded) + `make docs-check` verification - declared bounded sweeps
- **Concurrency Group:** D
- **Issues:** bhodgens/meept#485 (epic #480)
- **Audit references:** master.md contracts C6, C7; Requirements R8, R9

## Goal

Make the swarm reachable: RPC methods, CLI verbs, and the daemon wiring that
builds the Loop from real parts (LLM completion for the referee, delegate
Mode:"spawn" for legs). Dark by default: when `[swarm] enabled=false`, all
three RPC methods return a clear "swarm disabled" error - never a silent
no-op, never a panic.

## Context

Meept's daemon registers RPC handlers via `server.RegisterHandler(method,
func(ctx, json.RawMessage) (any, error))` in per-file daemon sources
(internal/daemon/changes_rpc.go is the worked example to mirror). CLI verbs
live under cmd/meept/. The delegate spawn seam is internal/agent/delegate.go
(Spec.Mode "spawn"|"fork"|"acp"; swarm uses "spawn" ONLY - task-scope briefs,
never fork: context amnesia is the mechanism).

- internal/daemon/changes_rpc.go - handler registration + param/response JSON patterns - MIRROR THIS FILE's structure
- internal/agent/delegate.go - Spec.Mode, task-scope spawn - read the Mode comment and the DelegateContext fail-safe
- internal/config/schema_swarm.go (leaf 01) - SwarmConfig.Enabled gate
- internal/swarm/loop.go (leaf 04) - NewLoop, Options, SetTotalBudget

## Verified Anchors

- internal/daemon/changes_rpc.go - [server.RegisterHandler("changes.list", ...)] - registration pattern (grep-confirmed at authoring)
- internal/agent/delegate.go:247 - [Mode string `json:"mode,omitempty"` // "spawn"|"fork"|"acp"] - the spawn seam
- cmd/meept/agents_cmd.go - [goal-create CLI verb structure] - CLI precedent
- plans/20261227-swarm-agent/master.md - contracts C6/C7 - exact RPC shapes

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
// internal/daemon/swarm_rpc.go
swarm.start  {workspace, goal?, workers?, budget_cents?} -> {plan_path, baseline_score, status}
swarm.status {workspace} -> {state: swarm.State, plan: swarm.Plan, running: bool}
swarm.stop   {workspace} -> {stopped: bool}
// internal/daemon/swarm_wiring.go - C7: builds Loop with daemon LLM completion
// (referee model) + delegate-spawn Spawner; gated on cfg.Swarm.Enabled.
// cmd/meept/swarm_cmd.go: meept swarm init|run|status|eval per C6.
```

### What This Leaf Consumes

- C5 Loop/Options/SetTotalBudget - leaf 04
- C1/C2 Plan/Store - leaf 01
- Delegate Spec.Mode="spawn" - internal/agent/delegate.go (read-only use)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | swarm.* RPC handlers | Create: internal/daemon/swarm_rpc.go | `go test ./internal/daemon/ -run TestSwarmRPC -count=1` | handlers missing | swarm.start validates workspace, writes plan via swarm.OpenStore+WritePlan when goal given, returns {plan_path,baseline_score,status}; swarm.status returns state+plan+running; swarm.stop stops a running loop (context cancel) and returns {stopped}; ALL THREE return a structured "swarm disabled" error when cfg.Swarm.Enabled==false | Given enabled=false; When swarm.start; Then error contains "swarm disabled" (structured, not panic) |
| T2 | Daemon wiring (C7) | Create: internal/daemon/swarm_wiring.go | `go test ./internal/daemon/ -run TestSwarmWiring -count=1` | wiring missing | Wiring constructs Loop with: CompletionFunc -> daemon LLM client (referee/thinking per config), Spawner -> delegate spawn (Mode:"spawn", task-scope), Runner -> NewRunner(plan). When disabled, wiring returns nil and surfaces report disabled. Test uses fakes for the LLM + delegate seams (no real model calls) | Given enabled=true + fake seams; When wire; Then Loop non-nil and Spawner mode=="spawn" (assert brief has no parent transcript) |
| T3 | CLI verbs | Create: cmd/meept/swarm_cmd.go | `go build ./cmd/meept/ && ./cmd/meept/meept swarm --help` (via `go run`) | swarm command missing | `meept swarm init --keep f --eval "cmd" --min [--unit u] [--budget-usd N] GOAL` writes plan.json; `swarm run [--workers N] [--legs N] [--budget-usd N]` invokes swarm.start RPC and streams leg events to stderr; `swarm status` / `swarm eval --best` print status/best score; all fail with the disabled error message when daemon reports disabled | Given a toy workspace; When `meept swarm init --keep a.py --eval "cat a.py" --min "test goal"; Then .swarm/plan.json exists with goal "test goal" |
| T4 | Docs + generated gates | Create: docs/workflows/swarm-research.md; Modify: README agents section (one paragraph + link) | `make docs-generate && make docs-check && make graphs-check` | docs-check RED (undocumented new package + RPC surface) | swarm-research.md documents: goal/keep/eval contract, dark default + how to enable, cost warnings (per-leg caps), the amnesia model, and the R7 hedge flag; agents README mentions swarm-researcher roster agent usage; generated docs regenerated and committed by ORCHESTRATOR at review | Given new internal/swarm package; When make docs-check; Then GREEN after regen |
| T5 | swarm-researcher roster agent | Create: an AGENT.md snippet doc (docs/agents/snippets/swarm-researcher.md or the documented install snippet inside swarm-research.md - your call, document the choice) | `grep -c 'intents' <doc>` | no agent doc | Frontmatter block: name swarm-researcher, intents [research, optimization, benchmark], model per config, description carrying the eval-contract requirement (agent refuses/re-routes goals without an eval command). NOTE: roster agents are static AGENT.md definitions (discovery.go) - this leaf SHIPS THE SNIPPET, not an installed agent | Given the snippet; When parsed as AGENT.md frontmatter shape (mirror parser_test.go expectations); Then intents parse |

## Self-Verification Checklist

- [ ] All tasks implemented and tests passing
- [ ] Interface contracts satisfied exactly (C6 RPC field names)
- [ ] All files at exact specified paths
- [ ] No deviations (or deviations documented in the report)
- [ ] No scope creep - no GUI work, no mid-leg promotion, no new config fields beyond C6

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [every created/modified path]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list with rationale]

## Review Checklist (For Review Agent)

- [ ] Every task row implemented; gate tests untouched and GREEN
- [ ] RPC shapes match C6 EXACTLY (field names, param/response keys)
- [ ] Disabled posture: structured error on all three methods, wiring nil
- [ ] Spawner uses Mode:"spawn" ONLY (no fork path anywhere in wiring)
- [ ] make docs-check + graphs-check GREEN (regen artifacts present)
- [ ] No scope creep; no debug artifacts; no line-number corruption

Output: APPROVED or specific gaps with file + line references.

## Notes

- Handler registration changes the RPC surface: expect the handler
  method-map count tests to need updating in the SAME leaf if a count test
  covers the swarm map (grep for the count assertion pattern before
  assuming). The connectivity graph regenerates with `make graphs` - commit
  docs/generated/* changes per the RPC-surface rule.
- The RPC handler file must NOT import internal/agent directly if the
  daemon's wiring layer already mediates agent access - follow
  changes_rpc.go's dependency posture.
- CLI budget flags are USD floats (parse to cents int64 - document the
  conversion; never store floats).
- Long-running run command: `meept swarm run` may outlive the CLI call in
  daemon mode; v1 contract is synchronous-with-Ctrl-C (context cancel). A
  detached mode is deferred.
