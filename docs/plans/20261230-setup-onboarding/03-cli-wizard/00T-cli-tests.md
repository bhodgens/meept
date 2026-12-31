# CLI Wizard Test Gate - Test Leaf

> **For the test implementer:** You write tests ONLY. No implementation.
> Tests must fail RED for missing-implementation reasons. Do NOT commit.
> Do NOT run git add.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Hermetic e2e tests for `meept setup` (C4/03 surface).
- **Dependencies:** 01-engine COMPLETE, 02-api COMPLETE.
- **Estimated Context:** 50K
- **Budget:** wall [20m] | tool calls [80] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Author `e2e/suites/setup-cli/setup_cli_test.go` covering non-interactive
setup, sections, re-run idempotency, and the hosted prompt.

## Context

- CLI suites build the binary via `harness.CLIPath(t)`
  (`docs/workflows/e2e-testing.md`).
- Temp `MEEPT_HOME` per test (`t.TempDir()`); fake provider from the e2e
  harness (`e2e/harness/daemon.go` fake models config).
- `meept setup --json` output is the stable assertion channel.

## Verified Anchors

- `e2e/harness/` - `CLIPath`, daemon helpers.
- `e2e/manifest.json` - registration.
- `cmd/meept/main.go:149-210` - command registration list.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Test functions: `TestSetupNonInteractiveLocal`, `TestSetupSectionModels`,
`TestSetupHostedPrompt`, `TestSetupReRunIdempotent`.

### What This Leaf Consumes

- Command surface and JSON mode from 01-setup-command.md.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Non-interactive local | Create `e2e/suites/setup-cli/setup_cli_test.go`; modify `e2e/manifest.json` | `make e2e-fast-area AREA=setup-cli` | unknown command `setup` | GREEN | Given `meept setup --non-interactive --role local --model-source cloud --provider fake --provider-env FAKE_KEY --yes --json`; When it runs with FAKE_KEY set; Then exit 0, JSON has `ok: true`, `models.json5` has the provider, `setup.json5` has role local and complete |
| T2 | Section re-run | same file | same | unknown command | GREEN | Given a completed setup; When `meept setup models --non-interactive --model <id> --json`; Then only the model default changes and the plan reports one changed step |
| T3 | Hosted prompt | same file | same | unknown | GREEN | Given `--role client --cloud-url https://hosted.meept.dev --non-interactive --json`; Then state has `cloud.url` set and output names the hosted URL; interactive wizard text is checked by a `--print-prompts` or dry-run flag listing "hosted.meept.dev" |
| T4 | Idempotent re-run | same file | same | unknown | GREEN | Running the same non-interactive command twice: the second run exits 0 and reports all steps `noop` |

## Self-Verification Checklist

- [ ] Suite compiles and fails RED on unknown command
- [ ] Registered in `e2e/manifest.json`
- [ ] Temp MEEPT_HOME only; no live model
- [ ] No implementation code written

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. RED output
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Tests assert the command surface; no skipped cases
- [ ] Hermetic
- [ ] JSON schema assertions match 01-setup-command.md

Output: APPROVED or gaps with file:line.

## Notes

- Assert on JSON fields, not human wording, except the hosted URL string.
