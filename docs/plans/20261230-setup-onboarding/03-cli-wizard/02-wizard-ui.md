# `meept setup` TUI Wizard - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below. Do NOT commit. Do NOT run git add. Do NOT use
> read_file on existing source files - explore with search_files or
> terminal cat. After writing a file, do NOT read it back. Report files
> touched, verify output, and deviations.

## Meta

- **Parent:** orchestrator.md
- **Scope:** The interactive bubbletea wizard behind `meept setup` (no
  section arg, TTY stdin).
- **Dependencies:** 01-setup-command.md
- **Estimated Context:** 90K
- **Budget:** wall [25m] | tool calls [120] | thinking [full]
- **Budget exceptions:** none
- **Concurrency Group:** C

## Goal

Deliver a short, skippable wizard that covers role, model source, credentials
(when cloud), exposure and hosted option, service, and verify. Each screen
uses `Runner.Plan` to show what will change before apply.

## Context

- bubbletea v2 is already used in `internal/configui/app.go:1-12`
  (`charm.land/bubbletea/v2`, `charm.land/lipgloss/v2`).
- All UI text is lowercase (`AGENTS.md`).
- The runner from leaf 01 (`internal/setup/runner.go`) is the only backend.

## Verified Anchors

- `internal/configui/app.go:1-23` - bubbletea v2 import and Phase pattern.
- `internal/setup/runner.go` - `Runner` interface (leaf 01).
- `internal/setup/catalog.go` - `Catalog()` entries (branch 01).

## Interface Contracts (From Parent)

### What This Leaf Exposes

Package `internal/setup/wizard`:

```go
func Run(r Runner, initial Options) (*ApplyResult, error)
```

Screens (in order): role -> model source -> provider/credential (cloud
only) -> exposure (loopback default, "connect to a cloud instance at
hosted.meept.dev" option) -> service (server role) -> plan summary with
confirm -> apply progress -> verify result.

### What This Leaf Consumes

- `Runner` (leaf 01), `setup.Options`, `setup.Plan`, `setup.ApplyResult`,
  `setup.VerifyResult`.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Wizard model and screens | Create `internal/setup/wizard/wizard.go` | `go build ./internal/setup/wizard/` | missing | builds | Each screen advances, back navigation works, ctrl+c exits without applying |
| T2 | Plan preview and apply | Modify `wizard.go`; modify `cmd/meept/setup.go` to call `wizard.Run` | `make e2e-fast-area AREA=setup-cli` | gate RED | GREEN | Summary lists changed steps with secret values shown as `***`; confirm calls Apply; failure shows the failing step message |
| T3 | Hosted option | Modify `wizard.go` | gate suite | gate RED | GREEN | Exposure screen lists "connect to a cloud instance at hosted.meept.dev" and sets `Cloud{Join:true, URL:"https://hosted.meept.dev"}`; the rendered text contains `hosted.meept.dev` (asserted via a `RenderScreenForTest` helper or the dry-run flag) |

## Self-Verification Checklist

- [ ] `go build ./...` passes
- [ ] `make e2e-fast-area AREA=setup-cli` passes
- [ ] No secret displayed on any screen
- [ ] All text lowercase
- [ ] Gate tests untouched

**DO NOT commit.** The orchestrator handles git.

## Completion Report Format

1. Files touched
2. Verify commands + last 20 lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] Every screen skippable or back-navigable
- [ ] Secrets masked everywhere (plan summary, progress, verify)
- [ ] No blocking call without a spinner/status line
- [ ] No engine logic inside the wizard (runner only)

Output: APPROVED or gaps with file:line.

## Notes

- Keep the wizard in its own package so Flutter/GUI work never imports it.
- A screen-by-screen test seam (`RenderScreenForTest`) is acceptable for the
  hosted-text assertion.
