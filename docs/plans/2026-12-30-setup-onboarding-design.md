# Setup, Configuration API, and Hosted-Service Readiness - Design

Status: DRAFT - owner decisions recorded 2026-12-30. Review gate: this doc.
Related issues: #572 (default model re-evaluation), #573 (config writer
persists expanded secrets), #574 (credential store is never read).

## 1. Problem

Meept has the parts of setup but no owner for it:

- Five surfaces write config: Makefile bootstrap (`Makefile:292`, `:303`),
  the `meept config` TUI (`internal/configui`), `meept model`/`meept runtime`,
  HTTP `/api/v1/models/*` + `/api/v1/config/*`, and the Flutter raw-JSON5
  editor (`ui/flutter_ui/lib/features/settings/settings_daemon_sections.dart:77`).
- Setup logic lives in Make recipes. Windows users have no path without make.
- Two docs (`docs/reference/models-cli.md`, `docs/workflows/models-cli.md`)
  describe a removed `meept models setup` wizard.
- No setup API exists. The hosted portal design
  (`docs/workflows/hosted-portal.md`) assumes the portal proxies HTTP to a
  tenant daemon, but today's config write endpoints are loopback-only
  (`internal/comm/http/main_config_handlers.go:141`) and accept raw file
  bodies.
- The current config write path is unsafe: `ModelService.writeConfig`
  (`internal/services/model_service.go:264`) persists expanded API keys, drops
  comments, ignores `MEEPT_HOME`, and writes mode 0644 (#573).
- Credentials saved through `POST /api/v1/models/credentials/{provider}` are
  never read by provider resolution (#574).

Goal: one setup engine behind one versioned API. Surfaces are clients:
`meept setup` (CLI + TUI wizard), the Flutter GUI (macOS first), and later the
hosted web UI and mobile clients.

## 2. Owner decisions (ratified 2026-12-30)

1. Entry command is `meept setup`; `meept config` stays the power editor.
2. Distribution without make: signed release binaries with checksums plus
   self-install by the binary.
3. Recommended local model stays LFM 8B GGUF; re-evaluate per issue #572.
4. Network exposure defaults to loopback. Setup presents the option to
   connect to a cloud instance at `https://hosted.meept.dev`.
5. Credentials default to `~/.meept/credentials.json` (0600). OS keychain is
   a later desktop/mobile enhancement. Existing `${VAR}` installs keep working.
6. Runtime auto-install (pinned llama.cpp) requires user confirmation.
7. Service install is part of setup. User-level service by default; system
   scope needs an explicit flag and confirmation.
8. Phase 1 ships the local admin plane. Remote management ships behind an
   operation allowlist plus audit, designed in this doc.
9. Fix the two stale `models-cli.md` docs in this work.

Requirement added 2026-12-30: the setup surface must allow later integration
into a paid hosted service (central deployment plus configuration through a
web UI).

## 3. Architecture

### 3.1 One engine, four surfaces

```
internal/setup  (Detect, BuildPlan, Apply, Verify - the only setup writer)
   |- cmd/meept setup            CLI + TUI wizard (in-process for pre-daemon steps)
   |- internal/services SetupService + /api/v1/setup/* (daemon HTTP)
   |- Flutter GUI                HTTP client (macOS now, Windows later)
   `- hosted web UI              same HTTP API, later, behind the remote allowlist
```

Rules:

- The engine is the only code that writes setup-affecting state. Surfaces
  never write config files directly.
- Pre-daemon steps (write config, install runtime, pull models, install
  service) run in the CLI process. Steps on a running daemon go through the
  API so the daemon applies them live and reloads.
- The CLI uses the API when the daemon is reachable and falls back to the
  in-process engine when it is not.

### 3.2 Engine contract (C1)

Package `internal/setup`.

```go
type Role string        // "local" | "server" | "client"
type Exposure string    // "loopback" | "lan"
type ModelSource string // "local-llama" | "local-mlx" | "ollama" | "cloud"

type Options struct {
    Role          Role
    ModelSource   ModelSource
    ModelID       string   // catalog id, not a free-form ref
    ProviderID    string   // catalog provider id for cloud sources
    Exposure      Exposure
    Service       ServiceOptions // Install bool, Scope "user"|"system"
    InstallRuntime bool          // explicit confirmation (decision 6)
    PullModels     bool
    Cloud          CloudOptions  // Join bool, URL string (hosted.meept.dev)
}

type State struct {          // persisted at $MEEPT_HOME/setup.json5, no secrets
    Version     int
    InstanceID  string       // pkg/id.Generate()
    Role        Role
    Exposure    Exposure
    Completed   []string
    UpdatedAt   time.Time
}

type Change struct { Path, Old, New string; Secret bool } // Secret: New redacted
type Step struct {
    ID, Title string
    Kind      StepKind // config | credential | runtime | model | service | verify | cloud
    Action    Action   // create | update | noop
    Changes   []Change
    Confirm   bool
    LocalOnly bool     // rejected on the remote plane
    Warnings  []string
}
type Plan struct { ID string; Options Options; Steps []Step; Warnings []string; CreatedAt time.Time }

type StepResult struct { ID, Status, Message string } // pending|running|done|failed|skipped
type ApplyResult struct { RunID string; OK bool; Results []StepResult; Verify *VerifyResult }
type Check struct { Name string; OK, Warn bool; Detail string }
type VerifyResult struct { Checks []Check; ModelProbe *Probe }

func Detect(ctx context.Context, env Env) (*State, error)
func BuildPlan(ctx context.Context, env Env, opts Options) (*Plan, error) // pure
func Apply(ctx context.Context, env Env, plan *Plan, progress func(StepResult)) (*ApplyResult, error)
func Verify(ctx context.Context, env Env) (*VerifyResult, error)
```

`Env` abstracts MEEPT_HOME, config load/write, credential store, model store,
runtime installer, service manager, and the model probe. Hermetic tests inject
fakes; the daemon wires real implementations.

Plan rules:

- `BuildPlan` is pure. It reads state and computes diffs. No writes.
- Plan IDs are single-use with a 5 minute TTL. `Apply` rejects unknown,
  used, or expired IDs. A replayed plan returns the prior result.
- `Apply` is idempotent. Applying against already-applied state yields
  `noop` steps.
- Every secret `Change` has `Secret: true` and `New: "***"`. Secret values
  never enter a plan or a log.

### 3.3 Config writer contract (C2) - prerequisite

New package `internal/configwrite` (or functions in `internal/config`):

```go
// Edit applies fn to the raw JSON5 document at path and writes it back.
// Comments and formatting outside the edited nodes are preserved.
func Edit(path string, fn func(*hujson.Value) error) error
```

- Parse with `github.com/tailscale/hujson` (`Parse`, `Find`, `Patch`, `Pack`
  are available on `hujson.Value`).
- Honor `MEEPT_HOME` and explicit paths. Never hardcode `~/.meept`.
- Read the raw file. Never write a loaded/merged/expanded struct back.
  `${VAR}` text remains `${VAR}` text.
- Atomic write (temp + rename), mode 0600, backup `<file>.bak` on first
  change per run.
- Fixes #573: `ModelService.SetDefault`, `Remove`, and `writeConfig` switch to
  this writer and stop merging the bundled catalog into the user file.

### 3.4 Credential resolution (C3) - prerequisite

Fix #574 with one defined order:

1. `~/.meept/credentials.json` entry for the provider.
2. Process environment variable named by the provider (`models.json5`
   `${VAR}` reference resolves here).
3. `~/.meept/env` resolver script.

`models.json5` keeps `${VAR}` references and may leave `apiKey` empty when the
credential store holds the key. The setup credential step writes only the
credential store. Verify runs a live probe so a dead key fails at setup.

### 3.5 HTTP API contract (C4)

Prefix `/api/v1/setup`. JSON in and out. Reuse the existing HTTP error shape
with an added stable `code` field.

| Method | Path | Plane | Purpose |
|---|---|---|---|
| GET | `/api/v1/setup/status` | both | `{version, instance_id, role, exposure, complete, daemon_running, checks[], service}` |
| GET | `/api/v1/setup/catalog` | both | model sources, model entries (size, recommended), providers (auth kind, env var), `hosted: {url, available}` |
| POST | `/api/v1/setup/plan` | both | body `Options`; returns `Plan` (diffs redacted) |
| POST | `/api/v1/setup/apply` | both, per-step allowlist | body `{plan_id}`; returns `ApplyResult` or 202 `{run_id}` for long steps |
| GET | `/api/v1/setup/runs/{id}` | both | polling for long applies |
| POST | `/api/v1/setup/verify` | both | doctor checks + one-token model probe |
| GET | `/api/v1/setup/credentials/{provider}` | both | `{present, last4, source}` - never the key |
| PUT | `/api/v1/setup/credentials/{provider}` | both | body `{api_key}` - write-only |
| DELETE | `/api/v1/setup/credentials/{provider}` | both | remove |
| POST | `/api/v1/setup/pair/code` | local only | mint one-time pairing code + TLS fingerprint |
| GET | `/api/v1/setup/devices` | both | device roster |
| DELETE | `/api/v1/setup/devices/{id}` | both | revoke device |

Existing `/api/v1/models/*` and `/api/v1/config/*` remain for compatibility in
phase 1 and are marked deprecated in docs. New clients use `/api/v1/setup/*`.

### 3.6 Auth planes and scopes (C5)

Today: Bearer keys (`internal/comm/http/identity.go`), user store in
`internal/auth` with key roles `human` and `api` (`internal/auth/users.go:42`),
dev key in `$MEEPT_HOME/dev_key`, loopback guard helper
`isLoopbackRequest` (`main_config_handlers.go:145`).

Setup endpoints authorize by scope, not by loopback address, so a hosted
portal proxy can call them with the tenant key (matches
`docs/workflows/hosted-portal.md`). Two gates combine:

- **Identity scope.** `admin` requires an authenticated human-role user key,
  the dev key, or a unix-socket request (owner-trusted). `api`-role service
  keys never get `admin`.
- **Plane.** `local plane` = unix socket or loopback peer. `remote plane` =
  any other peer over HTTPS with an admin key.

Operation allowlist:

- Remote admin may: read status/catalog, plan, apply config-default changes
  (default model from the catalog, enable a catalog provider), set/delete
  credentials, start/stop a catalog-defined model pull, verify, list and
  revoke devices.
- Remote admin may NOT: change exposure, install or remove a service, change
  a system-scope service, write raw config files, set an arbitrary base URL,
  or set an arbitrary runtime spawn command. Those steps are `LocalOnly`.
- Every mutating call writes an audit record through `internal/auditlog`
  (`EmitContext`), with secrets redacted
  (`internal/auditlog/redact.go:37`).

### 3.7 Setup state and instance identity (C6)

`$MEEPT_HOME/setup.json5`:

```json5
{
  version: 1,
  instance_id: "<id from pkg/id.Generate()>",
  role: "local",            // local | server | client
  exposure: "loopback",     // loopback | lan
  cloud: { url: "" },       // filled when connected to hosted.meept.dev
  completed: ["role", "model", "verify"],
  updated_at: "2026-12-30T00:00:00Z",
}
```

Non-secret. Safe for config sync and backup. The instance id is the stable
handle a hosted control plane uses to address this daemon.

## 4. Security analysis

Threats, ranked:

1. **Config write is remote code execution.** `models.json5` carries base
   URLs and runtime spawn commands. A remote client that can write raw config
   can exfiltrate prompts and run processes. Mitigation: structured API only,
   catalog-defined entries only, remote allowlist (C5), raw endpoints stay
   loopback-only, audit.
2. **Secret disclosure.** Mitigation: write-only credential API, presence and
   last-4 only, redacted audit records, 0600 files, no secret in plans,
   logs, or argv (env or stdin only).
3. **Exposure by default.** Mitigation: loopback bind by default; exposure
   change is `LocalOnly`, needs TLS (self-signed already generated) and an
   admin key, and shows a warning naming the LAN address.
4. **Privilege.** Mitigation: user-level service by default; system scope is
   `LocalOnly` plus an explicit flag and interactive confirmation; setup never
   needs root for local mode.
5. **Supply chain.** Mitigation: pinned runtime release plus SHA-256 check,
   model pull from the configured host with size shown and disk check, user
   confirmation before any download (decision 6).
6. **Device pairing.** Mitigation: one-time code, short TTL (5 minutes),
   loopback or TLS-only exchange with rate limit, TLS fingerprint in the QR,
   device roster with per-device revoke.
7. **Service environment loss.** A launchd/systemd service does not inherit
   shell-profile env vars (`cmd/meept/daemon.go:96-122` documents the silent
   401). Mitigation: setup resolves provider keys into the credential store
   or `~/.meept/env` before service install, and verify probes a real call.
8. **Stale test surface.** Mitigation: every invariant above gets a hermetic
   e2e assertion (Section 6).

Review checklist for the API implementation:

- No handler accepts a file path or raw config body for setup operations.
- No handler returns a secret or logs one.
- Every mutation emits an audit record.
- Remote-reachable mutations are on the allowlist; `LocalOnly` steps return
  403 on the remote plane.
- Plan expiry and single-use are enforced.
- Pairing codes are never logged or put in URLs.

## 5. Hosted-service integration (paid central deploy plus web UI)

`docs/workflows/hosted-portal.md` fixes the model: one account, one tenant
daemon, portal proxies HTTPS plus WS upgrade, portal injects the tenant's
human key. This design adds what setup needs:

- **Provisioning.** The portal creates the tenant `MEEPT_HOME`, writes
  `users.json5` with one user and one human key, writes `meept.json5` with
  private bind and TLS on, and calls `/api/v1/health`. First user login, the
  web UI reads `/api/v1/setup/status`; if setup is incomplete it runs the
  setup screens through the same API. No daemon code change is required for
  proxying.
- **Auth seam.** Phase 1 uses the tenant key (human role) as the admin
  credential, matching the portal design. Later, a hosted-identity adapter
  (control-plane JWT, audience = instance id) slots behind the same
  `Authorizer` interface. The interface is defined in phase 1 so the adapter
  is additive.
- **Instance identity.** `instance_id` in `setup.json5` is the portal's
  handle. The cloud join option in setup (`cloud.url`) points at
  `https://hosted.meept.dev` and is stored for later client-side use.
- **Remote limits.** The hosted web UI works through the remote plane and
  the operation allowlist. Service install, exposure change, and raw config
  are unavailable from the hosted UI by design; provisioning owns those.
- **Clients.** Desktop and mobile clients pair to the hosted instance through
  the device pairing endpoints (or through the portal's own login), then use
  the same API.

## 6. Test strategy

Repo rule: new feature tests live in the hermetic e2e tier
(`docs/workflows/e2e-testing.md`), `e2e/suites/<name>/` with `//go:build e2e`.
Dart GUI tests live under `ui/flutter_ui/test/e2e`.

Planned suites:

- `setup-config-writer`: comment preservation, `${VAR}` preservation, MEEPT_HOME
  honored, 0600 mode, backup, SetDefault/Remove no longer leak (#573).
- `setup-engine`: Detect/BuildPlan/Apply/Verify with fake Env; idempotency,
  plan TTL, secret redaction.
- `setup-api`: auth matrix (dev key, human key, api-role key, remote peer);
  allowlist denials; audit rows; credential write-only; run polling.
- `setup-cli`: `meept setup` non-interactive flags, sections, client role,
  hosted prompt text, re-run idempotency.
- `gui-flows` (Dart): setup screen renders status/catalog, plan preview,
  credential entry sends PUT and never reads back the key.
- `setup-credentials`: resolution order credential store > env > env script
  with a fake provider call (#574).

## 7. Implementation phases

Phase 0 - prerequisites (small, separate commits):
- C2 config writer plus #573 fix.
- C3 credential resolution plus #574 fix.

Phase 1 - engine and API:
- `internal/setup`: types, Detect, BuildPlan, Apply (config + credential +
  state), Verify.
- `/api/v1/setup/*` handlers, authorizer (scope + plane), audit, run polling.
- `meept setup` CLI and TUI wizard: role, model source, credentials, exposure
  (with hosted.meept.dev option), service, verify; section re-runs; flags for
  non-interactive use.

Phase 2 - provisioning and GUI (macOS):
- Runtime install (pinned llama.cpp plus SHA-256), model pull, user-level
  service install, live probe.
- Flutter settings screens driven by the setup API; first-run gate routes to
  setup when incomplete.

Phase 3 - hosted and release:
- Device pairing endpoints and roster; hosted join flow; release artifacts
  and make-less install docs; fix stale docs.

## 8. Open questions

1. Whether phase 1 should retire the raw `/api/v1/config/*` write endpoints
   for the GUI or keep them deprecated. Default: keep, deprecated, loopback
   only.
2. Pairing exchange transport: loopback HTTP only in phase 1, or HTTPS with
   TLS fingerprint check from the start. Default: loopback in phase 1.
3. Whether the OS keychain lands in phase 2 with the desktop GUI or later.
   Default: later; credential store file first.
