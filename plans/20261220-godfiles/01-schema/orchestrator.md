DISPATCH INSTRUCTION: orchestrator document. The executing agent (main
model, in-session) dispatches the leaves below, reviews each in-session, and
commits. All leaves run in the isolation worktree /Users/caimlas/git/meept/.hermes/worktrees/godefwork.

# 01-schema — orchestrator

STATUS: COMPLETE (all leaves landed; ratchets green)

Parent: plans/20261220-godfiles/master.md.
Target: internal/config/schema.go (8,076 lines), package internal/config.

## Architecture Overview

01-schema moves cohesive declaration ranges of internal/config/schema.go into companion files inside
the same package. Exported API and behavior stay byte-identical; only file
location changes.

## Interface Contracts

- `go doc -all ./internal/config | sort` is identical before and after every commit.
- No `_test.go` file changes anywhere in this branch.
- Slices are located by ANCHOR TEXT, never line numbers; cuts run bottom-up.
- Each new file carries `package config` and a trimmed import block.

## Child leaves

| Leaf | Scope | Status |
|---|---|---|
| 00T | ratchet gate: schema.go <= 200 lines, schema_*.go <= 1500, DefaultConfig().ValidateAll() nil, 74 unique json fields | TESTS_VALIDATED |
| 01 | validate/tts/messaging -> schema_validate, schema_tts_hooks, schema_messaging | COMMITTED |
| 02 | voice -> schema_voice | COMMITTED |
| 03 | runtime accessors -> schema_runtime | COMMITTED |
| 04 | DefaultConfig verbatim -> schema_defaults | COMMITTED |
| 05 | skills/protocols -> schema_skills, schema_protocols | DONE |
| 06 | security/agent -> schema_security, schema_agent | DONE |
| 07 | memory/llm -> schema_memory, schema_llm | DONE |
| 08 | daemon/workflow/integrations -> schema_daemon, schema_workflow, schema_integrations | DONE |

## Child Index

The leaves table above is the child index; every leaf document lives beside this
orchestrator (01-schema/NN-*.md) and is dispatched by filename in numeric order.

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
   `go build ./internal/config` + `go test ./internal/config -count=1 -short` green, gofmt clean.
4. Commit only the leaf's files with the leaf id in the message; update the
   tracking table after every transition.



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
| 00T | ratchet gate: schema.go <= 200 lines, schema_*.go <= 1500, DefaultConfig().ValidateAll() nil, 74 unique json fields | TESTS_VALIDATED | |
| 01 | validate/tts/messaging -> schema_validate, schema_tts_hooks, schema_messaging | DONE | |
| 02 | voice -> schema_voice | DONE | |
| 03 | runtime accessors -> schema_runtime | DONE | |
| 04 | DefaultConfig verbatim -> schema_defaults | DONE | |
| 05 | skills/protocols -> schema_skills, schema_protocols | DONE | |
| 06 | security/agent -> schema_security, schema_agent | DONE | |
| 07 | memory/llm -> schema_memory, schema_llm | DONE | |
| 08 | daemon/workflow/integrations -> schema_daemon, schema_workflow, schema_integrations | DONE | |

## Integration Test Plan

Branch close: full package suite uncached (`go test ./internal/config -count=1`),
`make analyzers`, and the `go doc -all` pin. The schema branch additionally runs
`make docs-generate && make docs-check` (docs/reference/generated/config.md is
regenerated from declaration order) and commits the regenerated doc.
