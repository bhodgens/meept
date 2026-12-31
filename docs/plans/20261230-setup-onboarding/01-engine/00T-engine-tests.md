# Engine Test Gate - Test Leaf

> **For the test implementer:** You write tests ONLY. No implementation.
> Tests must fail RED for missing-implementation reasons. Do NOT commit.
> Do NOT run git add. Report files touched and the RED output.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Hermetic e2e tests for C1 (engine), C2 (config writer), C3
  (credential resolution), fixing #573 and #574.
- **Dependencies:** none (tests are committed before implementation).
- **Estimated Context:** 60K
- **Budget:** wall [20m] | tool calls [80] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Author the three e2e suites named in the branch Test Gate matrix. The
suites compile and fail RED because the packages and functions do not exist
yet.

## Context

- Suites live in `e2e/suites/<name>/` with `//go:build e2e` (see
  `docs/workflows/e2e-testing.md`).
- Register each suite in `e2e/manifest.json` following the existing shape.
- Use a temp `MEEPT_HOME` (`t.TempDir()`), never `~/.meept`.
- Existing anchors: `internal/llm/credentials.go:18` (`NewCredentialStore`),
  `internal/services/model_service.go:46` (`NewModelService`),
  `internal/services/model_service.go:173` (`SetDefault`),
  `internal/llm/providers.go:286` (`LoadProvidersConfig`).

## Verified Anchors

- `e2e/suites/config-models/` - existing models-config suite, copy the
  package and setup style.
- `e2e/manifest.json` - suite registration.
- `internal/llm/providers.go:295` - env expansion that causes #573.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Test files:

- `e2e/suites/setup-config-writer/config_writer_test.go`
- `e2e/suites/setup-engine/engine_test.go`
- `e2e/suites/setup-credentials/credentials_test.go`

Expected API under test (frozen by C1-C3):

```go
configwrite.Edit(path string, fn func(*hujson.Value) error) error
configwrite.Path(name string) string
setup.Detect(ctx, env) (*setup.State, error)
setup.BuildPlan(ctx, env, opts) (*setup.Plan, error)
setup.Apply(ctx, env, plan, progress) (*setup.ApplyResult, error)
setup.Verify(ctx, env) (*setup.VerifyResult, error)
```

### What This Leaf Consumes

- C1, C2, C3 signatures from ../../master.md.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Config-writer suite | Create `e2e/suites/setup-config-writer/config_writer_test.go`; modify `e2e/manifest.json` | `make e2e-fast-area AREA=setup-config-writer` | `configwrite` package missing | suite passes | Given a temp MEEPT_HOME models.json5 with comments and `${FAKE_KEY}` and FAKE_KEY=sk-secret; When `ModelService.SetDefault` runs; Then the file still contains `${FAKE_KEY}`, contains the comment, has no `sk-secret`, mode is 0600, a `.bak` exists, and the file is under MEEPT_HOME |
| T2 | Engine suite | Create `e2e/suites/setup-engine/engine_test.go`; modify `e2e/manifest.json` | `make e2e-fast-area AREA=setup-engine` | `internal/setup` missing | suite passes | Given a fake Env; When BuildPlan runs with a cloud credential option; Then no secret text appears in the plan, Apply twice yields noop steps on the second run, a second Apply with the same plan ID returns the prior result, an expired plan ID returns an error, and `setup.json5` contains `instance_id` |
| T3 | Credential suite | Create `e2e/suites/setup-credentials/credentials_test.go`; modify `e2e/manifest.json` | `make e2e-fast-area AREA=setup-credentials` | resolver function missing | suite passes | Given store key `A`, env key `B`, env-script key `C`; When providers are built; Then store wins, then env, then script; a provider with only a store key is not skipped by the empty-key check |

## Self-Verification Checklist

- [ ] Three suites exist and compile
- [ ] Each suite fails RED with a missing-symbol error, not a syntax error
- [ ] Manifest entries valid JSON and registered
- [ ] No implementation code written
- [ ] No secrets or fixed ports in tests

**Do NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. RED output (last 20 lines per suite)
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Tests assert the C1-C3 behaviors listed in the matrix
- [ ] Gate tests do not weaken or skip
- [ ] Hermetic: temp MEEPT_HOME, no live daemon, no fixed ports

Output: APPROVED or gaps with file:line.

## Notes

- `TestSetDefaultDoesNotLeakSecret` is the #573 pin.
- `TestProviderCallUsesStoredCredential` is the #574 pin; the exact resolver
  symbol is pinned by leaf 01-prerequisites (`llm.ResolveCredentials`), keep
  the test asserting behavior through `buildProviderConfigs` only if it is
  exported; prefer an exported `llm` helper so the suite stays in-package-free.
