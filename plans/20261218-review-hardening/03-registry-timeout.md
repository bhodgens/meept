# Leaf 03: Registry Tool Timeout - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate tests
> (G-INT F2) exist — make them pass. Do NOT weaken tests. Do NOT commit.
> No read_file — search_files/cat. Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** HI-3 — registry-applied timeout wrapper around tool.Execute.
- **Dependencies:** G-INT (TESTS_VALIDATED)
- **Estimated Context:** 45K
- **Budget:** wall 20m | tool calls 80 | thinking low — mechanical wiring to HI-3
- **Concurrency Group:** B

## Goal

MECHANICAL LEAF: minimal deliberation; do not re-derive pinned contracts.
In internal/tools/registry.go Execute (and ExecuteWithRetry — leaf 08 of
the foundation tree routes there; keep the wrapper in one place both paths
share): wrap tool.Execute in context.WithTimeout when the ToolSpec does
not declare its own timeout. Config `tools.default_timeout_secs` (schema.go,
default 120, Validate, docs row) + optional per-tool override
`tools.timeouts` map keyed by tool name. Exempt: MCP-proxied tools
(their CallTool stdio path already holds a 30s read ctx — mcp/client.go:306).
Timeout -> typed `ErrToolTimeout` (registry.go sentinel style),
errcls.IsTimeout classifies it, result surfaces as a normalized tool
error (existing error-envelope path) so the loop sees 'tool failed' not a
hang.

## Context

- internal/tools/registry.go:738-796 (ctx.Done select exists; no wrapper)
- internal/tools/tool.go ToolSpec shape (check for a self-timeout field;
  if none, an exported-tool declares 0 = "no self timeout")
- internal/errcls/classify.go (add IsTimeout if absent)

## Verified Anchors

- internal/tools/registry.go:796 — Registry.Execute ctx.Done() select
- internal/tools/mcp/client.go:306 — stdio read ctx exemption basis
  (anchor corrected by leaf 03: path was stale as internal/mcp/)

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [HI-3] `tools.default_timeout_secs`, `ErrToolTimeout`

### What This Leaf Consumes

- existing error normalization + gate seam (ExecGate must run BEFORE the
  timeout-wrapped exec, not after — do not reorder)

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | wrapper + config + errcls | internal/tools/registry.go (+spec file), internal/config/schema.go, internal/errcls/classify.go, docs row | `go test ./internal/tools ./internal/errcls -run 'TestRegistryTimeout|TestExecGate' -count=1` | was RED | GREEN | override + exempt cases |

## Self-Verification Checklist

- [ ] G-INT timeout tests green; gate tests still green (no reordering)
- [ ] No behavior change for self-timing tools (declare-and-respect)
- [ ] fmt/lint clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify output:** tail
3. **Deviations:** [none / self-timeout detection mechanism chosen]

## Review Checklist (For Review Agent)

- [ ] Timeout counts as tool failure for breakers/retry policy (foundation
      08 retry table marks side-effecting tools non-retryable — timed-out
      side-effect tool must not auto-retry)
- [ ] APPROVED or gaps
