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

## HTTP authorization planes (C5)

`internal/comm/http/setup_auth.go` authorizes `/api/v1/setup/*` requests on
two axes:

- **Identity scope.** Admin = a store-backed identity with a human-role key
  (any plane), the per-installation dev key presented on the local plane, or
  a unix-socket request (owner-trusted). `api`-role keys authenticate but are
  refused with `403 setup.forbidden`; a request with no identity gets
  `401 setup.unauthorized`. `RequireSetupAdmin` returns the `SetupAdmin`
  (`Subject`, `Plane`, `Role`) and writes the error body on failure. In
  multi-user mode the auth middleware admits the dev key to `/api/v1/setup/*`
  from loopback only (`withSetupLoopbackDevKey`); every other route still
  rejects it with 418.
- **Plane.** `PlaneLocal` = loopback TCP peer (`isLoopbackRequest`) or unix
  socket; `PlaneRemote` otherwise. `X-Forwarded-For` is never trusted.
  `StepAllowed(plane, step)` returns `*SetupLocalOnlyError` for a `LocalOnly`
  step on the remote plane, which handlers map to `403 setup.local_only`.
  `PlaneLocal` allows every step.

Setup error responses extend the normal error shape with a top-level `code`
field (`writeSetupError`). Every setup mutation emits one audit record
through `auditSetup` (`WithSetupAudit` seam, wired to the daemon's shared
audit chain with `EmitContext`); payloads pass through
`auditlog.SanitizePayload`, so secret-named keys are redacted. The dev key is
never logged.

## HTTP API (C4)

`internal/services.SetupService` (registered as `ServiceRegistry.Setup`,
constructed over `setup.RealEnv`) backs the handlers in
`internal/comm/http/setup_handlers.go`. Every route calls
`RequireSetupAdmin` first; the service stores plans in memory by id, so
`apply` only accepts `plan_id` and never trusts a client-supplied plan.

| Method | Path | Purpose |
|---|---|---|
| GET | `/api/v1/setup/status` | status payload (state + verify checks) |
| GET | `/api/v1/setup/catalog` | model sources, providers, hosted availability |
| POST | `/api/v1/setup/plan` | body `setup.Options` -> `setup.Plan` |
| POST | `/api/v1/setup/apply` | body `{plan_id}` -> `ApplyResult`, or 202 `{run_id}` |
| GET | `/api/v1/setup/runs/{id}` | poll an async apply; 202 `{run_id, status:"running"}` while pending, 200 `ApplyResult` when done |
| POST | `/api/v1/setup/verify` | `VerifyResult` (checks + one-token model probe) |

Response shapes (`internal/setup/response.go`):

- `StatusResponse`: `{version, instance_id, role, exposure, complete,
  daemon_running, checks[], service}`. `complete` is true when the state file
  has a non-zero `updated_at` AND `Verify` has no failing non-warn check
  (warn-only checks such as missing runtime/service/credential do not block
  it). The verify pass inside status is capped at 10s; `daemon_running`
  mirrors the wired `ServiceStatus().Running`.
- `CatalogResponse`: `{model_sources: [{id, source, provider_id, api,
  base_url, env_var, no_auth, models: [{id, name, recommended, local, size,
  size_bytes}]}], providers: [{id, auth, env_var}], hosted: {url:
  "https://hosted.meept.dev", available: false}}`. All keys are emitted
  (no `omitempty`); `auth` is `none` or `api_key`; hosted stays unavailable
  until the hosted phase.

Plan/apply lifecycle rules enforced by the service:

- `Plan` wraps engine validation errors as `setup.invalid` (400).
- `StoredPlan`/`Apply` treat unknown ids as `setup.plan_unknown` (404) and
  plans older than the engine's five-minute TTL as `setup.plan_expired`
  (410). A plan already applied replays its stored `ApplyResult`.
- Before executing, the apply handler runs `StepAllowed(admin.Plane, step)`
  over the stored plan's steps; any `LocalOnly` step on the remote plane
  returns `403 setup.local_only` (and is audited as a denied apply).
- Plans whose non-noop steps are only config/credential/verify run
  synchronously and return 200 `ApplyResult` (`ok` field). Plans with
  non-noop provisioning steps (`runtime`, `model`, `service`, `cloud`) run
  in a background goroutine (cancelled by `SetupService.Stop`) and return 202
  `{run_id}`; poll `GET /api/v1/setup/runs/{id}` until it returns 200
  `ApplyResult`. Unknown run ids return `404 setup.run_unknown`.
- Error codes: `setup.invalid` (400), `setup.unauthorized` (401),
  `setup.forbidden` (403), `setup.local_only` (403), `setup.plan_unknown`
  (404), `setup.run_unknown` (404), `setup.plan_expired` (410),
  `setup.unavailable` (503), `setup.error` (500).
- Mutations (`plan`, `apply`, `verify`) emit audit records through
  `auditSetup` with action `plan` / `apply` / `verify`.

Credential and device-pairing endpoints (`/api/v1/setup/credentials/*`,
`/pair/*`, `/devices`) belong to leaf 03 and are documented separately.

## `meept setup` CLI (leaf 03-cli-wizard/01)

`cmd/meept/setup.go` registers `meept setup [section]` with the frozen surface:

```
sections: (none)=full wizard | status | models | provider | credentials |
          security | service | verify
flags: --role local|server|client --model-source local-llama|local-mlx|ollama|cloud
       --model <id> --provider <id> --exposure loopback|lan
       --service --service-scope user|system --install-runtime --pull-models
       --cloud-url <url> --provider-env <VAR> --non-interactive --yes --json
```

The command runs the engine in-process via `internal/setup/runner.go`:

```go
type Runner interface {
    Detect(ctx) (*State, error)
    Plan(ctx, Options) (*Plan, error)
    Apply(ctx, planID string) (*ApplyResult, error)
    Verify(ctx) (*VerifyResult, error)
}
func NewLocalRunner(env Env) Runner
func NewAPIRunner(baseURL, apiKey string) Runner
```

`NewLocalRunner` drives `Detect`/`BuildPlan`/`Apply`/`Verify` directly and is
the CLI default (first run works with no daemon). `NewAPIRunner` speaks the
C4 `/api/v1/setup/*` endpoints with a bearer key (status, plan, apply with
202 `{run_id}` polling of `runs/{id}`, verify) and returns the same engine
types. Sections prefill `Options` from the persisted state (`LoadState`) and
flags, so re-runs are idempotent (`noop` steps). `status` and `verify`
sections skip apply and report `Detect` + `Verify`.

Non-interactive defaults fill what callers omit: `--model provider/model`
splits the provider prefix; an omitted `--model-source` follows the provider
(catalog source when known, else `cloud` when `--provider` is set, else
`local-llama`); an omitted `--model` takes the first catalog model for the
source/provider (`lfm-8b-gguf` local, `llama3.2` ollama, `default` for custom
cloud providers). `--cloud-url` sets `Cloud.Join=true` with that URL
(`https://hosted.meept.dev` is the default hosted URL) and records
`cloud.url` in `setup.json5`. `--provider-env VAR` reads the credential VALUE
from the process env var and stores it in the credential store
(`llm.NewCredentialStore(env.Home()).Set(provider, value)`) before planning,
so the secret stays out of argv and is never echoed; an unset var leaves the
engine's credential step to report it. Confirm-flagged provisioning steps
require `--yes` in non-interactive mode. With a terminal and no
`--non-interactive`/`--json` the command prints wizard guidance naming
`hosted.meept.dev` until the interactive wizard leaf lands; piped stdin runs
the non-interactive path.

`--json` prints one object:

```json
{"ok": true, "stage": "apply", "steps": [{"id": "config", "title": "configure default model",
 "kind": "config", "action": "create", "status": "done",
 "changes": [{"path": "models.json5:model", "old": "", "new": "fake/default", "secret": false}]}],
 "verify": {"checks": [...], "model_probe": {...}}, "state": {"version": 1, "role": "local", ...}}
```

`ok` is `applyResult.ok && setupVerifyOK(verify)` (the same rule as the status
`complete` flag: no failing non-warn check). Secret changes only ever carry
`new: "***"`; the credential value never appears in stdout or stderr.
