# Regression audit RG1 — LLM + swap + security (fix wave 4f0f65583..HEAD)

- Date: 2026-12-01
- Auditor: RG1 (LLM/swap/security lane)
- HEAD at read time: `b9d373ae2545` ("docs(voice): sweeper semantics match claimSweepSlot")
- Commits fully diffed (every hunk read):
  - `33b0a06df` H9 swap name->key map direction
  - `4ffe7f7ae` H10 registry bound + staleness
  - `626552d38` B-12 idle-unload re-validation
  - `a67e516c7` W2+W3 completion feed every-return + warm suppression
  - `5d9139f0f` flake re-time (test-only)
  - `0d7d07e07` D-10 haru port range
  - `e624508af` H1 fence workdir threading
  - `05558ee2b` / `c64c31736` / `6ce9a7190` docs/comment/test (verified pure — see Refuted)
  - `a2b060e22` H13 baseURL rewrite (read in full to answer question (e))
- Verification runs (all green):
  - `go build ./...` — exit 0
  - `go test -count=1 ./internal/llm/... ./internal/security/... ./internal/voicechild/providers/` — ok (llm 88s, llamaswap, metrics, security+pii+ssrf+taint, voicechild/providers 45s)
  - `go vet` on llm/security/daemon/voicechild — clean
  - `go test -race -count=1 ./internal/llm/ -run 'TestSwapDispatchRegistry|TestSwapIdle'` — ok 35s

## Findings

| ID | SEV | commit | file:line | one-line |
|----|-----|--------|-----------|----------|
| RG1-H1 | HIGH | a2b060e22 | internal/daemon/daemon.go:3357 (+ llamaswap_registration.go:632) | SIGHUP reload regenerates swap YAML but never re-runs `rewriteBaseURLsForSwap`, and nothing persists the original baseURLs: a swap-disable reload leaves every resolver model config pointing at the dead proxy port until restart |
| RG1-M1 | MED | 33b0a06df | internal/llm/llamaswap/generate.go:204-215 | modelNameMap collision winner is provider-sorted, but model ids derive per provider+key: the last sorted provider declaring a Name silently steals the name->key entry from an earlier provider, degrading that provider's teardown to the legacy fallback |
| RG1-M2 | MED | 4ffe7f7ae | internal/llm/llamaswap_idle.go:575-576 | eviction is an O(n) full-map scan per evicted row under swapDispatchMu — O(n²) (n=1024) on every insert past cap, convoying the teardown refcount reader |
| RG1-M3 | MED | 4ffe7f7ae | internal/llm/llamaswap_idle.go:646-654 | task-ID twin rows are never end-fed and their staleness/veto semantics key on an `at` shared with the session row; a single dead task row survives min-stamp eviction ahead of live session rows under cap pressure |
| RG1-M4 | MED | e624508af | internal/security/fence.go:311 | `~user/...` tokens carve out of the resolveBase join but are then Abs'd against the process cwd: in the plain (non-jailed) CheckCommand lane a `~root/file` read is judged at `<daemon cwd>/~root/file` (inside the fence root → allowed) while the shell expands it to `/root/file` |
| RG1-L1 | LOW | e624508af | internal/security/fence.go:306-310 | the new carve-out comment claims `cat ~/.ssh/id_rsa` "keeps refusing against $HOME, the legacy and correct posture" — no $HOME resolution exists anywhere in checkPath; `~` tokens are Abs-anchored against the process cwd (doc asserts a control the code does not have) |
| RG1-L2 | LOW | 4ffe7f7ae | internal/llm/llamaswap_idle.go:638-641 | swapDispatchOtherSessions takes m.mu (SwapDispatchTTL) then swapDispatchMu; correct today only because observeSwapDispatch nests the same order and no path inverts it — order is enforced by nothing but convention (the file comments it; no test pins the inversion) |
| RG1-L3 | LOW | 626552d38 | internal/llm/llamaswap_idle.go:451 | the re-validation keys on `st.lastRequest.After(claimedBaseline)` only: a completion-only re-arm (observeSwapCompletion re-create, lastRequest zero) cannot cancel an in-sweep unload — benign today (a completion implies the request already finished), noted as drift |

### RG1-H1 — H13 rewrite is boot-only; SIGHUP can strand it or never apply it (HIGH)

`rewriteBaseURLsForSwap` runs at exactly one call site (llamaswap_registration.go:550), inside
`registerLlamaSwapRuntime`, which runs once at boot (components.go:2176). The reload path:

```go
// daemon.go:3402 (inside reloadConfig)
d.regenerateLlamaSwapConfig()
```

`regenerateLlamaSwapConfig` (llamaswap_registration.go:631) re-runs `Generate` +
`WriteLlamaSwapConfig` and merges pending GGUFs — it never calls
`rewriteBaseURLsForSwap`, and `Resolver` has no original-URL storage:
`RewriteProviderBaseURL` (resolver.go:277) overwrites `mc.BaseURL` in place and
returns a count. The pre-rewrite value survives nowhere (not on the resolver,
not on the RuntimeManager registration for the *provider* — under swap mode the
per-provider runtimes are deliberately not registered; only the proxy endpoint
is).

Failure scenarios, both on HEAD:

1. **Swap-disable reload does not revert.** Operator sets `llama_swap.enabled=false`
   (or deletes lifecycle blocks), SIGHUPs. `regenerateLlamaSwapConfig` returns at
   `!ShouldUseLlamaSwap(...)` (registration.go:649) without touching the resolver.
   The rewritten `http://127.0.0.1:8090/v1` stays on every model config; nothing
   registers the proxy anymore; the proxy is not spawned. Every chat dial fails
   until daemon restart. The flag-off byte-identical guarantee
   (`TestSwapDisabledKeepsDialTargetsByteIdentical`) holds only for a fresh boot.
2. **Swap-enable via reload does not rewrite.** Symmetric: enabling swap under a
   running daemon regenerates the YAML and spawns the proxy on SIGHUP, but the
   resolver keeps the direct provider ports (no listener in swap mode) — H13's
   dead-dial defect returns without a restart.
3. **Double-proxy is NOT possible** (the question's other horn): a boot-time-only
   rewrite cannot run twice against the same resolver, so no
   `http://127.0.0.1:8090/v1` → same again corruption exists today. But because
   the original is not stored, *any* future attempt to re-apply or revert at
   reload time would need the pristine value — the pin must force the design
   decision now, while the original is still derivable from the providers config.

Pin that should exist: an e2e/unit pin driving `reloadConfig` (or
`regenerateLlamaSwapConfig` + the reload seam) asserting (a) resolver baseURLs
revert to the providers-config values when swap turns off under a live daemon,
(b) they rewrite to the proxy base when swap turns on under a live daemon, and
(c) a second registration pass over an already-rewritten resolver is idempotent
(no double-proxy) because it re-derives from providers config, not from the
current resolver value.

### RG1-M1 — modelNameMap Name-collision winner is provider-order, not config-order (MED)

33b0a06df's new direction handling:

```go
// generate.go:204-215
provIDs := make([]string, 0, len(providers.Providers))
for provID := range providers.Providers { provIDs = append(provIDs, provID) }
sort.Strings(provIDs)
for _, provID := range provIDs {
    ...
    id := modelID(p.Options.DefaultModel, provID, key)
    if def.Name != "" {
        names[def.Name] = id
        if id != def.Name { delete(names, id) }
    }
}
```

`modelID` derives `id` per (provider, key), but the map is keyed by `def.Name`
alone. Two providers that both declare `Name: "classifier"` with different keys
(`lfm-classifier`, `qwen-classifier`) leave exactly ONE entry:
`names["classifier"] = <lexicographically-last provider's id>`. The other
provider's wire name resolves to the WRONG key: its dispatches translate to the
winner's swap key, so teardown/idle target the wrong model on the proxy (and the
wrong provider's erase silently falls to `swapModelTargetLocked`'s legacy
first-registered order when the stolen key happens not to be registered for it).
The commit comment claims "a deterministic winner" — deterministic, yes; correct,
no. Bounded: only name-colliding configs, and llama-swap's own YAML routes by
generated id so serving still works — the damage is teardown/idle-targeting and
registry identity only. MED.

Pin that should exist: a Generate pin with two providers declaring the same
`Name` asserting either (a) an explicit warn + both ids preserved, or (b) the
winner chosen by models.json5/model-alias precedence (the config's own answer to
"which provider is THE classifier"), not sort order.

### RG1-M2 — H10 eviction is O(n²) under the teardown reader's lock (MED)

```go
// llamaswap_idle.go:574-576 (observeSwapDispatch, holding swapDispatchMu)
if over := len(m.swapDispatchSess) - swapDispatchRegistryCap; over > 0 {
    m.evictOldestSwapDispatchLocked(over)
}
```

`evictOldestSwapDispatchLocked` scans the whole map per evicted row. At steady
state (map full at 1024) EVERY new dispatch pair evicts 2 rows = 2 full scans =
~2048 comparisons under `swapDispatchMu` — the same mutex
`swapDispatchOtherSessions` (teardown refcount) and `swapDispatchEndpoint`
(Handles/erase route) hold. On a dispatch burst the erase path convoy-behind a
millisecond-scale scan; correctness is intact, latency is bounded-but-needless.
A heap or a periodic lazy sweep (the staleness window already runs per erase)
removes it. MED (perf-only, hot lock).

Pin that should exist: none strictly required for correctness; if kept, a
comment pinning "bounded per-insert work" or a benchmark budget would stop
regression to worse shapes.

### RG1-M3 — task-ID twin rows live forever and share one stamp (MED)

`observeSwapDispatch` inserts the SAME `b` (one `at`) under both the session id
and the task id ("the TASK id is the durable lineage"). Consequences on HEAD:

1. The task row is never end-fed and never refreshed, so it ages to stale in
   `ttl+grace+5m` — fine for the veto. But it still OCCUPIES registry capacity:
   under sustained dispatch churn the min-stamp eviction prefers exactly these
   never-refreshed rows first, i.e. the *dead* rows survive eviction longest
   only until cap pressure starts eating the oldest — at which point it eats
   them, ok — but in a mixed workload a long-lived planner task id keeps being
   re-dispatched (fresh `at`), making its task row effectively IMMORTAL and
   never stale: every erase veto check counts... no — the veto counts rows
   whose `sid != sessionID`; an immortal task row for a DIFFERENT session's
   task DOES count as a live other-session until it ages past the cutoff, and
   a re-dispatching task keeps it fresh forever → an erase on the shared
   endpoint can be vetoed indefinitely by another session's still-active task
   lineage. That is the same veto the fresh session row would produce, so it
   is *semantically consistent* — but the asymmetry (session ends, task row
   lives on and keeps vetoing) means the H10 staleness bound does NOT bound
   the veto for actively-recycling task ids: only task-store eviction would.
2. Each dispatch consumes TWO cap slots (H10's own comment admits "no fewer
   than two rows per dispatch"), so the effective session capacity is ~512,
   not 1024.

MED: wrong-but-bounded — the veto survives exactly as long as the other
session's task keeps dispatching, which is arguably correct refcounting; the
unbounded-growth claim of H10 is weakened to "bounded at 1024 rows, with ~half
the capacity consumed by lineage rows."

Pin that should exist: a pin asserting a session's task-id row is REMOVED (or
staleness-keyed independently) when the session is torn down, so a recycled
task id cannot outlive its session's veto.

### RG1-M4 — H1 `~` carve-out still lets `~user/...` bypass the plain-fence read check (MED)

```go
// fence.go:311
if resolveBase != "" && !filepath.IsAbs(path) && !strings.HasPrefix(path, "~") {
    path = filepath.Join(resolveBase, path)
}
...
abs, err := filepath.Abs(path)   // "~root/file" -> <process cwd>/~root/file
```

Nothing in `checkPath` resolves `~` against `$HOME` (verified: no
`os.UserHomeDir` in the file). So for a `~root/file` token in the plain
`CheckCommand` lane (shell.go guard → `fc.CheckCommand`), the judged path is
`<daemon cwd>/~root/file` — typically inside the configured fence root →
ALLOWED — while the executed shell (cmd.Dir = workDir) expands `~root` to
root's home and reads `/root/file`. The jail lanes are safe-by-accident (the
daemon-cwd path is outside the session root → refused), but the plain fence
lane's AllowRead posture is defeated by any `~user/...` token. Not introduced
by e624508af (the Abs-of-literal-`~` handling is legacy) — but H1 touched
exactly this decision line and its comment (RG1-L1) asserts a "$HOME refusal"
posture that does not exist, so the wave shipped a claim about a control the
code never had. MED on the plain lane; the jail lane (the agent loop's
production composeLoopFence path) is not exposed.

Pin that should exist: `CheckCommand("cat ~root/id_rsa", wd)` denied (or
resolved against $HOME semantics) on the plain lane; and a `~`-token pin in the
jail lane asserting the token is judged by $HOME expansion, not by the process
cwd, so the verdict is cwd-independent.

### RG1-L1 — the carve-out comment claims a nonexistent $HOME posture (LOW)

fence.go:306-310: "the shell expands it against $HOME ... (cat ~/.ssh/id_rsa
must keep refusing against $HOME, the legacy and correct posture)". The code
neither expands nor refuses against $HOME — it Abs-anchors the literal
`~/.ssh/...` against the process cwd. Whoever relies on the comment (e.g. a
future contributor removing the `HasPrefix` guard believing $HOME handling
exists elsewhere) inherits RG1-M4's bypass. Doc-drift; fix the comment and/or
add the $HOME resolution.

### RG1-L2 — m.mu → swapDispatchMu ordering is convention-only (LOW)

`swapDispatchOtherSessions` reads `SwapDispatchTTL` (m.mu) BEFORE
`swapDispatchMu` (llamaswap_idle.go:638-641); the writer nests the same order
("nested under m.mu here; no path takes swapDispatchMu and then m.mu"). The
invariant is documented at the writer but the new reader (H10) restates it in
neither comment nor test. A future reader taking swapDispatchMu → m.mu deadlocks
both erase paths. LOW (drift); the file-level lock-order comment plus a
regression pin would pin it.

### RG1-L3 — B12 re-validation ignores completion-only re-arms (LOW)

```go
// llamaswap_idle.go:451
if st, ok := m.swapIdle[d.endpointKey]; ok && st.lastRequest.After(d.claimedBaseline) {
```

A mid-sweep completion-only re-arm (`observeSwapCompletion` re-creating the
entry with lastRequest zero, lastCompletion=now) does not cancel the remaining
unloads. Benign: a completion means the request has already finished producing,
so erasing its KV afterwards harms nothing, and the re-created baseline protects
the NEXT episode. Noted so nobody "fixes" it by keying on `idleBaseline()` —
that WOULD be correct too, but the current narrower check is deliberate-shaped
without saying so.

## Highest-yield questions — verdicts

**(a) H10+B12 state machine.** No deadlock, no just-dispatched unload found.
- Staleness cutoff reads `b.at` under `swapDispatchMu` (swapDispatchOtherSessions,
  llamaswap_idle.go:641), with the TTL read taken under m.mu beforehand — same
  nesting order as the writer.
- Eviction cannot eat the current dispatch's rows: the cap check runs immediately
  after inserting the two newest-stamped rows, so the min-stamp scan's victims
  are always older rows.
- Trace: dispatch (registry rows stamped now; idle lastRequest=now) → teardown
  refcount sees the fresh row and vetoes (correct) → after ttl+grace+5m the row
  stops vetoing (B12's claimed-baseline compare is m.mu and unaffected) →
  scanSwapIdle claims + re-validates + POSTs. A just-dispatched model is never
  unloaded: a new dispatch both refreshes the veto row AND (via B12) cancels any
  in-sweep sweep whose claimed baseline it postdates. The residual (RG1-M3) is
  the actively-recycling task-id row, which keeps vetoing exactly as long as the
  other session keeps dispatching — consistent with refcount semantics, bounded
  by task activity, not by the wall clock.
- One real interplay wart: eviction (cap) and staleness (cutoff) can remove a
  vetoing row the B-12 re-validation never consults — but B-12 re-validation
  gates the IDLE sweep, not the erase, so the two mechanisms never contradict:
  the erase wants rows GONE, the sweep wants lastRequest fresh. No sequence
  found where an in-flight model is unloaded or a dead one held forever.

**(b) W2 deferred fire.** Refuted on both horns. (i) No nesting: the three entry
points never call each other except `ChatWithDeltaCallback`'s `onDelta == nil`
fallback → `c.Chat` — and that fallback returns BEFORE the outer stamps
`swapCfg/swapOpts`, so the outer defer fires a nil/no-op and the inner frame
fires the real completion exactly once (different stack frames, separate
`sync.Once` values). `ChatWithProgress` and `ChatWithDeltaCallback` contain no
calls to each other or to `Chat` beyond that one guarded fallback. (ii) Identity:
per PM rotation attempt, the dispatch feed fires pre-Chat with THAT entry's
Config (provider_manager.go:718-729), and the completion fires from the serving
entry's own client with its own cfg/BaseURL — the provider that ACTUALLY served,
matching what the dispatch registered for the successful attempt. Failed
attempts leave their own dispatch row (deliberate: dispatch-time registry, per
internal/llm/AGENTS.md); the completion the registry ignores by design.
`fireSwapCompletion` reads `c.config.BaseURL` — the serving client's own URL —
not a stale caller URL.

**(c) W3 noWarmSwapFeed.** Refuted. The flag is stamped on `callerOpts` inside
`dispatchWarm` (warm.go:212-219) and read by `buildChatRequest`'s feed site on
the SAME `chatOptions` the builder constructs and mutates — there is no copy
step between stamp and read. The other `&chatOptions{}` constructions
(provider_manager.go probes at :224/:322/:356/:1421/:1544, anthropic.go:383/:638,
codex.go:392, codex_sse.go:339) never reach `Client.buildChatRequest`, and warm
is the only Warm implementation that serializes through the shared builder
(`sendWarmRequest` consumes the built payload; PM.Warm/context-firewall forward
opts unchanged to `Client.Warm`). A warm cannot fire either feed (completion
never fires: the warm lane never returns through a chat entry point).

**(d) H1 resolveBase threading.** Every `checkPath` caller passes the right base:
fence.go:206 (CheckPath → ""), :261 (CheckPathJailed → ""), :446 (workDir check
→ ""), :482/:501 (redirect targets → workDir), :526 (read tokens → workDir).
Both jailed (`CheckCommandJailed` via jailedFenceStage.CheckCommand,
fence_stage.go:109-114) and plain (`CheckCommand`) lanes share `checkCommand`,
so the threading is uniform. The union/session decisive ruling is untouched
(fence_stage.go:594-605). The `~` carve-out is defeated on the plain lane by
`~user/...` (RG1-M4) but NOT by env expansion (`$HOME/...` is not path-like per
extractPathFromToken and is skipped entirely — pre-existing, unchanged by H1;
listed as an observation, not a regression). The M3/KV-179 sibling pins still
assert what their names claim: `TestExecutor_CommandScanTraversalStillDenied`
now runs from a deep cwd and proves the traversal is judged in path position
(non-vacuous), and the new `TestExecutor_CommandScanRelativeInJailAllowed`
proves the over-block fix with the process cwd outside the jail.

**(e) H13 SIGHUP.** Answered: no double-proxy today (boot-only rewrite), but
reload never rewrites and never reverts, and the original baseURL survives
nowhere — the disable-reload stranding is live (RG1-H1).

## Refuted (suspected, checked, clean)

- **05558ee2b** — hook-count label renumbering across 4 docs/CI files only; no
  production hunk. The `c64c31736` claim that `llamaswapCfgByKey` has no
  production readers checks out: the only reads are `llamaswapRuntimeConfig`
  (test seam). The relocated comment now lives beside `generate.go:277`'s error,
  which is where the no-`--port` classification actually happens — accurate.
- **6ce9a7190** — e2e/suites/llama-swap/hybrid_test.go only (assertion window
  fix); no production hunk.
- **5d9139f0f** — test-only retime of `llamaswap_idle_completion_test.go`; the
  new cumulative-second timeline is internally consistent (old-code unload
  moment +4.0s vs assert-at +6.0s vs refreshed due +7.5s; settle past the
  second episode at ~+12.5s). No production hunk.
- **0d7d07e07 (D-10) vs daemon AGENTS.md spawn rules** — compliant. The remap
  happens in `normalizeHaruEngineConfig` (config admission), before any spawn;
  the daemon's no-spawn-into-served-endpoint guard (`RuntimeProcess.Start`
  probe) is untouched and remains the second line of defense. The new guard
  `lo <= 8091 && 8091 < hi` covers slot ports `BasePort+slot` (haru_engine.go:369
  confirmed) for every fixture shape, exact-8091 keeps the CH1 8100 remap, and a
  clear range is untouched. Defaults resolve BEFORE the range check so a
  zero-MaxInstances config is judged on the resolved width. `8091` is the frozen
  `RumbleLoopbackAddr` (config/schema.go:5949), so the forbidden-port premise
  holds.
- **W2 double-fire on the success path** — the inline sites were deleted, not
  commented; the deferred closure is the only fire site (verified across all
  three entry points; the factory-vs-wrapper defer trap is avoided correctly at
  all three sites).
- **H9 direction vs. consumers** — the only producer consumer is
  `SetSwapModelNames` (daemon registration, registration.go:223) feeding
  `observeSwapDispatch`'s name→key lookup; the lookup, the registry, teardown
  targeting and the idle driver all key on the swap KEY. The new
  name→key direction matches; identity entries for unnamed models preserved;
  the seeded `names[id]=id` entries are correctly deleted when a Name replaces
  them (no stale identity shadow).

## Files read

- internal/llm/AGENTS.md, internal/daemon/AGENTS.md, internal/agent/AGENTS.md (context), internal/voice/AGENTS.md (via D-10 trace)
- internal/llm/llamaswap_idle.go (full region 60-720), llamaswap/generate.go,
  internal/llm/client.go (feed sites, entry points, chatOptions, swapCompletionOnce,
  fireSwapCompletion), internal/llm/warm.go, internal/llm/resolver.go
  (RewriteProviderBaseURL), internal/llm/provider_manager.go (dispatch feed,
  rotation), internal/llm/provider_manager_warm.go, internal/llm/context_firewall.go (Warm),
  internal/llm/teardown.go (adapter/refcount/erase), internal/llm/teardown_llamaswap.go
  (eraseSwap/swapModelTargetLocked), internal/llm/runtime_manager.go (fields)
- internal/daemon/daemon.go (reloadConfig), internal/daemon/llamaswap_registration.go
  (registration, rewrite, regen, SetSwapModelNames call), internal/daemon/components.go
  (feed wiring, teardown adapters, endpoint fallback)
- internal/security/fence.go (checkPath/checkCommand/extractPathFromToken/tokenize),
  internal/security/engine.go (fence arm), internal/agent/fence_stage.go,
  internal/agent/executor.go (working_dir injection), internal/tools/builtin/shell.go /
  tool_job_start.go / tool_schedule_create.go (CheckCommand callers)
- internal/voicechild/providers/haru_engine.go, internal/config/schema.go (8091/defaults)
- full diffs of all 10 commits incl. their test files

## Files NOT read (out of RG1 lane; flagged for RG2/RG3)

- internal/daemon/voice_*.go, internal/voice/** (haru duck/pacer commits 3f6cf1b36,
  468787eb5, 8da2a9df4 — RG-voice's lane; only D-10's haru_engine.go read here)
- internal/tui, ui/flutter_ui (haru status surface commits)
- internal/metrics/store.go migrations, e2e/suites/** beyond the two read
- internal/session/**, internal/comm/**
- The remaining ~60 wave commits outside my assigned set (enumerated; not diffed)

## Environment note

`GOTOOLCHAIN=auto` exported for every go invocation, per the wave context. Repo
was left untouched (no stash/checkout/reset/commit); the only write is this report.
