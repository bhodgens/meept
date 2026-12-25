# Promotion Engine (n8n client + lifecycle) - Branch Orchestrator

> **For the executing agent:** You are the branch orchestrator. Dispatch
> your leaves per the waves below from `../master.md` contracts C1-C8.
> Review each leaf in-session (main model). Commit only after review.
> Working directory: the isolation worktree
> `.hermes/worktrees/n8n-promotion` (created by the root orchestrator).
> Leaf agents NEVER commit or `git add`.

## Meta

- **Parent:** ../master.md
- **Role:** Branch
- **Children:** 10 leaves (see Child Index)
- **Scope:** `internal/integrations/n8n/` (client, breaker, fake),
  `internal/integrations/n8n/promotion/` (scanner, registry, stage
  machine, preview, publish), evolver proposal-type addition, daemon
  bridge + CLI.

## Goal

Deliver the promotion engine: a typed n8n MCP client with fail-open
breaker, an in-process fake n8n MCP server, the structural scanner, the
promoted-workflow registry, the two-stage preview/publish actuator with
the C4 plan-Meta stage machine, the `promote_workflow` proposal type, and
the daemon wiring + operator CLI. Everything testable offline (R6).

## Context

Read before dispatching wave 1:
- ../master.md — contracts C1-C8 are frozen; leaves consume, never restate.
- `internal/skills/lifecycle/evolver.go` — mapReflectionType:370,
  ApplyApprovedPlan:1034, processProposal dispatch:834-866.
- `internal/daemon/evolver_approval_bridge.go` — bridge shape to extend.
- `internal/plan/manager.go` — ApprovePlan + TaskCreator + Meta round-trip.
- Spec refs: `docs/plans/n8n-spec-refs/` (wire contract citations).

## Interface Contracts

None authored here — C1-C8 live in ../master.md. This branch's leaves
expose/consume them unchanged. Branch-internal ordering contract:
- 02-fake MUST be merged before 06/07 tests run (they drive against it);
  00T tests compile against C1 signatures only (no fake import).
- 05-registry is pure SQLite — no fake dependency.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 1 | 00T-gate-tests.md | leaf | none | 25K | E |
| 2 | 01-client.md | leaf | 00T committed | 45K | A |
| 3 | 02-fake.md | leaf | none | 40K | B |
| 4 | 03-breaker.md | leaf | 01 | 25K | A |
| 5 | 04-scanner.md | leaf | 00T | 30K | C |
| 6 | 05-registry.md | leaf | 00T | 30K | C |
| 7 | 06-preview.md | leaf | 01,02,03,05,08 | 55K | A |
| 8 | 07-publish.md | leaf | 01,03,04,05,06 | 50K | A |
| 9 | 08-proposal-type.md | leaf | 00T | 30K | D |
| 10 | 09-bridge-cli.md | leaf | 06,07,08 | 55K | F |

## Dispatch Protocol

Waves (from master): gate first (00T), then B/C/D independents parallel
(02-fake, 04-scanner, 08-proposal-type), commit gate tests when VALIDATED,
then 01, 05; then 03; then 06 || 07 (file-disjoint: preview.go vs
publish.go, both may APPEND distinct test files but never edit a shared
one); then 09. Per leaf:

1. `delegate_task` brief = goal + full leaf doc + master contracts verbatim
   + worktree path + "Do NOT commit. Do NOT run git add." + verify cmds.
2. Review in-session: read `git status --short`, `git diff --stat`, each
   touched file; run the leaf's verify commands; confirm contracts.
3. Commit: `git add <exact files> && git commit -m "feat(n8n): <leaf>"`.
4. Update Completion Tracking Table below.

Test-gate protocol: after 00T returns, the orchestrator (never a child)
validates every gate test compiles and fails for MISSING-IMPLEMENTATION
reasons only. On any delta between plan and test: update the LESSER to
reflect the GREATER; record the delta note in this file's tracking table.

## Coding Conventions

As master (Go per go.mod, no new deps, modernc DSN rule, table-driven
tests, spec-citation comments). Additional branch rules:
- Package doc comments on `n8n` and `promotion` naming the contract IDs
  they implement (C1..C8) — helps the next reader.
- No goroutine leaks: every started sweeper/monitor takes ctx and a
  Stop/waitgroup seam, mirroring internal/tools/mcp manager style.
- All time behavior injectable (clock func or short intervals in tests) —
  breaker backoff tests must not sleep 900s; inject the delay series.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-tests | PENDING | 0 | |
| 01-client | PENDING | 0 | |
| 02-fake | PENDING | 0 | |
| 03-breaker | PENDING | 0 | |
| 04-scanner | PENDING | 0 | |
| 05-registry | PENDING | 0 | |
| 06-preview | PENDING | 0 | |
| 07-publish | PENDING | 0 | |
| 08-proposal-type | PENDING | 0 | |
| 09-bridge-cli | PENDING | 0 | |

## Integration Test Plan

Branch-local (root runs the full plan):
1. `go build ./internal/integrations/...` clean.
2. `go test ./internal/integrations/n8n/... -count=1` green.
3. `go test ./internal/skills/lifecycle/ -run 'Evolver|Reflection|Promote' -count=1` green.
4. Item-6 end-to-end-fake test (07-publish) passes: submit->sweep->approve
   ->published with C4 Meta transitions + registry row + audit line.

## Test Gate

The 00T leaf IS this branch's gate; coverage matrix lives in
../master.md §Test Gate. Status bumps to TESTS_VALIDATED when the
orchestrator commits the gate files.

## Execution Budgets

Per-leaf table: see ../master.md §Execution Budgets (authoritative; the
rows for 01/*). Dispatch policy line: same as master — stall watchdog,
no wall cap, steer 1.5x, audit 2x tool calls.

## Review Checklist

- [ ] Each leaf: verify commands re-run green by orchestrator
- [ ] Gate tests intact at branch close (diff vs committed 00T files)
- [ ] C4 Meta keys written EXACTLY (grep `promo-` across package — only
      the six from C4 appear)
- [ ] No import cycle: internal/plan must not import integrations (wiring
      lives in daemon, per evolver precedent)
- [ ] breaker: no network call while open (test asserts httptest server
      request count == 0 during open window)
- [ ] fail-open: sweep returns nil error when breaker open (no error
      propagation into scheduler logging loops)

## Open Questions

- Q1: does promotion/stage.go belong to 06 (author) or 07 (advance)?
  Ruling: 06 creates it; 07 imports only. Contract in leaf briefs.
- Q2: pin-data generator strictness — zero-values vs schema examples.
  Default: zero-values + proposal override; revisit at live acceptance.

## Notes

- Deadcode gate: exported-but-unwired funcs (client methods used later)
  baseline WITH owner attribution per campaign convention, 09-bridge-cli
  removes the lines after wiring.
- 08-proposal-type touches the shared lifecycle package — dispatch it
  alone per group D; no other leaf edits lifecycle files concurrently.
