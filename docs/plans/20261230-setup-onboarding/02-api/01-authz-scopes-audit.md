# Setup API Authorization and Audit - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verify output, and deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** Authorization (scope + plane) and audit for the setup API.
- **Dependencies:** 00T-api-tests.md validated
- **Estimated Context:** 80K
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Deliver C5: a setup request authorizer that maps the request to a plane
(local vs remote) and an admin identity, plus the per-step allowlist check
and the audit emitter. Handlers in leaf 02 call it.

## Context

- HTTP auth: legacy API keys and `auth.StoreAuth` middleware
  (`internal/comm/http/identity.go:46-113`); `IdentityFromContext` at :102;
  legacy key check in `server.go:3097-3115`.
- Key roles: `internal/auth/users.go:42` (`KeyRoleHuman`, `KeyRoleAPI`).
- Loopback helper: `internal/comm/http/main_config_handlers.go:141-160`.
- Dev key: `$MEEPT_HOME/dev_key` (never log it; AGENTS.md hard rule).
- Audit: `internal/auditlog/emit.go:9` (`EmitContext`), redaction
  `internal/auditlog/redact.go:37` (`SanitizePayload`).

## Verified Anchors

- `internal/comm/http/server.go:3090-3115` - how the server reads legacy key
  vs store identity.
- `internal/comm/http/identity.go:102` - `IdentityFromContext`.
- `internal/comm/http/main_config_handlers.go:145` - `isLoopbackRequest`.
- `internal/auth/users.go:105` - `Identity.Role`.
- `internal/auditlog/emit.go:9` - `EmitContext`.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/comm/http/setup_auth.go
type SetupPlane int
const (PlaneLocal SetupPlane = iota; PlaneRemote)

type SetupAdmin struct {
    Subject string // user id, "dev", or "local"
    Plane   SetupPlane
    Role    string // "human" | "dev" | "local"
}

// RequireSetupAdmin returns the admin on success; writes the error response
// and returns ok=false on failure (401 no identity, 403 non-admin).
func (s *Server) RequireSetupAdmin(w http.ResponseWriter, r *http.Request) (SetupAdmin, bool)

// StepAllowed returns an error for a LocalOnly step on PlaneRemote.
func StepAllowed(plane SetupPlane, step setup.Step) error

// WithSetupAudit installs the audit sink (nil = no audit, tests only).
func WithSetupAudit(fn func(ctx context.Context, rec auditlog.Record)) ServerOption
```

Server field `setupAudit func(context.Context, auditlog.Record)`; helper
`s.auditSetup(ctx, admin, action, target string, payload map[string]any)`
applies `auditlog.SanitizePayload` then calls the sink.

### What This Leaf Consumes

- C5 from ../../master.md.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Authorizer | Create `internal/comm/http/setup_auth.go` | `go build ./internal/comm/http/` | file missing | builds | Admin requires: loopback peer with dev key or human key, or any peer with a human-role key; api-role key never admin; no key -> 401; authenticated non-admin -> 403 |
| T2 | Allowlist | Modify `setup_auth.go` | `go build ./...` | missing | builds | `StepAllowed(PlaneRemote, step{LocalOnly:true})` returns a typed error the handler maps to 403 with code `setup.local_only`; `PlaneLocal` always allows |
| T3 | Audit seam + wiring | Modify `internal/comm/http/server.go` (option + field); modify `internal/daemon` HTTP wiring to pass the audit sink | `make e2e-fast-area AREA=setup-api` | 404 | GREEN | Every setup mutation calls `auditSetup`; a payload key named `api_key` is redacted by `SanitizePayload`; no secret text in the record |

## Self-Verification Checklist

- [ ] `go build ./...` passes
- [ ] setup-api auth tests pass once handlers exist; authorizer unit
      behavior verified through the suite
- [ ] Dev key is never logged
- [ ] Gate tests untouched

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verify commands + last 20 lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C5 signature exact
- [ ] Role check fails closed (unknown role = non-admin)
- [ ] Plane detection uses the existing loopback helper, not a new one
- [ ] Audit payload goes through `SanitizePayload`

Output: APPROVED or gaps with file:line.

## Notes

- The daemon may run with `RequireAuth` off in dev; the authorizer still
  requires an admin identity. A test-only `SetPlaneForTest` hook is allowed
  for the remote-plane tests but must be inert when not set.
