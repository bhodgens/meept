# Engine Provisioning and Verify - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verify output, and deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Fill engine step kinds `runtime`, `model`, `service`, `cloud`,
  and the live `Verify` probe.
- **Dependencies:** 02-engine-core.md
- **Estimated Context:** 90K
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** D

## Goal

Make `meept setup` able to provision end to end: install a pinned local
runtime on confirmation, pull model weights, install a user-level service,
store the hosted.meept.dev connect option, and prove the model answers with
a one-token probe.

## Context

- Service install already exists: `internal/daemon/launchd.go:258`
  `NewServiceManager`, `:279` `Install`, `:405` `Uninstall`, `:443` `Start`,
  `:478` `Stop` (wraps `github.com/kardianos/service`).
- Model store: `cmd/meept/model.go:34` `newModelStore`, `:22` `Pull`
  (HuggingFace GGUF download with progress).
- The service environment does not inherit shell profile keys
  (`cmd/meept/daemon.go:96-122`); keys must be in the credential store or
  `$MEEPT_HOME/env` before install.
- Decision 6: runtime auto-install requires user confirmation.

## Verified Anchors

- `internal/daemon/launchd.go:257-300` - `ServiceManagerConfig`, `NewServiceManager`.
- `cmd/meept/model.go:20-23` - `modelClient` interface (`Pull`, `List`, `Get`).
- `cmd/meept/daemon.go:124` - `startDaemon` (background spawn pattern).
- `config/models.json5` - `local-gguf/lfm-8b-gguf` default and lifecycle blocks.

## Interface Contracts (From Parent)

### What This Leaf Exposes

Adds to `internal/setup`:

- Step kinds implemented in `apply.go` (via `Env` methods):
  `Env.InstallRuntime(ctx, source) error`,
  `Env.PullModel(ctx, source, modelID, progress) error`,
  `Env.InstallService(ctx, scope string) error`,
  `Env.ServiceStatus() ServiceStatus`,
  `Env.Probe(ctx, modelRef) (*Probe, error)`.
- `RealEnv` implementations in `env_real.go` (or a sibling file) using export
  binaries, `llm.OpenModelStore`, and `daemon.NewServiceManager`.
- `Cloud` step writes `cloud.url` into `state.json5`; no network call.

### What This Leaf Consumes

- C1 engine types and functions from 02-engine-core.md.
- C2 `configwrite`.
- C3 credential resolution for the probe.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Runtime install | Modify `internal/setup/env_real.go`; create `internal/setup/runtime.go` | `go build ./...`; `make e2e-fast-area AREA=setup-engine` | gate RED | GREEN | Given `InstallRuntime` false; Then the plan marks the runtime step `noop`; Given true; Then the step carries `Confirm: true` and a pinned version plus SHA-256 in its changes, and `RealEnv` downloads to `$MEEPT_HOME/deps/llama.cpp/<version>/` and refuses a hash mismatch |
| T2 | Model pull | Modify `internal/setup/apply.go`, `env_real.go` | gate suite | gate RED | GREEN | Given `PullModels` true; Then the model step calls `ModelStore.Pull` with progress reported to the `progress` callback; failure marks the step `failed` and stops later steps |
| T3 | Service install (user scope) | Create `internal/setup/service.go`; modify `env_real.go` | gate suite | gate RED | GREEN | Given scope `system`; Then BuildPlan returns a plan with `LocalOnly: true` and `Confirm: true`; Given scope `user`; Then `RealEnv.InstallService` uses `daemon.NewServiceManager` and returns an error naming the manual step when the platform is unsupported |
| T4 | Verify probe | Modify `internal/setup/verify.go` | `make e2e-fast-area AREA=setup-engine` | gate RED | GREEN | Given a fake `Env.Probe` returning a result; Then `Verify` reports it in `ModelProbe`; a failed probe marks `OK: false` with detail |

## Self-Verification Checklist

- [ ] `make e2e-fast-area AREA=setup-engine` passes
- [ ] `go build ./...` passes
- [ ] No runtime install happens without `Confirm: true`
- [ ] No download without a version and SHA-256 pin
- [ ] Gate tests untouched

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verify commands + last 20 lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Confirmation flags and pins enforced, not advisory
- [ ] Service install uses the existing daemon service manager (no second
      service implementation)
- [ ] Probe uses the real provider path (resolved credentials, not env only)
- [ ] Errors are actionable (name the path or command)

Output: APPROVED or gaps with file:line.

## Notes

- If a pinned llama.cpp release manifest does not exist yet in the repo,
  add `internal/setup/runtime_manifest.go` with a single pinned entry
  (`version`, platform URLs, SHA-256 placeholders filled from the release)
  and mark placeholders in the report; do not invent hashes.
- Service scope `system` is planned but may return a clear unsupported
  error in phase 1; keep the `LocalOnly + Confirm` flags regardless.
