# Setup API Test Gate - Test Leaf

> **For the test implementer:** You write tests ONLY. No implementation.
> Tests must fail RED for missing-implementation reasons. Do NOT commit.
> Do NOT run git add.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Hermetic e2e tests for the setup HTTP API (C4) and auth planes
  (C5).
- **Dependencies:** 01-engine COMPLETE (engine exists).
- **Estimated Context:** 60K
- **Budget:** wall [20m] | tool calls [80] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Author `e2e/suites/setup-api/setup_api_test.go`. The daemon must start with a
temp MEEPT_HOME, a fake LLM, and an auth store with three keys (human,
api-role, dev key).

## Context

- Suite conventions: `docs/workflows/e2e-testing.md`; daemon launch pattern
  in `e2e/suites/smoke/` and `e2e/suites/auth-multiuser/`.
- Auth: `internal/auth/users.go:42` (`KeyRoleHuman`, `KeyRoleAPI`).
- Loopback guard: `internal/comm/http/main_config_handlers.go:145`.
- Routes: `internal/comm/http/server.go:1710`.

## Verified Anchors

- `e2e/harness/` - daemon and CLI build/launch helpers.
- `e2e/manifest.json` - registration.
- `internal/auth/users.go` - key creation for the test fixture.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `e2e/suites/setup-api/setup_api_test.go` with the test functions named in
  the matrix: `TestSetupAuthMatrix`, `TestRemoteLocalOnlyDenied`,
  `TestSetupCredentialWriteOnly`, `TestSetupPlanApplyRun`,
  `TestApplyRejectsUnknownPlan`.

### What This Leaf Consumes

- C4 endpoint list and JSON shapes from ../../master.md and design section 3.5.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Auth matrix | Create `e2e/suites/setup-api/setup_api_test.go` | `make e2e-fast-area AREA=setup-api` | 404 on `/api/v1/setup/status` | GREEN | Given no key -> 401; api-role key -> 403 on POST plan/apply; human key or dev key -> 200 on status |
| T2 | Remote allowlist | same file | same | 404 | GREEN | Given a request stamped as non-loopback (harness helper or a proxy header per server test seam): GET status 200; POST apply with an exposure-change plan -> 403; POST apply with a catalog default-model plan -> allowed |
| T3 | Credential write-only | same file | same | 404 | GREEN | PUT credential returns `{present:true, last4}`; GET returns the same shape and body never contains the key text; DELETE clears presence |
| T4 | Plan/apply lifecycle | same file | same | 404 | GREEN | POST plan returns a plan_id; POST apply returns 200 or 202; a run_id polls to done; unknown plan_id -> 404/410 with code |

## Self-Verification Checklist

- [ ] Suite compiles and fails RED with 404 (not a syntax error)
- [ ] Registered in `e2e/manifest.json`
- [ ] Temp MEEPT_HOME only; free ports only
- [ ] No implementation code written

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. RED output per test
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Tests assert C4/C5 behaviors; no weakened assertions
- [ ] Hermetic
- [ ] Remote simulation matches the server's `isLoopbackRequest` seam

Output: APPROVED or gaps with file:line.

## Notes

- If simulating a remote peer needs a test-only trust header or a proxy
  listener, prefer a real `httptest` reverse proxy bound to a non-loopback
  local address; if unavailable, the server test seam may be an
  `X-Forwarded-For`-free option the leaf 01 authorizer exposes
  (`http.SetPlaneResolverForTest`).
