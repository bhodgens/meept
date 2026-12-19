# Leaf 09: MCP Health Respawn - Implementation Leaf

> **For the implementing agent:** Implement ALL tasks with TDD. Gate test
> from gate-wiring exists — make F8 (MCP half) green. Do NOT weaken
> gate tests. Do NOT commit. Explore with search_files/terminal cat.
> Write once, stop.

## Meta

- **Parent:** ../master.md
- **Scope:** C5 item 2 — bounded automatic respawn in the MCP health
  monitor (today it only marks StateError).
- **Dependencies:** T-G4 (TESTS_VALIDATED)
- **Estimated Context:** 40K
- **Budget:** wall 20m | tool calls 70 | thinking low — bounded restart per C5
- **Concurrency Group:** D

## Goal

In Manager.StartHealthMonitor (internal/tools/mcp/manager.go:248): when a
enabled server is found disconnected, attempt restart via the existing
start/reload path (two-phase Reload exists — reuse its server-start
function; do not write a parallel spawn path), capped at 3 restarts per
server per rolling hour (counter map under m.mu, next to recordError
:314-320). Past the cap: give up, recordState StateError + give-up flag,
slog.Warn once (not per tick). Restart failures must not panic or stop the
monitor loop. Keep npx/uvx unpinned refusal semantics untouched (issue #166).

## Context

- internal/tools/mcp/manager.go — StartServer/StopServer/Reload,
  StartHealthMonitor (:248-287), recordError (:314)
- existing manager tests (fake clients) — copy their harness

## Verified Anchors

- internal/tools/mcp/manager.go:248 — StartHealthMonitor
- internal/tools/mcp/manager.go:268-287 — current mark-only behavior

## Interface Contracts (From Parent)

### What This Leaf Exposes

- [C5] respawn semantics: 3/hour cap, give-up + warn.

### What This Leaf Consumes

- existing start/stop manager internals

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | respawn on dead + cap + give-up | Modify: internal/tools/mcp/manager.go (+ small new file mcp_respawn.go if cleaner) | `go test ./internal/tools/mcp -run TestMCPHealthRespawns -count=1` | assertion fails today | gate GREEN | Given dead fake server; When healthCheck x4; Then 3 restart attempts, then give-up, loop alive |
| T2 | cap window rolls (old failures age out) | same | same table case | — | gate GREEN | Given 3 fails 2h ago; When dead now; Then fresh 3-attempt budget |

## Self-Verification Checklist

- [ ] mutex discipline: counters under m.mu (repo has a mutex-under-IO
      analyzer — do not hold m.mu across the restart IO call)
- [ ] no goroutine leak (monitor still single instance)
- [ ] existing mcp + tools-mcp e2e tests green; fmt/lint clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** last 20 lines
3. **Deviations:** [none / list]

## Review Checklist (For Review Agent)

- [ ] Lock never held across spawn/IO (analyzer + inspection)
- [ ] Give-up state surfaces in ServerStatus (operator-visible)
- [ ] APPROVED or gaps

Output: APPROVED or specific gaps with file + line references.
