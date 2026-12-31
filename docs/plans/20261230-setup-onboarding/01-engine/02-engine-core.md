# Setup Engine Core - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verify output, and deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Create `internal/setup`: types, Env interface, state file,
  Detect, BuildPlan, Apply (config + credential + state steps), Verify.
- **Dependencies:** 01-prerequisites.md
- **Estimated Context:** 90K
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Deliver C1 (engine core) and C6 (state file). The `e2e/suites/setup-engine`
gate tests must turn GREEN. Provisioning step kinds (`runtime`, `model`,
`service`) register as `noop` in this leaf with a `not implemented` warning;
leaf 03 fills them.

## Context

- Design: `docs/plans/2026-12-30-setup-onboarding-design.md` sections 3.2-3.3.
- `internal/configwrite` (leaf 01) is the only writer.
- `internal/llm/credentials.go` holds the store.
- `internal/llm/providers.go:316` loads models config.
- Config templates ship at `config/models.json5` and `config/meept.json5`.
- `pkg/id.Generate()` for IDs.

## Verified Anchors

- `internal/configwrite/configwrite.go` - `Edit`, `Path` (leaf 01).
- `internal/llm/credentials.go:44` - `Get`, `:52` `Set`, `:67` `Delete`.
- `internal/llm/providers.go:316` - `LoadProvidersConfigDefault`.
- `cmd/meept/model.go:34` - `newModelStore` (model dir pattern).
- `internal/config/config.go` - `MeeptHome()`.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Package `internal/setup`:

- All types from C1 (`Role`, `Exposure`, `ModelSource`, `Options`,
  `ServiceOptions`, `CloudOptions`, `State`, `Change`, `Step`, `Plan`,
  `StepResult`, `ApplyResult`, `Check`, `Probe`, `VerifyResult`, `StepKind`,
  `Action`).
- `Env` interface (real implementation `RealEnv` in `env_real.go`).
- `Detect`, `BuildPlan`, `Apply`, `Verify`.
- `LoadState(env) (*State, error)` and `SaveState(env, *State) error`.

### What This Leaf Consumes

- C2 `configwrite.Path`, `configwrite.Edit`.
- C3 credential store and resolution.
- C6 state shape from ../../master.md.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Types + Env + state | Create `internal/setup/types.go`, `env.go`, `state.go`, `env_real.go`; modify `AGENTS.md` package table | `go build ./internal/setup/` | package missing | builds | `LoadState` reads `$MEEPT_HOME/setup.json5` (missing = zero State with new `instance_id` on first `SaveState`); `SaveState` uses `configwrite.Edit` or create with 0600 |
| T2 | Detect | Create `internal/setup/detect.go` | `go test` compile + gate suite | RED | GREEN | `Detect` reports role/exposure/completed from state, whether models config loads, whether the credential store has providers, and runtime/model presence through `Env` |
| T3 | BuildPlan + Apply config/credential | Create `internal/setup/plan.go`, `apply.go` | `make e2e-fast-area AREA=setup-engine` | gate RED | GREEN | Plan IDs from `pkg/id.Generate()`, stored with a 5 minute TTL, single use; `BuildPlan` performs no writes; secret changes have `Secret: true, New: "***"`; `Apply` runs config and credential steps via `configwrite.Edit` and `CredentialStore`, records results, re-applying yields noop, replaying a used plan ID returns the stored result |
| T4 | Verify | Create `internal/setup/verify.go` | gate suite | RED | GREEN | `Verify` runs the `Env` checks and the model probe; returns `VerifyResult` with at least one check per configured provider |

## Self-Verification Checklist

- [ ] `make e2e-fast-area AREA=setup-engine` passes
- [ ] `go build ./...` passes
- [ ] `make agents-check` passes (new package row)
- [ ] `BuildPlan` never calls a writing method
- [ ] No secret value appears in a Plan, log, or error
- [ ] Gate tests untouched

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verify commands + last 20 lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C1 and C6 signatures exact
- [ ] Plan purity: no `Env` write calls in `plan.go`
- [ ] TTL, single-use, idempotency enforced and tested
- [ ] `LocalOnly` is set on exposure and service steps
- [ ] No scope creep

Output: APPROVED or gaps with file:line.

## Notes

- `Env` methods must be small: `Home() string`, `ReadFile(path)`,
  `WriteFileAtomic(path, data, mode)`, `FileExists(path)`,
  `CredentialStore()`, `ModelStore()`, `Probe(ctx, modelRef)`,
  `ServiceStatus()`, `RuntimeStatus()`.
- For phase 1 the catalog is a Go slice in `catalog.go` (built from
  `config/models.json5` provider ids); leave a TODO-free seam function
  `Catalog()` returning the slice.
- Keep `Env` unexported? No - exported so the API leaf wires `RealEnv` into
  the daemon.
