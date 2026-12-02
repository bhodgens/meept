# Bughunt B — llama-swap runtime + LLM swap registry (READ-ONLY audit)

- **Auditor**: B (llama-swap runtime / swap registry)
- **Repo**: /Users/caimlas/git/meept, branch `main`, HEAD `3ebbc467e`
- **Range**: `4d1bcf6eb..3ebbc467e`
- **Mode**: read-only. No git stash/checkout/reset/commit, no edits to tracked files. Probe tests were injected via `go test -overlay` from `/tmp/probe_dir/` (nothing written to any package dir; verified `git status` unchanged).
- **Build**: `GOTOOLCHAIN=auto go build ./...` → exit 0.
- **Targeted tests** (`-count=1 -p 2 ./internal/llm/... ./internal/daemon/ -run 'Swap|LlamaSwap|FD8|Classifier|Hybrid|Routable|Teardown|Orphan'`) → all `ok`. NOTE: the working tree carries uncommitted sibling edits in `internal/llm/client.go`, `llamaswap_idle.go`, `provider_manager.go`, `internal/daemon/components.go`; those were compiled in but every finding below cites **committed HEAD** content (`git show HEAD:<path>`).
- **Probe tests** (overlay, read-only): 3/3 FAILED as designed, proving findings B-01, B-02, B-03 against production code (output quoted per finding).

## Commits fully diffed

| SHA | Subject |
|---|---|
| 9d37f68fc | feat(llamaswap): hybrid mode - unroutable sidecar providers keep direct endpoints; binary_path tilde expansion |
| a161e7d96 | fix(llamaswap): hybrid sidecar direct endpoint actually spawns and serves health |
| ce2a96f4b | test(e2e): register llama-swap hybrid mode scenario in manifest |
| 79e353e4d | test(e2e): add llama-swap hybrid mode scenario fixture |
| 3e19a7595 | refactor(llamaswap): export ModelIDFor + Generated.Cmds; F-D8 gate consumes generator |
| 55ec6edfb | fix(llamaswap): unify swap orphan-sweep pid-file path via injected setter |
| ac2b4935b | fix(llamaswap): teardown erase targets the dispatched model (#202) + wire-name->key translation |
| 7c664d4d8 | fix(ci): close llama-swap teardown fixture race (llama-swap half: `internal/llm/teardown.go`) |
| 38cbbe2e3 | fix(ci): platform-invariant deny pin + self-contained prodsink fixture |
| a0f07bc3a | chore(ci): clear staticcheck findings |

## Findings

| ID | SEV | commit | file:line @ HEAD | finding |
|---|---|---|---|---|
| B-01 | HIGH | ac2b4935b | `internal/llm/llamaswap_idle.go:203-206` vs `internal/llm/llamaswap/generate.go:191-211` | `SetSwapModelNames` map is built **key→name** by the generator but consumed as **name→key** by `observeSwapDispatch`; lookup with the wire NAME always misses when name≠key, registry stores the wire name, teardown's registered-key check rejects it → the #202 dispatch-target fix is **inert** on the shipped config shape. Pin test passes only because it hand-inverts the map. |
| B-02 | HIGH | (predates range; 68728742b shipped `llama_swap.enabled:true`) live at HEAD | `internal/llm/llamaswap_idle.go:223-238`, `internal/daemon/llamaswap_registration.go:405-457`, `config/models.json5:224,298,357,694-698` | Nothing rewrites routable providers' `baseURL` to the proxy port. Shipped config: providers on `:8143/:8084/:8080`, proxy on `:8090`. Under swap mode no per-provider runtime is spawned, so every local request dials a dead port; `endpointByBaseURL` never matches → **dispatch registry is always empty** → dispatch-fed teardown + idle-TTL driver never arm. |
| B-03 | HIGH | 9d37f68fc, a161e7d96 | `internal/daemon/classifier_gate_llamaswap.go:50-61, 327-339` | `classifierRefSwapServed` does not consult `llamaswap.Routable`. Hybrid boot where the classifier chain's only lifecycle member is an unroutable sidecar: swap gate selected, `Generate`→nil, no swap endpoint registered → gate returns the **FATAL** "registration gap" error → daemon refuses to boot. Proven. |
| B-04 | HIGH | 9d37f68fc | `internal/daemon/classifier_gate_llamaswap.go:312-325, 364-377` | In hybrid mode an unroutable sidecar in the classifier chain is treated as "swap-served"; the gate waits **only on the proxy's** `/health`. A dead/unhealthy direct sidecar passes the F-D8 gate — the invariant "a LOCAL classifier runtime that never becomes healthy is a platform failure" is silently dropped for direct endpoints under swap mode. |
| B-05 | HIGH | ac2b4935b (and the registry's origin) | `internal/llm/llamaswap_idle.go:188-216, 481-515` | `swapDispatchSess` has **no eviction** (no `delete` anywhere) yet `swapDispatchErase` reference-counts over the whole map. After a second session has ever dispatched to the proxy, every teardown sees stale "other sessions" → erase is **always skipped**; the map grows O(sessions+tasks) for the daemon's lifetime and is scanned O(n) under `swapDispatchMu` on every erase, while the writer holds `m.mu` waiting on the same mutex. |
| B-06 | MED | 3e19a7595 | `internal/daemon/daemon.go:2563` vs `classifier_gate_llamaswap.go:204-206, 236-245` | The gate **reloads** providers.json from disk (`LoadProvidersConfigDefault`) instead of consuming the snapshot registration used; the doc comment claims "the SAME loaded snapshot". A SIGHUP/edit between the two loads flips `ShouldUseLlamaSwap` → legacy gate demands per-provider checkers swap mode never registered → boot fails (the exact scenario the selector exists to prevent). The ctx-size check also runs over the new file. |
| B-07 | MED | a161e7d96 | `internal/daemon/llamaswap_registration.go:385-398`; `daemon.go:303` vs `:2529` | `startDirectUnroutableRuntimes` spawns from `NewComponents` (daemon construction) on `context.Background()`, **before** `StartupOrphanSweep` in `Run`. Violates "Sweep before spawn" (internal/daemon/AGENTS.md). A hard-killed prior daemon's sidecar orphan is adopted (observed-not-owned) by the early `StartProvider`, then the sweep reaps it under the endpoint → health flips dead → restart churn. Ctx is not the daemon's, so shutdown does not cancel the up-to-60s wait. |
| B-08 | MED | 38cbbe2e3 | `tools/analyzers/mutexio/mutexio/testdata/src/prodsink/prodsink.go` (whole file); `analyzer_test.go:11-20`; `prod_sinks_pin_test.go:28` | prodsink is a **dead fixture**: `TestAnalyzer` runs only `bad`, `clean`, `github.com/.../internal/rpc` — never `prodsink`; Go tooling excludes `testdata/` from `./...`. Its `// want` diagnostics are never evaluated. Even if run, the analyzer matches by FQN (`fn.Pkg().Path()+"."+fn.Name()`, analyzer.go:407) so `prodsink.SaveConfigAtomicProbe` ≠ `internal/rpc.SaveConfigAtomicProbe` → zero diagnostics → the wants would fail. The comment in `prod_sinks_pin_test.go:28` ("TestAnalyzer's Run over \"prodsink\"") is false. |
| B-09 | MED | 9d37f68fc (scope of the tilde fix) | `internal/daemon/llamaswap_config.go:36`, `llamaswap_registration.go:114`, `config.go:643-648` | Tilde expansion was added for `binary_path` only. `ResolvedConfigPath()` returns `ConfigPath` verbatim; `WriteLlamaSwapConfig` does `MkdirAll(filepath.Dir("~/..."))` → a literal `~` tree under CWD (violates the no-CWD rule) and the proxy is handed the same unexpanded `--config` literal. |
| B-10 | LOW | 7c664d4d8 / 79e353e4d | `e2e/suites/llama-swap/hybrid_test.go:134` | Hybrid marker/WARN assertions read a 4 MiB **tail** of the daemon log; registration lines are emitted at components construction, before bus/HTTP noise. On a verbose boot they can scroll out → spurious failure (the test itself notes the tail "floods with bus DEBUG noise" at :170). Not vacuous; flaky-prone. |
| B-11 | LOW | a161e7d96 | `internal/daemon/llamaswap_registration.go:64-67, 194-196, 204-208` | `llamaswapCfgByKey` / `llamaswapRuntimeConfig()` is write-only in production (zero prod dot-callers; only `llamaswap_registration_test.go:297`). Documented as a C7 "test seam", but `LlamaSwapMergeLocalModel` never updates it, so it reports the pre-merge cfg. Dead seam. |
| B-12 | LOW | — | `internal/llm/llamaswap_idle.go:306-329` | `scanSwapIdle` deletes the episode under `m.mu`, unlocks, then POSTs unload with no re-check. A dispatch landing in that gap re-arms `swapIdle[ep]` but the unload still fires → cache erased for an in-flight request. The sibling's uncommitted completion feed addresses "request outliving TTL", **not** this dispatch-in-POST-gap window. HEAD state; flagged for overlap with live sibling work. |

---

### B-01 — `ModelNames` direction inverted at the consumer (HIGH, ac2b4935b)

`internal/llm/llamaswap/generate.go:191-211` (producer):
```go
func modelNameMap(entries []modelEntry, providers *llm.ProvidersConfig) map[string]string {
	names := make(map[string]string, len(entries))
	for _, e := range entries {
		names[e.modelID] = e.modelID          // key -> key
	}
	...
		for key, def := range p.Models {
			id := modelID(p.Options.DefaultModel, provID, key)
			if def.Name != "" {
				names[id] = def.Name           // key -> NAME
```
`internal/llm/llamaswap_idle.go:196-207` (consumer, from the #202 commit):
```go
	// The dispatch feed carries the WIRE NAME ... Translate under m.mu via
	// the registered name->key identity map; ...
	if keyByID := m.swapModelNames[endpointKey]; keyByID != nil {
		if key, ok := keyByID[modelID]; ok && key != "" {   // indexes by the WIRE NAME
			modelID = key
		}
	}
	b := swapSessionBinding{endpointKey: endpointKey, modelID: modelID, at: now}
```
The feed (`provider_manager.go:697-703` → `requestModelOverride`) carries `ModelConfig.ModelID`, which `components.go:10010` sets to `model.Name` — the wire NAME. `RegisterLlamaSwapEndpoint` passes `gen.ModelNames` to `SetSwapModelNames` unmodified (`llamaswap_registration.go:181`). So the lookup is `names[NAME]` on a map keyed by KEY → miss whenever `name != key`. The registry then stores the NAME; `swapModelTargetLocked` (`teardown_llamaswap.go:126`) checks `seen[dispatchModel]` against registered **keys** → rejects → legacy first-in-use/first-registered erase → **wrong model unloaded** (issue #202 unresolved in production).

Shipped shape (`config/models.json5:389-393`): key `lfm-8b-gguf`, name `LFM2.5-8B-A1B-Q4_K_M.gguf` → always misses.

**Pin defect**: `teardown_llamaswap_dispatch_target_test.go:109-114` hand-seeds `SetSwapModelNames(endpointKey, map[string]string{"Model-B.gguf": "model-b"})` — the *inverted* map — so the test proves nothing about the generator's output. No test anywhere routes the real `gen.ModelNames` through the teardown path.

**Proof** (overlay probe `TestAuditProbe_RealModelNamesDirection`):
```
REAL gen.ModelNames = map[model-a:Model-A.gguf model-b:Model-B.gguf]
PROBE: swapModelNames[ep]["Model-B.gguf"] MISSES with the real generator map -> registry stores the WIRE NAME verbatim
```

**Pin that should exist**: register via the real `llamaswap.Generate(...)` output → `SetSwapModelNames` → `ObserveSwapDispatch(..., <model.Name>, ...)` → erase must hit `/upstream/<key>/slots/0`. Currently red.

---

### B-02 — Routable providers' baseURL never points at the proxy; shipped swap config dials dead ports (HIGH)

`internal/llm/llamaswap_idle.go:223-238`:
```go
func (m *RuntimeManager) endpointByBaseURL(baseURL string) (string, bool) {
	host, port := hostPortFromBaseURL(baseURL)
	...
	for endpointKey, ep := range m.endpoints {
		...
		eHost, ePort := hostPortFromBaseURL(ep.hc.baseURL)
		if eHost == host && ePort == port {
```
The feed passes `entry.Config.BaseURL` (`provider_manager.go:703`). Under swap mode the only registered endpoint is `http://127.0.0.1:<swap port>` (`llamaswap_registration.go:168, 174`). `registerLlamaSwapRuntime` never mutates `providers.Providers[*].Options.BaseURL`, and `buildProviderConfigs` (`components.go:2031`) runs **before** the swap branch (`:2158`), so even a mutation would be too late for the PM pool. Grep for any baseURL→proxy rewrite across `resolver.go`/`provider_manager.go`/`providers.go`/`components.go`: none.

Shipped `config/models.json5`: `llama_swap.enabled: true, port: 8090` (`:694-698`) while lifecycle providers declare `:8143` (`:224`), `:8084` (`:298`), `:8080` (`:357`). `ShouldUseLlamaSwap` → true on every install with the shipped config; the per-provider lifecycle loop is skipped; **nothing listens on those ports**. Every local request fails; `endpointByBaseURL` misses; the dispatch registry, idle-TTL driver, and dispatch-fed teardown are all dead. The e2e fixture avoids this only by setting the provider `baseURL` = `fake.port` = proxy port (`boot_test.go:398, 412`).

**Proof** (overlay probe `TestAuditProbe_BaseURLNotProxy`): swap endpoint registered on `:8090`; `ObserveSwapDispatch(..., "http://127.0.0.1:8080/v1")` → `SwapDispatchEndpointForSession` returns `("", false)`.

**Pin that should exist**: a boot-level test on the shipped `config/models.json5` shape (swap enabled + lifecycle providers on their own ports) asserting either (a) baseURLs are rewritten to the proxy, or (b) `ShouldUseLlamaSwap` is false / registration logs a fatal. Also a dispatch-registry test whose baseURL is the provider's declared port, not the proxy's.

---

### B-03 — Hybrid boot with an all-unroutable classifier chain is FATAL (HIGH, 9d37f68fc/a161e7d96)

`internal/daemon/classifier_gate_llamaswap.go:50-61`:
```go
func classifierRefSwapServed(providers *llm.ProvidersConfig, ref string) (providerID, modelKey string, ok bool) {
	...
	p, exists := providers.Providers[provID]
	if !exists || p.Lifecycle == nil || !llm.IsLoopbackBaseURL(p.Options.BaseURL) {
		return "", "", false
	}
	return provID, key, true
}
```
No `llamaswap.Routable(p.Lifecycle)` check — the generator skips unroutable providers (`generate.go:101-112`), but the gate treats them as swap-served. `:327-339`:
```go
	if mgr == nil { ... }
	endpointKey := llamaSwapEndpointKey(swap)
	hc, hcOK := mgr.GetHealthChecker(llamaSwapProviderID)
	if !hcOK || hc == nil {
		return fmt.Errorf("classifier runtime for the llama-swap endpoint %s ... has no health checker; "+
			"the proxy must be registered before the classifier gate runs", ...)
```
With zero routable providers, `Generate` returns `(nil, nil)` → `registerLlamaSwapRuntime` warns and returns (`llamaswap_registration.go:413-416`) → no swap endpoint → the gate is still selected (`selectClassifierBootGate` keys on `ShouldUseLlamaSwap`, true for any lifecycle block) → FATAL → `daemon.go:2577-2582` shuts down and exits non-zero. The hybrid contract ("one unroutable provider never blocks") is inverted when it is the only lifecycle provider in the chain.

**Proof** (overlay probe `TestAuditProbe_HybridAllUnroutableChainFatalBoot`):
```
gate error = classifier runtime for the llama-swap endpoint http://127.0.0.1:8090 ... has no health checker; the proxy must be registered before the classifier gate runs
PROBE: hybrid boot with an all-unroutable classifier chain is FATAL
```
**Pin that should exist**: swap enabled + one unroutable lifecycle provider in the classifier alias, `failFast=true` → gate returns nil (sidecar registered direct and healthy).

---

### B-04 — Direct sidecar in the classifier chain is never health-gated under swap mode (HIGH, 9d37f68fc)

Same root as B-03. `:312-325` collects every lifecycle+loopback ref as a `swapMember`; `:364-377` builds a **standalone checker on the proxy port** and waits only there. A direct sidecar's `/health` is never consulted by the gate. The hybrid e2e (`hybrid_test.go:246-249`) places `router-sidecar/prompt-router` in the classifier alias and passes — because the fake proxy is healthy — while asserting nothing about the gate's view of the sidecar. A sidecar that dies at boot (the original live-boot failure a161e7d96 fixed for *spawn*) passes F-D8.

**Pin that should exist**: hybrid boot, sidecar in the chain, proxy healthy, sidecar port closed → gate must fail; and the gate log must name the sidecar's own endpoint (today `swapGateMeta` attributes `members[0]`'s ModelPath/ProviderID to the proxy wait — mis-attribution in the failure message, bounded).

---

### B-05 — Dispatch registry never evicts; refcount makes teardown erase unreachable after the second session (HIGH)

`internal/llm/llamaswap_idle.go:188-216` writes `swapDispatchSess[sessionID]` and `[taskID]` on every dispatch; `git grep 'delete(m.swapDispatchSess'` → **no hits**. `:481-515`:
```go
func (m *RuntimeManager) swapDispatchOtherSessions(sessionID, endpointKey string) int {
	m.swapDispatchMu.Lock()
	defer m.swapDispatchMu.Unlock()
	n := 0
	for sid, b := range m.swapDispatchSess {
		if sid != sessionID && b.endpointKey == endpointKey {
			n++
		}
	}
	return n
}
...
	if n := m.swapDispatchOtherSessions(sessionID, endpointKey); n > 0 {
		m.logger.Debug("teardown: skipping dispatch-registry swap erase, endpoint still in use", ...)
		return nil
	}
```
Scenario: sessions S1 and S2 both dispatch to the proxy; S1 archives → `swapDispatchOtherSessions("S1")` = 1 (S2's row) → skip (correct). S2 archives → S1's stale row still present → count = 1 → **skip** (wrong: nothing is in use). From then on every erase on that endpoint is skipped forever; the model is never unloaded on session end. Additionally the map grows without bound (2 entries per dispatch: session + task id) and every erase scans it under `swapDispatchMu` while `observeSwapDispatch` holds `m.mu` and blocks on the same mutex → dispatch latency grows with history.

**Pin that should exist**: S1 and S2 dispatch; S1 teardown (skipped); S2 teardown must POST the erase. Currently red.

---

### B-06 — F-D8 gate reloads providers.json instead of consuming registration's snapshot (MED, 3e19a7595)

`internal/daemon/daemon.go:2563`:
```go
			bootProviders, bootProvidersErr := llm.LoadProvidersConfigDefault()
```
while registration used the load at `components.go:2018`. `classifier_gate_llamaswap.go:204-206` asserts "The providers config is an explicit argument so the selector's decision and the gate's config are the SAME loaded snapshot (components.go loads it once per boot)" — false at HEAD. The signal handler is armed before the gate (internal/daemon/AGENTS.md), so a SIGHUP or operator edit during a slow boot changes the second read. If `llama_swap.enabled` is flipped off between loads: `ShouldUseLlamaSwap` false → legacy gate → `GetHealthChecker("local-gguf")` misses → boot fails. Also the `checkLlamaCtxSizeLimitGenerated` verdict runs over the new file, not the registered one.

**Pin that should exist**: pass `components`' snapshot to the gate (or assert both loads are identical and fail loudly otherwise).

---

### B-07 — Hybrid lane spawns before the orphan sweep and off the daemon context (MED, a161e7d96)

`internal/daemon/llamaswap_registration.go:385-398`:
```go
func startDirectUnroutableRuntimes(mgr *llm.RuntimeManager, providerIDs []string, logger *slog.Logger) {
	...
	go func() {
		for _, providerID := range providerIDs {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			if err := mgr.StartProvider(ctx, providerID); err != nil {
```
`registerDirectUnroutableRuntimes` is called inline from `NewComponents` (`components.go:2159`), which runs at `daemon.go:303` — before `Run`'s `d.StartupOrphanSweep()` at `:2529`. internal/daemon/AGENTS.md: "Sweep before spawn. ... Moving it later makes the duplicate-spawn guard refuse the spawn of the endpoint the sweep has not freed yet." Here the spawn moved earlier. For a sidecar left by a hard-killed daemon: `RuntimeProcess.Start` adopts the live pid (observed-not-owned, `runtime_process.go` adoption branch) → the endpoint believes it is running → the sweep's stale-record pass then reaps that pid (the veto in `RuntimeHasLiveOwner` compares `filePID == pid` → no veto) → the endpoint's process dies under it → health flips → `attemptAutoRestart`. Self-heals, but with churn and a misleading "running" window. The `context.Background()` also means daemon shutdown does not cancel the up-to-60s `WaitForHealthy` wait (the `m.shutdown` re-check prevents a *post*-shutdown spawn, so no leak — only a goroutine that outlives `StopAll` by up to 60s).

**Pin that should exist**: hybrid registration followed by `SweepOrphanRuntimes` with a stale record must not race; or defer the direct lane to after the sweep.

---

### B-08 — mutexio `prodsink` fixture is dead (MED, 38cbbe2e3)

`tools/analyzers/mutexio/mutexio/analyzer_test.go:11-20` runs `analysistest.Run` for `"bad"`, `"clean"`, `"github.com/caimlas/meept/internal/rpc"` — **not** `"prodsink"`. `go list ./tools/analyzers/... | grep -c prodsink` → 0 (Go excludes `testdata/`). So `prodsink.go` is never compiled or analysed by any gate; its `// want` lines are inert. Even if it were run, `analyzer.go:407` matches `fn.Pkg().Path()+"."+fn.Name()` and `sinkFuncs` (`:159-180`) lists only `internal/rpc.*Probe` FQNs — the local `prodsink.SaveConfigAtomicProbe` would produce zero diagnostics and the `want`s would fail. The original purpose ("Deleting the production entries from sinkFuncs turns this pin red") no longer holds for this file. `prod_sinks_pin_test.go:28` still claims `TestAnalyzer's Run over "prodsink"` asserts the diagnostics — stale.

The live production-FQN catch survives via `testdata/src/github.com/caimlas/meept/internal/rpc` + `prod_sinks_pin_test.go` (verified present). Recommend deleting prodsink or re-pointing its `want`s at the rpc-path fixture and fixing the comment.

---

### B-09 — `config_path` tilde not expanded; `binary_path` is (MED/LOW, 9d37f68fc scope)

`llamaswap_registration.go:102` expands the binary; `:114` passes `swap.ResolvedConfigPath()` raw; `llamaswap_config.go:36` writes to `cfg.ResolvedConfigPath()` raw; `config.go:643-648` returns `c.ConfigPath` verbatim. A `config_path: "~/…"` creates a literal `~/` tree relative to CWD and hands the proxy the same literal. Doc table (`llama-swap.md:62`) only promises expansion for `binary_path`, so this is drift from the house `~/.meept/...` convention rather than a documented-contract break. Every other meept path rides `ExpandMeeptPath`.

---

### B-10 — Hybrid e2e log assertions on a 4 MiB tail (LOW)

`hybrid_test.go:134` reads `tailFile(s.logPath, 4*1024*1024)` for the registration marker and WARN lines emitted at components construction. Verbose boots (bus DEBUG) can evict them; the test's own failure path at `:170` switches to `grep` for that reason. Use grep for the assertions too.

---

### B-11 — `llamaswapCfgByKey` is write-only in production (LOW, dead seam)

`llamaswap_registration.go:194-196` writes; `:204-208` reads; only caller of the reader is `llamaswap_registration_test.go:297`. `LlamaSwapMergeLocalModel` never updates it. Documented as a test seam; noting for completeness.

---

### B-12 — Idle unload fires even if a dispatch lands in the POST gap (LOW, HEAD state; sibling overlap)

`llamaswap_idle.go:312-329`: `delete(m.swapIdle, …)` under `m.mu`, `Unlock()`, then `unloadSwapModel` per model with no re-check. A dispatch arriving between the unlock and the POST re-arms the entry but the unload still erases the just-loaded cache. The uncommitted sibling work adds a completion feed for requests *outliving* the TTL; it does not close this window (a re-check of `swapIdle[ep]` under `m.mu` immediately before each POST would). Not reporting the uncommitted hunks; this finding is on HEAD.

---

## Refuted (with evidence)

- **(d) `SetSwapOrphanSweepPIDFile` is a dead seam** — REFUTED. Production caller at `llamaswap_registration.go:173`; consumer at `runtime_sweep.go:824`. Unification claim of 55ec6edfb holds: one writer, one reader, composed default retained for the pre-injection path.
- **(d) Sweep kills by pid without identity check (pid reuse)** — REFUTED. `ReapRuntimeProcesses` (`runtime_sweep.go`) re-scans and requires `info.PPID == 1 && info.Command == t.Command` before SIGTERM **and** again before SIGKILL. The swap-orphan pass is also gated by pid-file-exists + pid-dead + binary basename + port range.
- **(e) Hybrid `buildDirectRuntimeConfig` discards the operator's `pid_file: "~/.meept/…"`** — REFUTED. `ValidateAndNormalize` (`runtime_config.go:223`) tilde-expands before the `IsAbs` check, so the shipped form survives; only an omitted pid_file is replaced.
- **Hybrid lane vs `StartAll` double-spawn race** — REFUTED. `RuntimeProcess.Start` serializes on `acquireStartLock(pidFile)` + `p.mu` + pid-file adoption (`runtime_process.go`); the second call is a no-op adopt.
- **`StopProvider` passing `""` as dispatchModel (ac2b4935b hunk in runtime_manager.go)** — NOT A DEFECT. `StopProvider` is the operator path keyed by provider id; the C4 contract is "first registered key". The #202 dispatch-model path is `swapDispatchErase → eraseSwap`, which does pass the resolved model.
- **(c) Two sources of truth for generated model IDs after 3e19a7595** — REFUTED. `llamaswapModelIDFor`/`llamaswapSlug` mirrors were deleted in the same commit; the gate reads `llamaswap.ModelIDFor` and `Generated.Cmds`. `modelID` in-package is now a thin alias. `Generated.Cmds == emitted cmd:` lines is pinned (`generate_exports_test.go`).
- **(c) `Cmds` snapshot drift vs registration** — the gate *regenerates* from the same providers snapshot (modulo B-06) rather than reading the registered cfg; Cmds content is pure over config so this is equivalent. No second truth.
- **(h) staticcheck chore hiding a behavior change in llm/daemon/llamaswap** — REFUTED for scope. `a0f07bc3a` touches no llm/daemon/llamaswap production file; its only production hunk is `internal/voicechild/omni_leg.go` (ticker→one-shot timer, out of my scope — flagged to auditor C by file ownership). Test hunks are behavior-preserving (type-assert→nil-check, loop-label `break`, `select`→direct recv).
- **(g) Hybrid fixture emits a string the parser cannot read** — REFUTED. The sidecar script answers `{"ok": true}` on `/health`; `fetchHTTP` only checks status < 400. The fake llama-swap log/YAML assertions use the same parser as the boot suite. No substring collides with the temp path (`"router-sidecar"`, `"sidecar.py"`, the marker and WARN literals are not path components).
- **Hybrid sidecar spawn with a busy port is silently refused** — BY DESIGN per AGENTS.md ("check applies only to a spawn command that declares the port"); unroutable = no `--port` = probe does not apply. Not a defect, but it means a sidecar on an occupied port fails at bind time, surfaced only via the health gate (which B-04 shows is absent for sidecars under swap mode).

## Files read (HEAD content)

- `internal/daemon/llamaswap_registration.go`, `llamaswap_config.go`, `classifier_gate_llamaswap.go`, `classifier_boot_gate.go` (classifierChainRefs region), `components.go` (HEAD: lines 9917-10031, 1995-2175; uncommitted diff reviewed only to exclude), `daemon.go` (2520-2600), `orphan.go` (StartupOrphanSweep)
- `internal/llm/llamaswap_idle.go` (HEAD, full), `runtime_manager.go` (StartProvider/StopProvider/GetHealthChecker/hostPortFromBaseURL), `runtime_sweep.go` (780-1260 + ReapRuntimeProcesses), `runtime_process.go` (Start), `runtime_config.go` (ValidateAndNormalize), `teardown_llamaswap.go` (swapModelTargetLocked/eraseSwap hunks), `teardown.go` (dispatch hunk), `provider_manager.go` (HEAD: dispatch feed 640-720), `client.go` (HEAD: requestModelOverride)
- `internal/llm/llamaswap/generate.go` (full)
- `internal/config/config.go` (LlamaSwapConfig resolvers)
- `config/models.json5` (llama_swap block + three lifecycle providers)
- `docs/workflows/llama-swap.md`, `internal/llm/AGENTS.md`, `internal/daemon/AGENTS.md`
- `e2e/suites/llama-swap/hybrid_test.go`, `boot_test.go` (sandbox/fixture region), `e2e/manifest.json` (llama-swap-6 entry)
- `tools/analyzers/mutexio/mutexio/analyzer.go` (sinkFuncs), `analyzer_test.go`, `prod_sinks_pin_test.go`, `testdata/src/prodsink/prodsink.go`
- Tests: `teardown_llamaswap_dispatch_target_test.go`, `llamaswap_hybrid_*_test.go`, `llamaswap_routable_unit_test.go`, `runtime_sweep_pidfile_test.go`, `generate_exports_test.go`

## What was NOT read

- `scripts/install-llama-swap.sh` (not touched by any scoped commit; no finding asserted against it).
- `internal/config/schema.go` beyond the `LlamaSwapConfig` struct/resolvers.
- `internal/voicechild/omni_leg.go` and all voice test files in `a0f07bc3a`/`7c664d4d8` (out of scope).
- `internal/agent/executor_denied_path_test.go` hunk of 38cbbe2e3 (out of scope; the prodsink half is B-08).
- `e2e/suites/llama-swap/ttl_test.go`, `deps_check_test.go`, `fake_llama_swap.sh` (not modified in range).
- The llama-swap e2e suite was **not** executed (`-tags e2e` requires the daemon binary build + python3; not cheap on a shared tree).
- Pre-range history of the swap registry (`git log` before 4d1bcf6eb) except where needed to attribute B-02 (68728742b).

## Unacted observations

- `config/models.json5:696` default proxy port `8090` collides with `scripts/embed_server.py`'s documented `http://127.0.0.1:8090/v1` embedding endpoint (`internal/agent/embedding.go:46`). Not acted on: config default, not a scoped-commit code path; worth a doctor check.
- `llamaswap_registration.go:430` carries a stray comment fragment (`// llamaswap: provider %s spawn_command has no --port token; …`) that duplicates the generator's error text without a code counterpart. Cosmetic; not acted on.
- The swap-orphan sweep's 5800-5899 port range predates the range and has no provenance in the generator (which never emits a port number); if llama-swap's `${PORT}` allocation differs, the widened sweep never matches. Not acted on: no evidence in-repo of the real allocation range.
