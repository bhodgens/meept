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
- In the engine core build, `runtime`, `model`, `service`, and `cloud` step
  kinds are planned as `noop` with a warning; the provisioning leaf fills them.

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

This package currently ships the engine core (types, `Env`/`RealEnv`, state,
`Detect`, `BuildPlan`, `Apply`, `Verify`, and the built-in `Catalog()`). The
`meept setup` command and the `/api/v1/setup/*` HTTP API land in later leaves;
their docs will extend this file.
