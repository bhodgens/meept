# e2e TUI flows after the sessions-view retirement

> **For the implementing agent:** You are the implementer for this leaf.
> Do NOT commit - the orchestrator handles all git operations after review.
> Report files touched, verify output, deviations, and a `Discovered issues`
> section (empty allowed).

## Meta

- **Parent:** `../orchestrator.md`
- **Scope:** `e2e/suites/tui-flows/*.go` only - retarget the flows that drive the retired `ViewSessions` surface and the retired `s` key
- **Dependencies:** 02-tui-shell leaves 01-04 (retired view + 6-row rail)
- **Estimated Context:** 25K
- **Budget:** wall 30m | tool calls 90 | thinking tier full
- **Budget exceptions:** `go test -tags e2e ./e2e/suites/tui-flows/ -count=1` (~2-5m, one bounded sweep)
- **Concurrency Group:** G6
- **Audit references:** discovered by leaf 04 (`tui_flows_test.go:73` references `tui.ViewSessions`)

## Goal

Make the hermetic e2e TUI suite build and pass against the post-retirement TUI:
the full-screen sessions view is gone, `s` is unbound, the chat view carries
the session column.

## Context

`e2e/suites/tui-flows/tui_flows_test.go` has three flow families that drive the
retired surface: the palette flow (sends `s` then asserts `ViewSessions` and
that the view shows the seeded session), the session-switch flow (uses the
`sessions` view's picker), and an absence check that opens the view via `s`.
The session column now renders the session list in the chat view, fed by the
same `session.list` RPC.

## Verified Anchors

- e2e/suites/tui-flows/tui_flows_test.go:69-86 TestPaletteFlowOpensExecutesAndIssuesRPC
- e2e/suites/tui-flows/tui_flows_test.go:172-175 session picker flow (sends `s`)
- e2e/suites/tui-flows/tui_flows_test.go:417-424 absence check via `openViewWithKey(t, stack, "s")`
- e2e/suites/tui-flows/normalize_view_test.go:5, :34 sidebar comments
- internal/tui/rail.go (6 rows), internal/tui/sessioncolumn.go (column render)

## Interface Contracts (From Parent)

### What This Leaf Exposes

```
e2e tui-flows suite compiling and green under -tags e2e
```

### What This Leaf Consumes

- master.md C5, C6

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Drop `tui.ViewSessions` refs so the suite compiles under `-tags e2e` | Modify: e2e/suites/tui-flows/tui_flows_test.go | `go vet -tags e2e ./e2e/suites/tui-flows/` | FAIL: undefined tui.ViewSessions | PASS | Given suite; When vetted with e2e tag; Then clean |
| T2 | Palette flow uses a surviving palette action and asserts its RPC effect | Modify: tui_flows_test.go TestPaletteFlow... | `go test -tags e2e ./e2e/suites/tui-flows/ -run TestPaletteFlow -count=1` | FAIL before | PASS | Given seeded session; When palette action runs; Then modal closes and the target view/RPC effect is visible |
| T3 | Session switch flow drives the column or a surviving picker | Modify: tui_flows_test.go session-switch tests | same suite | FAIL before | PASS | Given two sessions; When the flow switches; Then the active session follows the column selection |
| T4 | Absence check no longer opens the retired view | Modify: tui_flows_test.go | same suite | FAIL before | PASS | Given chat view; When rendered; Then the check still discriminates its target |
| T5 | Stale sidebar comments updated | Modify: normalize_view_test.go | `go vet -tags e2e ./e2e/suites/tui-flows/` | PASS | comments name the session column |

## Self-Verification Checklist

- [ ] `go vet -tags e2e ./e2e/...` clean
- [ ] `go test -tags e2e ./e2e/suites/tui-flows/ -count=1` green
- [ ] No assertion weakened to a tautology; each test still asserts a daemon-side RPC effect

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every modified path
2. **Verify command + output:** last 20 lines
3. **Deviations:** none / list
4. **Discovered issues:** none / list

## Review Checklist (For Review Agent)

- [ ] No `tui.ViewSessions` left
- [ ] Flows still prove RPC round-trips, not just rendering
- [ ] Only e2e/suites/tui-flows files changed
