# GLM-5.2 Findings (Round 1) — Deferred Implementation

**Source:** `docs/plans/glm52-findings.md`

This plan catalogues the 20 deferred items (D1-D20) from the Round 1 GLM-5.2 review in the
protocol table format. The detailed per-phase execution log for the same items lives in
`docs/plans/glm52-deferred-implementation.md`; that document records the fix commits and the
final dispositions summarized below.

## Deferred Items

| ID | Severity | File | Description | Resolution |
|----|----------|------|-------------|------------|
| D1 | Critical | `internal/llm/context_firewall.go:642-683` (same pattern in `context_compressor.go:485-520`) | `dropOldContext` at the hard limit keeps `system + last 2 non-system messages`, orphaning tool results from their preceding assistant tool_call; provider APIs reject with 400 | Fixed — Phase 2 (commit 475c6a4): truncation walks backward and retains referenced assistant tool_call messages; tests added |
| D2 | High | `internal/llm/broker.go:160-185` | `ModelBroker.Chat()` has no failover on single-provider runtime failure, unlike `ProviderManager.Chat()` | Fixed — commit 4199ba1: broker rotates on runtime failure/health integration |
| D3 | High | `internal/llm/anthropic.go:851-874` | Streaming metrics dropped on mid-stream parse failure (success metrics gated on `parseErr == nil && parsedResp != nil`) | Closed — verified no change needed: existing "record at end of stream" behavior accepted (Session 3 in `docs/plans/glm52-deferred-implementation.md`) |
| D4 | High | `internal/llm/client.go:856-1090` | `ChatWithDeltaCallback` has no retry on transient errors (single `httpClient.Do`, any non-200 aborts stream) | Fixed — Session 4 in `docs/plans/glm52-deferred-implementation.md`: retry loop (3 attempts), resume via `Last-Event-ID`, full replay fallback, backoff, state tracking |
| D5 | High | `internal/daemon/daemon.go:717-725` | `d.shutdown()` not called when `StartAll`/`components.Start` fails; RPC listener, goroutines, bus, metricsStore leaked | Fixed — Phase 1 (commit abb776e): `shutdown()` made idempotent and called on error paths |
| D6 | High | `internal/daemon/daemon.go:738-744` | `ContainerManager.StartAll` background goroutine uses parent `context.Background()`, unstoppable on reload | Fixed — Phase 1 (commit abb776e): cancellable daemon-lifecycle context + Wait synchronization |
| D7 | Medium | `internal/llm/budget.go:168-178` | Asymmetric reset at UTC day boundary — `hourlyCostWindow` truncated while `hourlyWindow` left intact | Fixed — commit 5e30dd7: window resets synchronized |
| D8 | Medium | `internal/llm/context_firewall.go:588-607` | `chunkMessage` rewrites tool/assistant messages as `RoleUser`, corrupting conversation structure | Fixed — Phase 2 (commit 475c6a4): message roles preserved during chunking |
| D9 | Medium | `internal/llm/context_compactor.go:124-200` | Mutex held across LLM summarizer call, serializing all compactions system-wide | Fixed — commit 4199ba1: copy-out-then-call refactor |
| D10 | Medium | `internal/llm/resolver.go:223-235` | `ResolveForAlias` does not validate the rotation target is also out of cooldown | Fixed — commit 5e30dd7: replacement model cooldown validated |
| D11 | Medium | `internal/llm/anthropic.go:176-218` | Anthropic retry ignores `Retry-After` header from `RateLimitError` (529 Overloaded) | Fixed — commit f48ea8b: header parsed and respected |
| D12 | Medium | `internal/comm/http/api_handlers.go:2597-2601` (and 5 other handlers) | Unbounded `?limit=` query parameters (memory exhaustion risk) | Fixed — commit c7b44b5: `parseIntParam` applied (8 handlers) |
| D13 | Medium | `internal/comm/http/server.go:905-930` | CORS preflight missing `Vary: Origin` and `Access-Control-Allow-Credentials` in OPTIONS path | Fixed — commit c7b44b5: proper CORS headers added |
| D14 | Medium | `internal/security/fence.go:31-51` | `resolveSymlinks` does not call `filepath.Clean` on suffix after join (verified benign) | Closed — false positive: `filepath.Join` already cleans its result and `filepath.Abs` cleans the input (noted in F13) |
| D15 | Low | `internal/daemon/components.go:2051-2053` | `Components.Start` returns first error without stopping already-started handlers | Fixed — commit 4199ba1: Start rollback implemented |
| D16 | Low | `internal/daemon/components.go:1878-1879` | `c.ClusterConfig.ClusterID` dereferenced without nil guard | Fixed — commit da16305: nil guard added |
| D17 | Low | `internal/daemon/components.go:1707-1721` | `Components.Stop` does not close `ClassifierClient` / `SummarizerClient`, leaking idle TCP connections on restart | Fixed — Phase 1 (commit abb776e): clients closed in Stop |
| D18 | Low | `internal/rpc/server.go:318-369` | `dispatch` swallows handler errors into generic `ErrCodeInternal` instead of JSON-RPC `ErrCodeInvalidParams` (-32602) | Fixed — commit da16305: proper JSON-RPC error codes returned |
| D19 | Low | `internal/comm/http/server.go:1708` | MCP POST handler uses 10 MB body limit while rest of API uses 1 MB (documented intentional difference) | Fixed — commit da16305: difference aligned/documented |
| D20 | Low | `ui/flutter_ui/lib/services/daemon_cert_pinner.dart:79-94` | TLS pinning fallback accepts any localhost cert when fingerprint is unavailable | Documented as intentional — accepted design, mitigated by API key auth |

## Resolution Status

- Total deferred items catalogued: 20 (D1-D20)
- Fixed: 17 (D1, D2, D4, D5, D6, D7, D8, D9, D10, D11, D12, D13, D15, D16, D17, D18, D19)
- Verified no change needed: 1 (D3)
- Closed as false positive: 1 (D14)
- Documented as intentional: 1 (D20)
- Remaining open: 0

Detailed evidence, commits, and verification commands are recorded in
`docs/plans/glm52-deferred-implementation.md`.
