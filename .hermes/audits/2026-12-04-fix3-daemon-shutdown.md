# FIXER 3 — daemon shutdown + drain (bughunt wave B)

Branch main, commit **1885a6ba7** (single commit, explicit paths, all 23 pre-commit gates green — no `--no-verify`).
Verified first at HEAD `14f755160` against `.hermes/audits/2026-12-04-bughunt-B-llm-daemon-rpc-comm.md`: all four findings reproduced as reported.

## Fixed

### B-01 HIGH — drain ran AFTER metricsStore.Close() (drain inert)
- `internal/daemon/daemon.go`: the #226 drain block moved ABOVE `d.metricsStore.Close()` (it sat ~20 lines below the close). Refactored into `Daemon.drainLLMUsageStores()` with the ordering contract documented at the call site.
- planStore ordering left unchanged (no evidence the drain depends on it; the drain only needs metrics.db open).

### B-03 MED — auxiliary LLM clients excluded from the drain
- `drainLLMUsageStores` fans out to: main `LLMClient`, `LLMProvider` (`UsageStoreDrainer` — ProviderManager fans to its chatters), and every `createAuxiliaryLLMClientWithResolver` product retained on Components: ClassifierClient, SummarizerClient, TranscriptSummarizerClient, ExtractClient, MemoryModelClient, PlannerModelClient, CriticModelClient, HostileCriticModelClient. All share ONE 2s ceiling context (worst case still one ceiling, not N).
- Voice supervisor chatter: verified the dedicated client is resolved at wire time (`voice_wiring.go:813`, via the same auxiliary factory) but NOT retained on Components; when `voice.supervisor_model` is unset/unclearable it falls back to ClassifierClient/LLMClient, which are drained. Documented in the helper's comment; not separately drainable without a retention seam (see Unresolved).

### B-06 LOW — usageWG.Add can race Wait at zero
- Root fix: replaced the WaitGroup with `usageGate` (`internal/llm/usage_gate.go`) — a mutex+cond counter with NO Add/Wait ordering constraint. A record created during a drain increments the same counter and the drain extends; bounded by ctx (watcher goroutine broadcasts on `ctx.Done()`; `ctx.Err()` checked in the wait loop so a ceiling expiry releases the waiter).
- All three clients rewired: `Client` (client.go), `AnthropicClient` (anthropic.go), `CodexClient` (codex.go) — `DrainUsageStores` unchanged as public API; `waitForUsageRecords`/`waitForUsageRecordsLocked` now delegate to the gate.
- Two intermediate designs were rejected by live testing: (1) serialize Wait vs Add under one mutex → deadlocks a record created mid-drain (Add blocks on the mutex the Waiter holds while the Waiter waits for counter zero); (2) draining-flag + late-Add recheck → internal/sync WaitGroup itself race-detects Add-at-zero concurrent with Wait. The gate has neither failure mode.
- `UsageRecordsInFlightForTest()` added (exported read seam) so cross-package pins can prove a record is mid-insert before draining/closing.

### B-08 LOW — `metrics.llm_call_insert_failures` registered but never served
- Verified no `expvar.Handler`/`/debug/vars` mount exists anywhere (`internal/`, `cmd/`, `pkg/`). Chose EXPOSE over remove: `LiveMetricsSnapshot.LLMCallInsertFailures` (JSON `llm_call_insert_failures`) added in `internal/metrics/store.go`, populated from the expvar in `GetLiveMetrics()` — the surface `SubscribeMetrics`/live-metrics consumers already relay. Cumulative-since-start semantics documented.

## Pins (all red-proofed, all green under `-race`)

- `internal/daemon/daemon_usage_drain_test.go` (new):
  - `TestShutdown_DrainRunsBeforeMetricsStoreClose` — full production path (real `Chat` against httptest server, store's single DB connection held so the insert stalls); drain waits, row lands, then Close. Disable the reorder → the sequence becomes the red-proof twin's.
  - `TestShutdown_ClosingWithInFlightRecordLosesRow` — red-proof twin: Close-then-record swallows the insert and bumps the expvar (`before+1` asserted). Proves the failure mode the ordering pin prevents, so the pin cannot pass vacuously.
  - `TestDrainLLMUsageStores_CoversAuxiliaryClients` — an in-flight record on `ClassifierClient` blocks `drainLLMUsageStores` until it lands; drains-only-main-client fails this at the 200ms still-waiting assertion.
  - `TestDrainUsageRecords_NoLateAddOrphan` — a record created DURING a running drain is captured (drain doesn't return until both rows land; count = 2).
  - `TestDrainConcurrentAddsNeverPanic` — 3 chat workers vs a 30ms-ceiling drain loop for 1.2s; race-hammer of the Add-vs-Wait boundary.
- `internal/metrics/llm_call_insert_failure_surface_test.go` (new): `TestLiveMetricsSnapshot_ExposesInsertFailureCounter` — forced swallowed insert bumps the expvar; `GetLiveMetrics` reports `>=` the counter; JSON wire key pinned.
- Existing `internal/llm/client_usage_drain_test.go` pins still pass unchanged (public API preserved).

## Gates (all `-count=1`, at commit)

- `go test ./internal/daemon/` — ok 104.9s
- `go test ./internal/metrics/` — ok 4.1s
- `go test ./internal/llm/` — ok 92.3s (in isolation; none of the 4 known `-p 2` interference flakes fired)
- Pin subset also run under `-race` — all green.
- pre-commit 23/23 PASS (mutexio initially blocked `usage_gate.go:75` `cond.Wait` under mutex; suppressed with `//nolint:mutexio` + comment — sync.Cond.Wait requires the held mutex by contract and releases it internally; false positive).

## Files

- Modified: `internal/daemon/daemon.go`, `internal/llm/client.go`, `internal/llm/anthropic.go`, `internal/llm/codex.go`, `internal/metrics/store.go`
- Added: `internal/llm/usage_gate.go`, `internal/daemon/daemon_usage_drain_test.go`, `internal/metrics/llm_call_insert_failure_surface_test.go`

## Unresolved / notes

1. Voice supervisor dedicated client: created at wire time through `createAuxiliaryLLMClientWithResolver` but not retained on `Components`, so `drainLLMUsageStores` cannot reach it directly. It is covered transitively whenever it falls back to the classifier/main client; a dedicated `SupervisorChatterClient` is only undrained in the narrow window where `voice.supervisor_model` resolves to a distinct client AND a record is in flight exactly at shutdown. Retaining the resolved client on Components (one field + nil-guard) would close it fully; left out to keep this commit's blast radius to the audited findings.
2. Sibling-dirty files respected: no edits to `internal/agent/**`, `internal/comm/**`, `internal/rpc/**`, `internal/voice*/**`, `config/meept.json5`, `internal/config/schema.go`, `docs/generated/*`.
3. One transient `internal/voice` build break (another fixer mid-edit) delayed a test run ~2min; resolved itself, unrelated.
