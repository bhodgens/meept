# Bughunt auditor F: sibling WIP forensics + docs/truth + provenance

READ-ONLY. Nothing was fixed, stashed, checked out, or committed. The only
file written is this report.

## 1. Header

- Repo: /Users/caimlas/git/meept, branch main, HEAD `3ebbc467e` (full
  `3ebbc467efaaa40271fe7daf66e49ecb9f242052`).
- Gap under docs/truth review: `4d1bcf6eb..3ebbc467e` = 50 non-merge + 2
  merge commits (2026-11-28 23:19 -> 2026-11-30 23:30 MST). All 50 are
  ancestors of HEAD (`git merge-base --is-ancestor` x50, 0 missing).
- WIP under forensic review: 5 modified + 2 untracked files (see 1.1).

Commands and exit codes (run in the working tree unless noted):

| # | Command | Exit | Note |
|---|---------|------|------|
| 1 | `git status --short` / `git diff HEAD --stat` | 0 | 5 M, 2 ??; 273 insertions, 9 deletions |
| 2 | `go build ./internal/llm/ ./internal/daemon/` | 0 | WIP compiles |
| 3 | `go vet ./internal/llm/ ./internal/daemon/` | 0 | clean |
| 4 | `go test -count=1 -v ./internal/llm/ -run 'SwapIdle\|Completion\|Diag'` | **1** | 13 PASS, **1 FAIL** (`TestSwapIdleCompletionRefreshesBaseline`) |
| 5 | `go test -count=1 -p 2 ./internal/config/ ./internal/tui/ ./internal/voice/... ./internal/voicechild/...` (no filter) | 0 | 10/10 packages ok (haru unit gates GREEN) |
| 6 | `go test -count=1 -tags e2e ./internal/voicechild/ -run 'TestE2EHaru\|TestE2ECascadeNoHaru\|TestHaruLeg'` | **1** | 8 PASS, **1 FAIL** (`TestHaruLegSessionErrorReleasesLease`) |
| 6b | same, isolated, on a clean `git archive HEAD` snapshot, x3 | 1,1,1 | deterministic at committed HEAD; not WIP-caused |
| 7 | `python3 scripts/gen-connectivity-graph.py --check` (working tree) | **1** | stale: every diff is `components.go` line +18 |
| 7b | same on `git archive HEAD` snapshot | **0** | up to date at committed HEAD |
| 8 | `make docs-check` (gomarkdoc) | **2** | `STALE: config.md` (committed drift) |
| 9 | `bash .githooks/pre-commit-ascii docs/workflows/haru-audio-paths.html` | 0 | but scanned 0 files (hook arg-mode bug, see Refuted) |
| 10 | explicit CJK/Hangul/fullwidth regex scan of the diagram (execute_code) | n/a | 0 hits; non-ASCII set = {middle dot, em-dash, right arrow} only |

A `-race` run of command 4 was launched but its process died at the subagent
session boundary before writing a log; no race verdict is claimed. The lock
analysis in 2.3 is by source read.

HEAD moved during the audit: `20a9ce7fb docs(voice): add haru audio-path
diagram v2 + plan cache-local hold leaf` landed on top of `3ebbc467e` before
this report closed. It is docs-only, touches none of the files verified
below, and every SHA checked here is still an ancestor of `20a9ce7fb`; all
verdicts are stated against `3ebbc467e` as scoped and remain valid. A
sibling is implementing the voice-opening-prewarm plan in
`.hermes/worktrees/voice-opening-prewarm` (its `go test` processes were
observed running; not this auditor's).

### 1.1 WIP inventory (working tree)

Modified: `.hermes/audits/2026-11-29-sandbagging-audit.md` (+11/-?),
`internal/daemon/components.go` (+18), `internal/llm/client.go` (+99),
`internal/llm/llamaswap_idle.go` (+112/-?), `internal/llm/provider_manager.go`
(+42). Untracked: `internal/llm/llamaswap_idle_completion_test.go` (220
lines, `package llm_test`), `internal/llm/zz_diag_swapidle_test.go` (64
lines, `package llm`).

## 2. Part 1 - uncommitted sibling WIP

### 2.1 What the production hunks add (one paragraph)

A llama-swap COMPLETION feed, twin to the existing dispatch feed. The
`Client` gains a `swapCompletion` callback field plus `fireSwapCompletion`
(called from the success and exhaustion returns of `Chat`,
`ChatWithProgress`, `ChatWithDeltaCallback`) and `SetSwapCompletionFeed`;
`ProviderManager` gains `swapCompletion`, `swapCompletionFeed()`, and
`SetSwapCompletionFeed` (which fans the callback onto every `*Client`
chatter); `RuntimeManager` gains `observeSwapCompletion` / exported
`ObserveSwapCompletion`, a `lastCompletion` stamp on `swapIdleState`, and a
new `idleBaseline()` = max(lastRequest, lastCompletion) + `swapCompletionGrace`
(2s) that `scanSwapIdle` now uses instead of wall-clock since dispatch. The
daemon (`components.go`) wires both the ProviderManager path and the
single-client fallback to `cm.ObserveSwapCompletion`. Net effect: a request
that outlives the TTL no longer has its model unloaded mid-flight by MEEPT's
own idle driver, because completion refreshes the baseline; a completion
that lands after the episode was consumed re-creates the entry.

### 2.2 Compile / vet / test verdicts

- Compiles against HEAD: YES (`go build` exit 0).
- `go vet`: clean (exit 0).
- New tests: **NOT green.** `TestSwapIdleCompletionRefreshesBaseline` (the
  headline pin (a), `llamaswap_idle_completion_test.go:134-156`) fails
  deterministically: `completion-refreshed endpoint unloaded 2 time(s)
  ([/api/models/unload/model-a /api/models/unload/model-b] | timeline
  [unload at +8.004s ...])`. The other 3 new pins pass
  (`DispatchOnlyStillUnloads` 4.03s, `CompletionThenDispatchReArms` 6.03s,
  `CompletionNonSwapEndpointNoOp` 1.50s); the diag test passes (8.52s, it
  asserts nothing).

### 2.3 Lock-ordering check against prior L2 (split-lock race, same file)

`observeSwapCompletion` (`llamaswap_idle.go:263-307`) takes ONLY `m.mu` and
never touches `swapDispatchMu`. It calls only `endpointByBaseURL`,
`swapDispatchTTLLocked` (which takes the package-global `swapEndpointsMu`
under `m.mu`, same as the dispatch twin and `SwapDispatchTTL`), and
`armSwapIdleLocked` (spawns a goroutine under `m.mu`, same as the dispatch
twin). The invariant "m.mu -> swapDispatchMu, never the reverse"
(`:221-223`, `:565-567`) is preserved. The completion feed does not
re-introduce L2. No I/O under `m.mu` in the new code (the unload POSTs stay
after `m.mu.Unlock()` in `scanSwapIdle`). No goroutine leak:
`armSwapIdleLocked` is idempotent via `swapIdleStop != nil`.

### 2.4 WIP findings (working-tree line numbers; ALL 'uncommitted')

| ID | SEV | file:line (working tree) | finding |
|----|-----|--------------------------|---------|
| WIP-1 | **HIGH** | `internal/llm/llamaswap_idle_completion_test.go:145-155` | The headline pin is RED at the working tree and is **miswritten, not the code**: dispatch t=0, completion t=3.5s, grace 2s, ttl 2s means the documented design makes the unload DUE at t=7.5s (first 1s tick -> 7.5-8.0s; observed +8.004s). The test then sleeps to t=8.0s and asserts `unloadCount()==0`. The comment at :148-151 even says "wait past BOTH the old-code unload moment AND the new baseline: zero POSTs is the pin" - waiting past the new baseline is precisely when the unload must fire. The assertion is unsatisfiable under the design it documents. Correct shape: assert 0 unloads at ~t=6.5s (past the old 4.0s dispatch-only moment, before the 7.5s completion baseline), then assert exactly 1 unload after ~t=9s. This is why the sibling has `zz_diag_swapidle_test.go` open (its timeline log shows `would-fire=false` at t+5..7, `true` at t+8..9, i.e. the design working). Do NOT commit the test as-is; it will fail CI. |
| WIP-2 | MED | `internal/llm/client.go:1142-1161, 1194, 1227, 1230, 1254, 1261` (Chat); `1456, 1462, 1474, 1495, 1525, 1529, 1553, 1561` (ChatWithProgress); `3304, 3314, 3323, 3354, 3380, 3404, 3422, 3430` (ChatWithDeltaCallback) | "Fired ONCE per request, success OR error" (comment `client.go:2700-2703`) is false: the completion fires only on the success return and the final `allFailed`/`streamFailed` exhaustion returns (`:1302, :1315, :1612, :1622, :3288, :3439`). 24 early error returns never fire it: refusal, quota, ctx-overflow, empty-completion exhaustion, throttle escalation (`ThrottleBackoffError`), ctx cancellation, fatal/unclassifiable, and every streaming mid-stream abort. For those requests the baseline stays dispatch-only (ttl+grace) - exactly the class of request (a hung or cancelled stream) most likely to outlive the TTL, so the feature does not cover its own motivating case. Either fire at every return via `defer`, or downgrade the comment to "success or exhaustion". |
| WIP-3 | MED | `internal/llm/client.go:889-897` (dispatch fire inside `buildChatRequest`) + `internal/llm/warm.go:217` | `Warm` calls `buildChatRequest`, which fires the DISPATCH feed (comment `:921` admits "this builder runs on dispatch and on warm"). Warm never fires completion (by design). So every context-warm DISPATCH-ARMS the idle driver with a dispatch-only baseline, i.e. a warm can schedule an unload of a model that was never actually requested, ttl+grace later. This violates the Warm contract "Zero side effects ... participates in NONE of: ..." (`internal/llm/AGENTS.md` R8) - the dispatch twin already leaks this way pre-WIP, but the WIP's completion design makes the asymmetry consequential (dispatch-only = unload-eligible). Gate the dispatch fire on `chatOpts` carrying a no-warm marker, or have `Warm` build via a path that skips the feed. |
| WIP-4 | LOW | `internal/llm/client.go:2724-2746` | `fireSwapCompletionFromAttempt` has ZERO callers (grep across `internal/`). Its own comment says "Currently unplaced". Dead seam; `go vet` will not flag it, `staticcheck` U1000 may. Delete or wire. |
| WIP-5 | LOW | `internal/llm/provider_manager.go:280-292` | `swapCompletionFeed()` has ZERO callers. `SetSwapCompletionFeed`'s doc (`:314-321`) says it "retains [the callback] for rotation-loop completion sites" - no such site exists. The rotation loop calls `entry.Chatter.Chat(...)` so the Client fires it anyway; the retained field + getter are dead. Dead seam. |
| WIP-6 | LOW | `internal/llm/llamaswap_idle.go:289-293` | `_ = modelID` with a 5-line comment explaining the name->key translation is "mirrored" but not performed. The idle state is per-endpoint so this is harmless, but the comment claims a posture the code does not have. Trim the comment to "per-endpoint; model id unused". |
| WIP-7 | LOW | `internal/llm/llamaswap_idle.go:63, 84-90` | Behavioral change not called out as such: `swapCompletionGrace` is added to the DISPATCH-ONLY baseline too (max() + grace), so every dispatch-only episode now unloads at ttl+2s instead of ttl. `TestSwapIdleDispatchOnlyStillUnloads` documents this as "the documented design shape" but no operator-facing doc (`docs/workflows/llama-swap.md`) mentions a +2s grace. Bounded; flag for the doc update. |
| WIP-8 | LOW | `internal/llm/zz_diag_swapidle_test.go` (whole file) | **Diagnostic scratch file - must NOT be committed.** Self-labelled "Diagnostic (temp)" (`:8`), pokes `mgr.swapIdle` under `mgr.mu` directly (`:30-46`), asserts nothing, burns 8.5s of wall clock in `go test`. The `zz_` prefix is a tell. Name it in the sibling's commit plan as excluded. |
| WIP-9 | LOW (collision) | `internal/daemon/components.go:2077-2085, 2147-2155` | The +18 lines here shift every `components.go` line number in `docs/generated/bus-topology.{json,md}` by 18. `gen-connectivity-graph.py --check` is GREEN at committed HEAD (exit 0) and RED in the working tree (exit 1) purely because of this hunk. If the WIP commits without `python3 scripts/gen-connectivity-graph.py`, CI's `generated-artifacts` job goes red. |

### 2.5 Defect classes checked and NOT found

- typed-nil: n/a (no interface assignment; `*Client` type assertions use the two-value form at `provider_manager.go:330`).
- nil-guard on new `Set*`: both `SetSwapCompletionFeed` (Client `:2735-2737`, PM `:322-324`) guard `nil` receiver and `nil` callback. OK.
- two-value map assertions: `m.swapIdle[endpointKey]` reads use `, exists` / `, ok` (`llamaswap_idle.go:207, 297`). OK. `entry.Chatter.(*Client)` two-value. OK.
- ignored errors: none new (feeds are void by contract).
- ctx not honored: the feed is synchronous and lock-bounded; no ctx involved. OK.
- I/O under mutex: none (POSTs remain outside `m.mu`). OK.

### 2.6 Production caller for the daemon hunk?

YES. `components.go:2077` wires `pm.SetSwapCompletionFeed` (ProviderManager topology) and `:2147` wires `c.LLMClient.SetSwapCompletionFeed` (single-client fallback); both reach `RuntimeManager.ObserveSwapCompletion` (`llamaswap_idle.go:437`), which reaches `observeSwapCompletion`. The chain is live end to end: `Client.fireSwapCompletion` -> daemon closure -> `ObserveSwapCompletion` -> `observeSwapCompletion`. (The dead seams are WIP-4 and WIP-5, not the daemon wiring.)

### 2.7 Overlap with gap commits

Textual: none pending. Both gap commits that touch WIP files are already
ancestors of HEAD: `ac2b4935b` (llamaswap_idle.go +54, issue #202 name->key
translation - the WIP's `observeSwapCompletion` sits directly after that
hunk and compiles against it) and `9d37f68fc` (components.go
`llamaSwapSpawnCommand` region at the old :2148; the WIP hunk is at :2074 and
:2135 in the current file, no shared lines). The WIP has effectively rebased
past both. Semantic collision: WIP-9 (generated topology line shift).

## 3. Part 2 - docs/truth in 4d1bcf6eb..3ebbc467e

| doc commit | claim | verdict | evidence |
|------------|-------|---------|----------|
| 344552543 | haru tracking table: ALL 8 children COMPLETE; every row names a commit | **DRIFT (MED)** | All 8 commits (06db00fc9, a65561989, 309587107, 01d01704c, 2c2884345, dd72e04f2, 23972c594, edec4b512) are ancestors of HEAD - VERIFIED. Non-e2e haru gates GREEN at HEAD (10/10 pkgs, cmd 5) - VERIFIED. BUT the e2e-tagged gate `TestHaruLegSessionErrorReleasesLease` (`internal/voicechild/haru_leg_lifecycle_test.go`, the leaf-04 row's "ALL CH5 gates GREEN" + "AdapterDialogue drain pin" scope) is **RED at committed HEAD**, deterministically (3/3 on a clean `git archive HEAD`): `haru_leg_lifecycle_test.go:117: condition not met within 5s: error-path release`. The log shows the leg attached, duck cap re-engaged, resumed, duck ended - but the session-error path never released the lease within 5s. A COMPLETE/green claim with a RED gate = MED truth drift. Note: this test only runs under `-tags e2e`, so `go test ./...` and the plain `make test` never see it; it runs under `make e2e-fast` / the pre-push gate. |
| 3ebbc467e | hierarchical plan for cached opening audio + inbound answer hold | VERIFIED (plan-only) | Commit body: "No code changes." All 13 files under `docs/plans/20261130-voice-opening-prewarm/`. `master.md:325-336` is a dispatch table with no status column; no "COMPLETE"/"landed" claims. Nothing claimed as shipped. |
| edec4b512 | `docs/workflows/haru-leg.md` runbook | VERIFIED | Config keys: all 11 `VoiceHaruConfig` json tags (`enabled binary_path model_path voice_ref base_port max_instances temperature max_seconds max_duck_frames inject_mode card`) and all 5 `HaruCardConfig` tags exist at `internal/config/schema.go` (types near :6431/:6932). Defaults match: `DefaultHaruBasePort=8100` (:6474), `MaxInstances=1` (:6476), `Temperature=0.6` (:6478), `MaxSeconds=600` (:6480), `MaxDuckFrames=130` (:6482), `CardLanguage="en"` (:6486). `employee_leg[].haru` tri-state `*bool` at :6932. Event kinds `haru_leg_attached ... haru_pool_unavailable` match `internal/tui/haru_status.go:50-56` byte-for-byte; UI lines are lowercase (`haru_status.go:62-66`, e.g. "haru: leg attached"). `voiceEventLine` exists in `ui/flutter_ui/lib/services/voice_service.dart:551`. `RumbleLoopbackAddr`/`127.0.0.1:8091` (`haru-leg.md:209-210`) matches `schema.go:5948`; `stt_provider: "rumble"` derivation at :5927/:6285. Speak floor "<= 0.15" (`haru-leg.md:137`) matches `haru_engine.go:204`. Paths `cmd/meept-voice`, `internal/voicechild/haru_leg.go`, `scripts/haru_spike/BUILD.md`, `run_server.sh`, `02-answers.md`, `measures-00.md`, `findings.md` all exist (`ls scripts/haru_spike/`). `speech serve <model>` matches `haru_engine_proc.go:50`. |
| 988175818 | `binary_path` tilde rule: "~/.meept/... rides MEEPT_HOME, other ~ rides $HOME; expanded at registration; exec'd with no shell" | VERIFIED | `internal/daemon/llamaswap_registration.go:102`: `bin := pathutil.ExpandMeeptPath(swap.ResolvedBinaryPath())` inside `llamaSwapSpawnCommand` (registration layer, same layer the doc names). `internal/pathutil/expand.go:58-73` implements exactly the documented rule. No shell: `internal/llm/supervisor.go:320` `exec.Command(opts.Argv[0], ...)`. Env note: `supervisor.go:572` `append(os.Environ(), ...)` so a `/usr/bin/env` prefix inherits - matches the doc. |
| 3f3d07367 | 8091 collision: "haru leg now defaults base_port to 8100 and remaps 8091 at pool construction" | VERIFIED (but see f19cb87c4 row for the regen it skipped) | `schema.go:6474 DefaultHaruBasePort = 8100`; `internal/voicechild/providers/haru_engine.go:190` `slog.Warn("haru engine pool: base_port 8091 is RumbleLoopbackAddr; remapping to the default"`. Constant stays frozen at `schema.go:5948`. Resolution text matches code. |
| dbf7c17ce | failure-drops-sticky: `ProviderManager.forgetSessionEndpoint` calls `Resolver.ForgetSessionEndpointIf` (compare-and-forget) on a failed attempt against the REMEMBERED endpoint | **VERIFIED** | `provider_manager.go:360-382` exists, guards nil entry/config/resolver, called from 4 rotation failure sites (:839 auth, :863, :1100, :1387). `resolver.go:1236-1247`: locks `r.mu`, compares `r.sessionEndpoints[sessionID] == endpointKey`, then `rememberSessionEndpointLocked(sessionID, "")` which `delete`s (`:1171-1173`). The doc is TRUE; no stick-through-failure path survives. |
| f19cb87c4 | generated docs refreshed for green CI | DRIFT (LOW, committed) | `python3 scripts/gen-connectivity-graph.py --check` is GREEN at committed HEAD (exit 0). `make docs-check` is **RED at HEAD** (exit 2): `STALE: config.md` - because 3f3d07367 added a 7-line doc comment on `RumbleLoopbackAddr` (`schema.go:5937-5947`) without running `mage docsGenerate`. The drift was introduced by the docs commit after f19cb87c4, not by f19cb87c4 itself. One regen commit fixes it. |
| ccfc7e04f + ceb02bf7c | haru audio-path diagrams (`docs/workflows/haru-audio-paths.html`) | VERIFIED | Secret/path scan (`/Users/`, `/home/`, IPv4, `token`, `key=`, `secret`, `password`, `api_key`, `Authorization`): 0 hits in the 15,820-byte file. ASCII gate: 0 CJK/Hangul/fullwidth code points; the only non-ASCII characters are U+00B7 (middle dot), U+2014 (em-dash), U+2192 (right arrow) - all three explicitly allowed by `.githooks/pre-commit-ascii:16-19`. Passes. |

## 4. Part 3 - provenance (model attribution by evidence)

Method: `~/.hermes/state.db` (19.6 GB, opened `mode=ro` + `PRAGMA query_only`),
`messages_fts MATCH "<sha>"` joined to `sessions.model`/`billing_provider`,
time-boxed to [commit -120s, commit +30min] so later inspector sessions
(including THIS audit wave's parent `20261201_003046` and its subagents,
which mention every SHA) are excluded. Tiers: **SHA-stamped** = a `role=tool`
message carrying `git commit` output (`[main <sha>]` + file stats /
"All pre-commit checks passed"); **SHA-stamped (self-report)** = the
assistant's own message naming the SHA within the window ("committed ... at
commit `<sha>`"); **topic-inferred** = SHA appears only in a tool read
(`git log`, branch table, patch of the tracking doc). Git metadata: single
identity `e2e <e2e@example.invalid>` on all 50, 0 Co-authored-by/Generated-by
trailers, the 1 git note is on `15c8be85b` (pre-window) - no provenance in
metadata, as the method predicts. Cross-check `~/.hermes/logs/agent.log*`:
retention starts 2026-11-29 20:47; it corroborates `upstage/solar-mini4:free
provider=nous` (x33, session 20261129_095545) and `deepseek-v4.1-flash
provider=custom` (x159, session 20261130_225429); older sessions rotated out.
Zero commits had conflicting model candidates in-window.

| sha | subject (60) | model/provider | evidence |
|-----|--------------|---------------|----------|
| 3ebbc467e | docs(plans): hierarchical plan for cached opening audio + in | deepseek-v4.1-flash / custom | SHA-stamped (self-report) |
| ccfc7e04f | docs(voice): haru audio-path diagram v2 - real SVG arrows con | upstage/solar-mini4:free / nous | topic-inferred |
| ceb02bf7c | docs(voice): haru audio-path diagram - interactive web UML with | glm-5.3-flash / zai | topic-inferred |
| 292598f7e | fix(voice): implement token-level first-sentence retraction in | upstage/solar-mini4:free / nous | SHA-stamped (self-report) |
| 7f4b24443 | fix(voice): reject symlinked recording inputs in file-mode mic | upstage/solar-mini4:free / nous | SHA-stamped (self-report) |
| 3f3d07367 | docs(config): document the 8091 port-collision resolution on R | glm-5.3-flash / zai | topic-inferred |
| 0391f147a | fix(voice): warn at haru pool construction when temperature sit | glm-5.3-flash / zai | topic-inferred |
| 75b2a74ef | fix(voice): refuse to overwrite recording paths that are symlink | upstage/solar-mini4:free / nous | SHA-stamped |
| ac2b4935b | fix(llamaswap): teardown erase targets the dispatched model (iss | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 611152ba8 | feat(voice): haru socrates engine shim + launcher + live pool/di | glm-5.3-flash / zai | SHA-stamped (self-report) |
| dbf7c17ce | docs(llm): ratify failure-drops-sticky ruling (issue #203) - s | glm-5.3-flash / zai | SHA-stamped (self-report) |
| e794c281f | feat(voice): haru socrates protocol shim + live dial test | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 988175818 | docs(llamaswap): binary_path tilde-expansion rule + hybrid sidecar | glm-5.3-flash / zai | topic-inferred |
| 55ec6edfb | fix(llamaswap): unify swap orphan-sweep pid-file path via injecte | glm-5.3-flash / zai | topic-inferred |
| 3e19a7595 | refactor(llamaswap): export ModelIDFor + Generated.Cmds; F-D8 gate | glm-5.3-flash / zai | topic-inferred |
| 344552543 | docs(plans): haru voice leg - ALL 8 children COMPLETE; integratio | glm-5.3-flash / zai | topic-inferred |
| edec4b512 | feat(voice): haru leg TUI/GUI status parity + docs (leaf 06; har | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 031ca9bec | docs(plans): haru voice leg - group C leaves 04/05 REVIEWED; le | glm-5.3-flash / zai | SHA-stamped (self-report) |
| dd72e04f2 | feat(voice): haru child leg + cmd mount (leaf 04, CH5; O1-style a | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 23972c594 | feat(voice): haru daemon keys emission (leaf 05, CH5; admission tr | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 7c664d4d8 | fix(ci): close llama-swap teardown and omni barge-in fixture races | upstage/solar-mini4:free / nous | topic-inferred |
| 38cbbe2e3 | fix(ci): platform-invariant deny pin and self-contained prodsink fi | tencent/hy4-flash:free / nous | SHA-stamped (self-report) |
| 32fad038f | test(hooks): update gates self-test for 23-hook chain | upstage/solar-mini4:free / nous | SHA-stamped |
| 79e353e4d | test(e2e): add llama-swap hybrid mode scenario fixture | upstage/solar-mini4:free / nous | SHA-stamped |
| e09615e1c | fix(voice-omni): S4 barge-in driver and S6 dual-boot ring race for | tencent/hy4-flash:free / nous | SHA-stamped |
| 54b5a48a0 | docs(plans): haru voice leg - group B leaves 01/02/03 REVIEWED | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 2c2884345 | feat(voice): haru engine pool (leaf 03, CH4; lease exclusivity, sp | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 01d01704c | feat(voice): haru duplex adapter + registry (leaf 02, CH3; EventRe | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 309587107 | feat(voice): haru config schema + keys selectors (leaf 01, CH1/CH2 | glm-5.3-flash / zai | SHA-stamped (self-report) |
| d5d25a9b9 | docs(plans): haru voice leg gate - 00T+01T TESTS_VALIDATED; group B | glm-5.3-flash / zai | SHA-stamped (self-report) |
| a65561989 | test(voice): haru leg e2e gate - CA-faithful fake server + pool fak | glm-5.3-flash / zai | SHA-stamped (self-report) |
| ce2a96f4b | test(e2e): register llama-swap hybrid mode scenario in manifest | upstage/solar-mini4:free / nous | SHA-stamped |
| a161e7d96 | fix(llamaswap): hybrid sidecar direct endpoint actually spawns and s | tencent/hy4-flash:free / nous | SHA-stamped |
| 06db00fc9 | test(voice): haru leg gate tests - config schema + keys selectors | glm-5.3-flash / zai | SHA-stamped (self-report) |
| c88d30951 | docs(plans): hierarchical tree for haru voice leg - omni-parity dup | glm-5.3-flash / zai | SHA-stamped (self-report) |
| a0f07bc3a | chore(ci): clear staticcheck findings for green CI | tencent/hy4-flash:free / nous | SHA-stamped |
| f19cb87c4 | chore(ci): refresh generated docs and gofmt for green CI | upstage/solar-mini4:free / nous | SHA-stamped |
| b0624228c | docs(audit): record remaining-items fix wave disposition | upstage/solar-mini4:free / nous | SHA-stamped |
| 9d37f68fc | feat(llamaswap): hybrid mode - unroutable sidecar providers keep d | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 65812d702 | docs(plans): voice-omni-leg tracking final - post-merge streaming- | glm-5.3-flash / zai | SHA-stamped |
| 624d9d372 | fix(voice): omni director lane survives the streaming-say path (st | glm-5.3-flash / zai | topic-inferred |
| 34726d42f | docs(spike): Q-D blocker closed (real owner voice both sides, 10 A | glm-5.3-flash / zai | topic-inferred |
| c718efe48 | docs(spike): implementation record - tree COMPLETE, verdict HOLD ( | glm-5.3-flash / zai | topic-inferred |
| bdc4f0876 | docs(spike): leaf 03 artifacts - Q-C PASS (p50 847/899ms vs 2.5s | glm-5.3-flash / zai | topic-inferred |
| 8eebd0144 | docs(spike): leaf 02 REVIEWED - Q-A.2/Q-A.3/Q-B validated; leaf 03 | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 4a287b500 | docs(spike): leaf 02 artifacts - Q-A/Q-B answered (33 live sessions | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 5e70aa767 | docs(spike): leaf 01 REVIEWED - Q-A.1 validated; leaf 02 unblocked | glm-5.3-flash / zai | topic-inferred |
| 3c45efdc4 | docs(spike): leaf 01 artifacts (live CC traces, observability bridg | tencent/hy4-flash:free / nous | topic-inferred |
| 698bd37be | docs(spike): leaf 00 REVIEWED (Q-E GO verified, artifacts in 8d84b | glm-5.3-flash / zai | SHA-stamped (self-report) |
| 8d84b3695 | docs(spike): leaf 00 artifacts - Q-E feasibility GO (F16 133.3ms p | glm-5.3-flash / zai | SHA-stamped |

### Cluster summary

| cluster | model / provider | commits | evidence | sessions |
|---------|------------------|---------|----------|----------|
| haru voice leg (tree, gate tests, leaves 01-06, spike leaves 00-03, socrates shim, omni director fix, llamaswap hybrid + issue #202/#203) | glm-5.3-flash / zai | 34 | 22 SHA-stamped (incl. self-report), 12 topic-inferred | cli `20261128_223833` (the long-lived haru-leg orchestrator), cli `20261127_215656` (llamaswap/sticky), cli `20261128_232209` (omni) |
| CI greening, hybrid e2e fixtures, voice recording symlink fixes, first-sentence retraction, diagram v2 | upstage/solar-mini4:free / nous | 10 | 6 SHA-stamped, 4 topic-inferred | cli `20261129_095545` (log-corroborated x33), subagents `20261130_132905`, `20261130_191003` |
| staticcheck/CI cleanup, omni barge-in driver, hybrid sidecar spawn, prodsink deny pin, spike leaf-01 artifacts | tencent/hy4-flash:free / nous | 5 | 3 SHA-stamped, 2 topic-inferred | subagents `20261129_230954`, `20261129_234349`, `20261130_013758`, `20261130_034145`, `20261128_223400` |
| voice-opening-prewarm plan tree (HEAD) | deepseek-v4.1-flash / custom | 1 | SHA-stamped (self-report, +9s) | cli `20261130_225429` (log-corroborated x159) |

Evidence vs inference: 35/50 are SHA-stamped (11 by `git commit` tool
output, 24 by the committing assistant's own SHA-naming message within 30
min); 15/50 are topic-inferred (the SHA appears only in a `git log`/branch
table/tracking-doc patch in a contemporaneous session whose topic matches
the subject). No commit had more than one model candidate in-window, so no
attribution conflicts. For certainty on the 15 inferred rows a commit-to-
session trailer (a `git commit` hook writing `Hermes-Session:` /
`Hermes-Model:` from `$HERMES_SESSION_ID`) would close the gap.

## 5. Disclosure

Files read (working tree): `internal/llm/llamaswap_idle.go` (full, 618
lines), `internal/llm/client.go` (diff + lines 865-900, 1041-1320, returns
1322-1625 and 3089-3445, 2683-2746), `internal/llm/provider_manager.go`
(diff + :283-312, :360-382, :828-842), `internal/llm/resolver.go`
(:1161-1175, :1236-1247), `internal/llm/warm.go` (:200-235),
`internal/llm/runtime_manager.go` (:60-100), `internal/llm/supervisor.go`
(grep), `internal/daemon/components.go` (:2040-2160),
`internal/daemon/llamaswap_registration.go` (:101-115),
`internal/pathutil/expand.go` (:28-80), `internal/config/schema.go`
(VoiceHaruConfig/HaruCardConfig/defaults/RumbleLoopbackAddr regions),
`internal/voicechild/providers/haru_engine.go` (grep :190, :204),
`internal/tui/haru_status.go` (:50-66), `ui/flutter_ui/lib/services/
voice_service.dart` (grep), `.githooks/pre-commit-ascii` (full),
`docs/plans/20261129-haru-voice-leg/master.md` (:204-318),
`docs/plans/20261130-voice-opening-prewarm/master.md` (:325-336),
`docs/workflows/haru-leg.md` (:50-66, :205-215, all backtick tokens),
`docs/workflows/llama-swap.md` (:21-48),
`docs/workflows/haru-audio-paths.html` (regex scans), both untracked test
files (full), `.hermes/audits/2026-11-29-sandbagging-audit.md` (diff only),
`~/.hermes/skills/meept-bughunt-wave-ops/references/model-provenance.md`
(full). Commits fully diffed: 988175818, 3f3d07367, dbf7c17ce, 344552543
(master.md hunk), 3ebbc467e (stat + body + table), 9d37f68fc (components.go
+ registration hunks), ac2b4935b (stat). Databases: `~/.hermes/state.db`
read-only (sessions, messages, messages_fts); `~/.hermes/logs/agent.log*`
(grep only).

Commands run: table in section 1, plus `git log/status/diff/show/
merge-base/notes/archive`, `sqlite3 -readonly` schema probes, and the
execute_code provenance joins. Scratch artifacts under `/tmp/auditF_*` and
`/tmp/auditF_head.*` (a `git archive HEAD` snapshot) - nothing written to
the repo except this report.

NOT read: the 40 non-docs commits' Go diffs in the gap (auditors A-E own
them; this scope only verified docs claims against HEAD and WIP). The
`-race` run of the new tests (process died; no verdict). The full
`docs/workflows/haru-leg.md` prose (only its code-like tokens were
verified). The sandbagging-audit.md WIP hunk was read as a diff only - it
claims fix `c87f0b0a9` landed; that commit is pre-window and was not
re-verified here. `internal/voice/AGENTS.md` and `internal/llm/AGENTS.md`
were loaded only as far as the tool surfaced them.

## 6. Refuted

- "ASCII gate blocks em-dashes/arrows" (brief premise): REFUTED by the hook
  itself - `.githooks/pre-commit-ascii:16-19` says typographic punctuation
  (em-dash, arrows, box-drawing, middle dot, checkmarks) is deliberately NOT
  checked; the gate targets CJK/Hangul/fullwidth. Both diagram commits and
  the `3f3d07367` Go doc comment (which contains an em-dash) pass.
- "Stale generated topology after 27 Go commits = expected drift": REFUTED
  for the committed tree - `gen-connectivity-graph.py --check` is exit 0 on
  a clean HEAD snapshot. The only staleness is in the WORKING TREE and is
  caused by the uncommitted WIP hunk (WIP-9), not by committed drift.
- "dbf7c17ce may be a lie about a safety behavior": REFUTED - the drop-on-
  failure path is real, compare-and-forget, and called from 4 rotation
  failure sites; `rememberSessionEndpointLocked(sid,"")` deletes.
- "The WIP re-introduced the L2 split-lock race": REFUTED -
  `observeSwapCompletion` takes only `m.mu`; the m.mu -> swapDispatchMu
  order is untouched.
- "The headline WIP failure is a code bug in the completion feed": REFUTED
  - the diag timeline shows the design behaving as documented (due at
  t+8); the TEST asserts zero unloads at the instant the design makes them
  due (WIP-1 is a miswritten pin, not an idle-driver defect).
- `bash .githooks/pre-commit-ascii <file>` printed "0 file(s) scanned":
  the hook's documented `<file...>` mode is broken (`MODE="$1"` consumes the
  filename, then `shift` drops it, so `FILES="$*"` is empty). Hook bug,
  out of scope to fix; the diagram was verified by applying the hook's own
  regex directly (0 hits). Both diagram commits passed the staged-mode
  check when they landed, which is the binding evidence.
