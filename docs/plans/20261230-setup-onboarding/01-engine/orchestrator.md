# Setup Engine Branch - Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Dispatch implementation agents, review in-session (main model), re-dispatch
> if incomplete, track completion. Full detail: skill
> `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 1 test-gate leaf + 3 implementation leaves
- **Scope:** Build `internal/configwrite`, fix #573 and #574, build
  `internal/setup` core (Detect, BuildPlan, Apply, Verify), and provision
  runtime/models/service plus the live verify probe.

## Goal

Deliver the setup engine and its prerequisites so the API, CLI, and GUI
leaves share one writer, one credential path, and one plan/apply model.

## Architecture

`internal/configwrite` edits JSON5 files in place through `hujson`
(comment-preserving, atomic, 0600). `internal/setup` depends on it through
the `Env` interface. All engine functions take `context.Context` and `Env`;
no function reads `os.Getenv` directly.

## Interface Contracts

Contracts C1, C2, C3, C6 are defined in `../../master.md` and are frozen
here. This branch owns C1, C2, C3, C6 and must not change their signatures.

- C1 `internal/setup` types and four functions.
- C2 `internal/configwrite` `Edit` and `Path`.
- C3 credential resolution order.
- C6 `$MEEPT_HOME/setup.json5` state shape.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-engine-tests.md | test leaf | none | 60K | A |
| 01 | 01-prerequisites.md | leaf | 00T validated | 80K | B |
| 02 | 02-engine-core.md | leaf | 01 | 90K | C |
| 03 | 03-provision-verify.md | leaf | 02 | 90K | D |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T-engine-tests.md first: tests only, fail RED. Validate the test
list against the matrix in this document in-session. Commit gate tests;
mark TESTS_VALIDATED.

### Phase 1: Dispatch 01-prerequisites.md

One `delegate_task` call for 01. Review in-session; run the
setup-config-writer and setup-credentials suites; commit; status REVIEWED.

### Phase 2: Dispatch 02-engine-core.md

One call. Review against C1 and C6; run setup-engine suite; commit.

### Phase 3: Dispatch 03-provision-verify.md

One call. Review against C1 and C3; run setup-engine and setup-credentials;
commit.

### Phase 4: Integration Review

Run `go build ./...`, `make agents-check`, and the three suites. Set all
children COMPLETE and report to master.

## Review Checklist

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (signatures, types, paths)
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Security rules: no expanded secret written to disk; no secret in logs
- [ ] No scope creep; no debug artifacts
- [ ] No line-number corruption in source files

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- Go 1.27+, gofmt; errors wrapped with `%w`.
- No ignored errors on new lines (pre-commit hook blocks them).
- Contexts first; `Env` interface for all IO so tests inject fakes.
- ID generation uses `pkg/id.Generate()`.
- New package rows go in root `AGENTS.md`.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-engine-tests | TESTS_VALIDATED | 0 | committed 27e6d4775; suites tag-gated `e2e && setup_pending` until impl leaves lift the tag |
| 01-prerequisites | REVIEWED | 0 | committed d536f2b80; configwrite + #573/#574 green; orchestrator added docs/workflows/configwrite.md and fixed 3 ignored-error sites |
| 02-engine-core | REVIEWED | 0 | internal/setup core (types, RealEnv, state, Detect, BuildPlan, Apply, Verify, catalog); setup-engine suite green |
| 03-provision-verify | REVIEWED | 0 | runtime/manifest + hooks + PullModel + live Probe; provision_test.go added; suite green |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T | 20m | 80 | full | none |
| 01-prerequisites | 25m | 120 | full | none |
| 02-engine-core | 25m | 120 | full | none |
| 03-provision-verify | 25m | 120 | full | none |

Dispatch policy: sequential (each leaf depends on the previous). Thinking
`full` for all four: contract and security judgment.

## Integration Test Plan

```
go build ./...
make e2e-fast-area AREA=setup-config-writer
make e2e-fast-area AREA=setup-engine
make e2e-fast-area AREA=setup-credentials
make agents-check
```

Expected: all pass. Cross-check: `grep -rn "ModelService.writeConfig"
internal/` returns only the removed or replaced symbol; no call remains.

## Test Gate

Test leaves: 00T-engine-tests.md.

| # | Feature | Source | E2E test names | Status |
|---|---------|--------|----------------|--------|
| F1 | comment + ${VAR} preservation, 0600, backup, MEEPT_HOME | C2 | TestConfigWriterPreservesCommentsAndEnv, TestSetDefaultDoesNotLeakSecret, TestWriteMode0600AndBackup | PENDING |
| F2 | credential resolution order | C3 | TestCredentialResolutionOrder, TestProviderCallUsesStoredCredential | PENDING |
| F3 | plan purity, redaction, TTL, idempotent apply, state file | C1 | TestBuildPlanPureAndRedacted, TestPlanSingleUseAndExpired, TestApplyIdempotent, TestSetupStateFile | PENDING |

Statuses: PENDING | DELTA | VALIDATED

## Notes

- Read `docs/plans/2026-12-30-setup-onboarding-design.md` sections 3.2-3.4
  before dispatch.
- `internal/daemon/components_learning.go:80` skips providers with empty
  APIKey; C3 must resolve the credential store BEFORE that check.
