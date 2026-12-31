# Setup Engine (`internal/setup`)

The setup engine is the single writer for setup-affecting state (design C1 and
C6, `docs/plans/2026-12-30-setup-onboarding-design.md`). Surfaces (CLI wizard,
daemon setup API, GUI) call the engine; they never write setup config directly.

## Engine functions

```go
func Detect(ctx context.Context, env Env) (*State, error)
func BuildPlan(ctx context.Context, env Env, opts Options) (*Plan, error) // pure
func Apply(ctx context.Context, env Env, plan *Plan, progress func(StepResult)) (*ApplyResult, error)
func Verify(ctx context.Context, env Env) (*VerifyResult, error)
func LoadState(env Env) (*State, error)
func SaveState(env Env, *State) error
func Catalog() []CatalogEntry
```

`Env` abstracts `$MEEPT_HOME`, config load/edit, the credential store, the
model store, runtime installer, service manager, and the model probe. The
production implementation is `RealEnv` (its zero value resolves every path
from the process environment at call time); hermetic tests inject fakes.

## Plan and apply rules

- `BuildPlan` is pure: it reads state and computes a diff, with no writes and
  no directory creation. It validates and defaults `Options`.
- Plan IDs come from `pkg/id.Generate()` and are single-use with a five
  minute TTL. `Apply` rejects unknown or expired plan IDs (checked against the
  `CreatedAt` on the plan passed in) and returns the stored prior result when
  a used plan ID is replayed.
- `Apply` is idempotent: applying against already-applied state yields `noop`
  steps in a fresh plan.
- Secret changes carry `Secret: true` and `New: "***"`; secret values never
  appear in a plan, a warning, a log, or an error.
- Config changes are applied through `internal/configwrite` (`Edit`,
  comment- and `${VAR}`-preserving, mode 0600). Credentials go only into the
  credential store (`$MEEPT_HOME/credentials.json`).
- `runtime`, `model`, `service`, and `cloud` steps are planned as `create`
  when their option is set (`InstallRuntime`, `PullModels`,
  `Service.Install`, `Cloud.Join`). Once a step ID is listed in
  `setup.json5`'s `completed` array, a fresh plan marks it `noop`. The
  runtime and service steps carry `Confirm: true` and `LocalOnly: true`; the
  model step has `Confirm: false`.

## Provisioning and live probe

- **Runtime install** (`RealEnv.InstallRuntime`, `runtime.go`). Downloads the
  pinned llama.cpp prebuilt release described in `runtime_manifest.go`
  (`version` plus per-platform URL and SHA-256) to
  `$MEEPT_HOME/deps/llama.cpp/<version>/`, verifies the archive SHA-256
  before extracting, and marks `bin/llama-server` executable. A hash mismatch
  is refused. An empty manifest hash is refused with an actionable error
  (`runtime manifest pin missing sha256 for <platform>; fill
  internal/setup/runtime_manifest.go`) instead of downloading unverified; the
  current manifest pins version b9660 and assets but leaves the SHA-256 slots
  empty until filled from the upstream release. `RealEnv.RuntimeStatus`
  checks the installed paths and can be overridden through the status hook.
- **Model pull** (`RealEnv.PullModel`, `provision.go`). Opens the local model
  store through `llm.OpenModelStore` (`$MEEPT_MODELS_DIR` else
  `$MEEPT_HOME/models`) and calls `Pull` with the HuggingFace repo id mapped
  in `modelPullSpecs` (currently `local-gguf/lfm-8b-gguf` ->
  `LiquidAI/LFM2.5-8B-A1B-GGUF`, quant `Q4_K_M`). Ollama/cloud sources return
  a clear "no local pull needed" error; `Apply` marks the model step
  `skipped` for those sources instead of failing.
- **Service install** (`RealEnv.InstallService`, `service.go`). The setup
  package never imports `internal/daemon` (the daemon imports
  `internal/services`, which will import `internal/setup`, so a direct import
  would cycle). Instead the CLI/daemon wires hooks in the same process:

  ```go
  // service install: receives the normalized scope ("user" | "system")
  setup.SetServiceInstaller(func(ctx context.Context, scope string) error {
      mgr, err := daemon.NewServiceManager(nil) // daemon-side wiring
      if err != nil { return err }
      return mgr.Install()
  })
  // service status for Verify's "service" check
  setup.SetServiceStatusProvider(func() setup.ServiceStatus { /* ... */ })
  // optional runtime status override
  setup.SetRuntimeStatusProvider(func() setup.RuntimeStatus { /* ... */ })
  ```

  Passing `nil` clears a hook. With no installer wired, `InstallService`
  returns an actionable error naming `SetServiceInstaller` and the manual
  command (`meept-daemon service install`). Phase 1 plans `system` scope with
  the same `LocalOnly + Confirm` flags; the wired installer may return a
  clear unsupported error for `system`. Callers must ensure credentials live
  in the credential store or `$MEEPT_HOME/env` before install (the service
  environment does not inherit shell profile keys).
- **Cloud connect** (`Cloud.Join`). No network call: the cloud step is
  planned as `create` and `Apply` records the `cloud` options in
  `$MEEPT_HOME/setup.json5` through `recordSetupState`.
- **Live probe** (`RealEnv.Probe`, `verify.go`). Loads providers config
  through `ProvidersConfig` (credential store, process env, and
  `$MEEPT_HOME/env` resolution all apply), resolves `modelRef` (falling back
  to `cfg.Model`) with `llm.ResolveModelRef`, and sends one `max_tokens: 1`
  chat request with a 30-second context bound. It records latency and returns
  `Probe{OK, Model, LatencyMS, Detail}`. Expected failures (unresolved model,
  transport/provider error, timeout) return `Probe{OK: false, Detail: ...}`
  with a nil error so `Verify` reports them in `ModelProbe` rather than
  failing the verify call.

## State file (C6)

`$MEEPT_HOME/setup.json5`, mode 0600, holds only non-secret data:

```json5
{
  "version": 1,
  "instance_id": "inst-...",   // pkg/id.Generate()
  "role": "local",             // local | server | client
  "exposure": "loopback",      // loopback | lan
  "cloud": { "join": false, "url": "" },
  "completed": ["config"],
  "updated_at": "2026-12-30T00:00:00Z"
}
```

`LoadState` reads the file; a missing file returns a zero `State` with a fresh
in-memory `instance_id` and writes nothing. `Detect` wraps `LoadState`.

## Status

This package ships the engine core (types, `Env`/`RealEnv`, state,
`Detect`, `BuildPlan`, `Apply`, `Verify`, and the built-in `Catalog()`) plus
provisioning (`InstallRuntime`, `PullModel`, `InstallService`, the service
hooks, and the live `Probe`). The `meept setup` command and the
`/api/v1/setup/*` HTTP API land in later leaves; their docs will extend this
file, and the CLI/daemon wires the service hooks above.
