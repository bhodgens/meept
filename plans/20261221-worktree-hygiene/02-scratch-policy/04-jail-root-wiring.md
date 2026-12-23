# Jail Root Wiring (C2+C3) - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks using TDD. Gate
> tests exist (committed). Do NOT commit. Do NOT use read_file on
> existing sources. Write once, never read back.

## Meta

- **Parent:** orchestrator.md (02-scratch-policy)
- **Scope:** sessionExtraRoots + unbound writes-only jail posture wired into the fence mint
- **Dependencies:** 00T-jail-gates TESTS_VALIDATED + 03 (override value must be readable)
- **Estimated Context:** 60K
- **Budget:** wall 25m | tool calls 80 | thinking full
- **Budget exceptions:** none
- **Concurrency Group:** E (file-disjoint from 03: agent/security vs project/rpc/cmd)

## Goal

The per-session jail admits the full ruled root set; unbound sessions
get a writes-only jail whose error message names the admitted roots;
bound-session behavior is byte-identical to shipped.

## Context

- internal/agent/fence_stage.go - the mint + stage (T1/T2 site)
- internal/security/fence.go - CheckPathJailed/checkPath jail branch (op awareness)
- The daemon wiring site that constructs stages per session lane (grep
  `NewSessionFenceStage(` internal/daemon/ to find where hygiene config
  must reach the factory closure)
- composeLoopFence / ComposeSessionFence call sites

## Verified Anchors

- internal/agent/fence_stage.go:96-114 - jailedFenceStage struct + CheckPath/CheckCommand (grep-confirmed)
- internal/agent/fence_stage.go:188-199 - NewSessionFenceStage (grep-confirmed)
- internal/agent/fence_stage.go:235-264 - composeLoopFence + ComposeSessionFence (grep-confirmed)
- internal/security/fence.go:292-355 - checkPath jail branch (grep-confirmed)

## Interface Contracts (From Parent)

- [C2] `sessionExtraRoots(hygiene *config.HygieneConfig, sessionID,
  projectPath, projectScratchOverride string) []string` exact.
- [C3] unbound posture exact: jailRoot=="" + extras -> op=="write" jailed
  only; read/exec ordinary path. Bound sessions byte-identical.
- Error text names admitted roots.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---|---|---|---|---|---|---|
| T1 | sessionExtraRoots resolver | Modify: internal/agent/fence_stage.go | `go test ./internal/agent/ -run TestSessionExtraRoots` | resolver missing | order+dedupe+override green | [C2] order |
| T2 | Writes-only unbound posture | Modify: internal/agent/fence_stage.go + internal/security/fence.go | `go test ./internal/agent/ -run TestUnboundJail` | posture missing | write denied / read allowed | Given unbound; write outside roots denied naming roots; read allowed |
| T3 | Wire hygiene into the mint | Modify: internal/daemon/ (the factory closure sites) | `go build ./... && go test ./internal/daemon/ -run TestSessionFence` | factory carries no hygiene | stages admit config roots | Given config roots; When stage minted; Then CheckPathJailed admits root path |
| T4 | Docs | Modify: docs/agents/projects-and-workdirs.md + docs/workflows/<pkg>.md row | `make agents-check` | - | docs green | - |

## Self-Verification Checklist

- [ ] Gate tests pass unmodified
- [ ] Bound-session jail behavior unchanged (existing jail tests still green)
- [ ] Error text names roots
- [ ] go build ./... clean

**DO NOT COMMIT.**

## Completion Report Format

1. Files touched
2. Verify commands + outputs
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Gate tests untouched
- [ ] Pre-existing jail tests still green (byte-identical bound posture)
- [ ] No os.Getwd introduced in internal/
- [ ] Daemon factory sites all carry hygiene (grep every NewSessionFenceStage call site)

## Notes

internal/security/fence.go changes must be minimal. The writes-only
branch lives in the agent-side stage wrapper (jailedFenceStage), NOT in
FenceChecker: CheckPathJailed already treats jailRoot=="" + extras as a
full jail, so the STAGE decides - when unbound (jailRoot=="" with extras
present), only op=="write" forwards to the checker with the extra roots;
read/exec return the ordinary path unchanged. Put the branch in
jailedFenceStage.CheckPath/CheckCommand. internal/security stays
semantically untouched.
