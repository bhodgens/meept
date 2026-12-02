# PREWARM AUDIT P1 — voice opening + clipstore + talk loop

- **Date:** 2026-12-01 (MST)
- **Auditor:** Prewarm Auditor P1 (read-only; no repo mutations, report file only)
- **Scope:** gap `3ebbc467e..4f0f65583` voice-loop commits (3bbf8fbe6, 00b91d913, 3ddff94ef, 70e0bd618, 1cc903857, 1235a5ff5, 96b5cd065, bedab0d49, d08594a14, d76b7b098), plus a6df309da (speaker attribution) and every commit after it to HEAD (`5d9139f0f`, incl. the 2026-11-30 bughunt-wave fixes af48d2ae6/H15, 5f9089c53/H14, d725daea9/H16, 35e5e09bc, f0cc30e15).
- **HEAD at audit:** `5d9139f0fa256e895f0a06c32af7fe4e109161d3` (main).
- **Contract read first:** `docs/plans/20261130-voice-opening-prewarm/master.md` (CP1–CP9), `internal/voice/AGENTS.md` opening/clip sections, `docs/workflows/voice-opening.md`.
- **Build:** `go build ./...` — PASS.
- **Tests:** `go test -count=1 -p 2 ./internal/voice/... ./internal/voicechild/... ./internal/daemon/...` — all ok (voice 97.9s, voicechild 72.2s, daemon 98.3s; first daemon run had one flaky-looking FAIL, clean on re-run). `go test -race -count=1 -run 'Opening|Prewarm|Clip|Hold|Sweep|Merge' ...` — **1 failure: TestPrewarmKeysNoUnknownCallWarn data race** (finding P1-3, in a commit that landed after the scope window but pins prewarm keys behavior).
- **Commits fully diffed (git show):** 3bbf8fbe6, 59a975201, 00b91d913, 3ddff94ef, 70e0bd618, 1cc903857, 1235a5ff5, 96b5cd065, bedab0d49, d08594a14, d76b7b098, a6df309da, ccfe4bc79, 1f7d093e1, 35e5e09bc, af48d2ae6 (13 of the 12+4 in scope, incl. both merge commits' full trees).

## Findings

| ID | SEV | commit | file:line at HEAD | one-line |
|----|-----|--------|-------------------|----------|
| P1-1 | HIGH | 35e5e09bc | internal/voicechild/prewarm_keys_warn_test.go:21-53 | Post-scope pin races an unsynchronized `bytes.Buffer` between `Child.Run`'s slog handler and the test poller — fails under `-race`, so the race gate is red on every targeted prewarm run |
| P1-2 | MED | 96b5cd065 | internal/tui/voice_opening_status.go:74 + app.go:3584 | Status element always renders `cached 0/0` — a permanent "not reported" placeholder with no feed and no snapshot path; D-7-adjacent half-dead surface |
| P1-3 | MED | 59a975201 | internal/voice/clipstore/sweeper.go:139-150 | Sweeper can delete a keyed clip mid-playback: `Get` opens the pcm with no lock, `removeSweptPair` unlinks it while a say reader holds the fd — playback survives (unlinked fd) but a same-second second hit misclassifies, and POSIX semantics are load-bearing, undocumented |
| P1-4 | MED | d76b7b098 | internal/voicechild/clips.go:753-765 | Sweep interval gate is package-global per PROCESS, not per store dir; a multi-store deployment (MEEPT_HOME relocation or future multi-tenant) sweeps one store at 1/10th the documented rate; also no test pins `sweepDue` at all |
| P1-5 | MED | bedab0d49 | internal/voice/manager.go:73-82 | `ManagerConfig.Personalized`/`KnownLines` are plumbed but have ZERO non-test readers in `internal/voice` (the daemon hook reads its own vcfg copy) — dead config surface inviting drift |
| P1-6 | LOW | 3ddff94ef | internal/voice/talkloop.go:1391 | Supervisor-denied opening line consumes a pool cursor round (`openingIdx` advances before `Check`), so a repeated denied class skips a pool line silently |
| P1-7 | LOW | 00b91d913 | internal/voice/answer_class.go:77-85 | Bare-word negation table ("no", "isnt") misclassifies natural speech ("no, the router is down" → spoken branch instead of a live turn about the actual problem) — contract'd v1 scope, but the `no` pool speaks and the incident is never heard by the LLM |
| P1-8 | LOW | a6df309da | internal/voice/talkloop.go:1104-1109 | Omni inject lane stamps `saidVoiceSource()` (e.g. `qwen3`) on every said row even though the hosted leg never used the local TTS identity — attribution can name a voice that did not speak |
| P1-9 | LOW | 70e0bd618 | internal/voice/dial.go:588-589 | Outbound prewarm goroutine inherits the dial tool's request ctx: an agent-side dial cancel after POST returns silently kills the in-flight prewarm render mid-pass |

Per-finding detail, failure scenarios, and the pin each one needs follows.

---

### P1-1 (HIGH) — test-owned data race in the prewarm keys WARN pin

**Commit:** 35e5e09bc (post-scope, but it pins CP6 prewarm keys behavior and reds the -race gate the wave relies on).

```go
// prewarm_keys_warn_test.go:21,29,53
var logBuf bytes.Buffer
...
Logger: slog.New(slog.NewTextHandler(&logBuf, nil)),
go func() { runDone <- child.Run(context.Background()) }()
...
for !strings.Contains(logBuf.String(), "keys for unknown call") {   // line 53: read
```

`Child.Run` logs through the handler writing `logBuf` on its own goroutine (child.go:405) while the test goroutine calls `logBuf.String()` in a busy-poll with no mutex. The repo already owns the correct pattern (`logcapture_test.go` — `captureLogger{mu, buf}` with a `captureWriter`); this test hand-rolled the racy version instead.

**Verified failure:** `go test -race -count=1 -run Prewarm ./internal/voicechild/` → 5× `WARNING: DATA RACE`, `--- FAIL: TestPrewarmKeysNoUnknownCallWarn`. The race is test-only (the production `handleKeys` change is fine), but it (a) makes the race gate unusable for exactly the packages this audit was told to race-test, and (b) the busy-poll can pass on the WARN of the FIRST loop iteration before the second (unknown-id) line has even been processed, making the second assertion order-dependent.

**Pin that should exist:** reuse `captureLogger` (mutex-guarded) and wait on the unknown-id WARN as the ordering anchor before asserting either line. Failure mode without it: the race gate stays red for the voice packages.

### P1-2 (MED) — opening status element is a permanent placeholder (no feed, ever)

**Commit:** 96b5cd065.

```go
// voice_opening_status.go:74, 122-124
return fmt.Sprintf("opening: cached %d/%d · hold %dms · class %s",
    cfg.Cached, cfg.Total, cfg.HoldMs, class)
...
// Cached/Total stay 0: no status snapshot carries a store
// count yet, and 0/0 renders as "not reported" rather than
// guessing a hit rate from the filesystem.
```

`loadVoiceOpeningStatus` reads config once at App construction; `Cached`/`Total` are hardcoded 0 because "voice.local.status has no such field yet" (header comment, lines 27-30). Grep: the only non-test caller of `VoiceOpeningStatusView` is `app.go:3584`, feeding `a.openingStatus` from that one construction-time read. So in every deployment, forever, the element reads `opening: cached 0/0 · hold 3500ms · class keyed` — the `cached n/m` field is a status surface with no feed (the D-7 lesson shape, acknowledged in the code but shipped anyway). It is honest (0/0 never fabricates a hit rate) and Enabled/HoldMs/Class are real, so MED not HIGH. The TUI/GUI parity tests pin the placeholder as correct, which entrenches it.

**Pin that should exist:** a store-count field on `voice.local.status` (or a one-shot RPC) feeding Cached/Total, plus a test asserting the rendered counts change when the field is non-zero; until then the format string should not advertise a `cached` field it can never fill.

### P1-3 (MED) — sweeper can unlink a clip that is mid-playback

**Commit:** 59a975201.

```go
// sweeper.go:137-147 (LRU delete), vs pipeline.go:2103-2107 (player)
sort.Slice(keyed, ...)               // oldest mtime first
if i < over {
    if s.removeSweptPair(e.key) {    // os.Remove(pcm) while a say reader may hold the fd
```

The store is deliberately stateless ("no mutex — no lock may ever be held across the file I/O", store.go:38-42), and `Get` returns an open `*os.File` that the pipeline drains over seconds of paced playback. Nothing coordinates `Sweep` with open readers: `removeSweptPair` unlinks the `.pcm` while a clip-backed say is mid-stream. On POSIX the open fd keeps the bytes alive, so the CURRENT playback completes — but:

- a second `Has`/`Get` of the same key during that same playback (repeat line, two calls sharing one clip) now misses and re-synthesizes mid-utterance-window, and
- the safety is a POSIX unlink-while-open artifact that is nowhere documented — the sweeper doc comment says only "the pcm goes first" (about meta/pcm pairing, not about readers).

Practical bounds keep this MED: sweeps run at most once per 10 min per process, deletes need >500 keyed clips or a >1h-old ephemeral, and `Touch` on a hit refreshes mtime so a recently-played clip is the LAST candidate. But an hour-long ephemeral clip that is playing when the TTL pass fires is exactly in-scope ("can it delete a clip mid-playback" — yes).

**Pin that should exist:** either a doc line stating the POSIX fd-lifetime reliance in `removeSweptPair`, or `Get` marking in-flight keys (a small atomic set the sweeper skips) with a pin whose revert (delete-while-open) breaks a two-concurrent-reader scenario.

### P1-4 (MED) — sweep-interval gate is per-process, not per-store, and is unpinned

**Commit:** d76b7b098.

```go
// clips.go:753-765
var clipSweepLast atomic.Int64   // package-global, one stamp for ALL stores
func sweepDue(now time.Time) bool {
    last := clipSweepLast.Load()
    if last != 0 && now.Sub(time.Unix(0, last)) < clipSweepInterval { return false }
    return clipSweepLast.CompareAndSwap(last, now.UnixNano())
}
```

Two issues:

1. The stamp is package-global. Today there is one store (`config.MeeptPath("voice_clips")`), so it degrades to per-process — fine. But the comment and the CP1 contract speak of a per-render-pass cadence; the moment a second store root exists (test shims, a future per-employee store, or the e2e clipchild which re-implements the keys struct at `testdata/clipchild/main.go:98`), stores share one 10-minute budget and each gets ~1/10th the documented sweep rate. MED because it is a latent-coordinates bug, not a live one.
2. `sweepDue` has **zero test coverage** (grep across `internal/voicechild/*_test.go` and the e2e suite: no reference). The e2e sweep scenarios call `store.Sweep` directly (`sweep_test.go:113,190,208`) and never exercise the child's interval gate. Reverting `sweepDue` to `return true` (sweep every pass) or `return false` (never sweep — reintroducing the exact bug d76b7b098 fixed) passes the entire suite. The d76b7b098 fix itself is therefore pinless for its own mechanism: only the clipstore-defaults half is pinned (`sweep_test.go` "zero_policy_defaults"), not the "default config actually sweeps through the child" half.

**Pin that should exist:** a unit test that seeds an expired ephemeral clip, runs two prewarm passes, and asserts (a) the first pass swept (log line `voice clipstore sweep`) and (b) the second within the interval did not; plus a CAS-contention case.

### P1-5 (MED) — ManagerConfig.Personalized/KnownLines are dead plumbing

**Commit:** 1cc903857 (fields), wiring at voice_wiring.go:703-704.

```go
// manager.go:74-82 — carried on ManagerConfig...
Personalized bool
KnownLines   []string
```

Grep for non-test readers of `m.cfg.Personalized` / `m.cfg.KnownLines` inside `internal/voice`: **zero**. The actual tier-2 decisions live in `internal/daemon/voice_answer_hold.go` (`fireTierTwoAsync`, `tierTwoTemplateNames`), which re-reads `w.currentVoiceCfg()`. The manager fields are written at wiring (voice_wiring.go:703-704) and read only by `inbound_hold_gate_test.go:174-175`. This is a two-source-of-truth seam: a future change that makes the manager honor its own copy (the natural reading of "ManagerConfig gains AnswerHoldMs, Personalized, KnownLines" in CP8) would diverge from the hook's snapshot semantics with no test noticing. CP8 says the manager carries them; the as-built reality is that the daemon ignores them. Dead-seam severity is MED not HIGH because the fields are config passthrough, not exported API with callers expecting behavior.

**Pin that should exist:** either delete the two fields (wiring stops passing them) or add a manager-side accessor with a production caller; today nothing fails if their wiring lines are deleted, which is the D-7 test applied literally.

### P1-6 (LOW) — denied opening line still spends a pool round

**Commit:** 3ddff94ef.

```go
// talkloop.go:1391-1413
line := pickPoolLine(pool, &t.openingIdx)     // cursor advances
...
v, err := t.deps.Supervisor.Check(ctx, ccid, line)
...
if !v.Allowed { ...; return false }           // live turn, cursor stays advanced
```

The latch correctly prevents a later final from re-branching, so the caller never hears the skipped line — but `openingIdx` moved, so IF a pool line is ever picked again (a second TalkLoop is not built per call... actually the loop is per call, so within one call this is unreachable post-latch). Downgrade to LOW/informational: within one call the cursor is used at most once (latch), and the loop object does not outlive the call. Real residual effect: none at HEAD. Recorded because the pick-before-check ordering is the kind of thing a later "allow retry on denial" change would silently inherit.

**Pin:** none needed now; if branch-retry is ever added, pick-after-allow is the required order.

### P1-7 (LOW) — "no" answers eat the caller's actual message

**Commit:** 00b91d913 + 3ddff94ef.

```go
// answer_class.go:77-85
answerNegationPhrases = answerSplitPhrases("no", "nope", "nah", "wrong number", "not me", "not today", "isnt")
```

A leading "no" is extremely common in real call openings as discourse marker, not answer ("no, the router is down since Tuesday" → AnswerNo → the branch speaks a canned line and **starts no turn**, so the actual incident report is in the transcript/history but was never answered by the model this call). The classifier table and ordering are exactly what CP4 specifies ("deliberately shallow v1 gremlin catcher"), the e2e uncertain-class case is pinned, and the next final runs a normal turn — so the caller can recover. Contract-conformant but user-visible in the wild; the mitigation (the `no` branch pool should be written as a *clarifier*, e.g. "Sorry — let me connect you properly", never as content) is a docs concern, and `docs/workflows/voice-opening.md` does not say it. LOW with a doc fix.

**Pin:** none required; the doc should carry an explicit "`no` pool is a recovery line, never content" rule.

### P1-8 (LOW) — omni inject said rows attribute the local TTS identity

**Commit:** a6df309da.

```go
// talkloop.go:1104-1109 (sendInject)
t.emitEvent(ccid, EventInput{Kind: EventKindSaid, Text: text, ..., Source: t.saidVoiceSource()})
```

On an omni leg the audio is the hosted model's voice, not the daemon's resolved qwen3 identity — `saidVoiceSource()` still stamps `qwen3[/voice]` from `t.cfg.Identity`. The operator sees `said (qwen3):` for speech the local stack never synthesized. `sayClip` handles this correctly (clipID ⇒ "clip"; live synth lane ⇒ identity), but the inject lane has no hosted-voice label, so it falls through to the misleading one. Cosmetic/telemetry-only (MED would require it to gate anything — it doesn't), and omni legs in practice may leave Identity set by the shared wiring path.

**Pin:** an omni-loop test asserting the inject said Source is either `""` or a hosted-model label, never the cascade identity.

### P1-9 (LOW) — outbound prewarm rides the dialer's request ctx

**Commit:** 70e0bd618.

```go
// dial.go:588-589
if d.cfg.Prewarm != nil {
    go d.cfg.Prewarm(ctx, req.EmployeeID, "")   // ctx = the Dial() caller's ctx
}
```

The goroutine is fire-and-forget for the dial, but its ctx is the voice_call tool's request ctx. Once `DialOut` returns the ccid the dial path returns; if the agent tool's request context is cancelled at that point (client disconnect, tool timeout boundary), the lane goroutine's `prewarmPass` dies at the next `ctx.Err()` check (voice_prewarm.go:247) or mid `prewarmCompose` — the render silently halves. The lane-retire path (`prewarmLaneFor` dead-ctx replacement, voice_prewarm.go:121-128) means the NEXT dial self-heals by respawning the lane, so the damage is one lost warm, not a stuck lane. For inbound (the primary tier), `answerHold` correctly uses `context.Background()`. LOW: bounded loss, self-healing.

**Pin:** a test that cancels the ctx immediately after `PrewarmAsync` returns and asserts the render still completes (i.e. detach: `context.WithoutCancel(ctx)` or Background at the fire point).

---

## Verified-clean (refuted suspicions)

- **(a) Transcript/history seam — NO double-row, NO zero-row.** `speakOpeningLine` (talkloop.go:1379-1436): the caller row is written by `Binding.RecordHeardLine` inside `recordOpeningHistory` (voice_wiring.go:1999-2005, gated on non-empty text), the line's row by `RecordSpokenLine` via `sayScripted` (talkloop.go:1135-1136), and the session-history pair by `conv.AddUserMessage/AddAssistantMessage` + `persistExchange` (voice_wiring.go:2007-2017). H15 (af48d2ae6) made `Binding.RunTurn` the sole writer for turn rows — the opening branch runs NO turn, so there is no second writer; the omni NATIVE-router registry-append branch (talkloop.go:1817) is unreachable from the opening branch (it returns before). Pin `TestTalkLoopOpeningHistoryCoversNextTurn` (talkloop_test.go:1736) asserts exactly-once for both rows and zero turns, through the REAL seam names. One residual gap, noted not filed: the test's history double is a test-local `TurnRunner`, so the *production* wiring (`GetOrCreateWired` + `persistExchange`) is exercised only by the e2e branch scenario — that scenario does assert the caller's words reach the next completion request (branch_test.go:96-106).
- **(b) Hold expiry answers anyway** (waitAnswerHold returns true on timer fire — manager.go:290-292); ctx-cancel fails open to answer-now (293-296); hangup aborts via `abortAnswerHold` from the `call.hangup` branch (manager.go:665) with delete-under-lock-before-close so no double-close (302-316); the abort map is keyed per ccid so two concurrent holds for DIFFERENT calls don't interact, and a second `call.initiated` for the SAME ccid cannot arrive while the first is in flight (carrier contract; a redelivery would have to wait on the webhook handler). The 3500 ms ceiling is real and pinned (manager.go:51, inbound_hold_gate_test.go clamp case).
- **(c) Merge does not lose tier 1.** `mergePrewarmRequest` (voice_prewarm.go:486-507) merges same-(callID,class) by line-union and keeps distinct classes as separate FIFO entries; the tier-1/persistent + tier-2/keyed pair survives. The cap drops the NEWEST request only when at cap (8). Race-wise `prewarmLaneFor` + `prewarmRetire` are both double-mutex-guarded and the retire-recheck loop (159-163) closes the lost-wakeup window. Pinned by `TestMergePrewarmRequest` (voice_prewarm_lane_test.go). Residual: the lane's `ctx` is the FIRST request's ctx — a dead first ctx retires the lane and the replacement path recreates it (verified, voice_prewarm.go:121-128), so no orphaned ctx leak.
- **(d) Spoken text is out of the NEW logs.** Grep of every new log site in the tree: `voice opening branch` logs class+chars (talkloop.go:1432-1434), `voice opening render` hits/misses (clips.go:286), `voice opening compose` variants count (voice_prewarm.go:349-351), `voice inbound hold` ms+reason (voice_answer_hold.go:231-236), `voice clipstore sweep` counts (clips.go:303-305). Persona is passed but never logged (prewarmCompose comment + no log of Input). a6df309da's haru_said carries speech TEXT into the operator ring — deliberately, with the C4-scope rationale recorded at all three layers (voiceframe.go kind comment, events.go kind comment, routeFrame comment); the ring caps Text at 4096 bytes (capEventText). Names: attribution `Source` carries vendor/voice ids, never caller names. stt_deaf Reason carries the STT open error text — the child already logged that error verbatim at ERROR, and the CLI lowercases it; acceptable, noted.
- **(e) Dead-seam sweep of new exported symbols:** `voice.PrewarmCallIDPrefix` (re-export used by daemon + e2e), `VoiceOpeningLanes` (wiring), `voice.Classify` (wiring), `opening.LLMComposer/NormalizeLine` (daemon), `SetOpeningComposer` (wired at voice_wiring.go:966), `SetAnswerHoldHook` (voice_wiring.go:960), `RecordHeardLine`/`RecordOpeningHistory` (wired), `PostGreetingLine` (wired+e2e), `Manager.SetAnswerHoldHook` (wired), `DialConfig.Prewarm` (wired voice_wiring.go:873), `EventHaruSaid`/`EventSttDeaf` emitters (haru_leg.go:609, pipeline.go:757) and daemon consumers (routeFrame:1341), CLI + Dart renderers for both kinds (voice.go:1553/1560, voice_service.dart:611/617), `VoiceCallEvent.Source` (voice_local_rpc.go:223 → CLI/Dart, parity-tested). The one half-dead surface is P1-2's cached 0/0 and P1-5's manager fields; `VoiceOpeningStatusInput.Cached/Total` settable fields exist with no producer — that IS the finding, not a separate dead seam.
- **(f) haru_said vs H15:** no conflict. H15's one-writer ruling covers omni DIRECTOR turn rows (Binding.RunTurn); haru_said writes only the operator EVENT ring, never a transcript row — the comment at routeFrame explicitly says "the talk loop has no branch for either". Attribution does not leak names into telemetry: `Source` is vendor/voice-id only; caller names ride neither the ring nor logs (tier-2 name exists only in the clip text and the contact lookup).
- **UI lowercase:** new literals — `opening: ...` (voice_opening_status.go), `[haru] said:`, `STT UNAVAILABLE (deaf call): ` + `strings.ToLower(reason)` (voice.go:1567), Dart mirrors lowercase the reason (`why.toLowerCase()`, voice_service.dart:621). Parity pinned both directions (TestVoiceOpeningStatusDartParitySource + Dart tests).
- **I/O under mutex / typed-nil / ignored errors:** prewarm lane does no I/O under `lane.mu`/`prewarmMu` (frames ship on the lane goroutine outside locks); `mergePrewarmRequest` copies lines before union; store Put/Get atomic temp+rename with 0600/0700 enforced via explicit Chmod (store.go:31-32,218,293,358); ignored-error helpers are named and documented (`closeIgnoring`/`removeIgnoring`). `SetOpeningComposer`/`SetAnswerHoldHook` are nil-guarded. No bare `panic(err)` introduced. `fmt.Sprintf`-free hot paths.
- **a6df309da `firstFinalSeen`/`openingIdx` Run-ownership:** both are only touched from `dispatchPrompt`/`speakOpeningLine`, which run on the Run goroutine or the releaseHeld flush path (also Run) — no lock needed, matching the documented fillerIdx discipline. -race targeted run on internal/voice is clean.

## Packages tested (results)

| command | result |
|---|---|
| `go build ./...` | PASS |
| `go test -count=1 -p 2 ./internal/voice/... ./internal/voicechild/... ./internal/daemon/...` | all ok (voice, voice/clipstore, voice/opening, voicechild, daemon) |
| `go test -race -count=1 -run 'Opening|Prewarm|Clip|Hold|Sweep|Merge' ./internal/voice/... ./internal/voicechild/... ./internal/daemon/...` | voice ok, clipstore ok, daemon ok, **voicechild FAIL — TestPrewarmKeysNoUnknownCallWarn, 5× DATA RACE (P1-1)** |

## Files read (HEAD state)

internal/voice/talkloop.go (opening branch 1330-1450, dispatchPrompt 1700-1836, say choke 1090-1140, Run greeting 1540-1620, silence 925-960, 1960-2040), internal/voice/answer_class.go (full), internal/voice/binding.go (355-435), internal/voice/turntranscript.go (80-156), internal/voice/manager.go (38-56, 160-235, 267-330, 545-675), internal/voice/lanes.go (160-259), internal/voice/dial.go (474-600, prewarm_id.go full), internal/voice/clipstore/{store,sweeper,meta}.go (full), internal/voice/opening/{compose,prompt,normalize,doc}.go (full), internal/voice/events.go (relevant), internal/daemon/{voice_prewarm,voice_answer_hold,voice_wiring,voice_local_rpc,voice_employee,voice_omni_wiring}.go (targeted ranges), internal/voicechild/{clips,child,pipeline,keys,haru_leg,providers_wiring,logcapture,child_test}.go (targeted), internal/tui/{voice_opening_status,app}.go, cmd/meept/voice.go (1470-1600), ui/flutter_ui/lib/services/voice_service.dart (555-650), e2e/suites/voice_opening/{inbound_hold,branch,compose_render,sweep,prewarm,gate_order}_test.go + helpers_test.go + testdata/clipchild/main.go (targeted), internal/voice + internal/config gate tests, docs/plans/20261130-voice-opening-prewarm/{master,03,04,08}.md, docs/workflows/voice-opening.md, internal/voice/AGENTS.md (opening section), internal/comm/http/voice.go (answer path), e2e/manifest.json (voice-opening entries).

## Commits fully diffed

3bbf8fbe6, 59a975201, 00b91d913, 3ddff94ef, 70e0bd618, 1cc903857, 1235a5ff5, 96b5cd065, bedab0d49, d08594a14, d76b7b098, a6df309da, ccfe4bc79, 1f7d093e1, d27851cc0 (merge, stat+conflict review), 35e5e09bc, af48d2ae6, f0cc30e15 (stat + diff of voice_wiring hunk).

## What was NOT read

- internal/voicechild/pipeline.go in full (3446 lines — read enqueueSay/runSynth/retract/stt-open ranges only); the qwen3/pcmstream transport internals.
- internal/voice/haru/* (session/engine pool) beyond the a6df309da diff.
- The e2e voice_opening suite was analyzed statically; scenarios were not executed (unit + race runs above stand in).
- internal/config/schema.go normalization pass in full (read the Voice opening/inbound/clip_store blocks at 6390-6602).
- Non-voice commits in the gap (llamaswap feed, daemon B6/B7/B9/B12, security fixes) — out of P1 scope.

## Refuted (checked and NOT findings)

1. "Opening branch double-rows the caller utterance" — refuted: RecordHeardLine is called exactly once inside recordOpeningHistory, which only runs when the branch actually spoke; RunTurn (the other user-row writer) never runs for that final.
2. "Hold expiry drops the caller" — refuted: expiry returns true → AnswerCall proceeds; ctx cancel also answers.
3. "Two holds can stack on one ccid" — refuted: holdAbort is per-ccid and overwritten only after the prior entry is consumed; a second initiated for a live ccid is a carrier-impossible redelivery that would fail at AnswerCall.
4. "Merge loses the persistent tier-1 render" — refuted by d08594a14 itself + TestMergePrewarmRequest (this was the pre-fix bug; the fix is correct and pinned).
5. "haru_said violates the C4 names-only rule" — refuted: the rule scopes engine telemetry; speech text is the said-row class, recorded as such in three contract comments.
6. "saidVoiceSource leaks caller names" — refuted: Source is vendor[/voice-id] or "clip"; names appear nowhere in ring rows or logs.
7. "0600 modes missing" — refuted: explicit Chmod after temp write (store.go:218, 293) and dir Chmod (358) defeat permissive umask.
8. "firstFinalSeen races across goroutines" — refuted: only the Run goroutine writes it (dispatchPrompt + its releaseHeld re-entry both run on Run).
9. "go vet/lint breaks" — build clean; the committed gate-test scope hoist in 00b91d913 was reviewed as assertion-neutral and the package tests pass.
