# Bughunt audit D — cross-cutting + pin integrity + config/TUI/RPC/metrics/docs (gap 4d1bcf6eb..3ebbc467e)

- Repo: `/Users/caimlas/git/meept`, branch `main`, HEAD `3ebbc467e` (`3ebbc467efaaa40271fe7daf66e49ecb9f242052`).
- Range: 50 non-merge commits, 27 of them touching `*.go`. Working tree had sibling WIP in `internal/llm/*` and `internal/daemon/components.go` (not mine; never touched). Generated-artifact checks were therefore ALSO run against a `git archive HEAD` export in `/tmp` so the verdict is about the committed tree, not the dirty tree.
- Read-only audit. No file edited except this report. No probe tests written into package dirs.

## 1. Commands run (exit codes)

| Command | Where | Exit | Note |
|---|---|---|---|
| `go build ./...` | worktree | 0 | |
| `bash scripts/gates-speedup-selftest.sh` | worktree | 0 | 25/25 cases OK (17.7s) |
| `python3 scripts/gen-connectivity-graph.py --check` (= `make graphs-check`) | worktree | **1** | stale ONLY because of sibling's uncommitted `components.go` (+18 lines shifts line offsets) |
| `python3 scripts/gen-connectivity-graph.py --check` | `git archive HEAD` export | **0** | committed bus-topology artifacts are current |
| `make docs-check` (mage docsCheck) | worktree | 1 | |
| `mage -d magefiles docsCheck` | `git archive HEAD` export | **1** | **HEAD is RED** — see D-1 |
| `mage -d magefiles docsGenerate` + diff vs committed | HEAD export | 0 | `config.md` and `llm.md` regenerate differently (D-1) |
| `go test -count=1 ./internal/config/ ./internal/tui/ ./internal/rpc/ ./internal/metrics/ ./internal/configui/` | worktree | 0 | all ok (config 4.2s, tui 38.8s, rpc 8.9s, metrics 5.2s, configui 1.8s); includes the A311 duration tripwire `TestStringDurationKeys_A311_FullSchemaCoverage` |
| `go test -count=1 -run 'Haru' ./internal/tui/` | worktree | 0 | |
| `go test -count=1 -run 'TestLlamaSwapTeardown\|TestSwapOrphanSweep\|TestRuntimeSweep\|TestGenerate' ./internal/llm/ ./internal/llm/llamaswap/` | worktree | 0 | (note: ran against sibling-WIP `llamaswap_idle.go`) |
| `go test -tags e2e -count=1 ./e2e/suites/manifest/` | worktree | 0 | manifest self-consistent |
| `go test -tags e2e -count=1 -v -run 'Haru' ./internal/voicechild/` | worktree | **1** | 10 PASS, **1 FAIL** `TestHaruLegSessionErrorReleasesLease` — see D-2 |
| `flutter test test/services/voice_events_subscription_test.dart` | worktree | 0 | 9/9 passed (18s), includes the haru parity test |
| Stale-literal grep `\[22/`, `\[21/` across repo (excl. `.hermes/worktrees`) | — | — | none in main tree |

## 2. Findings

| ID | SEV | commit | file:line @ HEAD | one-line finding |
|---|---|---|---|---|
| D-1 | **HIGH** | 3f3d07367, 55ec6edfb | `docs/reference/generated/config.md`, `docs/reference/generated/llm.md` | HEAD fails `make docs-check` (CI hard gate `generated-artifacts`): two commits AFTER the "refresh generated docs for green CI" commit (f19cb87c4) changed exported doc comments without regenerating. |
| D-2 | **HIGH** | dd72e04f2 (+ a65561989) | `internal/voicechild/haru_leg_lifecycle_test.go:1`, `haru_e2e_test.go:1`, `haru_fake_test.go:1` | Three `//go:build e2e` files live IN-PACKAGE (`internal/voicechild/`) — no make target or CI job runs `-tags e2e ./internal/...`; the haru "e2e gate" is unreachable, and one of its pins is RED at HEAD. |
| D-3 | **HIGH** | dd72e04f2 | `internal/voicechild/haru_leg_lifecycle_test.go:101-122` | `TestHaruLegSessionErrorReleasesLease` is RED (5s timeout): the fixture's forcing mechanism `httptest.Server.CloseClientConnections()` is a no-op on the hijacked `coder/websocket` conn, so EventClosed never fires; the lease-leak-on-session-error path (HIGH-risk: `max_instances` default 1) has NO working pin. |
| D-4 | **HIGH** | 624d9d372 | `internal/voice/talkloop.go:2717-2735` | Streamed-say → `sendInject` routing on `OmniLeg` (and retirement of `omniDedupeSink`/`omniSuppressionRunner`) shipped with ZERO test changes; no test runs `streamSayTurn` with `OmniLeg: true` — reverting the block makes a hosted leg synthesise TTS locally and nothing fails. |
| D-5 | **HIGH** | 01d01704c, e794c281f, 2c2884345, dd72e04f2, 23972c594, 309587107, edec4b512 | `e2e/manifest.json` (no `internal/voice/haru/` key, no haru suite) | The entire haru leg feature (7 feat commits) shipped with ZERO e2e-tier fixtures: 9 new in-package `_test.go` files, no manifest suite, no path_map key. The census passes only because `internal/voice/` bidirectionally prefixes `internal/voice/haru/` — mapping haru changes to voice-lifecycle/bargein/concurrency/clips/context_warm, none of which exercise haru. Recurrence of prior-wave D1 in a new shape. |
| D-6 | **MED** | a0f07bc3a | `internal/voicechild/omni_leg.go:692-713` | The "lint fix" (ticker→timer in `omniStreamGapWatch`) is a behavior change on a HIGH-risk path, and the gap watcher is NOT a gap watcher: the timer is never reset on chunk arrival, so EVERY hosted output stream is force-closed 500ms after open regardless of activity; the played edge (consumed at stream open) then fires ~500ms into any answer longer than 0.5s. No pin covers a multi-burst turn. |
| D-7 | **MED** | edec4b512 | `internal/tui/haru_status.go:44-137` | `HaruEventLine`, `HaruStatusToken`, `HaruEventRow`, all `HaruKind*` consts have ZERO production callers (file header admits it). The "same posture as quota_status.go" claim is false — quota_status.go's exports ARE wired (`RenderAgentStatus` 3 callers, `SetQuotaTimeDisplay` 1, …). Class (f) dead seam. |
| D-8 | **MED** | edec4b512 | `cmd/meept/voice.go:1461-1506` | TUI/GUI/CLI parity break: `voiceEventRender` (the CLI telemetry feed — the family `haru_status.go` claims membership of) got NO haru branch; CLI renders haru kinds as the raw-kind fallback (`HH:MM:SS haru_duck_start`) while Dart/Go render `haru: duck start (employee speaking)`. |
| D-9 | **MED** | 624d9d372 | `internal/daemon/voice_omni_wiring.go:25-38` | File-level doc still describes the RETIRED `omniDedupeSink + omniSuppressionRunner` as live handoff (i) with the OPPOSITE ruling ("the wiring suppresses the binding's rows") — the invariant doc now contradicts the code. |
| D-10 | LOW | 3f3d07367 | `internal/voicechild/providers/haru_engine.go:189, :324` | Doc says the 8091 collision is "resolved haru-side"; the guard only remaps `BasePort == 8091`. Instance ports are `BasePort+slot`, so `base_port: 8090, max_instances: 2` still binds 8091. Bounded (default max_instances=1; ~10 GB/instance). |
| D-11 | LOW | 55ec6edfb | `internal/llm/runtime_sweep_pidfile_test.go:13-53` | Pin is WEAK: it tests setter→getter round-trip only; deleting the single production call `llm.SetSwapOrphanSweepPIDFile(cfg.PIDFile)` in `llamaswap_registration.go:174` fails nothing. |
| D-12 | LOW | 8f7555245 (pre-gap) / manifest touched in gap | `e2e/manifest.json` `voice-omni.status = "todo"` | Stale status: suite dir exists with 9 implemented tests and 8 scenarios; the sweep runs it by dir-existence so this is drift, not a gate gap. |
| D-13 | LOW | — (docs) | `docs/workflows/e2e-testing.md:5,139,145`; `docs/agents/coding-practices-extra.md:39`; `.githooks/README.md:120`; `NEXT-STEPS-…md:148`; `.github/workflows/code-quality.yml:23` | Stale `[n/NN]` hook labels (`[19/20]`, `[20/20]`, `[n/21]`, `[20/21]`) vs the live `[n/23]`. Not a self-test breakage (32fad038f is correct at `/23`), pure drift. |
| D-14 | LOW | 3e19a7595 | `internal/llm/llamaswap/generate_exports_test.go:53-73` | Dead half-written parse in `TestGeneratedCmdsMatchEmittedYAMLCmdLines`: `id := …` then `_ = id`. Harmless, confusing. |
| D-15 | LOW | edec4b512 | `internal/tui/haru_status.go:56` | Exported constant typo `HaruKindDuckCapReengag` (missing `e`). Rename is free today (zero callers, D-7). |

## 3. Per finding

### D-1 — HEAD is red on `make docs-check` (HIGH; CI gate)

Two in-gap commits added/changed exported doc comments AFTER f19cb87c4 ("refresh generated docs … for green CI"):

`3f3d07367` → `internal/config/schema.go:5941-5947`:
```go
// PORT COLLISION (issue #207): 8091 is inside the range a co-resident
// haru duplex engine could pick. The haru leg now defaults base_port to
// 8100 and remaps 8091 at pool construction, so the collision is
// resolved haru-side; this constant stays frozen because the endpoint
// key ("rumble:"+addr) is persisted identity — moving it is a config
// migration wave, not an in-place edit.
const RumbleLoopbackAddr = "127.0.0.1:8091"
```
`55ec6edfb` → `internal/llm/runtime_sweep.go:1091` new exported `SetSwapOrphanSweepPIDFile` + rewritten `SwapOrphanSweepPIDFile` doc comment. Its diffstat touches zero `docs/reference/generated/*`.

Regenerating at HEAD-source (in a `git archive HEAD` export) and diffing:
```
Files config.md differ  → +3 lines (the PORT COLLISION paragraph)
Files llm.md differ     → +func SetSwapOrphanSweepPIDFile(...) entry, +7-line section, SwapOrphanSweepPIDFile paragraph rewritten
```
Why defect: `code-quality.yml` job `generated-artifacts` runs `make docs-check` as a hard gate (Makefile:1152-1163). HEAD is red on it. The task's severity rule puts "a gate/self-test that cannot fail" at HIGH; this is the mirror — a committed tree that fails a hard gate.
Failure scenario: any PR branched at/after 3f3d07367 fails CI generated-artifacts until someone regenerates; the f19cb87c4 commit message's claim ("for green CI") is false at HEAD.
Pin that should exist: none needed beyond the gate itself — but the gate must be green. Fix is `make docs-generate` + commit (not done here; read-only).

### D-2 / D-3 — Unreachable + RED haru e2e gate (HIGH)

```
$ grep -rl '^//go:build e2e' --include='*_test.go' internal/ cmd/ pkg/
internal/voicechild/haru_e2e_test.go
internal/voicechild/haru_leg_lifecycle_test.go
internal/voicechild/haru_fake_test.go
```
Makefile e2e targets (`Makefile:1786,1793,1822`): `go test -tags e2e -count=1 ./e2e/...` / `./e2e/suites/$(AREA)/...` — never `./internal/...`. `make test` runs without the tag. CI (`.github/workflows/*.yml`) has no `go test -tags e2e ./internal/...`. So:
- untagged `go test ./internal/voicechild/` → the three files are **excluded** by the build tag;
- tagged e2e runs → **excluded** by path.
Result: the 01T gate (F3-F9 rows: `TestE2EHaruPool`, `TestE2EHaruLegDuck`, `TestE2EKeysLineHaru`), the fake CA server, and the T7 lifecycle pins never execute anywhere.

Running them by hand (`go test -tags e2e -count=1 -v -run Haru ./internal/voicechild/`): 10 PASS, **1 FAIL**:

```
--- FAIL: TestHaruLegSessionErrorReleasesLease (5.01s)
    haru_leg_lifecycle_test.go:117: condition not met within 5s: error-path release
```
Log shows the pacer ran the full 130-frame duck window (`haru_duck_cap_reengaged` at +3s, `haru_resume`, `haru_duck_end`) with NO `haru feed failed` WARN and NO `haru session ended` line — i.e. the session never saw the socket die.

`internal/voicechild/haru_leg_lifecycle_test.go:101-122`:
```go
func TestHaruLegSessionErrorReleasesLease(t *testing.T) {
	fake := fakeHaruServerNew(t)
	const ccid = "harulcerr"
	child, pool, _ := mountHaruLifecycleChild(t, ccid, fake.addr())
	// The ERROR path is forced by killing the live conn server-side:
	// httptest's CloseClientConnections drops the socket; the session's
	// read pump errors and emits EventClosed with an error, which tears
	// the leg down (lease released) without the call ending.
	fake.srv.CloseClientConnections()
	fakeHaruAwait(t, 5*time.Second, "error-path release", func() bool {
		return pool.releases.Load() == 1
	})
```
Why defect: `coder/websocket` (`internal/voice/haru/speechcpp.go:29`) hijacks the TCP conn on `Accept`; `httptest.Server.CloseClientConnections()` only closes conns the server still tracks via `ConnState`, and hijacked conns are untracked — the call is a no-op here. The comment's premise is false; the test can never pass; the production path (`consumeEvents` → `EventClosed` → `teardown()` → `releaseOnce.Do(release)`, `haru_leg.go:420-465`) is therefore UNVERIFIED. With `max_instances` default 1, a lease that is not released on a session error permanently removes the only engine until the child restarts — HIGH-risk path with a vacuous pin.
Pin that should exist: a fixture that actually kills the socket (e.g. the fake's `dialogueLoop` closes `c` server-side via `c.Close(StatusInternalError,…)` or `net.Conn` from a tracked conn map), plus a make target / CI step that runs `-tags e2e ./internal/voicechild/` OR (per the AGENTS.md rule) relocation to `e2e/suites/<haru>/` with a manifest entry.

### D-4 — 624d9d372 behavior change with no pin (HIGH)

`internal/voice/talkloop.go:2717-2735` (added):
```go
	if t.deps.OmniLeg {
		if err := t.sendInject(ccid, sentence, p.turnSeq, false); err != nil {
			t.log.Warn("voice talk loop: streamed inject send failed", "ccid", ccid, "error", err)
			return
		}
		spoken.record(sentence)
		if spoken.markVoicePlay() {
			t.emitStreamVoicePlay(ccid, p, sentence)
		}
		t.interruptMu.Lock()
		p.said++
		p.replyWords += wordCount(sentence)
		t.interruptMu.Unlock()
		continue
	}
```
Also removed in the same commit: `omniSuppressionRunner` wrap and `omniDedupeSink` registration in `internal/daemon/voice_wiring.go:1404-1430`.
Commit stat: 3 production files, **0 test files**. `internal/voice/talkloop_stream_test.go` (8 tests) never sets `OmniLeg: true`; `talkloop_omni_gate_test.go` tests greeting/silence/farewell lanes and the non-streamed reply (`TestTalkLoopOmniRouteInjectNotSay` pins `TurnSeq != 0` on the NON-streamed inject — the streamed path deliberately omits `turnSeq`, so this pin does not cover it).
Failure scenario: revert the block → streamed sentences fall through to the `say` path (`seq := spoken.nextSeq()` …) on a hosted leg where there is no local synthesis; the caller hears nothing for every streamed sentence, the binding's C-O9 row count changes. No test fails. Likewise re-adding the dedupe sink would drop the only DIRECTOR row with no test failing.
Pin that should exist: a `talkloop_stream_test.go` case with `OmniLeg: true` + a 2-sentence streamed reply asserting N inject frames with `Last=false`/no TurnSeq and ZERO say frames; and an e2e voice-omni scenario asserting the binding carries exactly one DIRECTOR Run-turn row.

### D-5 — haru feature has zero e2e-tier coverage (HIGH; D1 recurrence in a new shape)

New in-gap package dirs with no path_map key and no `exempt` entry: `internal/voice/haru/` (01d01704c, e794c281f). The census (`.githooks/pre-commit-e2e:7-24`) uses bidirectional slash-boundary prefix match, so the existing key `internal/voice/` "covers" `internal/voice/haru/` → census green. But `path_map["internal/voice/"] = [voice-lifecycle, voice-bargein, voice-concurrency, voice_clips, context_warm]` — none of these suites import or exercise haru. `grep -rn haru e2e/` → nothing; `ls e2e/suites | grep haru` → nothing.
Against the repo hard rule (AGENTS.md "All new feature tests go in the hermetic e2e tier. No new unit test files for new features."), the 7 haru feat commits added 9 new in-package unit test files:
```
01d01704c internal/voice/haru/speechcpp_test.go
2c2884345 internal/voicechild/providers/haru_engine_test.go
dd72e04f2 internal/voicechild/haru_leg_lifecycle_test.go   (e2e-tagged, unreachable — D-2)
23972c594 internal/daemon/voice_haru_invariant_test.go
edec4b512 internal/tui/haru_status_test.go
a65561989 internal/voicechild/haru_e2e_test.go             (e2e-tagged, unreachable — D-2)
a65561989 internal/voicechild/haru_fake_test.go            (e2e-tagged, unreachable — D-2)
06db00fc9 internal/config/haru_schema_test.go
06db00fc9 internal/voicechild/keys_haru_test.go
```
Pin that should exist: a `e2e/suites/haru-leg/` suite (or scenarios under voice-local) with path_map `internal/voice/haru/`, `internal/voicechild/providers/haru_engine.go`, `internal/daemon/voice_haru.go`, `internal/daemon/voice_keys.go` → that suite; and the manifest self-check extended with a "new package dir must map to a suite whose fixtures reference the package" rule so prefix-coverage by a sibling feature stops counting.

### D-6 — `omniStreamGapWatch` is an absolute-lifetime close, not a gap watch (MED)

`internal/voicechild/omni_leg.go:692-713` at HEAD:
```go
func (p *pipeline) omniStreamGapWatch() {
	t := time.NewTimer(omniStreamGap)
	defer t.Stop()
	select {
	case <-p.ctx.Done():
		return
	case <-t.C:
	}
	p.playMu.Lock()
	live := p.omniStream != nil
	p.playMu.Unlock()
	if !live {
		return // replaced by a newer stream or already closed
	}
	p.omniCloseStream(true)
}
```
Spawned once per stream from `omniActivePipe` (`:688`). Nothing ever resets the timer: `omniAudioChunk` → `omniActivePipe` returns the existing pipe without touching the watcher. So the stream is closed `omniStreamGap` (500ms) after it OPENED, regardless of how many chunks arrived. Consequences:
1. `omniActivePipe` consumes `omniPlayedArmed` (set by `omniFinal` at dispatch) into `omniPlayedStamp` on the FIRST stream (`:677-680`). At +500ms the watcher closes it with `natural=true` → stamp survives → `omniOutReader` emits `emitPlayed` (`:762-767`) **~500ms into every hosted answer longer than 0.5s**. Daemon side `voice_wiring.go:1284-1302`: `MarkFinalPlayed()` arms the drain watch and `clipPrewarm.onPlayed` releases prewarm — i.e. floor-release/talk-over becomes possible mid-reply (the exact class the internal/voice AGENTS.md "played edge is the audio truth" bullet exists to prevent).
2. The liveness check is `p.omniStream != nil`, not identity: a stale watcher from stream A (opened t=0, closed by barge-in at t=300ms) fires at t=500ms, sees stream B non-nil, and closes B at 200ms old.
The ticker version (08d0bd4d6, pre-gap) had the same two flaws and was worse (re-closed every 500ms); a0f07bc3a's rewrite is a real behavior change (ticker→one-shot) landed under "chore(ci): clear staticcheck findings" with a new doc comment that ratifies the one-shot shape without fixing the gap semantics. No test in `internal/voicechild` or `e2e/suites/voice-omni` covers a multi-burst hosted turn >500ms or the positive played-edge timing (only the negative phantom-guard pin in `TestOmniInterrupt`).
Pin that should exist: unit test driving `omniAudioChunk` with bursts every 100ms for 1.2s asserting the stream stays open and exactly ONE played edge fires after the LAST byte; plus a stale-watcher identity test.

### D-7 / D-8 — haru TUI renderer: dead seam + 3-way parity break (MED)

`internal/tui/haru_status.go:24-31` (header): "The daemon's voice.local.events ring does not append them yet, so the live TUI status bar has no haru row to render today … This posture — a committed render layer ahead of the wire field — is the same one quota_status.go shipped under."
Verified at HEAD: `grep -rn 'HaruEventLine\|HaruStatusToken\|HaruEventRow\|HaruKind' --include=*.go . | grep -v _test.go | grep -v haru_status.go` → **empty**. Whereas `quota_status.go` exports have production callers (`RenderAgentStatus` 3, `SetQuotaTimeDisplay` 1, `QuotaWaitLabel` 5, `RenderQuotaDetailLines` 2 …). The precedent claim is inaccurate; the Go renderer is a dead seam (class f).
Parity: the header names `voiceEventRender` (cmd/meept/voice.go) as the CLI member of the family. `cmd/meept/voice.go:1461-1506` has NO haru case → `default: return at + " " + ev.Kind`. Dart `voiceEventLine` (`voice_service.dart:571-595`) has the seven haru cases and IS live (voice_page.dart renders `VoiceEventRow.fromEvent`). So when the ring starts emitting haru kinds: GUI shows `haru: duck start (employee speaking)`, CLI shows `haru_duck_start`. `TestHaruLineDartParitySource` only greps the Dart file; the CLI file is not in the parity pin.
Pin that should exist: parity test that also greps `cmd/meept/voice.go` for the seven labels (or a shared Go table both TUI and CLI import), and a production call site (the TUI /voice status bar consuming `HaruEventLine`) in the same leaf or a documented deviation.

### D-9 — stale invariant doc after 624d9d372 (MED)

`internal/daemon/voice_omni_wiring.go:25-38` still reads: "omniDedupeSink + omniSuppressionRunner: handoff (i) … RULING: the loop's registry rows are the C-O9 rows of record; the wiring suppresses the binding's rows for the exact window a director turn is inside RunTurn". 624d9d372 deleted both types and inverted the ruling (binding row IS the record; no suppression). Neither identifier exists at HEAD outside this comment and one explanatory comment in voice_wiring.go:1420. Doc says X, code does Y.

### D-10 — 8091 guard covers only the base port (LOW)

`internal/voicechild/providers/haru_engine.go:189-193` remaps only `cfg.BasePort == haruForbiddenPort`; `:324` `port := p.cfg.BasePort + slot`. With `base_port: 8090, max_instances: 2` slot 1 binds 8091. The schema comment (`schema.go:6431-6433`) and the 3f3d07367 comment both say the collision is "resolved haru-side". Bounded by default `max_instances=1` and ~10.2 GB/instance; LOW.

### D-11 — `SetSwapOrphanSweepPIDFile` pin is weak (LOW)

`runtime_sweep_pidfile_test.go` asserts set→get, default compose, `$MEEPT_HOME` compose, empty-clears. All four pass with the production call `llm.SetSwapOrphanSweepPIDFile(cfg.PIDFile)` (`llamaswap_registration.go:174`) deleted, because the tests call the setter themselves. The claim the commit makes ("the sweep reads the one file the spawn maintains") is the wiring line, which is unpinned. `llamaswap_registration_test.go:315` asserts `rtCfg.PIDFile` but not the override. Should exist: after `RegisterLlamaSwapEndpoint(...)`, `llm.SwapOrphanSweepPIDFile() == rtCfg.PIDFile`.

### D-12..D-15 — LOW drift (see table). D-13 verified: the self-test literal `blocked at [1/23]` (`scripts/gates-speedup-selftest.sh:355`) matches the live chain (`pre-commit-dispatch-lib:169` and the 21-entry `ENTRIES` block + `[0/23]` + `[16/23]`); no `[22/` or `[21/` literals remain in the main tree; the remaining `[19/20]`/`[20/20]`/`[n/21]`/`[20/21]` strings are prose in docs/comments only.

## 4. Pin-integrity table (every gap commit touching `*.go` that claims a fix/pin)

Judged by: real path vs double; consequence vs guard-restatement; the exact line whose revert fails it; reachable (tags + make target).

| commit | claimed pin | test @ file:line | verdict | why |
|---|---|---|---|---|
| 292598f7e fix(voice) token-level first-sentence retraction | `TestTalkLoopFirstSentenceRetractControlFrame` | `internal/voice/talkloop_test.go` (new, +157) | NON-VACUOUS | Through `NewTalkLoop` real loop; asserts the retract control frame's byte boundary; untagged, runs in `make test`. |
| 7f4b24443 fix(voice) reject symlinked recording inputs (file-mode mic) | `TestRawMicCaptureSymbolicInputRejected` | `internal/voice/clientaudio_test.go` | NON-VACUOUS | Real `os.Symlink` → real open path → asserted error; revert of the Lstat/`O_NOFOLLOW` line fails it. Untagged. |
| 75b2a74ef fix(voice) refuse to overwrite symlinked recording paths | `TestOpenRecordingFileRejectsSymlink` | `cmd/meept/voice_local_record_test.go` | NON-VACUOUS | Same shape as above on the output side. Untagged. |
| 0391f147a fix(voice) warn below speak floor (#204) | `TestHaruEngineConfigTemperatureSpeakFloorWarn` | `internal/voicechild/providers/haru_engine_test.go` | NON-VACUOUS | Captures `slog.Default()` and asserts the `issue #204` line for 0.2, absence for 0 and 0.6; deleting the `slog.Warn` at haru_engine.go:200-202 fails it. (Mutates `slog.Default()` process-wide — fine serially.) |
| ac2b4935b fix(llamaswap) erase targets dispatched model + name→key | `TestLlamaSwapTeardownEraseTargetsDispatchedModel`, `…NoDispatchRecordKeepsFallback`, `…DispatchNameTranslatesToKey` | `internal/llm/teardown_llamaswap_dispatch_target_test.go` | NON-VACUOUS | `ObserveSwapDispatch` → `SwapDispatchTeardownAdapter` → real HTTP stub; asserts exact `POST /upstream/model-b/slots/0?action=erase`. Fallback pin is green-before-and-after by design (labelled). |
| 55ec6edfb fix(llamaswap) injected pid-file path | `TestSetSwapOrphanSweepPIDFileOverride/DefaultComposed/DefaultMeeptHome/EmptyClearsOverride` | `internal/llm/runtime_sweep_pidfile_test.go:13-53` | **WEAK** | Setter/getter round-trip only; the production wiring line `llamaswap_registration.go:174` is not exercised. See D-11. |
| 3e19a7595 refactor(llamaswap) export ModelIDFor + Cmds | `TestModelIDFor*` (3), `TestGeneratedCmdsMatchEmittedYAMLCmdLines` | `internal/llm/llamaswap/generate_exports_test.go` | NON-VACUOUS | Cmds↔YAML agreement via real `Generate`. Dead `id`/`_ = id` fragment (D-14). Daemon consumer `llamaswapGeneratedCmds` has no direct test but the pre-existing `classifier_gate_llamaswap_test.go` runs the gate. |
| a161e7d96 fix(llamaswap) hybrid sidecar spawns + health | `TestHybridDirectEndpointConfig`, `TestHybridDirectEndpointRegisteredAndInUse` (+3 unit) | `internal/daemon/llamaswap_hybrid_pin_test.go` | NON-VACUOUS for config shape/registration; **WEAK** for the commit title's "actually spawns and serves health" | `startDirectUnroutableRuntimes` (own-lane goroutine, `StartProvider`) is not exercised by any unit test; the e2e `TestLlamaSwapHybridModeSidecarKeepsDirectEndpoint` (`e2e/suites/llama-swap/hybrid_test.go`, `//go:build e2e`, manifest scenario `llama-swap-6`, path_map `internal/daemon/llamaswap_registration.go → llama-swap`) is the only pin — reachable via `make e2e-*`/pre-push. |
| 9d37f68fc feat(llamaswap) hybrid mode + tilde expansion | — | — (no test in commit) | covered by a161e7d96 + 79e353e4d | Tilde expansion of `binary_path` has no dedicated assertion found in the test set (`grep binary_path` hits schema tests only). LOW gap; auditor B territory. |
| a0f07bc3a chore(ci) staticcheck | `break eventsLoop` in `TestGeminiGoAwayResume` | `internal/voicechild/providers/gemini_gate_test.go:678-696` | behavior change in TEST, correct | Old `break` exited only the `switch` (SA4011); loop kept consuming to `collectEvents` timeout. New label breaks the loop on the C-O8 interlock. Later assertions (goAways==1, closed==nil, connN>=2) still run. Fine. |
| a0f07bc3a | ticker→timer `omniStreamGapWatch` | none | **production behavior change under "chore"** | See D-6. |
| a0f07bc3a | `deriveTraceID` determinism | `internal/metrics/bughunt_a17_a18_pin_test.go:133-146` | improved | Added `key` capture + distinct-keys assertion; still a pure-function pin (fine). |
| a0f07bc3a | `findField(...).(Field)` → nil check | `internal/configui/sections_llamaswap_test.go:119-133` | behavior-preserving | `findField` returns `Field` (interface) already; type assertion was tautological. |
| a0f07bc3a | `select{case err:=<-done}` → `<-done` | `internal/rpc/groups_persist_lock_test.go:173` | behavior-preserving | Single-case select without default is equivalent. |
| f19cb87c4 chore(ci) gofmt | `TestUnpinnedMCPCommandRefusedBeforeSpawn` | `e2e/suites/notification-bot/mcp_version_pin_test.go` | unchanged semantics | Pure gofmt; pre-existing pin through real `mcp.ValidateVersionPin`. Reachable (`e2e/suites/notification-bot`, `//go:build e2e`). |
| 32fad038f test(hooks) [1/23] | `dispatch_serial_failstop` | `scripts/gates-speedup-selftest.sh:355` | NON-VACUOUS | Self-test ran 25/25; literal matches `pre-commit-dispatch-lib:169` and the 21-entry ENTRIES list. Will fail on the next hook bump (desired). |
| 38cbbe2e3 fix(ci) platform-invariant deny pin | `TestDecisionLog_DeniedPathAndWorkdir` | `internal/agent/executor_denied_path_test.go:35-42` | NON-VACUOUS now | `/opt/meept-denied-path-fixture` is outside `/tmp` allowlist and `/etc` blocklist; mock tool only returns a canned result (no FS access). Correct fix for a Linux-vacuous pin. |
| 7c664d4d8 / e09615e1c fix(ci/voice-omni) fixture races | (e2e voice-omni fixture edits) | `e2e/suites/voice-omni/*_test.go` | reachable | `//go:build e2e`, dir exists, path_map `internal/voicechild/omni_leg.go`, `internal/voice/omni/`, `internal/voiceframe/inject.go`, `e2e/suites/voice-omni → voice-omni`. Manifest `status: todo` is stale (D-12) but the sweep keys on dir existence. |
| 79e353e4d / ce2a96f4b hybrid fixture + manifest | `TestLlamaSwapHybridModeSidecarKeepsDirectEndpoint` | `e2e/suites/llama-swap/hybrid_test.go:56` | reachable, registered | scenario `llama-swap-6` present; `TestEverySuiteIsReachableFromSomePath`/`TestEveryScenarioPathIsCovered` pass (`go test -tags e2e ./e2e/suites/manifest/` ok). |
| 624d9d372 fix(voice) streamed inject on OmniLeg | — | — | **NO PIN** | See D-4. |
| 611152ba8 / e794c281f haru shim + live dial | `live_pool_dialogue_test.go`, `live_pool_shim_test.go`, `internal/voice/haru/live_shim_test.go` | 0 prod go files | not pins | Test-only commits; "live" tests (real engine) — not evaluated for reachability; outside the e2e tier rule as they are tests, not feature code. |
| 01d01704c haru adapter + registry | `speechcpp_test.go` + `haru_e2e_test.go` | in-package | **unreachable (haru_e2e_test.go)** | `//go:build e2e` inside `internal/voicechild/` — D-2. |
| 2c2884345 haru engine pool | `haru_engine_test.go` | `internal/voicechild/providers/` | reachable (untagged) | Unit tier only; no e2e fixture (D-5). |
| dd72e04f2 haru child leg + cmd mount | `haru_leg_lifecycle_test.go`, `haru_e2e_test.go`, `haru_fake_test.go` | in-package, e2e-tagged | **unreachable + 1 RED** | D-2/D-3. |
| 23972c594 haru daemon keys emission | `voice_haru_invariant_test.go` | `internal/daemon/` | reachable (untagged) | Unit tier only (D-5). |
| 309587107 / 06db00fc9 haru config schema + keys | `haru_schema_test.go`, `keys_haru_test.go` | `internal/config/`, `internal/voicechild/` | reachable (untagged) | Unit tier only (D-5). |
| edec4b512 haru TUI/GUI parity | `haru_status_test.go` (8 tests) + Dart `haru leg kinds render at TUI parity` | `internal/tui/haru_status_test.go`; `ui/flutter_ui/test/services/voice_events_subscription_test.dart:140-193` | Go: NON-VACUOUS for string shape but pins a DEAD seam (D-7); Dart: NON-VACUOUS | Dart test goes through real `VoiceEventRow.fromEvent` → `voiceEventLine`; flutter test 9/9. `TestHaruLineDartParitySource` `t.Skipf`s when the Dart file is absent (never in this repo's CI) and does not grep the CLI (D-8). |
| a65561989 / 06db00fc9 RED-by-design gate tests | `TestE2EHaruPool`, `TestE2EHaruLegDuck`, `TestE2EKeysLineHaru`… | in-package, e2e-tagged | **unreachable** | D-2. |

Cross-cutting sweep over `git diff 4d1bcf6eb..HEAD -- '*.go' ':!*_test.go'` (all packages incl. llm/llamaswap):
- (a) `%s[:N]`/index slices on short sentinels: only `at[11:19]` in `haru_status.go:93`, guarded by `len(at) >= 19`. **Clean.**
- (b) `!= nil {…} else if … == nil` dead branches: none. **Clean.**
- (c) flag params with a never-setting producer: `haruLegAdmitted(…, omniAdmitted bool)` is fed `kw.OmniVendor != ""` (`voice_keys.go:380`); `haruInjectEnd(drained bool)`, `omniCloseStream(natural bool)` have both producers. **Clean.**
- (d) wire-key producer/consumer: all six `haru_*` tags mirror byte-exact between `internal/daemon/voice_keys.go:175-191` and `internal/voicechild/keys.go:161-178`. **Clean.** (Non-wire parity break is D-8.)
- (e) UI text lowercase: TUI labels and Dart cases are lowercase; Dart test enforces it. **Clean.**
- (f) new exported with zero prod dot-callers: `HaruEventLine`, `HaruStatusToken` (D-7); `WithHaruSpawnFn` (test-only option, by design); `AtomicWriteProbe`/`SaveConfigAtomicProbe` (analyser testdata, by design).
- (g) `UnixNano()`/`math/rand` for IDs: **none** in the gap.
- (h) `_ =` on I/O: **none** added in production gap diff; no new `nolint:errcheck`.
- (i) duration-in-string config: no new string-typed duration fields (`haru.*` block is int/float/string-path); A311 tripwire passes.

## 5. Refuted

- **"voice-omni `status: todo` hides the suite from the sweep"** — refuted: `scripts/e2e-affected.sh:189-197` keys on `[ -d "$d" ]`, not status; the dir exists, so the suite runs. Downgraded to D-12 (label drift).
- **"graphs-check is stale at HEAD"** — refuted: passes on the `git archive HEAD` export (exit 0); the worktree failure is the sibling's uncommitted `components.go` (+18 lines).
- **"dbf7c17ce failure-drops-sticky ruling contradicts code"** — refuted: `ProviderManager.forgetSessionEndpoint` (HEAD `provider_manager.go:318-341`) calls `Resolver.ForgetSessionEndpointIf` (`resolver.go:1236-1248`, compare-and-forget) from the auth-error and default/server-error branches, exactly as documented. The quota/429 branches intentionally do not forget (transient lanes; doc scopes the ruling to "a failed attempt against the REMEMBERED endpoint" and names the endpoint-block line as the recovery mechanism).
- **"the hooks self-test hardcodes a stale denominator"** — refuted: `[1/23]` matches the live chain; no `[22/`/`[21/` literals in the main tree.
- **"a0f07bc3a's `break` fix in gemini_gate_test.go starves later assertions"** — refuted: post-loop assertions still execute; the label only ends collection at the interlock.

## 6. Files read / commits fully diffed / not read

Commits fully diffed: 32fad038f, f19cb87c4, a0f07bc3a, 3f3d07367, dbf7c17ce, edec4b512 (Go + Dart + test), 624d9d372, 55ec6edfb, 3e19a7595, ac2b4935b, a161e7d96 (prod hunks + pin test), 38cbbe2e3, 9d37f68fc (stat + diff summary), 0391f147a (test hunk), 292598f7e/7f4b24443/75b2a74ef (stat + test names), 7c664d4d8/e09615e1c/79e353e4d/ce2a96f4b (stat, tags, manifest registration). HEAD code read: `internal/voicechild/omni_leg.go` (600-830), `internal/voicechild/haru_leg.go` (155-255, 340-470), `internal/voicechild/haru_leg_lifecycle_test.go`, `internal/voice/haru/speechcpp.go` (grep), `internal/voice/talkloop.go` (2015-2050, 2640-2735), `internal/voice/talkloop_stream_test.go` + `talkloop_omni_gate_test.go` (grep + 162-212, 355-400), `internal/daemon/voice_wiring.go` (1278-1312), `voice_omni_wiring.go` (15-40), `voice_keys.go` (167-191, 380), `internal/tui/haru_status.go` + test, `cmd/meept/voice.go` (1455-1530), `ui/flutter_ui/lib/services/voice_service.dart` (525-600), `internal/config/schema.go` (5937-5982, 6400-6480), `internal/voicechild/providers/haru_engine.go` (50-60, 130-215), `internal/llm/{provider_manager.go,resolver.go}` via `git show HEAD:` (sticky paths), `runtime_sweep.go` hunks, `.githooks/pre-commit` + `pre-commit-dispatch-lib`, `scripts/gates-speedup-selftest.sh` (320-380), `scripts/e2e-affected.sh` (180-215), `.githooks/pre-commit-e2e` (1-60), `e2e/manifest.json` + `e2e/suites/manifest/manifest_completeness_test.go`, Makefile targets (graphs/docs-check/e2e-*), `.github/workflows/code-quality.yml` (18-30).

NOT read: the haru spike/plan docs commits (c88d30951, d5d25a9b9, 54b5a48a0, 031ca9bec, 344552543, 65812d702, 8d84b3695…8d84b.. spike series, 3ebbc467e, ccfc7e04f, ceb02bf7c) — docs only; `docs/workflows/haru-leg.md` body (only its existence/stat); `internal/llm/llamaswap_idle.go` at HEAD beyond the ac2b4935b test (sibling WIP file; auditor B); `internal/daemon/components.go` (sibling WIP); the full `haru_e2e_test.go`/`haru_fake_test.go` bodies (ran them, read `haru_leg_lifecycle_test.go` fully); the `live_*` haru tests (need a real engine); `internal/voicechild/providers/hemini_gate_test.go` beyond the hunk; e2e voice-omni scenario bodies beyond test names.
