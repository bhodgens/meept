# Setup Engine, Configuration API, TUI Wizard, GUI Config - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree node.
> Your job: (1) dispatch implementation agents, (2) review their work
> in-session (main model), (3) re-dispatch if incomplete, (4) track
> completion. Full operational detail: skill `hierarchical-plan-execution`.
> NOTE: approvals auto-deny inside delegate children on this host -
> owner-gated commands (git, restarts) run in the ORCHESTRATOR, never in a
> child.

## Meta

- **Role:** Root
- **Parent:** none (root)
- **Children:** 4 branch docs + 1 top-level leaf (see Child Index)
- **Scope:** Build the setup engine (`internal/setup`), the versioned setup
  HTTP API with scoped auth and audit, the `meept setup` CLI/TUI wizard, and
  the macOS Flutter setup screens. Prerequisite fixes: comment-preserving
  config writer (#573) and credential resolution wiring (#574). Design
  source: `docs/plans/2026-12-30-setup-onboarding-design.md`.
- **Decisions (owner 2026-12-30):** `meept setup` is the entry command;
  release binaries without make; LFM 8B stays recommended local model (#572);
  loopback default with a hosted.meept.dev connect option; credentials in
  `$MEEPT_HOME/credentials.json` (0600); runtime auto-install on confirmation;
  user-level service default; phase 1 local admin plane, remote plane behind
  an allowlist plus audit; fix stale `models-cli.md` docs.

## Goal

Replace the five overlapping setup surfaces with one setup engine behind one
versioned API. Users get `meept setup` (CLI and TUI wizard, re-runnable by
section) and a Flutter setup screen on macOS. The same API is remote-callable
with an admin key behind an operation allowlist, so the future hosted service
(`docs/workflows/hosted-portal.md`) can drive configuration through a web UI
with no daemon changes for proxying.

## Architecture

`internal/setup` is the only code that writes setup-affecting state. It
exposes Detect, BuildPlan, Apply, Verify over an `Env` interface so hermetic
tests inject fakes. The CLI runs the engine in-process for pre-daemon steps
(no daemon needed). The daemon serves the same engine through
`/api/v1/setup/*` (SetupService) for the GUI, the CLI when a daemon is
running, and later the hosted web UI. Config writes go through
`internal/configwrite` (comment-preserving, `${VAR}`-preserving, atomic,
0600). Credentials live in the credential store and resolve through one
defined order.

## Interface Contracts

### C1: Setup engine (internal/setup)

```go
type Role string        // "local" | "server" | "client"
type Exposure string    // "loopback" | "lan"
type ModelSource string // "local-llama" | "local-mlx" | "ollama" | "cloud"

type Options struct {
    Role           Role
    ModelSource    ModelSource
    ModelID        string   // catalog id, not a free-form ref
    ProviderID     string   // catalog provider id for cloud sources
    Exposure       Exposure
    Service        ServiceOptions // Install bool, Scope "user"|"system"
    InstallRuntime bool           // explicit confirmation
    PullModels     bool
    Cloud          CloudOptions   // Join bool, URL string
}
type ServiceOptions struct { Install bool; Scope string }
type CloudOptions struct { Join bool; URL string }

type State struct { // persisted at $MEEPT_HOME/setup.json5, no secrets
    Version    int
    InstanceID string
    Role       Role
    Exposure   Exposure
    Cloud      CloudOptions
    Completed  []string
    UpdatedAt  time.Time
}

type Change struct { Path, Old, New string; Secret bool }
type Step struct {
    ID, Title string
    Kind      StepKind // config | credential | runtime | model | service | verify | cloud
    Action    Action   // create | update | noop
    Changes   []Change
    Confirm   bool
    LocalOnly bool
    Warnings  []string
}
type Plan struct { ID string; Options Options; Steps []Step; Warnings []string; CreatedAt time.Time }
type StepResult struct { ID, Status, Message string } // pending|running|done|failed|skipped
type ApplyResult struct { RunID string; OK bool; Results []StepResult; Verify *VerifyResult }
type Check struct { Name string; OK, Warn bool; Detail string }
type Probe struct { OK bool; Model string; LatencyMS int64; Detail string }
type VerifyResult struct { Checks []Check; ModelProbe *Probe }

type Env interface { /* MEEPT_HOME, config load/edit, credential store, model store,
    runtime installer, service manager, probe; wired in internal/setup/env_real.go */ }

func Detect(ctx context.Context, env Env) (*State, error)
func BuildPlan(ctx context.Context, env Env, opts Options) (*Plan, error) // pure
func Apply(ctx context.Context, env Env, plan *Plan, progress func(StepResult)) (*ApplyResult, error)
func Verify(ctx context.Context, env Env) (*VerifyResult, error)
```

// Owner: 01-engine/02-engine-core.md
// Consumers: 02-api leaves, 03-cli-wizard leaves

Plan rules: BuildPlan is pure; Plan IDs are single-use with 5 minute TTL;
Apply is idempotent; secret changes carry `Secret: true, New: "***"`.

### C2: Config writer (internal/configwrite)

```go
// Edit applies fn to the raw JSON5 document at path and writes it back.
// Comments, formatting, and ${VAR} text outside edited nodes are preserved.
func Edit(path string, fn func(*hujson.Value) error) error
// Path resolves the user config path honoring MEEPT_HOME.
func Path(name string) string // e.g. Path("models.json5") -> $MEEPT_HOME/models.json5
```

Rules: raw read, targeted edit via `github.com/tailscale/hujson` Parse/Find/
Patch/Pack; atomic temp+rename; mode 0600; `<file>.bak` on first change;
never write expanded env values.

// Owner: 01-engine/01-prerequisites.md
// Consumers: 01-engine/02-engine-core.md, 01-engine/01-prerequisites.md (#573)

### C3: Credential resolution order

```
1. $MEEPT_HOME/credentials.json (llm.CredentialStore) entry for provider id
2. process env variable named by the provider's models.json5 ${VAR} reference
3. $MEEPT_HOME/env resolver script (existing internal/llm/envscript.go)
```

// Owner: 01-engine/01-prerequisites.md
// Consumers: 01-engine/03-provision-verify.md (verify probe)

### C4: Setup HTTP API

Prefix `/api/v1/setup`. Endpoints and payloads are frozen in
`docs/plans/2026-12-30-setup-onboarding-design.md` section 3.5:

- `GET  /api/v1/setup/status`
- `GET  /api/v1/setup/catalog`
- `POST /api/v1/setup/plan`        body `setup.Options` -> `setup.Plan`
- `POST /api/v1/setup/apply`       body `{plan_id}` -> `ApplyResult` or 202 `{run_id}`
- `GET  /api/v1/setup/runs/{id}`   -> `ApplyResult`
- `POST /api/v1/setup/verify`      -> `setup.VerifyResult`
- `GET|PUT|DELETE /api/v1/setup/credentials/{provider}`
- `POST /api/v1/setup/pair/code`   (local plane only)
- `GET  /api/v1/setup/devices`
- `DELETE /api/v1/setup/devices/{id}`

Error body adds a stable `code` field to the existing error JSON shape.
Credential GET returns `{provider, present, last4, source}` and never the key.

// Owner: 02-api/02-setup-handlers.md
// Consumers: 03-cli-wizard leaves, 04-gui-mac leaves

### C5: Auth planes and scopes

```go
type Plane int // PlaneLocal (unix socket or loopback peer) | PlaneRemote
type Scope string // "admin"
// Authorizer.ReqScope(r) (Identity, Plane, error); Admin requires human-role
// key, dev key, or unix-socket request. api-role keys never get admin.
```

Allowlist: remote admin may read status/catalog, plan, apply catalog-defined
config/credential/model steps, verify, list/revoke devices. Remote admin may
NOT change exposure, install/remove a service, write raw config, set an
arbitrary baseURL, or set an arbitrary spawn command (`LocalOnly` steps
return 403 on the remote plane). Every mutation writes an `internal/auditlog`
record with secrets redacted.

// Owner: 02-api/01-authz-scopes-audit.md
// Consumers: 02-api/02-setup-handlers.md, 02-api/03-credentials-pairing.md

### C6: Setup state and instance identity

`$MEEPT_HOME/setup.json5` holds version, instance_id (pkg/id.Generate()),
role, exposure, cloud, completed, updated_at. Non-secret, sync-safe.

// Owner: 01-engine/02-engine-core.md
// Consumers: 02-api/02-setup-handlers.md, 03-cli-wizard leaves

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 01 | 01-engine/orchestrator.md | branch | none | - | A |
| 02 | 02-api/orchestrator.md | branch | 01 (C1-C3, C6) | - | B |
| 03 | 03-cli-wizard/orchestrator.md | branch | 01 (C1-C3, C6) | - | B |
| 04 | 04-gui-mac/orchestrator.md | branch | 02 (C4, C5) | - | C |
| 05 | 05-docs-release.md | leaf | 01-04 | 30K | D |

Same-letter children have no inter-dependencies and dispatch together.
Branches 02 and 03 may run in parallel after 01 reaches TESTS_VALIDATED for
the shared contracts; 04 needs 02. Branch 02 and 03 write-file sets are
disjoint (02: internal/services + internal/comm/http; 03: cmd/meept +
internal/setup/wizard).

## Dispatch Protocol

For each concurrency group, in dependency order. Full recipe: skill
`hierarchical-plan-execution`.

### Phase 0: Test Gate (code branches, before ANY implementation dispatch)

Dispatch 00T- test leaves first: tests only, fail RED for
missing-implementation reasons. Validate in-session (never delegate review)
against the Test Gate matrix; apply the delta protocol; commit gate tests;
set children to TESTS_VALIDATED. Then implementation may dispatch.

### Phase 1: Dispatch Concurrency Group A (engine branch)

Dispatch 01-engine leaves: 00T first, then 01-prerequisites, then
02-engine-core and 03-provision-verify (02 before 03).

### Phase 2: Dispatch Concurrency Groups B (api and cli branches)

After 01-engine is COMPLETE, dispatch 02-api and 03-cli-wizard in parallel.
Each branch runs its own test gate first.

### Phase 3: Dispatch Group C (gui) and Group D (docs/release)

After 02-api is COMPLETE, dispatch 04-gui-mac. 05-docs-release runs last.

### Phase 4: Review and Commit Each Child

Review in-session (main model - never a delegated reviewer). Check leaf spec,
contracts, Review Checklist; run tests; gate-test diff must be empty. Pass:
commit + status REVIEWED. Gaps: re-dispatch with findings, max 3 cycles.

### Phase 5: Integration Review

After ALL children REVIEWED: verify contracts between children, run the
suites (`make e2e-fast-area AREA=setup-engine`, `setup-api`, `setup-cli`,
`gui-flows`), `make agents-check`, `go build ./...`. Pass: set children
COMPLETE, report COMPLETE.

## Review Checklist

- [ ] All tasks from the leaf document are implemented
- [ ] Interface contracts satisfied (signatures, types, paths)
- [ ] All specified files created/modified at exact paths
- [ ] Gate tests pass GREEN; `git diff` shows no gate-test modification
- [ ] Tests written and passing (TDD followed)
- [ ] Code follows project conventions (lowercase UI text, error wrapping)
- [ ] No scope creep; no obvious bugs or security issues
- [ ] Security invariants (design section 4) hold for API-touching leaves
- [ ] No debug artifacts, no line-number corruption in source files

Output: APPROVED or a list of specific gaps.

## Coding Conventions

- Go 1.27+, gofmt; wrap errors with `fmt.Errorf("...: %w", err)`; return early.
- No ignored errors (`_ =`) on new lines - the pre-commit hook rejects them.
- New package: add a row in root `AGENTS.md` package table (`make
  agents-check` enforces it).
- Tests: new feature tests go in the hermetic e2e tier (`e2e/suites/<name>/`,
  `//go:build e2e`); Dart tests under `ui/flutter_ui/test/e2e`.
- Flutter: `@freezed` model changes need `dart run build_runner build
  --delete-conflicting-outputs`; no top-level `dart:io` without `kIsWeb`.
- All UI text is lowercase.
- Use `pkg/id.Generate()` for IDs, never time or math/rand.
- No I/O under a mutex; nil-guard every `Set*`.

## Requirement Traceability

| Req | Source (user words) | Plan element | Verified by |
|-----|---------------------|--------------|-------------|
| R1 | "I want an API, because of future plans for a hosted service" | C4, 02-api leaves | setup-api suite |
| R2 | "start with that + TUI and GUI config for mac" | 03-cli-wizard, 04-gui-mac | setup-cli + gui-flows suites |
| R3 | "wizard should be a viable option for later re-run to reconfigure things" | 03-cli-wizard/01-setup-command.md sections, idempotent Apply | setup-cli suite |
| R4 | "Sidestepping 'make' may be considered" | release docs leaf 05 + CLI self-install path | docs review |
| R5 | "consideration in design for future GUI use on Windows and Android/iPhone" | C4 auth by key scope (no loopback dependency), device pairing | design + 02-api tests |
| R6 | "configuration API + UI" | C4 + 04-gui-mac | gui-flows suite |
| R7 | "security concerns are addressed at the forefront" | C2, C3, C5, design section 4 | setup-api auth matrix, setup-config-writer |
| R8 | "setup surface allows for later integration into a paid hosting service" | C6 instance id, C5 remote plane allowlist, design section 5 | setup-api remote-plane tests |
| R9 | decision 3: gh issue to re-evaluate default model | #572 (filed) | issue link |
| R10 | decision 9: fix stale models-cli docs | 05-docs-release.md | docs review |
| R11 | prerequisites found during design: #573, #574 | 01-engine/01-prerequisites.md | setup-config-writer, setup-credentials |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 01-engine | COMPLETE | 0 | all 4 leaves reviewed; engine + provisioning + docs/workflows/setup.md landed (27e6d4775, d536f2b80, 7ba09a4ae, leaf 03 commit) |
| 02-api | COMPLETE | 0 | 4 leaves reviewed; setup-api 5/5 green; credentials/pairing endpoints landed |
| 03-cli-wizard | COMPLETE | 0 | 3 leaves reviewed; meept setup command + wizard; setup-cli 5/5 green |
| 04-gui-mac | COMPLETE | 0 | 3 leaves reviewed; SetupSection + SDK methods; setup_screen_test 6/6 |
| 05-docs-release | COMPLETE | 0 | committed 59699ec85; docs truth + stale models-cli fix + release path; agents-check OK |

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-engine/00T | 20m | 80 | full | none |
| 01-engine/01-prerequisites | 25m | 120 | full | none |
| 01-engine/02-engine-core | 25m | 120 | full | none |
| 01-engine/03-provision-verify | 25m | 120 | full | none |
| 02-api/00T | 20m | 80 | full | none |
| 02-api/01-authz-audit | 25m | 120 | full | none |
| 02-api/02-setup-handlers | 25m | 120 | full | none |
| 02-api/03-credentials-pairing | 20m | 100 | full | none |
| 03-cli-wizard/00T | 20m | 80 | full | none |
| 03-cli-wizard/01-setup-command | 25m | 120 | full | none |
| 03-cli-wizard/02-wizard-ui | 25m | 120 | full | none |
| 04-gui-mac/00T | 15m | 60 | full | none |
| 04-gui-mac/01-sdk-setup-client | 20m | 80 | low - mechanical SDK wiring | none |
| 04-gui-mac/02-setup-screen-first-run | 25m | 120 | full | none |
| 05-docs-release | 20m | 60 | low - docs only | none |

Dispatch policy: one `delegate_task` call per wave, `tasks[]` sized to the
concurrency cap over file-disjoint leaves; thinking `low` briefs open with
"MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts."
`make e2e-fast` is not a required gate inside leaves; each leaf runs only its
named suite.

## Integration Test Plan

```
go build ./...
make e2e-fast-area AREA=setup-config-writer
make e2e-fast-area AREA=setup-engine
make e2e-fast-area AREA=setup-api
make e2e-fast-area AREA=setup-cli
make e2e-affected-area AREA=gui-flows
make agents-check
```

Expected: all pass. Cross-boundary proof: a hermetic test that runs
`meept setup --non-interactive --role local --model-source cloud --provider
fake` against a temp MEEPT_HOME, starts the daemon, calls `GET
/api/v1/setup/status` with a human key, and gets `complete: true` and a
model probe result from the fake provider.

## Test Gate

Test leaves: 01-engine/00T-engine-tests.md, 02-api/00T-api-tests.md,
03-cli-wizard/00T-cli-tests.md, 04-gui-mac/00T-gui-tests.md - dispatched in
Phase 0 per branch, validated by the control agent (orchestrator,
in-session).

| # | Feature | Source | Unit/E2E tests | Status |
|---|---------|--------|----------------|--------|
| F1 | config writer preserves comments and ${VAR} | C2 | setup-config-writer suite | PENDING |
| F2 | credential resolution order | C3 | setup-credentials suite | PENDING |
| F3 | plan is pure and redacts secrets; apply idempotent; plan TTL | C1 | setup-engine suite | PENDING |
| F4 | auth matrix and remote allowlist denials | C5 | setup-api suite | PENDING |
| F5 | credential API write-only | C4 | setup-api suite | PENDING |
| F6 | CLI sections and non-interactive path | C4/03 | setup-cli suite | PENDING |
| F7 | GUI setup screen renders status and plans | C4 | gui-flows suite | PENDING |

Statuses: PENDING | DELTA | VALIDATED

## Frozen Documents

Leaf documents freeze at dispatch. Corrections ride dispatch context as
dated addenda. Never edit a dispatched leaf document mid-execution.

## Notes

- Design doc: `docs/plans/2026-12-30-setup-onboarding-design.md`.
- Closeout 2026-12-30: merged to main at `f8764e040` (merge commit; conflict in
  `internal/comm/http/server.go` resolved keeping both the capabilities route
  and the setup routes). Gates at merged tip: `go build ./...`,
  `make agents-check`, suites setup-config-writer, setup-engine,
  setup-credentials, setup-api, setup-cli, manifest, config-models,
  auth-multiuser, gui-pairing, smoke, config-home; Dart setup_screen_test,
  sdk_fake_surface_test, settings suites, flutter analyze. Worktree/branch
  removal was blocked by the consent gate and handed to the owner.
- Do not use `ModelService.writeConfig` for any new write path; it is the
  bug in #573 and is replaced by C2 in leaf 01-prerequisites.
- The heredoc / line-number corruption pitfalls apply to all Go leaves.
- The GUI leaves depend on the API leaf's JSON shapes; C4 is frozen.
