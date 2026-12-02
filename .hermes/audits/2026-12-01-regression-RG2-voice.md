# Regression audit RG2 — voice leg + talk loop + child (bughunt 2026-11-30 fix wave)

- Auditor: RG2 (voice leg / talk loop / child), read-only review, repo `/Users/caimlas/git/meept`, branch `main` @ `b9d373ae2`.
- Date: 2026-12-01.
- Scope: 24 commits (`650ce8bdb` H2 pool mount, `21374aed0` H3 dial path, `668421e06` H5 fixture, `49d7f8178` H6 temperature, `eafeb1ca5` H4 async attach, `000f0cf6c` H4 fixture, `5abf1ed05` H20 duck, `3f6cf1b36` A9 stale inject, `468787eb5` C1-C9 micQ, `5f9089c53` H14 retraction, `af48d2ae6` H15 omni rows, `d725daea9` H16 gap watcher, `0f4c6ae05` P2-H3 keys stash, `b8c0906fd`/`21bd59af1` P1-3, `e31254f83` H8 keys pins, `5ed9f5ef8` H7 surface, `9efbc5aee` H21 recording, `0db40f276` H19 suite, `581bdd3d2` race fix, `f6e7473a3` H17/E3, `2d042e12e` MED-1/3/4, `84c1e2a7c` P1-2, `b53d07e1f` P3-1). Contract: `internal/voice/AGENTS.md` (frames/played edge/duck cap/one-writer ruling) read first.
- Verification run at HEAD:
  - `go build ./...` — OK.
  - `go test -count=1 -p 2 ./internal/voice/... ./internal/voicechild/ ./internal/voiceframe/` — all 9 packages `ok`.
  - `go test -count=1 -race -run 'TestTalkLoop|TestOmni|TestHaru|TestBargeIn|TestRetract|TestE2EHaru' ./internal/voice/ ./internal/voicechild/` — both packages `ok`.
  - `go vet ./internal/voicechild/ ./internal/voice/ ./cmd/meept-voice/` — clean.
  - Live probe of the H21 `/var` → `/private/var` EvalSymlinks behavior (see finding R-6).

## Findings table

| # | Sev | Commit | Area | Finding |
|---|-----|--------|------|---------|
| R-1 | MED | 5ed9f5ef8 (H7) | haru telemetry surface | The seven name-only haru kinds have NO production child→daemon emitter; the routeFrame classification, CLI renderer, and TUI labels shipped by H7 are unreachable from the real child binary. The surface is dead until a frame emitter lands in `internal/voicechild/haru_leg.go`. |
| R-2 | LOW | eafeb1ca5 (H4) | haru attach/teardown lease | A narrow interleaving in `haruAttachRun` can double-invoke the pool lease release (install→`attachFailed=false` vs a same-moment `EventClosed` teardown). Defended downstream: pool `release()` is idempotent and the leg uses `releaseOnce`, so no lease leak or corruption — latent only. |
| R-3 | LOW | 5f9089c53 (H14) | retraction window | A barge-in landing in the drain race (checker closed `p.checks`, `clearPipeline` not yet run) can send a retract for a first sentence whose audio has fully played. Bounded: already-played PCM cannot be unsent, the transcript row stays, the child only drops current-gen queued says + trims the echo window. No caller-audible vanishing; accepted posture. |
| R-4 | LOW | 9efbc5aee (H21) | CLI file mode | In `runVoiceLocalFileMode`, if `micDone` and `spkDone` are both ready when the first select runs, Go's random select choice can pick `<-spkDone` and swallow a real mic failure (silent exit 0) — the exact lie H21 set out to prevent, in a rare race only. |
| R-5 | LOW | 0f4c6ae05 / 84c1e2a7c | prewarm status counters | `prewarmStatusCached/Total` are cumulative process-lifetime atomics with no reset: across passes `cached` can exceed `total` and the "cached n/m" surface drifts from any single pass's reality. Cosmetic. |
| R-6 | INFO | 9efbc5aee (H21) | recording containment | Verified correct (no defect): the `EvalSymlinks` base-name containment treats a `/var` → `/private/var` prefix resolution as the platform's own layout (probed live: base names match; only a renamed final component trips the guard). Explicit `--out` failure is loud + non-zero; symlinked record dir degrades recording off with a stderr WARN and the call continues. |

## Per-finding detail

### R-1 (MED) — H7 wired a consumer for telemetry nobody emits

Commit `5ed9f5ef8` claims "wire the haru status surface". Its halves are real: `internal/daemon/voice_wiring.go:1356` classifies the seven kinds into the ring,

```go
case "haru_leg_attached", "haru_duck_start", "haru_duck_end",
    "haru_inject_done", "haru_duck_cap_reengaged", "haru_resume",
    "haru_pool_unavailable":
    w.callEvents.Append(f.CallID, voice.EventInput{Kind: f.Event, Reason: f.Reason})
```

and `cmd/meept/voice.go:1609-1624` renders them. But the child side never sends these kinds as C1 frames. Every emission site in `internal/voicechild/haru_leg.go` is a **log line only**:

```go
// haru_leg.go:370, :445, :488, :509-510, :530, :306
p.logger.Info("voicechild: haru_leg_attached", "call_id", p.ccid, "addr", addr, "duck_frames_cap", capFrames)
leg.p.logger.Info("voicechild: haru_inject_done", "call_id", leg.p.ccid)
l.p.logger.Info("voicechild: haru_duck_start", "call_id", l.p.ccid)
l.p.logger.Info("voicechild: haru_resume", "call_id", l.p.ccid, "reason", reason)
```

A repo-wide search finds no `sendFrame`/`Frame{Event: ...}` construction carrying any of the seven kinds (`internal/voiceframe/frame.go` defines only `EventHaruSaid`/`EventSttDeaf` as new child→daemon events; `keys.go` emits only `emitHaruSaid`/`emitSttDeaf` plus the pre-existing kinds). The pin itself acknowledges the split (`internal/daemon/voice_haru_invariant_test.go:366`: "The emitters are child-side (haru_leg.go, another owner)"), and `internal/tui/haru_status.go:20-26` (written pre-H7) says the ring "does not append them yet" — H7 added the daemon append but still no producer.

Scenario: an operator runs a haru-admitted call; the leg attaches, ducks, resumes — `child.log` fills with the kinds, but `voice.local.events` never carries a haru row, the CLI prints nothing, the TUI haru status bar stays empty. No wrong data is shown (fail-inert), but H7's purpose — the operator surface — is not user-visible yet, and the root rule "every feature needs at least one user surface" is unmet for this lane until a child-side frame emitter (e.g. an `emitHaruKind(kind, reason)` beside `emitHaruSaid`) lands.

Pin: `internal/daemon/voice_haru_invariant_test.go:370 TestRouteFrameHaruKindsReachRing` (drives `routeFrame` directly — it proves the consumer, never the end-to-end path; no e2e in `e2e/suites/haru-leg` sends a haru telemetry kind either).

### R-2 (LOW) — H4 attach: a theoretical double-release window, defended downstream

`internal/voicechild/haru_leg.go` `haruAttachRun` hands lease ownership to the leg in a two-step tail:

```go
// :349-:367
p.playMu.Lock()
if !p.haruAttachPending { ... leg.teardown(); return }
if p.haru != nil { ... leg.teardown(); return }
p.haru = leg
p.haruAttachPending = false
p.playMu.Unlock()
...
go leg.pacer()
go leg.consumeEvents()      // :378
attachFailed = false        // :382 — deferred drain disarmed
```

with the deferred drain:

```go
// :286-:299
attachFailed := true
defer func() {
    if !attachFailed { return }
    cancel()
    p.playMu.Lock(); p.haruAttachPending = false; p.playMu.Unlock()
    release()
}()
```

The interleaving: `go leg.consumeEvents()` at :378 is scheduled; the session dies instantly and `EventClosed` is consumed; `consumeEvents` → `leg.teardown()` → `releaseOnce.Do(release())` (release #1) — all while the main goroutine is preempted before :382, so `attachFailed` is still `true` and the deferred drain fires `release()` again (release #2).

Why this is only LOW:
- The leg's `teardown` guards session Close + release with `releaseOnce` (`haru_leg.go:653-666`), and the pool's own `release` is documented idempotent (`providers/haru_engine.go:399-403`: "Double release and post-Stop release are no-ops"; the second call finds the addr absent from `p.live` and returns). No instance is stopped twice, no lease leak in either direction.
- Every other interleaving checks out exactly-once: teardown-during-pending (`haruTeardown` clears the marker; the goroutine's next marker check drains itself and `cancel()` unblocks a wedged Acquire/Connect), attach-failure (`release` is still the pool lease or a no-op, released once in the defer), barge-in before attach (`clear()` never touches `haruAttachPending`; the attach completes and the opening duck window closes via the cap policy — no leak), and keys re-send (`already := p.haru != nil || p.haruAttachPending` → first wins).
- A9 (`3f6cf1b36`) composes cleanly: `haruInjectStart` reads `dropQueued` under `playMu`; since `clear()` sets it in the same critical section as the `playGen` bump and only `enqueueSay`/`playbackStream`'s gen-matching branch reset it, the retired-at-entry inject is a complete no-op — the orphaned-window mute is fixed.

Pin: `internal/voicechild/haru_leg_lifecycle_test.go` (H5 fixture `severForcibly` now really kills the upgraded conn — `httptest.CloseClientConnections` was a no-op on a hijacked websocket; the session-error lease release is genuinely exercised), `retract_pin_test.go`, `haru_e2e_test.go` stale-inject pin.

### R-3 (LOW) — H14: retract cannot follow a *settled* draft, but the drain race window exists

The allow-list is correct for its stated goal:

```go
// talkloop.go:2826
if reason == "barge-in" && p.firstSentenceBoundary > 0 {
    nsent := t.deliveredFirstSentenceRunes(p)
    t.unpublishFirstSentence(p, ccid, nsent, reason)
}
```

- `teardown` / `supersede` / `farewell` never retract (farewell speaks after the answer finished — a retract there would un-speak a played line; excluded by construction, new reasons default to no retract).
- After a draft finishes, `Run`'s drain branch runs `t.clearPipeline()` (`talkloop.go:1994`), which nils `t.cur` under `interruptMu`; a later barge-in finds `p == nil` in `cancelPipeline` and returns before the retract branch. A fully settled turn can never be retracted.
- Child side: `retractFirstSentence` drops only CURRENT-gen queued says (`dropQueuedSaysInRange`, `pipeline.go:2675` — retired stamps are kept for the worker's existing gen drop) and trims the echo window; the daemon's `clear` on the same cancel path owns the audio plane.

Residual window (this finding): a barge-in arriving from the splice goroutine (`HandleBargeIn` → `cancelPipeline(ccid, "barge-in")`, a different goroutine than `Run`) can slip between the checker closing `p.checks` and `Run` executing `clearPipeline()`. At that instant `t.cur` is non-nil and `firstSentenceBoundary > 0`, so a retract frame is sent for a first sentence that may have fully played. Impact is bounded: the already-played PCM stays played (nothing can unsend it), the clear on the same path stops only the remaining audio, the transcript keeps its rows (no row is removed anywhere on the retract path), and the child-side drops only affect not-yet-played current-gen drafts (at drain, the queue is typically empty). The retract here is effectively echo-window hygiene; the caller never hears text vanish. Accepted posture, worth a pin if the drain shape ever changes.

Child/H16 interaction (question c, second half): refuted. On omni legs the cascade say path is bypassed (hosted audio rides `omniStream`), so `p.sayQueue`/`echoWin` are empty and `retractFirstSentence` is a DEBUG no-op; the H16 gap watcher closes `omniStream`, which the retract path never touches. `handleRetract` (`child.go:696-705`) is DEBUG-drop on malformed payload/unknown call and never errors the dispatch loop.

### R-4 (LOW) — H21 file mode: mic failure can be swallowed by select randomness

`cmd/meept/voice.go:497-506`:

```go
if inPath != "" {
    select {
    case err := <-micDone:
        if err != nil && ctx.Err() == nil {
            return fmt.Errorf("mic input failed: %w", err)
        }
    case <-spkDone:
    case <-ctx.Done():
    }
}
```

If the speaker drain ends at the same moment the mic copy fails (daemon ends the call fast; the mic's socket write then errors), Go picks an arbitrary ready case: `<-spkDone` falls through, the second select consumes `spkDone`, and the run exits 0 with a failed mic and possibly no audio delivered — the "silent exit 0 would lie about the call" shape H21 fixed, surviving in a narrow race. A deterministic priority (check `micDone` non-blockingly after `spkDone`) would close it.

The normal-EOF half of question (e) is refuted: `copyMicFile` returns nil on natural EOF (half-close success path, `voice.go:555`), so a normal end-of-file mic produces `err == nil` and the select arm does not fail the run; a ctx-cancel death is suppressed by `ctx.Err() == nil` (`voice.go:556-557` returns nil on `<-ctx.Done()` inside `copyMicFile`). Live mode is unchanged and keeps its zero-byte-death vs hangup classification (`voice.go:1483-1499`).

### R-5 (LOW) — P1-2 counters are lifetime-cumulative

`internal/daemon/voice_prewarm.go:516-527`:

```go
var (
    prewarmStatusCached atomic.Int64
    prewarmStatusTotal  atomic.Int64
)
func prewarmNoteCounts(hits, misses int) {
    prewarmStatusCached.Add(int64(hits))
    prewarmStatusTotal.Add(int64(hits + misses))
}
```

Every pass adds; nothing resets per employee or per day. After several passes the surface reports e.g. "cached 9/6" (cached accumulates hits that were also counted in an earlier total). The commit message frames the counts as "real dispatch counts", which is honest, but the n/m shape implies a per-pass ratio. Cosmetic drift in a new observability surface; a per-pass snapshot (last pass's hits/total) or a reset at each dispatch would read better.

### R-6 (INFO, verified) — H21 containment behaves on macOS /var

Live probe (`filepath.EvalSymlinks` on this host):

```
configured=/var/folders              resolved=/private/var/folders        baseMatch=true
configured=/tmp/h21probe/recordings  resolved=/private/tmp/.../recordings baseMatch=true
configured=/tmp/h21probe/link        resolved=/private/tmp/.../recordings baseMatch=false
```

`cmd/meept/voice.go:1156` only trips when the FINAL component renames — the `/var` → `/private/var` prefix resolution (and `/tmp` → `/private/tmp`) keeps `baseMatch=true`, so both the configured `--record DIR` and the defaulted `$MEEPT_HOME/voice_recordings` (which lives under `~`, unaffected either way) keep recording. A genuinely symlinked dir degrades recording off with the stderr WARN and the call continues (pinned by `TestSetupLiveSpeakerSymlinkedRecordDirWarnsAndContinues`); explicit `--out` fails loudly and non-zero with the target untouched (pinned by `TestDrainSpeakerFileSymlinkOutFailsLoudly`). Note: `writeLocalRecordingMeta` now O_TRUNCs through `openRecordingFile`, so a reused call id in the same dir overwrites the prior meta — pre-existing semantics preserved, informational only.

### Nit — `haruAttachRun` shadows the first cancel

`haru_leg.go:265-269`:

```go
ctx, cancel := context.WithCancel(p.ctx)
ctx, cancel = context.WithTimeout(ctx, 10*time.Minute)
```

The `WithCancel` cancel func is dropped; that ctx stays a registered child of `p.ctx` for the pipeline's life. Bounded (dies with `p.ctx` at teardown), no goroutine leak; `go vet` is clean because the reassignment satisfies the lostcancel check.

## Highest-yield question verdicts

**(a) H4+H5+A9 lease exactly-once** — No consequential leak or double-release. The pending marker + `attachFailed` + `releaseOnce` + pool-idempotent-`release` composition closes every interleaving except the theoretical R-2 race (defended downstream). Verified paths: teardown-during-pending (drain via marker check + ctx cancel), attach failure after Acquire (defer releases once), Connect failure (defer releases once), barge-in before attach (clear never touches the marker; leg completes; opening duck closes via cap policy), keys re-send (idempotent first-wins), post-install session death (`EventClosed` → `releaseOnce`).

**(b) H15 vs a6df309da / opening branch** — REFUTED. `a6df309da` (15:05:48) landed 7½ minutes *before* H15 (15:13:16) and writes ONLY the telemetry ring (`routeFrame` `EventHaruSaid`/`EventSttDeaf` append, plus `Source` on said rows via `emitEvent`) — it never calls `AppendTranscript`; there is no third transcript writer for H15 to miss. The opening branch holds `RecordOpeningHistory`, which writes the *session history* (`conv.AddUserMessage/AddAssistantMessage` + `persistExchange`) and `RecordHeardLine` for the caller's transcript row — both fire only when NO turn ran, so they cannot collide with `Binding.RunTurn`'s rows; the line's own call-transcript row comes from `sayScripted`→`RecordSpokenLine`. H15's pin (`TestTalkLoopOmniRowsExactlyOnce`, streamed variant) drives a real loop + real binding and holds at HEAD. Remaining writers after H15: `Binding.RunTurn` (user + assistant), the two `appendStaleAssistantRow` Run-return stale guards (Run returned → no binding row → sole writer), and the native-router bookkeeping user row at `talkloop.go:1824` (no turn runs). Each row has exactly one writer per path.

**(c) H14 played-edge safety** — Allow-list verified: no retract for teardown/supersede/farewell; a settled draft (`clearPipeline` ran) cannot be retracted; child retract is DEBUG-drop, never erroring. One bounded drain-race window documented as R-3 (no audible vanishing). H16 interaction refuted (above).

**(d) H16 gap watcher** — REFUTED both halves. A `touch` after close: `omniCloseStream` nils `p.omniStream` under `playMu`; `omniTouch` reads `s := p.omniStream` under the same lock — nil ⇒ returns before the wake send; if the stream is read alive and closes in the gap before `s.wake <- struct{}{}`, the buffered(1) channel never blocks and the exited watcher simply never receives it. No re-armed timer for a dead stream (the timer belongs to the watcher goroutine, which exits when `p.omniStream.gen != gen` or on `p.ctx.Done()`). Gen-check vs swap race: `omniActivePipe` re-checks `p.playGen != gen` after the pipe-construction unlock and closes both pipe ends instead of installing; a stale watcher can never close a newer stream (identity check `p.omniStream.gen == gen` at every wake/fire under `playMu`). Single-goroutine dispatch (`omniPump`) rules out an interleaved open-between-checks. Pins `TestOmniGapWatcherStaysOpenAcrossChunks` / `OwnsItsStream` / `NoBusyLoop` green, including under `-race`.

**(e) H21** — Normal-EOF false failure: REFUTED (R-4 details). `/var` → `/private/var`: handled for both configured and defaulted dirs (R-6, probed live). Residual: R-4's select-randomness race.

**(f) P2-H3 keys stash** — REFUTED both halves. Collision: live ccids are `local-<id>` / carrier call-control ids (`id.Generate("local-")`, Telnyx UUIDs); the prewarm id is the reserved `prewarm:<employee>` (`voiceframe.PrewarmCallIDPrefix`, the source of truth both sides share) and `setPrewarmKeys` now refuses any line whose call id lacks that prefix — a live call's keys line can never enter `prewarmKeysByID`, and `prewarmRender` resolves by its exact own id (`clips.go:253`). Fallback: nothing needed was removed — the pre-fix `'__last'` last-writer-wins stash was the corruption bug (cross-employee identity on a shared conn); the identity-scoped map IS the correct fallback path, and a missing identity fails closed per-key with `clip_ready ok:false` (the documented CP6 degradation). Order is safe: the daemon sends the identity keys line before the clip_render frames (`prewarmPass`), and a render beating keys answers ok:false without waiting.

**(g) H6 temperature precedence** — REFUTED. Ladder is wire value > pool normalized default > frozen 0.6 constant (`haruSessionTemperature`). The pool's `Temperature()` reads its normalized config (0 → `DefaultHaruTemperature` at `normalizeHaruEngineConfig`), so the fallback can never be 0. A legitimate explicit 0 cannot be shadowed into silence wrongly: 0 in `[voice.haru]` is normalized to 0.6 at the load boundary (`schema.go:6782`, applied only when `enabled`) — deliberate, since ≤0.15 is the spike-frozen silence class (issue #204); the daemon emits `vcfg.Haru.Temperature` (`voice_keys.go:393`) only when admitted, and omitempty keeps absent = child fallback. There is no per-employee temperature card field (`HaruCardConfig` = name/persona/language/backchannel/eop_bias), so no card override exists to be shadowed; explicit positive values ≥ floor ride verbatim; values in (0, 0.15] are floored to 0.6 with a WARN — consistent with the pool's construction-time warning posture.

## Also verified (no findings)

- **H2** (`650ce8bdb`): `HaruPoolConfigured` mirrors `haruLegAdmitted` over the whole config (global enabled OR any row `haru=true`, both paths fail-closed); the child mounts via `config.LoadDefault` → same normalize pass the daemon's `sendKeysFrame` reads, so predicate and wire agree. `cmd/meept-voice` importing `internal/daemon` does not cycle (build green).
- **H3** (`21374aed0`): path-less dial addrs gain `/v1/dialogue` at the single `Connect` chokepoint; explicit paths dial verbatim; unparseable falls back to concatenation so the failure surfaces at the dial.
- **H20 / C1-C9** (`5abf1ed05`, `468787eb5`): ducked pacer drains one queued chunk per tick (discard, never replay) keeping the queue at depth ~1 — drop-oldest cannot evict mid-duck; `closeDuck` additionally drains parked chunks on resume. Consistent with the AGENTS.md duck-cap contract.
- **P1-3** (`b8c0906fd`/`21bd59af1`): doc + pin only; unlink-while-open posture documented, POSIX-safe, and the LRU touch keeps a recently played clip the last sweep candidate.
- **H8** (`e31254f83`): keys pins now drive the real `sendKeysFrame` emission over a real C1 socket — deleting the emission block reds the pins.
- **H19** (`0db40f276`): haru-leg e2e suite registered in `e2e/manifest.json` with a hermetic child stand-in carrying the six selectors.
- **H17/E3** (`f6e7473a3`): the rewrite-path sink wrap is fully retired (field pointer identity preserved for the daemon's per-turn install/clear; the one-flush latch is no longer re-armed); the recover warn now carries `debug.Stack()` per the daemon AGENTS.md rule.
- **MED-1/3/4** (`2d042e12e`): prewarm leg resolution fixes the local-leg clip-key miss (all four production fire points carry a leg; three are LegPhone, the local dial path renders only via prewarm when fired, `""` = legacy LegPhone for hand-built callers); lanes bind `stopCtx` so teardown cancels in-flight renders; the hold budget is live-read at arm time with the manager's 3500 ms as a pure clamp (hook armed at `voice_wiring.go:993`; `answerHoldDelay` clamps hook-delay ≤ budget ≤ ceiling).
- **P3-1** (`b53d07e1f`): flutter opening status line renders; additive to the P1-2 daemon surface.
- **581bdd3d2**: test-only race fix (mutex-guarded capture logger), assertions unchanged.

## Files read

`internal/voice/AGENTS.md` (full, contract first); `internal/voice/talkloop.go` (cancelPipeline/unpublish/delivered/publish boundary/appendStale/spawnPipeline dispatch/stale guards/streamSayTurn/handleInterrupt/HandleBargeIn/clearPipeline/drain branch/speakOpeningLine); `internal/voice/turntranscript.go`; `internal/voice/binding.go` (OnCallStart/RunTurn/RecordSpokenLine/RecordHeardLine); `internal/voice/manager.go` (answerHoldDelay/maxInboundAnswerHold/IsOutbound); `internal/voice/dial.go` (Prewarm hook); `internal/voiceframe/frame.go` + `prewarm.go`; `internal/voicechild/haru_leg.go` (full); `internal/voicechild/pipeline.go` (clear/enqueueSay/playbackStream/dropQueued sites/retractFirstSentence/dropQueuedSaysInRange/trimEchoWindowByRunes/teardown); `internal/voicechild/child.go` (handleRetract/prewarm stash/emit funcs); `internal/voicechild/keys.go` (retractPayload, emitters); `internal/voicechild/providers_wiring.go` (handleKeysFrame/handleKeys); `internal/voicechild/omni_leg.go` (dispatch/audioChunk/ActivePipe/gap watch/CloseStream/OutReader/Teardown); `internal/voicechild/clips.go` (prewarmRender); `internal/voicechild/providers/haru_engine.go` (Acquire/release/normalize/Temperature); `internal/daemon/voice_omni_wiring.go` (H15 block/omniLegActive); `internal/daemon/voice_wiring.go` (routeFrame haru/attribution cases, run-turn stamp, talk-loop seams incl. RecordSpokenLine/RecordOpeningHistory, recordOpeningHistory, manager AnswerHoldMs, dial Prewarm closure); `internal/daemon/voice_keys.go` (haru emission/sendKeysFrame); `internal/daemon/voice_haru.go` (admission/HaruPoolConfigured/cardBlob/addr); `internal/daemon/voice_prewarm.go`; `internal/daemon/voice_answer_hold.go`; `internal/daemon/voice_local_rpc.go`; `internal/daemon/voice_haru_invariant_test.go` (H7 pin); `internal/daemon/voice_employee.go` (persistExchange); `internal/config/schema.go` (haru normalize/HaruCardConfig/EmployeeLegConfig) + `config.go` (load boundary); `cmd/meept/voice.go` (file-mode selects/copyMicFile/drainSpeakerFile/setupLiveSpeaker/resolvedRecordDir/openRecordingFile/validate/event render); `cmd/meept-voice/main.go`; `internal/agent/voice_spoken_guard.go`; `internal/tui/haru_status.go`; `docs/workflows/haru-leg.md`; full diffs of all 24 commits; `internal/voiceframe/prewarm.go`.

## Files NOT read

`internal/voice/localsplice.go` and the link coordinator (relied on AGENTS.md contract); `internal/voice/haru/speechcpp.go` beyond the H3 hunk; `internal/voice/events.go` beyond the a6df hunk; `e2e/suites/haru-leg/helpers_test.go` + `testdata/haruchild/main.go` (grep-level only); `internal/voicechild/haru_e2e_test.go`/`haru_fake_test.go`/`haru_leg_lifecycle_test.go`/`retract_pin_test.go`/`omni_gap_watch_test.go`/`talkloop_omni_rows_test.go`/`talkloop_test.go` (diff hunks + targeted greps, not full files); `internal/agent/loop.go` (voiceDeltaCommit site); `ui/flutter_ui/**` beyond the b53d07e1f diff; `internal/voice/clipstore/sweeper.go` beyond the P1-3 hunk; `internal/llm/supervisor.go`; session store internals; `internal/voice/childproc.go` (grep hits only).

## Refuted (checked, no defect)

1. **(b)** a6df309da as a third transcript writer — ring-only, no `AppendTranscript` caller.
2. **(b)** opening branch `RecordOpeningHistory` conflict — session-history + heard-row writes fire only on the no-turn path; no collision with RunTurn rows.
3. **(c)** retract after a played edge on a settled draft — impossible; `t.cur` is nil after `clearPipeline`.
4. **(c)** retract × H16 generation guard — disjoint state (sayQueue/echoWin vs omniStream); omni-leg retract is a no-op.
5. **(d)** touch-after-close timer re-arm — nil check + buffered wake; no leak.
6. **(d)** gen check racing the swap — re-check after unlock closes both pipe ends; single-dispatcher serialization.
7. **(e)** non-zero exit on a natural EOF mic — `copyMicFile` returns nil at EOF; ctx-cancel suppressed.
8. **(e)** EvalSymlinks /var prefix — base-name containment verified live for both configured and defaulted dirs.
9. **(f)** live ccid colliding with `prewarm:<employee>` — reserved prefix + exact-id lookup; live keys lines refused.
10. **(f)** the fix removing a needed fallback — the prewarm render path is intact (own-id lookup, fail-closed ok:false); the removed `'__last'` stash was the bug.
11. **(g)** fallback shadowing a legitimate 0 — 0 is the documented silence class, normalized to 0.6 at the load boundary by design; positive values ride verbatim; no per-employee temperature override exists.
12. H4/A9 orphaned duck window — `dropQueued` is a complete retired-at-entry detector at the inject call site (set in clear's critical section, reset only by a fresh say/gen-matching playback).
13. H16 played-edge suppression — `omniOutReader` drops on `dropQueued || playGen != gen` before writing and before the stamp; phantom edges cannot fire.
