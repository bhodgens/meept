# Setup API Handlers - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verify output, and deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** `internal/services.SetupService` and the `/api/v1/setup/*`
  handlers for status, catalog, plan, apply, runs, verify.
- **Dependencies:** 01-authz-scopes-audit.md
- **Estimated Context:** 90K
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Deliver the core C4 endpoints backed by `internal/setup`. Credential and
pairing endpoints belong to leaf 03.

## Context

- Service registry: `internal/services/service.go` (Model registered at
  ~:199); add `Setup *SetupService` beside it and construct in `NewRegistry`
  (or equivalent).
- Route registration: `internal/comm/http/server.go:1710-1758`.
- Engine contract: C1 in `../../master.md`; `internal/setup` from branch 01.
- Existing error writer: `s.writeError(w, status, msg)`; extend additively
  with a `code` field for setup errors (do not change existing shapes).

## Verified Anchors

- `internal/services/service.go:190-210` - registry construction.
- `internal/comm/http/server.go:1700-1760` - route registration block.
- `internal/comm/http/api_handlers.go:1693` - models handler style.
- `internal/setup` (branch 01) - `Detect`, `BuildPlan`, `Apply`, `Verify`.

## Interface Contracts (From Parent)

### What This Leaf Exposes

`internal/services.SetupService`:

```go
type SetupService struct { /* env setup.Env, plans, runs, mu, now */ }
func NewSetupService(env setup.Env) *SetupService
func (s *SetupService) Status(ctx) (*setup.StatusResponse, error)
func (s *SetupService) Catalog(ctx) (*setup.CatalogResponse, error)
func (s *SetupService) Plan(ctx, opts setup.Options) (*setup.Plan, error)
func (s *SetupService) Apply(ctx, planID string) (*setup.ApplyResult, bool /*async*/, error)
func (s *SetupService) Run(ctx, runID string) (*setup.ApplyResult, error)
func (s *SetupService) Verify(ctx) (*setup.VerifyResult, error)
```

HTTP routes (registered in `server.go`, all behind `RequireSetupAdmin`):

- `GET /api/v1/setup/status`
- `GET /api/v1/setup/catalog`
- `POST /api/v1/setup/plan`
- `POST /api/v1/setup/apply`
- `GET /api/v1/setup/runs/{id}`
- `POST /api/v1/setup/verify`

Error codes: `setup.invalid`, `setup.plan_unknown`, `setup.plan_expired`,
`setup.local_only`.

### What This Leaf Consumes

- C1 engine calls, C4 payload shapes, C5 authorizer, C6 state.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | SetupService | Create `internal/services/setup_service.go`; modify `internal/services/service.go` | `go build ./internal/services/` | missing | builds | Plans and runs stored in memory under a mutex; single-use plan IDs; expired ID returns `setup.plan_expired`; replayed plan returns the stored result |
| T2 | Handlers + routes | Create `internal/comm/http/setup_handlers.go`; modify `internal/comm/http/server.go` | `go build ./...` | 404 | builds | Each route calls `RequireSetupAdmin` then the service; a plan with a `LocalOnly` step applied on `PlaneRemote` returns 403 `setup.local_only`; mutations call `auditSetup` |
| T3 | Async runs | Modify `setup_service.go`, `setup_handlers.go` | `make e2e-fast-area AREA=setup-api` | gate RED | GREEN | Apply with only fast steps returns 200; with provisioning steps returns 202 `{run_id}`; `GET runs/{id}` polls to done; unknown run 404 |
| T4 | Verify | Modify handlers | gate suite | gate RED | GREEN | `POST verify` returns `VerifyResult` JSON with `model_probe` |

## Self-Verification Checklist

- [ ] `go build ./...` passes
- [ ] `make e2e-fast-area AREA=setup-api` passes (with leaf 03 endpoints
      present or stubbed as 501 in the same leaf if needed; coordinate in
      report)
- [ ] No secret in any response or log line
- [ ] Gate tests untouched

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verify commands + last 20 lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C4 routes, payload keys, and error codes exact
- [ ] Every handler goes through `RequireSetupAdmin`
- [ ] Apply never trusts a client-supplied plan object (plan_id only)
- [ ] Audit on every mutation
- [ ] No raw config write

Output: APPROVED or gaps with file:line.

## Notes

- `StatusResponse` and `CatalogResponse` live in `internal/setup` (add
  them in this leaf under a new `response.go`) so the service, CLI, and GUI
  share one shape: status = `{version, instance_id, role, exposure, complete,
  daemon_running, checks, service}`; catalog = `{model_sources, providers,
  hosted: {url, available}}` where `hosted.url` is
  `https://hosted.meept.dev` and `available` is `false` until phase 3.
- Run goroutines must not leak: cancel on service stop.
