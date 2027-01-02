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
- `model_source` is `local-llama | local-mlx | manual | cloud`. A `manual`
  source accepts any HTTP endpoint: it requires `model_id` and `base_url`
  (`http` or `https` with a host), and takes a transport choice `api`:
  `openai` (default, OpenAI-compatible) or `anthropic`
  (Anthropic Messages compatible; `anthropic_messages` is accepted as an
  alias and normalized to `anthropic`). An empty `api` defaults to `openai`;
  any other value is rejected, and a non-empty `api` on a non-manual source
  is a validation error. Applying writes the provider entry with
  `api: "openai"` (for `openai`) or `api: "anthropic_messages"` (for
  `anthropic`), `options.baseURL`, and either `options.apiKey: "${VAR}"`
  (when a credential is available from the credential store or env var) or
  `options.noAuth: true` when no credential is configured. The config
  step's changes include the base URL and transport, and an existing
  provider whose `api` differs is an `update` step (idempotent `noop` after
  apply). The written `api` value drives chat client selection:
  `models.json5` provider `api: "anthropic_messages"` (or `"anthropic"`)
  selects the Anthropic Messages client even when the provider id and
  baseURL are not anthropic-shaped (the provider-id and baseURL heuristics
  remain for older configs).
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
  `LiquidAI/LFM2.5-8B-A1B-GGUF`, quant `Q4_K_M`). Manual/cloud sources return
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
  "cloud": { "join": false },   // url is omitempty (absent when empty)
  "completed": ["config"],
  "updated_at": "2026-12-30T00:00:00Z"
}
```

`LoadState` reads the file; a missing file returns a zero `State` with a fresh
in-memory `instance_id` and writes nothing. `Detect` wraps `LoadState`.

## Status

This package ships the engine core (types, `Env`/`RealEnv`, state,
`Detect`, `BuildPlan`, `Apply`, `Verify`, and the built-in `Catalog()`), the
provisioning steps (`InstallRuntime`, `PullModel`, `InstallService`, the
service hooks, and the live `Probe`), the `/api/v1/setup/*` HTTP API (below),
the `meept setup` CLI (`cmd/meept/setup.go`, below), the interactive wizard
(`docs/workflows/wizard.md`), and the Flutter setup screen (settings section
`setup`, `ui/flutter_ui/lib/features/settings/setup_section.dart`) driven by
the same API.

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

- `StatusResponse`: `{version, instance_id, role, exposure, cloud: {join, url (omitempty)},
  complete, daemon_running, checks[], service}`. `complete` is true when the state file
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

## Credentials, pairing, and devices API

`internal/comm/http/setup_credentials.go` and `setup_pairing.go` add the
write-only credential store and the device pairing flow to the same
`/api/v1/setup/*` prefix. Every route except `pair/exchange` calls
`RequireSetupAdmin` first; errors use the setup error shape (`writeSetupError`)
and mutations go through `auditSetup`.

| Method | Path | Plane | Purpose |
|---|---|---|---|
| GET | `/api/v1/setup/credentials/{provider}` | both | `{provider, present, last4, source}` - never the key |
| PUT | `/api/v1/setup/credentials/{provider}` | both | body `{"api_key": "..."}` -> same shape; write-only |
| DELETE | `/api/v1/setup/credentials/{provider}` | both | remove the stored credential (204) |
| POST | `/api/v1/setup/pair/code` | local plane (remote only when `transport.http.allow_remote_pairing` is on) | mint a one-time pairing code -> `{code, expires_at, tls_fingerprint, url}` |
| POST | `/api/v1/setup/pair/exchange` | loopback (non-loopback only when `transport.http.allow_remote_pairing` is on; unauthenticated, rate limited) | body `{code, device_name}` -> `{api_key, device_id, cert_sha256, instance}` |
| GET | `/api/v1/setup/devices` | both | device roster `{devices: [{id, name, created_at}], revocation_supported}` |
| DELETE | `/api/v1/setup/devices/{id}` | both | revoke a paired device (204) |

Credential rules:

- The raw key never leaves the server. Responses carry `present`, `last4`
  (`****` for keys of four characters or fewer), and `source`, which resolves
  in design C3 order: `credential-store` (`$MEEPT_HOME/credentials.json`,
  mode 0600) > `env` (the catalog provider's env var, else
  `UPPER_SNAKE(provider)_API_KEY`) > `none`. A missing/blank provider is
  `400 setup.invalid`; an empty `api_key` on PUT is `400 setup.invalid`.
- PUT always writes the credential store. The audit payload carries the key
  only under the `api_key` key so `auditlog.SanitizePayload` redacts it; the
  key is never logged or echoed. DELETE is audited as `credential.delete` and
  returns 204 even when nothing was stored.
- Read (`GET`) is allowed on both planes; source resolution never reveals the
  value, so a hosted admin can check presence without seeing the secret.

Pairing and device rules:

- **Pairing code**: 8 characters from 5 random bytes (unpadded base32, 40
  bits), 5 minute TTL, single use, compared in constant time. Minting on the
  remote plane is refused with `403 setup.local_only` (audited as
  `pair.mint` denied `remote_plane`) unless `transport.http.allow_remote_pairing`
  is true; that flag is the off-host pairing path for multi-user
  (`AuthStore != nil`) installs, where the legacy `/api/v1/pair/*` dev-key
  handshake stays unwired. A re-mint replaces any outstanding code. The code
  is returned once to the authenticated caller and is never logged, audited,
  or placed in a URL.
- **Exchange**: `POST /api/v1/setup/pair/exchange` is the only unauthenticated
  setup route. Both setup pairing routes share the `pairingRequestAllowed`
  predicate with `/api/v1/pair/*`: loopback peers are always admitted, and a
  non-loopback peer gets `403 setup.local_only` unless
  `transport.http.allow_remote_pairing` is enabled (default false, fail
  closed). The exchange is rate limited per peer address through the server's
  token-bucket limiter (10 requests/minute, burst 5 -> 429). Wrong, expired,
  consumed, and missing codes all return the same `403 setup.pair_invalid`
  body (no oracle; wrong codes leave the outstanding code intact). Input is
  normalized (uppercase, dashes/whitespace stripped). `device_name` defaults
  to `device` and is capped at 128 bytes. The response carries `cert_sha256`
  (lowercase hex SHA-256 of the server certificate DER) beside `instance` so
  an off-host client can pin the certificate before storing the key.
- **Device keys**: with multi-user auth storage configured, exchange creates
  the dedicated `devices` user if missing and mints a human-role key labelled
  with `device_name`, returning the raw key exactly once. `device_id` is that
  key's id. `GET /devices` lists only human-role keys under the `devices` user,
  sorted by `created_at` then id (`created_at` is tracked in memory per
  process and omitted when unknown). Revoking removes the key from the auth
  store, so later requests with it fail authentication; unknown ids return
  `404 setup.device_unknown`.
- **Single-user fallback**: when no auth store (or a validate-only store) is
  configured, exchange returns the per-installation dev key, `device_id:
  "dev"`, and `revocation_supported: false`. `GET /devices` reports one
  `dev-key` entry with `revocation_supported: false` and a note, and
  `DELETE /devices/{id}` returns `409 setup.revoke_unsupported`. The dev key
  is never logged.
- **Instance block**: exchange returns `instance: {id, url,
  tls_fingerprint}`. `id` is `setup.json5`'s `instance_id`, `url` is
  `https://<request host>` (falling back to the configured bind address), and
  `tls_fingerprint` is the lowercase hex SHA-256 of the configured
  `transport.http.tls_cert_file` (default `$MEEPT_HOME/tls/cert.pem`) DER
  bytes, empty when the cert is unavailable.
- Pairing and device mutations audit `pair.mint`, `pair.exchange`,
  `device.revoke` with lifecycle facts only (never the code or key).

## Hosted integration notes

Design section 5 (`docs/plans/2026-12-30-setup-onboarding-design.md`) and
`docs/workflows/hosted-portal.md` fix the hosted model: one account, one
tenant daemon, portal proxies HTTPS + WS and injects the tenant's human key.
For setup this means:

- A hosted daemon is provisioned with private bind, TLS on, `users.json5` with
  one human key, and `setup.json5`'s `instance_id` is the portal's handle. The
  hosted web UI reads `/api/v1/setup/status` and, when `complete` is false,
  runs the setup screens through the same `/api/v1/setup/*` API.
- The remote plane is authorized by the human-role admin key and limited by
  the operation allowlist: remote admin can read status/catalog, plan, apply
  config-default changes, set/delete credentials, verify, and list/revoke
  devices. Service install, exposure change, system scope, raw config writes,
  and arbitrary base URLs or spawn commands are `LocalOnly` and return
  `403 setup.local_only`.
- The `cloud` option points at `https://hosted.meept.dev` (`setup.HostedURL`)
  and records `cloud.url` in `setup.json5`; the catalog's `hosted` block stays
  `available: false` until the hosted phase ships. Clients pair to a hosted
  instance through the pairing endpoints above (or the portal's own login).
- `GET`/`PUT`/`DELETE /api/v1/models/*` and `/api/v1/config/*` stay for phase-1
  compatibility but are deprecated for setup; new clients use `/api/v1/setup/*`.

## Release artifacts and make-less install

Distribution without `make` (design decision 2) is: download a release
archive, verify the checksum (and its keyless cosign signature), put `meept`
and `meept-daemon` on `PATH`, then run `meept setup` (the wizard handles
config, runtime, model, service, and verify without any repo checkout).

Pushing a `vX.Y.Z` tag triggers `.github/workflows/release.yml` (also runnable
via `workflow_dispatch` with a `tag` input). What the workflow publishes on
the GitHub release:

- `meept_<version>_linux_amd64.tar.gz`, `meept_<version>_linux_arm64.tar.gz`,
  `meept_<version>_darwin_arm64.tar.gz`, where `<version>` is the tag without
  its leading `v` (e.g. `meept_1.2.3_linux_amd64.tar.gz`). The name comes from
  `archives[].name_template` in `.goreleaser.yml`. Each archive contains the
  three binaries: `meept`, `meept-daemon`, `meept-lite`.
- `*.sbom.json` — a syft SBOM per archive.
- `checksums.txt` — SHA-256 for every archive and SBOM. The per-OS build jobs
  run goreleaser separately (CGO requires each OS to build on its own
  runner), and the publish job aggregates the final files into one sorted
  manifest.
- `checksums.txt.sig` and `checksums.txt.pem` — detached signature and
  certificate over `checksums.txt` from keyless `cosign sign-blob` (Sigstore
  OIDC via `id-token: write`; no long-lived signing key). Verify with:

      cosign verify-blob \
        --certificate checksums.txt.pem \
        --signature checksums.txt.sig \
        --certificate-identity-regexp '^https://github.com/bhodgens/meept/' \
        --certificate-oidc-issuer https://token.actions.githubusercontent.com \
        checksums.txt

- macOS codesigning/notarization runs in the darwin leg only when the Apple
  secrets are configured (`APPLE_ID`, `APPLE_APP_PASSWORD`, `APPLE_TEAM_ID`,
  `APPLE_CERTIFICATE_P12`, `APPLE_CERTIFICATE_PASSWORD`, optional
  `APPLE_SIGN_IDENTITY`): the workflow signs the three darwin binaries with a
  Developer ID identity, submits them to `notarytool`, and re-packs the
  archive. Without those secrets the step is skipped with a notice and the
  darwin archive ships unsigned (Gatekeeper requires a manual override). The
  notarization branch is wired but has not been exercised with real Apple
  credentials yet, so treat it as unverified until a tag run proves it.

Not covered: Windows is not a target, the Flutter GUI `.app`/menubar payload
is not bundled in the archives (it ships as a separate artifact once the GUI
packaging leaf lands), and no container image is published. The local
`./scripts/release.sh` + goreleaser flow still works for snapshot and manual
tag runs; packaging detail lives in
`docs/workflows/release-packaging.md`.

## `meept setup` CLI (leaf 03-cli-wizard/01)

`cmd/meept/setup.go` registers `meept setup [section]` with the frozen surface:

```
sections: (none)=full wizard | status | models | provider | credentials |
          security | service | verify
flags: --role local|server|client --model-source local-llama|local-mlx|manual|cloud
       --model <id> --base-url <url> --api openai|anthropic --provider <id> --exposure loopback|lan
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
source/provider (`lfm-8b-gguf` local, `default` for custom cloud providers).
A `--model-source manual` run requires an explicit `--base-url <url>` and
`--model <model-id>`; both are rejected with a clear error when omitted, and
`--base-url` is written into the provider's `options.baseURL`. `--api
openai|anthropic` selects the manual endpoint transport (default `openai`;
`--api anthropic` writes provider `api: "anthropic_messages"`). `--api` with
a non-manual source, or an unknown value, is rejected. `--cloud-url`
sets `Cloud.Join=true` with that URL
(`https://hosted.meept.dev` is the default hosted URL) and records
`cloud.url` in `setup.json5`. `--provider-env VAR` reads the credential VALUE
from the process env var and stores it in the credential store
(`llm.NewCredentialStore(env.Home()).Set(provider, value)`) before planning,
so the secret stays out of argv and is never echoed; an unset var leaves the
engine's credential step to report it. Confirm-flagged provisioning steps
require `--yes` in non-interactive mode. With a terminal and no
`--non-interactive`/`--json` the command runs the interactive wizard
(`docs/workflows/wizard.md`); piped stdin runs the non-interactive path.

`--json` prints one object:

```json
{"ok": true, "stage": "apply", "steps": [{"id": "config", "title": "configure default model",
 "kind": "config", "action": "create", "status": "done",
 "changes": [{"path": "models.json5:model", "old": "", "new": "fake/default", "secret": false}]}],
 "verify": {"checks": [...], "model_probe": {...}}, "state": {"version": 1, "role": "local", ...}}
```

`ok` for `apply` is `applyResult.ok && setupVerifyOK(verify)` (verify has no
failing non-warn check). For the `status` section `ok` is
`(state.complete || state.updated_at non-zero) && setupVerifyOK(verify)` —
`state.complete` carries the server's completeness answer for the API runner
(`--transport http`, whose state has zero `updated_at`) and `updated_at
non-zero` the locally applied marker; a fresh unapplied install reports
`ok: false`. Secret changes only ever carry
`new: "***"`; the credential value never appears in stdout or stderr.
