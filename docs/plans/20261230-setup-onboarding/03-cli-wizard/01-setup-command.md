# `meept setup` Command - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verify output, and deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** The `meept setup` cobra command: flags, sections, runner
  selection (in-process engine vs daemon API), JSON output.
- **Dependencies:** 00T-cli-tests.md validated
- **Estimated Context:** 80K
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** B

## Goal

Make `meept setup` work end to end without a daemon, with flags for
non-interactive use and sections for re-runs. The interactive wizard UI is
leaf 02; this leaf exposes the `runner` it calls and a minimal line-mode
fallback when stdin is not a TTY.

## Context

- Command registration: `cmd/meept/main.go:149-210`; add `newSetupCmd()`
  beside `newModelCmd()` at :173.
- Engine: `internal/setup` (branch 01): `Detect`, `BuildPlan`, `Apply`,
  `Verify`, `RealEnv`.
- API client shape: design section 3.5; the CLI talks to the daemon API when
  `meept status`-style probe finds the socket/HTTP reachable, else in-process.
- Existing pattern for daemon RPC: `cmd/meept/dev.go:85` (`connectDaemon`).

## Verified Anchors

- `cmd/meept/main.go:173` - `rootCmd.AddCommand(newModelCmd())`.
- `cmd/meept/model.go:25-44` - cobra command style with flags.
- `internal/config/config.go` - `MeeptHome()`.
- `internal/setup` (branch 01) - engine entry points.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// internal/setup/runner.go (package setup)
type Runner interface {
    Detect(ctx) (*State, error)
    Plan(ctx, Options) (*Plan, error)
    Apply(ctx, planID string) (*ApplyResult, error)
    Verify(ctx) (*VerifyResult, error)
}
func NewLocalRunner(env Env) Runner
func NewAPIRunner(baseURL, apiKey string) Runner
```

`cmd/meept/setup.go`: `newSetupCmd()` with sections `status`, `models`,
`provider`, `credentials`, `security`, `service`, `verify` and flags from the
branch orchestrator. `--json` prints one JSON object:
`{ok, stage, steps[], verify, state}`.

### What This Leaf Consumes

- C1, C4, C6.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Runner abstraction | Create `internal/setup/runner.go` | `go build ./internal/setup/` | missing | builds | LocalRunner calls engine directly; APIRunner calls `/api/v1/setup/*` with Bearer key; identical result types |
| T2 | Command + flags | Create `cmd/meept/setup.go`; modify `cmd/meept/main.go:170-180` | `go build ./...` | unknown command | builds | Full wizard starts when interactive; `--non-interactive` requires `--role` and a model source or provider; `--yes` confirms install steps; unknown flags fail cleanly |
| T3 | Sections + JSON | Modify `cmd/meept/setup.go` | `make e2e-fast-area AREA=setup-cli` | gate RED | GREEN | `meept setup models --non-interactive --model x --json` changes only the default model; `setup status --json` prints state and checks; second identical run reports noop steps |
| T4 | Hosted option | Modify `cmd/meept/setup.go` | gate suite | gate RED | GREEN | `--role client --cloud-url https://hosted.meept.dev` writes `cloud.url` in state and prints the URL; wizard entry text mentions hosted.meept.dev |

## Self-Verification Checklist

- [ ] `go build ./...` passes
- [ ] `make e2e-fast-area AREA=setup-cli` passes
- [ ] No secret printed (provider keys entered through `--provider-env` or
      prompt are not echoed)
- [ ] Gate tests untouched

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verify commands + last 20 lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Command surface matches the orchestrator exactly
- [ ] No engine logic duplicated in cmd/
- [ ] JSON output stable and documented in the leaf report

Output: APPROVED or gaps with file:line.

## Notes

- Add `--provider-env <VAR>` so non-interactive tests can pass a credential
  by env var name instead of a key value on argv.
- Detect daemon reachability without failing when it is down; in-process is
  the default for first run.
