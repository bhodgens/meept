# Scratch Policy (C2+C3+C6) - Branch Orchestrator

> **For the executing agent:** You dispatch, review in-session, and commit
> this branch's leaves per the root orchestrator (../master.md). Children
> never commit. This branch dispatches only after branch 01 lands its
> config block on the worktree branch.

## Meta

- **Parent:** ../master.md
- **Contracts owned:** [C2] sessionExtraRoots resolution, [C3] unbound
  writes-only jail, [C6] project scratch override
- **Worktree:** the tree's isolation worktree

## Goal

The per-session jail admits the full ruled root set with override
precedence; unbound sessions get a writes-only jail; the per-install
project scratch override exists in the project store, RPC, and CLI -
never synced (ruling 3a).

## Interface Contracts (From Parent)

- [C2] `sessionExtraRoots(hygiene *config.HygieneConfig, sessionID,
  projectPath, projectScratchOverride string) []string` - ordered,
  deduped; override REPLACES the derived repo scratch entry.
- [C3] unbound posture: jailRoot=="" + extra roots -> jail op=="write"
  only; read/exec pass through to the ordinary fence. Bound sessions
  unchanged. Pinned both directions.
- [C6] `scratch_path` additive column, both stores, per-install only
  (no sync payload membership, stated in caps on the field);
  `project.scratch.set` RPC; `meept projects scratch` CLI.

## Child Index

| Child | Scope | Depends on |
|---|---|---|
| 00T-jail-gates.md | RED tests C2/C3/C6 | branch 01 landed |
| 03-project-scratch-override.md | C6 store/RPC/CLI | 00T-jail TESTS_VALIDATED |
| 04-jail-root-wiring.md | C2+C3 wiring | 00T-jail TESTS_VALIDATED + 03 |

## Dispatch Protocol

1. After root confirms branch 01 merged to the worktree branch: dispatch
   00T-jail-gates. Validate against the root's Test Gate matrix rows for
   C2/C3/C6 in-session; commit; TESTS_VALIDATED.
2. Dispatch 03 and 04 together (file-disjoint: project/rpc/cli vs
   agent/security). Review each in-session. Commit per leaf.
3. File Discovered-Issues as GitHub issues at discovery.
4. Report branch status to root after each transition.

## Coding Conventions

Per root. Jail error messages MUST name the admitted root set (the
self-correction contract). Migration must be additive and
forward-compatible; legacy rows read empty.

## Completion Tracking Table

| Child | Status | Commit |
|---|---|---|
| 00T-jail-gates | PENDING | - |
| 03-project-scratch-override | PENDING | - |
| 04-jail-root-wiring | PENDING | - |

## Integration Test Plan

`go build ./...` + `go test ./internal/agent/... ./internal/security/...
./internal/project/... ./internal/rpc/... -count=1` green, plus the
tools-filesystem and project-binding e2e rows under -tags e2e.

## Review Checklist

- [ ] 00T tests RED for missing-symbol reasons
- [ ] sessionExtraRoots exact signature + precedence (override replaces,
      never appends)
- [ ] Unbound writes-only asymmetry pinned BOTH directions (write denied
      outside scratch, read allowed)
- [ ] scratch_path NEVER in any sync/cluster payload (grep the sync
      structs - this is the ruling 3a tripwire)
- [ ] Error messages name the roots
- [ ] No scope creep beyond C2/C3/C6

## Test Gate

Covered by the root master.md Test Gate matrix rows for C2/C3/C6.

## Execution Budgets

Per root master.md Execution Budgets table (rows 00T-jail-gates,
03-project-scratch-override, 04-jail-root-wiring).
