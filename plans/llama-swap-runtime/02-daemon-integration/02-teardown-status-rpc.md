# Teardown, Status, and RPC Mapping - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf.
> Implement ALL tasks below using TDD. The branch's gate tests already
> exist - make them pass; do NOT delete, skip, weaken, or rewrite any gate
> test. Do NOT commit. Do NOT use read_file on existing source files -
> explore with search_files or terminal cat. Write once, do not read back.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** KV-slot erase routed through llama-swap's /upstream/
  passthrough, RuntimeStatus.RunningModels from /running,
  runtime.stop -> unload API mapping, orphan-sweep widening for dead
  llama-swap leftovers (orchestrator Notes decision).
- **Dependencies:** 01-endpoint-registration REVIEWED
- **Estimated Context:** 60K
- **Concurrency Group:** C (disjoint files from 03)
- **Audit references:** master.md C4, C7; orchestrator F7, F8

## Goal

Session-affinity KV erase and operator control keep working when the
model server lives behind llama-swap: erase targets
`/upstream/<model_id>/slots/0?action=erase` on the proxy; status shows
which models the proxy currently has running; `meept runtime stop
<provider>` unloads that model via the proxy API; a hard-killed
llama-swap leaves no orphaned model servers (sweep widening).

## Context

- `internal/llm/teardown.go` - LlamaServerTeardown.Handles/erase/SweepTeardown;
  baseURL /v1 strip logic at erase(); the swap route does NOT strip /v1
  (path passthrough, root-level route).
- `internal/llm/runtime_manager.go` - Status()/StatusForProvider;
  EndpointBaseURL; the endpoint's registered ModelKeys (C7 accessor).
- `internal/llm/runtime_sweep.go` - StartupOrphanSweep predicate (ppid==1,
  command-line match). Widening per orchestrator Notes: reap ppid==1
  llama-server/mlx_lm on ports 5800-5899 ONLY when the llama-swap pid
  file exists AND its pid is dead; never when alive; never untagged
  processes outside the port range.
- llama-swap API: GET /running -> list of running model IDs; POST
  /api/models/unload/<model_id>; POST /api/models/unload (all).
- runtime RPC: internal/daemon/runtime_rpc.go; RuntimeService
  (internal/services/runtime_service.go) -> manager methods.

## Verified Anchors

- [internal/llm/teardown.go:233] - Handles()
- [internal/llm/teardown.go:297] - erase()
- [internal/daemon/runtime_rpc.go:70-95] - handleStart/handleStop
- [internal/llm/runtime_manager.go:767] - Status()

## Interface Contracts (From Parent)

- C4: erase route `POST http://127.0.0.1:<port>/upstream/<model_id>/slots/0?action=erase`
  (no /v1 strip); model_id = first registered in-use ModelKey match;
  unknown -> skip + Debug log. RunningModels []string on RuntimeStatus.
  runtime.stop <provider> -> POST /api/models/unload/<model_id>.
- C7: `func (m *RuntimeManager) LlamaSwapModelIDs(endpointKey string) []string`
- Sweep widening decision (orchestrator Notes) - implement + unit test.

### What This Leaf Exposes

```
// internal/llm/teardown.go additions (or teardown_llamaswap.go - your
// call, keep the file cohesive):
//   swap endpoint detection: endpointKey port == configured swap port
//   (manager carries the swap endpoint key from registration; simplest:
//   compare against the endpoint whose spawn_command[0] resolves to a
//   llama-swap binary OR an explicit manager field set at registration -
//   prefer the explicit field: RegisterSwapEndpoint(endpointKey)).
// internal/llm/runtime_sweep.go: widened predicate + its own unit tests
// internal/llm/runtime_manager.go: RuntimeStatus.RunningModels +
//   LlamaSwapModelIDs + fetch-from-/running helper (plain http.Client,
//   2s timeout, error -> nil list + Debug log)
// internal/services/runtime_service.go + internal/daemon/runtime_rpc.go:
//   stop mapping to proxy unload for swap providers
```

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|------------|
| T1 | Swap-endpoint detection: RegisterSwapEndpoint + Handles/erase branch to the /upstream/ route (no /v1 strip); unknown model skip + Debug | Modify: internal/llm/teardown.go (+ new teardown_llamaswap.go if cleaner) | `go test ./internal/llm/ -run LlamaSwapTeardown` | missing | GREEN | per gate T5 |
| T2 | Erase fallback: if the /upstream/ route returns 404, discover the upstream port via llama-swap /running payload (documented shape; if it lacks ports, fall back to recording a deviation and mark erase skipped for swap models - log Warn ONCE per endpoint) | Modify: internal/llm/teardown.go | `go test ./internal/llm/ -run LlamaSwapTeardownFallback` | missing | GREEN | Given 404; When fallback; Then documented behavior |
| T3 | RuntimeStatus.RunningModels + LlamaSwapModelIDs + /running fetch helper | Modify: internal/llm/runtime_manager.go | `go test ./internal/llm/ -run LlamaSwapStatus` | missing | GREEN | per gate T6 |
| T4 | runtime.stop mapping: RPC/service detect swap provider -> proxy unload call; response text lowercase | Modify: internal/services/runtime_service.go, internal/daemon/runtime_rpc.go | `go test ./internal/llm/ -run LlamaSwapStatus` + `go test ./internal/services/` | missing | GREEN | per gate T6 |
| T5 | Sweep widening per orchestrator Notes with unit tests (dead-swap-pid reap; alive-swap-pid never; port range bound; command-line match required) | Modify: internal/llm/runtime_sweep.go | `go test ./internal/llm/ -run Sweep` | missing | GREEN | per decision table |

## Self-Verification Checklist

- [ ] All gate tests GREEN, unmodified
- [ ] Non-swap teardown path byte-identical (existing teardown tests pass)
- [ ] Sweep widening has BOTH positive and negative tests
- [ ] Error paths log, never panic; http helpers use timeouts
- [ ] gofmt clean

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** [paths]
2. **Verify command + output:** [last 20 lines]
3. **Deviations:** [none / list - especially the T2 fallback decision]

## Review Checklist (For Review Agent)

- [ ] C4 route string exact; /v1 strip NOT applied on swap route
- [ ] Existing teardown semantics untouched for direct endpoints
- [ ] Sweep widening narrow (dead pid file + port range + cmdline match)
- [ ] RPC mapping lowercased user text
- [ ] Gate tests untouched
