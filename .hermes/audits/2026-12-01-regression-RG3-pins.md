# RG3 — Regression audit: pins + wiring + disposition, wave 4f0f65583..HEAD (2026-12-01)

## Header

- **HEAD at read time:** `b9d373ae2` (docs(voice): sweeper semantics match claimSweepSlot). Range size: 56 commits.
- **Commands run (all at HEAD, GOTOOLCHAIN=auto):**
  | Command | Exit | Result |
  |---|---|---|
  | `go build ./...` | 0 | clean |
  | `go test -tags e2e ./e2e/suites/manifest/ -count=1` | **1** | **FAIL — TestEveryMappedSuiteHasScenarios: `voice-omni` is implemented + path-mapped with ZERO scenarios[] entries** (see GATE-1) |
  | `git worktree add .hermes/tmp-rg3-base 4f0f65583` + same manifest test at base | 0 | **green at base** — the wave flipped this gate red |
  | `gofmt -l` over all 62 wave-touched .go files | 0 | clean |
  | `make agents-check` | 0 | OK (size 8725/16384, 14 pointers, 48 packages, no omissions) |
  | `bash .githooks/pre-commit-deadcode` | 0 | shrink 0 / shrink 0 — **no baseline drift** |
  | `go vet -tags e2e` over all wave-touched packages | 0 | all new test files compile, tagged and untagged |
  | `go test -tags e2e ./internal/voicechild/ -run 'TestHaruSessionTemperature|…Said'` | 0 | the two tagged voicechild pins pass when run |

- **Read-only discipline:** no fixes, no resets. One leftover: worktree `.hermes/tmp-rg3-base` (base-HEAD check); removal was user-denied — leave or remove manually.

## GATE-1 (HIGH): the e2e manifest self-check is RED at HEAD and no wave gate could see it

`TestEveryMappedSuiteHasScenarios` fails: suite `voice-omni` has `status: "implemented"` + a path_map entry but **zero `scenarios[]` rows** (0 of 8 claimed scenario slots registered). The commit that flipped it is **3b8fc2c3e (D-12)**: `- "status": "todo"` → `+ "implemented"`, one line, no scenario entries added, no `scenariolessSuites` allowlist row.

Two compounding facts:

1. **The wave's close gate could not catch it.** The manifest tests are `//go:build e2e`-tagged; the wave's final gate ran the default (untagged) `go test ./...`, which silently skips them. The manifest self-check has been red since 3b8fc2c3e landed and every later commit inherited it.
2. **Base was green**: the identical test at 4f0f65583 passes. This is a wave-caused regression, not inherited drift.

Disposition row impact: **D-12 = DRIFTED** — the commit landed exactly as claimed, but its consequence is a red pre-push gate. The report's claim "suite run green 158s" is about running the suite, not the manifest self-check; the row's evidence does not cover the gate it broke. Fix shape (for the next wave, not this audit): add scenarios[] rows for `e2e/suites/voice-omni`'s 3 test files, or add an allowlist entry with justification.

Related note (LOW): the same gate emits a NOTE — manifest mtime (12-01 16:03) is older than the newest suite file (16:27). Cosmetic.

## 1. Disposition audit — verdict table

All 52 wave-attributed commits verified `git merge-base --is-ancestor` of HEAD: **ALL ANCESTOR**. Content markers grepped at HEAD per row. `ca2196423` is the only disposition-referenced sha with no tree content in the range — expected (dropped commit, recovered; see §4).

**Batch 2/3 + prewarm:**

| Finding | Commit | Ancestor | Marker at HEAD | Pin exists/reachable/compiles | Verdict |
|---|---|---|---|---|---|
| A8 respawn bound | 8da2a9df4 | ✓ | "ONE lazy respawn per Acquire" hoisted-out-of-loop comment, haru_engine.go:274+333+330s | haru_engine_test.go:423 (untagged, `make test`) | VERIFIED |
| A9 stale inject | 3f6cf1b36 | ✓ | `haruInjectStart` reads `dropQueued` before `openDuck` (haru_leg.go:424-432) | haru_e2e_test.go:723+ (tagged; unreachable by any make target — see §2 flag) | VERIFIED (pin reachability flagged) |
| C1-C9 ducked starvation | 468787eb5 | ✓ | pacer drains micQ while ducked, drop-never-replay (haru_leg.go pacer) | 300-frame duck pin, haru_e2e_test.go:807+ (tagged) | VERIFIED (pin reachability flagged) |
| D-10 8091 ports | 0d7d07e07 | ✓ | whole-range remap pin | haru_engine_test.go:106-114 (untagged) | VERIFIED |
| C1-C10 dead dedupe | f0cc30e15 | ✓ | zero symbol remnants; one tombstone comment only | grep-only dead state (as claimed) | VERIFIED |
| D-12 manifest status | 3b8fc2c3e | ✓ | status flip present | **broke the manifest self-check** | **DRIFTED** (GATE-1) |
| D-15 typo | bcd71e088 | ✓ | `HaruKindDuckCapReengag[^e]` = 0 hits; corrected id 2 uses in haru_status.go | rename-only | VERIFIED |
| D-13 hook labels | 05558ee2b | ✓ | `[19/23]`/`[20/23]` in place; `[n/20]`/`[20/21]` = 0 | docs-only. LOW drift: `.githooks/pre-commit:273-274` still says the dispatch lib "hardcodes the [n/21] denominator" — a stale number inside the NEW explanatory comment the wave added | VERIFIED (LOW comment drift) |
| E9 stray comment | c64c31736 | ✓ | fragment gone from llamaswap_registration.go | comment-only | VERIFIED |
| B-11 cfgByKey seam | c64c31736 | ✓ | documented as test seam at declaration; 0 production readers (accepted doc fix) | grep-only | VERIFIED |
| B-10 4MiB tail | 6ce9a7190 | ✓ | `readFileForAssert` full-log reads (hybrid_test.go:137,295) | e2e-tagged suite file; runs in `make e2e-fast ./e2e/...` | VERIFIED |
| idle flake | 5d9139f0f | ✓ | test file reworked (per-episode semantics) | internal/llm, untagged | VERIFIED by ancestry+presence (content not independently re-run) |
| P1-1/P2-H2 race | 581bdd3d2 | ✓ | `newCaptureLogger()` in prewarm_keys_warn_test.go:15 | untagged; -race-clean shape | VERIFIED |
| P2-H3 keys stash | 0f4c6ae05 | ✓ | `prewarmKeysByID` (child.go:101-111), fail-closed skip | prewarm_identity_pin_test.go (real child.Run, untagged) | VERIFIED |
| clip_* absent pin | 9909eee09 | ✓ | voice_keys_clip_invariant_test.go — REAL `sendKeysFrame` over REAL C1 socket, raw-byte asserts | untagged; red-proof shape documented in-file | VERIFIED (consequence, strongest pin in the wave) |
| P2-H1 sweeper slot+ctx | 8fda5cb9d | ✓ | `claimSweepSlot` (clips.go:805) + discipline comments | clips_sweep_gate_test.go 5 tests + clips_zero_policy_sweep_test.go, untagged | VERIFIED |
| P1-3 unlink-while-open | b8c0906fd+21bd59af1 | ✓ | doc + sweeper_unlink_test.go | untagged; consequence-shaped (both halves: fd survives sweep, fresh open misses). Partially tautological (POSIX semantics not revertible) — the file says so honestly | VERIFIED (LOW: weak by nature) |
| P3-5 zero-policy | 8fda5cb9d (+move) | ✓ | clips_zero_policy_sweep_test.go (1 test, red-both-ways claimed) | untagged | VERIFIED |
| MED-1/3/4 leg/ctx/budget | 2d042e12e | ✓ | `PrewarmRequest.Leg` (voice_prewarm.go:46-49), `prewarmLifetimeCtx` 5 prod call sites, 3500 clamp (voice_wiring.go:718-720) | TestAnswerHoldLiveBudgetOff (voice_prewarm_fixwave_test.go:168, untagged) | VERIFIED |
| P1-2 cached/total | 84c1e2a7c | ✓ | atomics (voice_prewarm.go:520-527) → OpeningCounts seam → `opening_cached` JSON | TestPrewarmStatusCountsProduce + rpc round-trip assert, untagged | VERIFIED |
| MED-2 max_keyed 0 | 8e085c74e | ✓ | decode-side clamp note (keys.go:194-197) + doc rows (voice-opening.md:100) | doc-only (scope deviation disclosed: clamp lives in clipstore, not child) | VERIFIED |
| ContentClipOK seam | 8e085c74e | ✓ | "Awaiting wiring" comment at talkloop.go:122 (recovered from ca2196423) | gate test pins it | VERIFIED |
| P3-1 Dart mirror | b53d07e1f | ✓ | `parseVoiceOpeningStatusInput` (voice_service.dart) + voice_page.dart render + widget test | flutter tests (outside Go gates; 68 pass per report — not re-run here) | VERIFIED by marker |
| docs truth sweep | cd82a2bac+ca38e1b98 | ✓ | AGENTS/voice-opening.md updated | gates-run claim; agents-check re-run here = OK | VERIFIED |
| E11/P1-6/P1-7 | 45e4ed43f | ✓ | 6 lines in internal/voice/AGENTS.md | docs-only | VERIFIED |
| P2-H1 docs recheck | b9d373ae2 | ✓ | HEAD itself | docs-only | VERIFIED |

**Batch 1 (the 26+3 fixwave):**

| Finding | Commit | Ancestor | Marker at HEAD | Pin | Verdict |
|---|---|---|---|---|---|
| H1 fence workdir | e624508af | ✓ | `resolveBase` (fence.go:285-311) | executor traversal pins (untagged); NOTE: parent dropped TestM3's `a/../b` line per fixer rec — disclosed | VERIFIED |
| E7 false comments | e624508af | ✓ | comment-only | — | VERIFIED |
| H2 pool mount | 650ce8bdb | ✓ | `HaruPoolConfigured` (voice_haru.go:101) wired at cmd/meept-voice/main.go:46 | TestHaruPoolMountTruthTable + real LoadDefault (untagged) | VERIFIED |
| H3 dial path | 21374aed0 | ✓ | `normalizeDialAddr` (speechcpp.go:74), used at :153 | dialpath_test.go, 4 tests through real Connect (untagged) | VERIFIED |
| H5 lease leak | 668421e06 | ✓ | fixture severs conn (haru_leg_lifecycle_test.go, e2e-tagged) | TestHaruLegSessionErrorReleasesLease | VERIFIED (reachability flagged) |
| H6 temperature | 49d7f8178 | ✓ | `haruSessionTemperature` (haru_leg.go:183), used at :326 | haru_temperature_test.go — **e2e-tagged, unreachable by any make target** | VERIFIED content / **pin unreachable (HIGH flag)** |
| H4 sync attach | eafeb1ca5 | ✓ | pending-attach machinery (pipeline.go +148) | TestHaruLegAsyncAttachSayNotBlocked (haru_fake_test.go, tagged) | VERIFIED (reachability flagged) |
| H20 vacuous duck pin | 5abf1ed05 | ✓ | drain-and-discard in pacer | consequence pin (distinct patterns withheld) — tag-flagged | VERIFIED |
| H9 swap map direction | 33b0a06df | ✓ | "wire-model-NAME → llama-swap-KEY" (llamaswap_idle.go:492) | pin through REAL `llamaswap.Generate` (teardown_llamaswap_dispatch_target_test.go:104-139) | VERIFIED (consequence) |
| H10 registry eviction | 4ffe7f7ae | ✓ | `swapDispatchRegistryCap=1024` + `evictOldestSwapDispatchLocked` (llamaswap_idle.go:72,660) | 3 pins incl. lock pin | VERIFIED |
| B-12 unload re-validate | 626552d38 | ✓ | `lastRequest` recheck before POST | revalidate pin: 1.5s delayed stub, deterministic claim-to-POST window (untagged) | VERIFIED (consequence) |
| H11 Routable gate | 08fd384f6 | ✓ | `classifierRefSwapServed` used at gate :379 | gate pin (hybrid_test, untagged) | VERIFIED |
| H12 direct health wait | e93fc1156 | ✓ | `classifierRefDirectServed` **production caller at :383** — not a dead seam | 503-then-200 pin | VERIFIED |
| H13 baseURL rewrite | a2b060e22 | ✓ | `RewriteProviderBaseURL` (resolver.go:277) + **prod caller llamaswap_registration.go:593** | rewrite + flag-off byte-identity pins (untagged) | VERIFIED |
| B-6 gate snapshot | f255232b0 | ✓ | snapshot handoff (registration +20/42 lines) | llamaswap_snapshot_handoff_test.go (untagged) | VERIFIED |
| B-9 config_path tilde | 280a3512c | ✓ | ExpandMeeptPath at both consumers | configpath_tilde_test.go (untagged) | VERIFIED |
| B-7 sweep-before-spawn | 099175554+5c2994e8d | ✓ | `ArmDirectUnroutableSpawn` **prod caller daemon.go:2541**, strictly after StartupOrphanSweep | llamaswap_sweep_spawn_order_test.go (untagged, order pin) | VERIFIED |
| H8 keys pins real | e31254f83 | ✓ | voice_haru_invariant_test.go 225 lines through real emission | untagged | VERIFIED |
| H21 recording | 9efbc5aee | ✓ | `openRecordingFile` (voice.go:573,617,1182) + EvalSymlinks :1156 | 3 pins (untagged) | VERIFIED |
| H7/D-8 haru surface | 5ed9f5ef8 | ✓ | daemon ring case (voice_wiring.go:1356) + CLI cases (voice.go:1609,1617) + TUI (haru_status.go) | parity pins | VERIFIED |
| H19 haru e2e tier | 0db40f276 | ✓ | suite + 2 manifest scenarios (`haru-keys-01/02`) + testdata child | tagged; runs in `make e2e-fast ./e2e/...` | VERIFIED |
| H14 retraction | 5f9089c53 | ✓ | `EventRetract` (frame.go:194), `handleRetract` (child.go:690), talkloop sender :2915, allow-list barge-in | retract_pin_test.go through REAL `Child.handleLine` (untagged) | VERIFIED (consequence) |
| H15 omni double rows | af48d2ae6(+5f9089c53) | ✓ | sole-writer `Binding.RunTurn` (voice_omni_wiring.go:27-40) | talkloop_omni_rows_test.go (untagged, row counts) | VERIFIED |
| H16 gap watcher | d725daea9 | ✓ | `wake` chan + `omniTouch` per-chunk reset (omni_leg.go:647-737) | omni_gap_watch_test.go on the REAL production lane | VERIFIED (consequence) |
| W2 completion every return | a67e516c7 | ✓ | `swapCompletionOnce` at 3 defer sites (client.go:1064,1370) | 6 exactly-once pins incl. refusal/quota/cancel (untagged) | VERIFIED |
| W3 warm no arm | a67e516c7 | ✓ | `noWarmSwapFeed` suppression (client.go:903,1688-1700; warm.go:216) | TestWarmDoesNotArmSwapIdleDriver + client-level suppression pin | VERIFIED |
| H17/E3 sink wrap | f6e7473a3 | ✓ | wrap deleted; `debug.Stack()` in recover warn (voice_spoken_guard.go:51, handler.go:880) | TestVoiceDeltaPanicContainment_* x5 (untagged). Red-runs consent-blocked — disclosed in report; non-vacuity weaker, as recorded | VERIFIED (weaker evidence, honestly disclosed) |
| H18 stale docs | 33e719229 | ✓ | regen landed; docs --check green at close per gate log | docs-check | VERIFIED (but see GATE-1: a *different* docs-adjacent gate is red) |

**Verdict summary: 51 VERIFIED, 1 DRIFTED (D-12 → GATE-1), 0 MISSING beyond the known ca2196423.**

### Other dropped-commit scan

Enumerated every sha the disposition names vs `git log 4f0f65583..HEAD --oneline`: **no additional report-claimed sha lacks tree content.** Two range commits are NOT wave work and are not in the disposition's finding→commit tables:
- `a6df309da` — sibling feature, **disclosed** in the ledger.
- `28ae0adca` (feat(rpc): voice.dial outbound dial surface + CLI + gate e2e, 7 new tests in internal/rpc/voice_dial_test.go) — **NOT disclosed anywhere in the fixwave report.** MED finding for the record: an unaudited feature commit sits inside the wave range; its pins compile and pass vet but no one audited its production wiring (internal/rpc/voice_dial seam) in this wave. Flag for the next regression wave.

## 2. Pin integrity — every NEW `*_test.go` in the wave (26 files)

Reachability key: **default** = `make test` (`go test ./... -short`); **e2e-dir** = `make e2e-fast` (`-tags e2e ./e2e/...`); **NONE** = compiled by no make target (only ad-hoc `go test -tags e2e ./internal/...`).

| Test file | Pkg | Reachable | Consequence / mirror | Line whose revert breaks it | Verdict |
|---|---|---|---|---|---|
| cmd/meept-voice/haru_mount_test.go | meept-voice | default | consequence (real LoadDefault→normalize→predicate) | mount predicate reverting to global-only flag (H2) | OK |
| internal/daemon/classifier_gate_hybrid_test.go | daemon | default | consequence (gate funcs + Routable/direct truth) | H11/H12 gate branches | OK |
| internal/daemon/llamaswap_baseurl_rewrite_test.go | daemon | default | consequence (registration rewrite + flag-off byte identity) | registration rewrite call :593 (H13) | OK |
| internal/daemon/llamaswap_configpath_tilde_test.go | daemon | default | consequence (both consumers) | ExpandMeeptPath at config_path (B-9) | OK |
| internal/daemon/llamaswap_snapshot_handoff_test.go | daemon | default | consequence (SIGHUP-mid-boot handoff) | snapshot stash/substitute (B-6) | OK |
| internal/daemon/llamaswap_sweep_spawn_order_test.go | daemon | default | consequence (order: register→arm; arm consumes queue) | ArmDirectUnroutableSpawn placement daemon.go:2541 (B-7) | OK |
| internal/daemon/voice_keys_clip_invariant_test.go | daemon | default | consequence (RAW bytes over real socket) | omitempty/clip_* stamps in sendKeysFrame | OK — strongest |
| internal/daemon/voice_prewarm_fixwave_test.go | daemon | default | consequence (real wiring hook, live budget read) | 3500 clamp + always-armed hook (MED-4) | OK |
| internal/daemon/voice_said_attribution_test.go | daemon | default | consequence (real routeFrame) | routeFrame said/stt_deaf classification (sibling a6df309da, not a wave pin) | OK (out of wave scope) |
| internal/llm/llamaswap_feed_w2w3_test.go | llm | default | consequence (real client paths, exactly-once counts) | swapCompletionOnce defers / noWarmSwapFeed (W2/W3) | OK |
| internal/llm/llamaswap_idle_sweep_revalidate_test.go | llm | default | consequence (real sweep vs 1.5s-delayed stub server) | lastRequest recheck before POST (B-12) | OK |
| internal/rpc/voice_dial_test.go | rpc | default | consequence | voice.dial surface (sibling 28ae0adca — unaudited) | OK (flagged §1) |
| internal/voice/clipstore/sweeper_unlink_test.go | clipstore | default | consequence (fd + fresh-open halves); partially tautological by nature, disclosed in-file | Sweep doc contract (P1-3) | OK (weak) |
| internal/voice/haru/dialpath_test.go | haru | default | consequence (real Connect on loopback WS) | normalizeDialAddr at the chokepoint (H3) | OK |
| internal/voice/talkloop_omni_rows_test.go | voice | default | consequence (row counts incl. streamed remainder) | loop-side omni writes (H15) | OK |
| internal/voice/talkloop_said_source_test.go | voice | default | consequence | said-source attribution (sibling a6df309da) | OK (out of wave scope) |
| internal/voicechild/clips_sweep_gate_test.go | voicechild | default | consequence (slot claim/release discipline) | claimSweepSlot (P2-H1) | OK |
| internal/voicechild/clips_zero_policy_sweep_test.go | voicechild | default | consequence (red both ways claimed) | zero-policy immediate sweep (P3-5) | OK |
| internal/voicechild/omni_gap_watch_test.go | voicechild | default | consequence (real omniDispatch lane) | per-chunk wake reset (H16) | OK |
| internal/voicechild/prewarm_identity_pin_test.go | voicechild | default | consequence (real child.Run; wrong-identity render fails) | prewarmKeysByID scoping (P2-H3) | OK |
| internal/voicechild/prewarm_keys_warn_test.go | voicechild | default | consequence (real child.Run over real socket, race-clean captureLogger) | PrewarmCallIDPrefix guard (35e5e09bc/#210) | OK |
| internal/voicechild/retract_pin_test.go | voicechild | default | consequence (real handleLine dispatch) | child retract handler (H14a) | OK |
| internal/voicechild/haru_temperature_test.go | voicechild | **NONE** | consequence (recorded start JSON vs committed fake CA) | haruSessionTemperature floor/default (H6) | **FLAG: unreachable pin** |
| internal/voicechild/haru_said_sttdeaf_test.go | voicechild | **NONE** | consequence | child-side said frames (sibling a6df309da) | **FLAG: unreachable pin** |
| e2e/suites/haru-leg/haru_keys_test.go | haru-leg e2e | e2e-dir | consequence (raw keys line, admitted + absent) | H19 scenarios haru-keys-01/02 | OK |
| e2e/suites/haru-leg/helpers_test.go | haru-leg e2e | e2e-dir | helper | — | OK |

### Flags

1. **HIGH — e2e-tagged pins in production packages are compiled by NOTHING the repo runs.** `make e2e-fast` and every other `-tags e2e` make target scope `./e2e/...` only; `make test` is untagged and excludes them. Files affected in THIS wave: `internal/voicechild/haru_temperature_test.go` (**the sole pin for HIGH finding H6**) and `internal/voicechild/haru_said_sttdeaf_test.go`. They compile and pass (verified by hand here), but no gate can fail on their revert. This is a pre-existing repo-class gap (haru_e2e_test.go etc. share it) that the wave made load-bearing by putting H6's only pin inside it. Fix shape: teach a make target (`e2e-internal` or extend e2e-fast) to run `-tags e2e` over the tagged production packages, or move H6's pin to an untagged file.
2. No test behind build tags that no make target runs *inside ./e2e/* — the haru-leg suite is reachable via e2e-fast and registered in the manifest with scenarios.
3. No hand-built-struct mirrors found: the keys pins drive the real `sendKeysFrame`, the temperature pin reads the recorded start JSON, the mount table goes through `config.LoadDefault`, the retraction pin goes through real `Child.handleLine`.
4. No log-string assertions on strings the code doesn't emit found (the unknown-call WARN pin asserts a WARN the guarded code genuinely emits, anchored ordering-wise).
5. LOW: `sweeper_unlink_test.go` pins OS-level semantics that cannot be reverted (the file admits this); its value is the documented-contract halves, not regression protection.

## 3. Wiring / deadcode — the exported seams

| Seam | Production dot-callers (non-test) | Verdict |
|---|---|---|
| `HaruPoolConfigured` | cmd/meept-voice/main.go:46 (mount predicate) | WIRED |
| `ArmDirectUnroutableSpawn` | internal/daemon/daemon.go:2541 (after StartupOrphanSweep, before StartAll — placement verified) | WIRED |
| `RewriteProviderBaseURL` | internal/daemon/llamaswap_registration.go:593 | WIRED |
| `classifierRefDirectServed` | internal/daemon/classifier_gate_llamaswap.go:383 | WIRED |
| `OpeningCounts` seam | wired voice_local_rpc.go:153-155 → read at rpc voice_local.go:359-360 → `opening_cached/total` JSON | WIRED |
| `prewarmLifetimeCtx` | 5 sites: voice_wiring.go:907, voice_answer_hold.go:90,110,137, voice_prewarm.go:97 | WIRED |
| `PrewarmRequest.Leg` | 4 production construction sites set `Leg:` | WIRED |
| `prewarmStatusCached`/`Total` | producer voice_prewarm.go:526-527; reader voice_local_rpc.go:154 | WIRED |

**Zero dead seams created by this wave.** The H19/D-7 class (fix exported, never dot-called) did not recur. Accepted/documented inert seams (pre-existing, disclosed): `ContentClipOK` (CP3-authorized, awaiting-wiring note present), TUI HaruStatusToken helpers (no prod caller — "deliberately not done"), `llamaswapCfgByKey` (test seam, doc-only fix, 0 production readers by design).

Deadcode gate: ran `.githooks/pre-commit-deadcode` standalone — **exit 0, shrink 0 on both baselines** (`.githooks/deadcode-baseline.txt`, `-notest.txt`). No baseline drift.

## 4. The dropped-commit class (shared-index casualties)

| Claim | Re-verification at HEAD | Verdict |
|---|---|---|
| ca2196423 dropped (W1) → recovered as 9909eee09 | MED-4 content present (3500 clamp + `currentVoiceCfg` read at hold-arm, TestAnswerHoldLiveBudgetOff); P1-2 content present (atomics, OpeningCounts seam, `opening_cached` in rpc + tui); clip invariant pin present (9909eee09, real-socket byte asserts); ContentClipOK awaiting-wiring comment present (talkloop.go:122, carried from ca2196423's talkloop.go diff); docs land in cd82a2bac. Cross-checked ca2196423's 11 changed files against the wave commits that touched the same paths — every hunk class has a HEAD counterpart | **RECOVERY COMPLETE — nothing lost** |
| 5abf1ed05 swept fixer 6's child.go retract handler | HEAD child.go carries `handleRetract` (:690) + dispatch (:622); 5abf1ed05's child.go diff contains 13 retract-related lines (fixer 6's in-flight work); H14's own pins (through real handleLine) pass vet and assert the fixed shape | CONFIRMED — content is fixer 6's intent, present and pinned |
| R3's E10 hunk rode sibling 35e5e09bc | The corrected attach-order comment IS in 35e5e09bc's diff (`+ // (O1). The call precedes constructProviders/startTranscripts below,`) and present verbatim at HEAD providers_wiring.go:450 | CONFIRMED byte-present |
| W1's commits absorbed by 0f4c6ae05 | 0f4c6ae05 carries the P2-H3 identity-scoped stash AND the test-file migration (clips_sweep_gate_test.go −100 / clips_zero_policy_sweep_test.go +129); both files exist at HEAD (5 + 1 tests), both compile; claimSweepSlot discipline comments intact | CONFIRMED — no pin lost in the rewrite |

**No NEW dropped-commit casualties found beyond the four known ones.**

## Files read / NOT read

**Read:** `.hermes/audits/2026-11-30-fixwave.md` (disposition of record, full); `.hermes/audits/2026-12-01-prewarm-P2-daemon.md` (35e5e09bc/E10 context); git objects for all 56 range commits (show/stat/name-only) incl. ca2196423; HEAD sources: fence.go, speechcpp.go, haru_leg.go, haru_engine.go, child.go, clips.go, providers_wiring.go, omni_leg.go, voice_omni_wiring.go, voice_wiring.go, voice_answer_hold.go, voice_prewarm.go, voice_haru.go, voice_local_rpc.go, llamaswap_registration.go, llamaswap_idle.go, classifier_gate_llamaswap.go, daemon.go (:2541 region), client.go (swapDispatch regions), warm.go, resolver.go (:269-277), frame.go, talkloop.go (:122, :2915), voice.go (CLI haru/recording), haru_status.go, keys.go, voice_local.go, voice_prewarm_fixwave_test.go, voice_keys_clip_invariant_test.go, sweeper_unlink_test.go, retract_pin_test.go, prewarm_keys_warn_test.go, prewarm_identity_pin_test.go, omni_gap_watch_test.go, haru_temperature_test.go, dialpath_test.go, teardown_llamaswap_dispatch_target_test.go, llamaswap_idle_sweep_revalidate_test.go, llamaswap_feed_w2w3_test.go, llamaswap_sweep_spawn_order_test.go, hybrid_test.go, haru_mount_test.go, manifest_completeness_test.go, e2e/manifest.json, Makefile (test/e2e targets), .githooks/pre-commit(-deadcode), 12 of 13 audit-file grep hits.

**NOT read:** the full fixer task logs under `~/.hermes/cache/delegation/live/deleg_50ce83f1/` (only spot-grepped deleg_1e7f69ba for W1's claims); the batch-3 gate log; the prewarm P1/P3 audit files (only grep hits); the Flutter widget tests (P3-1 verified by marker, tests not re-run); ui/flutter_ui sources beyond grep.

## Refuted (claims checked and found false — or checked and found TRUE against suspicion)

1. **Refuted claim-shape: "the wave's close gate is the verdict."** The close gate (untagged `go test ./...`) structurally cannot see e2e-tagged tests; the manifest self-check is red at HEAD and was reported green-adjacent. The gate as run is not evidence for the e2e tier's health.
2. **Refuted suspicion: dead seams.** All 8 named exported seams have production dot-callers. The H19/D-7 class did not recur.
3. **Refuted suspicion: more dropped commits.** Every report-claimed sha has tree content in the range; the 4 known shared-index casualties all carry their intended content at HEAD. Only ca2196423 is absent (recovered).
4. **Refuted suspicion: vacuous/mirror pins.** No new wave pin hand-builds what production builds, asserts an unemitted log string, or is dead by reachability *inside ./e2e/*. The only reachability failure is the two tagged voicechild files (§2 flag 1).
5. **Confirmed TRUE:** deadcode gate shrink 0; gofmt clean; agents-check OK; build clean; all 52 claimed commits ancestral; the 1-byte D-12 flip is the sole cause of GATE-1 (base green → HEAD red, no intervening commit touches voice-omni's manifest rows or the gate file).

## Findings ranked

- **HIGH-1 (GATE-1):** e2e manifest self-check red at HEAD; caused by D-12's one-line status flip (3b8fc2c3e); invisible to the wave's close gate because the gate is e2e-tagged and the close gate ran untagged. Every commit after 3b8fc2c3e inherits a red pre-push-stage gate.
- **HIGH-2:** H6's only pin (`haru_temperature_test.go`, plus `haru_said_sttdeaf_test.go`) is `//go:build e2e` in a production package that no make target compiles — a revert of `haruSessionTemperature` fails no gate.
- **MED-1:** `28ae0adca` (voice.dial feature) sits in the wave range, is not disclosed in the disposition, and was not audited by the wave.
- **LOW-1:** D-13's new explanatory comment at `.githooks/pre-commit:273` carries the stale `[n/21]` denominator it was fixing elsewhere.
- **LOW-2:** manifest mtime NOTE (stale vs newest suite file) from the same gate.
- **LOW-3:** `sweeper_unlink_test.go` is partially tautological (disclosed in-file); P1-3's real protection is the doc contract, not the pin.
