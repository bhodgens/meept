# Setup API Branch - Orchestrator

> **For the executing agent:** You are the orchestrator for this branch.
> Dispatch implementation agents, review in-session (main model), re-dispatch
> if incomplete, track completion. Full detail: skill
> `hierarchical-plan-execution`.

## Meta

- **Role:** Branch
- **Parent:** ../../master.md
- **Children:** 1 test-gate leaf + 3 implementation leaves
- **Scope:** Serve the setup engine over `/api/v1/setup/*` with scoped auth,
  plane separation, audit, credential write-only endpoints, and device
  pairing.

## Goal

Deliver C4 (HTTP API) and C5 (auth planes/scopes) on top of `internal/setup`
so the GUI, the CLI (when a daemon runs), and the future hosted web UI share
one API.

## Architecture

`internal/services.SetupService` wraps `internal/setup` engine calls and
holds the plan/run store (in-memory, TTL). `internal/comm/http` registers
routes in `registerRoutes` (`server.go:1710`) and authorizes via a small
`Authorizer` built from the existing key/dev-key/unix-socket identity inputs.
Loopback-only raw config endpoints stay unchanged. Remote-plane mutations are
checked against the step allowlist and audited through `internal/auditlog`.

## Interface Contracts

C4 and C5 are frozen in `../../master.md`. This branch owns them. The engine
contract (C1) is consumed unchanged.

## Child Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T | 00T-api-tests.md | test leaf | 01-engine COMPLETE | 60K | A |
| 01 | 01-authz-scopes-audit.md | leaf | 00T validated | 80K | B |
| 02 | 02-setup-handlers.md | leaf | 01 | 90K | C |
| 03 | 03-credentials-pairing.md | leaf | 02 | 80K | D |

## Dispatch Protocol

### Phase 0: Test Gate

Dispatch 00T-api-tests.md: tests only, fail RED. Validate in-session against
the matrix; commit; mark TESTS_VALIDATED.

### Phase 1-3: Dispatch leaves 01, 02, 03 in order

One `delegate_task` per leaf. Review in-session against C4/C5 and the design
security checklist (design section 4); run the setup-api suite; commit.

### Phase 4: Integration Review

`go build ./...`, `make agents-check`, `make e2e-fast-area AREA=setup-api`.
Set children COMPLETE and report.

## Review Checklist

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (signatures, types, paths)
- [ ] Gate tests pass GREEN; no gate-test modification
- [ ] No handler returns or logs a secret
- [ ] Every mutation writes an audit record
- [ ] Remote-plane `LocalOnly` denials return 403
- [ ] No raw file paths or config bodies accepted

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- Go 1.27+, gofmt; wrap errors with `%w`.
- No ignored errors; nil-guard every `Set*`; two-value map assertions.
- Handlers call services; logic lives in `internal/services`.
- Tests: hermetic e2e suite `e2e/suites/setup-api`.

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-api-tests | TESTS_VALIDATED | 0 | suite tagged `e2e && setup_api_pending`; leaf 03 lifts the tag; dev-key-in-multiuser finding passed to leaf 01 |
| 01-authz-scopes-audit | REVIEWED | 0 | setup_auth.go (planes/scopes/dev-key wrapper/audit/StepAllowed); daemon audit sink wired; orchestrator added legacy flat-key admin branch |
| 02-setup-handlers | REVIEWED | 0 | SetupService + response.go + 6 handlers/routes; setup-api suite 4/5 pass (credential test 404 pending leaf 03); auditSetup now called (unblocks leaf 01 commit) |
| 03-credentials-pairing | REVIEWED | 0 | credentials write-only endpoints + pair code/exchange + device roster; setup-api 5/5 pass; setup_api_pending lifted |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 00T | 20m | 80 | full | none |
| 01-authz-scopes-audit | 25m | 120 | full | none |
| 02-setup-handlers | 25m | 120 | full | none |
| 03-credentials-pairing | 20m | 100 | full | none |

Dispatch policy: sequential. Thinking `full` (security-sensitive).

## Integration Test Plan

```
go build ./...
make e2e-fast-area AREA=setup-api
make agents-check
```

Expected: pass. Cross-check: a request from a non-loopback peer with a
human key can `GET /api/v1/setup/status` (200) and `POST /api/v1/setup/apply`
for a catalog step (200/202) but gets 403 for an exposure or service step.

## Test Gate

Test leaves: 00T-api-tests.md.

| # | Feature | Source | E2E tests | Status |
|---|---------|--------|-----------|--------|
| F4 | auth matrix, allowlist denials | C5 | TestSetupAuthMatrix, TestRemoteLocalOnlyDenied | PENDING |
| F5 | credential API write-only | C4 | TestSetupCredentialWriteOnly | PENDING |
| F6 | plan/apply/run lifecycle | C4 | TestSetupPlanApplyRun, TestApplyRejectsUnknownPlan | PENDING |

Statuses: PENDING | DELTA | VALIDATED

## Notes

- Read `docs/workflows/hosted-portal.md` for the proxy auth model: the portal
  injects the tenant human key; the setup API must work for proxied
  (non-loopback) requests.
- Existing `PairingService` (`internal/comm/http/pairing.go`) and
  `isLoopbackRequest` (`main_config_handlers.go:145`) are reused.
