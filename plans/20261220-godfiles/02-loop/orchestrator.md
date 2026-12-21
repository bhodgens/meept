DISPATCH INSTRUCTION: orchestrator document. The executing agent (main
model, in-session) dispatches the leaves below, reviews each in-session, and
commits. All leaves run in the isolation worktree /Users/caimlas/git/meept/.hermes/worktrees/godefwork.

# 02-loop — orchestrator

STATUS: COMPLETE (all leaves landed; ratchets green)

Parent: plans/20261220-godfiles/master.md.
Target: internal/agent/loop.go (13,748 lines), package internal/agent.

## Architecture Overview

02-loop moves cohesive declaration ranges of internal/agent/loop.go into companion files inside
the same package. Exported API and behavior stay byte-identical; only file
location changes.

## Interface Contracts

- `go doc -all ./internal/agent | sort` is identical before and after every commit.
- No `_test.go` file changes anywhere in this branch.
- Slices are located by ANCHOR TEXT, never line numbers; cuts run bottom-up.
- Each new file carries `package agent` and a trimmed import block.

## Child leaves

| Leaf | Scope | Status |
|---|---|---|
| 00T | ratchet gate: loop.go <= 1200 lines, each loop_*.go <= 2100, AgentLoop/NewAgentLoop still declared | TESTS_VALIDATED |
| 01 | response guard, run channel, AGENTS.md ctx, wiring -> loop_response_guard, loop_run_chan, loop_agents_md, loop_wiring | COMMITTED |
| 02 | snapshot/conversation/events -> loop_config_snapshot, loop_conversation, loop_events | COMMITTED |
| 03 | prompt(2 ranges)/tools/task ctx -> loop_prompt, loop_tools, loop_task_context | COMMITTED |
| 04 | prompt ctx/memory/task run -> loop_prompt_context, loop_memory_context, loop_task_run | COMMITTED |
| 05 | failover/state -> loop_failover, loop_state | DONE |
| 06 | reasoningCycle/budgets/skills -> loop_reasoning_cycle, loop_budgets, loop_skills | DONE |
| 07 | lifecycle/claims/turn -> loop_lifecycle, loop_claim_honesty, loop_turn | DONE |
| 08 | constructor/reasoning/voice -> loop_constructor, loop_reasoning, loop_voice | DONE |
| 09 | turn model/options -> loop_turn_model, loop_options | DONE |
| 10 | config/detection + loop.go remainder trim -> loop_config, loop_detection | DONE |

## Child Index

The leaves table above is the child index; every leaf document lives beside this
orchestrator (02-loop/NN-*.md) and is dispatched by filename in numeric order.

## Test Gate

The branch's 00T ratchet leaf is authored and committed BEFORE any
implementation leaf. It must fail today only on the line-count / size
assertions, never on undefined symbols. Implementation leaves may not dispatch
until the gate is committed and TESTS_VALIDATED.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking tier | Gate exceptions |
|---|---|---|---|---|
| 00T | 15 min | 30-60 | low | none |
| impl leaves | 25 min | 60-120 | full | package test suite 60-110s per leaf |

Children run under the no-progress stall watchdog, not a wall-clock cap.

## Dispatch Protocol

1. Dispatch `00T-ratchet.md` (tests only, RED by design). Validate the failure
   is assertion-only, commit it, mark TESTS_VALIDATED.
2. Dispatch implementation leaves strictly SERIAL (they edit one original file),
   in numeric order (already ordered bottom-up over the original numbering).
3. Review each leaf in-session: anchors matched, deletions equal the sum of
   moved ranges, `git diff -w` shows no formatting churn inside a moved block,
   `go build ./internal/agent` + `go test ./internal/agent -count=1 -short` green, gofmt clean.
4. Commit only the leaf's files with the leaf id in the message; update the
   tracking table after every transition.

DEADCODE RE-KEY: in the same commit as the move, the orchestrator re-keys
.githooks/deadcode-baseline.txt and deadcode-baseline-notest.txt entries for the
moved symbols (11 lines each): buildConfSnapshot... listed in the survey — specifically
buildSystemPrompt/voice-era symbols listed in 01.md's report note. Path changes from
internal/agent/loop.go to the new file. Leaves must NOT edit these files.

## Review Checklist

- [ ] deletions equal the moved ranges' line sum; additions = sum + one header per file
- [ ] `go doc` pin empty; tests untouched and green; gofmt prints nothing
- [ ] moved blocks diff with `-w` as pure moves; //nolint comments travel verbatim
- [ ] no TODO/FIXME/debug prints introduced

## Coding Conventions

gofmt + goimports on every touched file. Repo linters unchanged for moved code.

## Completion Tracking Table

| Leaf | Status | Commit |
|---|---|---|
| 00T | TESTS_VALIDATED | see ratchet commit |
| 00T | ratchet gate: loop.go <= 1200 lines, each loop_*.go <= 2100, AgentLoop/NewAgentLoop still declared | TESTS_VALIDATED | |
| 01 | response guard, run channel, AGENTS.md ctx, wiring -> loop_response_guard, loop_run_chan, loop_agents_md, loop_wiring | DONE | |
| 02 | snapshot/conversation/events -> loop_config_snapshot, loop_conversation, loop_events | DONE | |
| 03 | prompt(2 ranges)/tools/task ctx -> loop_prompt, loop_tools, loop_task_context | DONE | |
| 04 | prompt ctx/memory/task run -> loop_prompt_context, loop_memory_context, loop_task_run | DONE | |
| 05 | failover/state -> loop_failover, loop_state | DONE | |
| 06 | reasoningCycle/budgets/skills -> loop_reasoning_cycle, loop_budgets, loop_skills | DONE | |
| 07 | lifecycle/claims/turn -> loop_lifecycle, loop_claim_honesty, loop_turn | DONE | |
| 08 | constructor/reasoning/voice -> loop_constructor, loop_reasoning, loop_voice | DONE | |
| 09 | turn model/options -> loop_turn_model, loop_options | DONE | |
| 10 | config/detection + loop.go remainder trim -> loop_config, loop_detection | DONE | |

## Integration Test Plan

Branch close: full package suite uncached (`go test ./internal/agent -count=1`),
`make analyzers`, and the `go doc -all` pin. The schema branch additionally runs
`make docs-generate && make docs-check` (docs/reference/generated/config.md is
regenerated from declaration order) and commits the regenerated doc.
