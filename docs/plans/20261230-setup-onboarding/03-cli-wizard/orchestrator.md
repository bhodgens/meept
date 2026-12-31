# `meept setup` CLI and TUI Wizard - Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Dispatch implementation agents, review in-session (main model), re-dispatch
> if incomplete, track completion. Full detail: skill
> `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 1 test-gate leaf + 2 implementation leaves
- **Scope:** Add the `meept setup` command (wizard + sections + flags) that
  runs the engine in-process without a daemon and uses the setup API when a
  daemon is reachable.

## Goal

Give users one entry command that replaces the Makefile bootstrap, works on
re-run by section, and can target a local install, a server install, or a
cloud instance at hosted.meept.dev.

## Architecture

`cmd/meept/setup.go` parses flags and sections. Interactive mode is a
bubbletea v2 wizard in `internal/setup/wizard` that reads engine plan and
apply calls through a thin `runner` interface (in-process engine or HTTP API
client). Non-interactive mode calls the same runner. No setup logic lives in
`cmd/`.

## Interface Contracts

Consumes C1, C2, C3, C4, C6; exposes no new cross-branch contracts. Command
surface is frozen below and in leaf 01-setup-command.md.

```
meept setup [section] [flags]
sections: (none)=full wizard | status | models | provider | credentials |
          security | service | verify
flags: --role local|server|client --model-source local-llama|local-mlx|ollama|cloud
       --model <id> --provider <id> --exposure loopback|lan
       --service --service-scope user|system --install-runtime --pull-models
       --cloud-url <url> --non-interactive --yes --json
```

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-cli-tests.md | test leaf | 01-engine COMPLETE, 02-api COMPLETE | 50K | A |
| 01 | 01-setup-command.md | leaf | 00T validated | 80K | B |
| 02 | 02-wizard-ui.md | leaf | 01 | 90K | C |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T-cli-tests.md: tests only, fail RED. Validate in-session; commit;
mark TESTS_VALIDATED.

### Phase 1-2: Dispatch leaves 01, 02 in order

Review in-session against the command surface and C4; run setup-cli suite;
commit.

### Phase 3: Integration Review

`go build ./...`, `make agents-check`, `make e2e-fast-area AREA=setup-cli`.
Set children COMPLETE and report.

## Review Checklist

- [ ] All tasks from the leaf document are implemented
- [ ] Command surface exact (names, flags, sections)
- [ ] Gate tests GREEN; no gate-test modification
- [ ] No setup logic in `cmd/` beyond flag parsing and wiring
- [ ] No secret echoed to terminal
- [ ] All UI text lowercase

Output: APPROVED or specific gaps.

## Coding Conventions

- Go 1.27+, gofmt; cobra for commands; bubbletea v2 for the wizard
  (`charm.land/bubbletea/v2`, as in `internal/configui`).
- Errors wrapped with `%w`; no ignored errors.
- Tests: hermetic e2e suite `e2e/suites/setup-cli`.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-cli-tests | TESTS_VALIDATED | 0 | e2e/suites/setup-cli (470 lines, 4 tests, tag e2e && setup_cli_pending); RED on unknown flags; impl leaf 01 must default --model/--model-source and map --provider-env |
| 01-setup-command | REVIEWED | 0 | cmd/meept/setup.go + internal/setup/runner.go; setup-cli 4/4 pass; setup_cli_pending lifted; orchestrator owns docs commit |
| 02-wizard-ui | REVIEWED | 0 | internal/setup/wizard (1049 lines, screens incl. hosted.meept.dev exposure + masked credential input), cmd/meept wiring, wizard_render_test.go, docs/workflows/wizard.md, AGENTS row; 5/5 setup-cli pass |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T | 20m | 80 | full | none |
| 01-setup-command | 25m | 120 | full | none |
| 02-wizard-ui | 25m | 120 | full | none |

Dispatch policy: sequential; thinking `full`.

## Integration Test Plan

```
go build ./...
make e2e-fast-area AREA=setup-cli
make agents-check
```

Expected: pass. Cross-check: `./bin/meept setup --non-interactive --role
local --model-source cloud --provider fake --credential-env FAKE_KEY` on a
temp MEEPT_HOME writes models config, state, and prints a verify line.

## Test Gate

Test leaves: 00T-cli-tests.md.

| # | Feature | Source | E2E tests | Status |
|---|---------|--------|-----------|--------|
| F6 | sections and non-interactive path, re-run idempotency, hosted prompt | C4/03 | TestSetupNonInteractiveLocal, TestSetupSectionModels, TestSetupHostedPrompt, TestSetupReRunIdempotent | PENDING |

Statuses: PENDING | DELTA | VALIDATED

## Notes

- Decision 1: entry command `meept setup`; `meept config` unchanged.
- Decision 4: the exposure step presents the hosted.meept.dev cloud option.
- The command must work when no daemon is running (in-process engine).
