# Bughunt audit C — Voice talk loop + omni leg + recording security

- **Repo**: /Users/caimlas/git/meept, branch main, **HEAD 3ebbc467e**
- **Range**: 4d1bcf6eb..3ebbc467e
- **Mode**: READ-ONLY. No files edited, no git state commands, no probe tests.
- **Contract read first**: `internal/voice/AGENTS.md`, `docs/agents/voice-invariants.md`, `internal/daemon/AGENTS.md`, `internal/agent/AGENTS.md`.

## Commits fully diffed

| SHA | Subject | Verdict |
|---|---|---|
| 292598f7e | token-level first-sentence retraction in the talk loop | **Does not restore first-sentence-early. Emits a frame the child never handles. C1-C1, C1-C4, C1-C5.** |
| 624d9d372 | omni director lane survives streaming-say; dedupe sink retired | **Retiring the dedupe re-opened duplicate transcript rows on every omni turn. C1-C2. Zero tests shipped.** |
| e09615e1c | S4 barge-in driver + S6 dual-boot ring race | Production S6 pump fix is real; S4 is telemetry-only; driver changes are reasoned, assertions kept. No weakening found. |
| 75b2a74ef | refuse to overwrite symlinked recording paths | Guard covers 1 of 4 output paths; **converts a loud failure into a silent no-recording**. C1-C6, C1-C7. |
| 7f4b24443 | reject symlinked recording inputs (file-mode mic) | Guard correct at the helper; **caller swallows the error** (C1-C8). 5-line header-strip comment deleted (LOW). |
| c13848a0e | file-mode recording artifacts 0600 (prior wave) | Still 0600 at HEAD for every path; `tightenRecordingMode` present on all 4 output paths. OK. |

## Packages tested

```
go build ./...                                                                   ok
go test -count=1 -p 2 ./internal/voice/... ./cmd/meept-voice/... \
    -run 'Retract|Stream|Omni|Symlink|Record'                                    ok (all pkgs)
go test -count=1 -race -p 2 ./internal/voice/ -run 'Retract|FirstSentence|TalkLoop'   ok
go test -count=1 -p 2 ./cmd/meept/ -run 'Record|Symlink|Out|Mic|Wav|Speaker'       ok
go test -count=1 -p 2 ./internal/daemon/ -run 'Omni|Transcript|RunTurnSource|Binding.*Row'   ok
```
All green — none of the findings below is caught by an existing pin.

## Findings

| ID | SEV | commit | file:line @HEAD | one-line finding |
|---|---|---|---|---|
| C1-C1 | HIGH | 292598f7e | internal/voicechild/child.go:551-554 | `event=retract` has no consumer: voiceframe has no constant, child dispatch drops it at DEBUG. The retract frame is dead on arrival. |
| C1-C2 | HIGH | 624d9d372 | internal/voice/talkloop.go:1940, 2416 + internal/voice/binding.go:320,345 | Retiring `omniDedupeSink` left no dedupe: every omni turn writes the USER row twice (binding + loop), and any turn with a remainder writes the ASSISTANT row twice (full reply + remainder fragment). |
| C1-C3 | HIGH | 292598f7e | internal/voice/talkloop.go:2794-2891 vs 2346 | `publishFirstSentenceBoundary` is called only from `playVerdict`; `streamSayTurn` never registers a boundary. On the streaming path (the path the commit claims to restore) the retract can never fire. |
| C1-C4 | HIGH | 292598f7e | internal/agent/loop.go:3025-3032, 3091-3126 | The agent delta bridge still commits deltas as ONE batch after the full stream ("NO token-level streaming"). The streamer gets the whole reply at once, so first-sentence-early is NOT restored in production; the e2e itself says so (voice_stream_test.go:861-867). |
| C1-C5 | MED | 292598f7e | internal/voice/talkloop.go:2568-2571, 2622-2626 | `nsent` is hardcoded to the full boundary, so `boundary_after` is always 0 — the "decrement" is vacuous. `firstSentenceBoundary` is written under `interruptMu` (publish) but read/written after `Unlock` in cancel/unpublish (data race by inspection). `publish` reads `t.cur`, not the `p` the verdict belongs to. Reason filter is allow-by-default: `"farewell"` (line 1169) also emits a retract. |
| C1-C6 | MED | 75b2a74ef | cmd/meept/voice.go:540-548 | `--out` open failure used to `return fmt.Errorf("create out file: %w")` (call fails loudly). Now `slog.Debug` + `return nil` — the call proceeds with no recording and no stderr, for ANY open error (EACCES/ENOSPC/EISDIR), including the symlink refusal the same commit introduces. |
| C1-C7 | MED | 75b2a74ef | cmd/meept/voice.go:2754, 1094, 1275/1281, 2728 | The symlink guard protects only `--out`. The DEFAULT-ON playback tee (`newSideRecorder`, `.raw`), the mic tee (`-mic.raw`), and the meta JSON still use bare `OpenFile`/`WriteFile` which follow leaf AND parent-directory symlinks. `Lstat` on the leaf never sees a symlinked `--record DIR`. |
| C1-C8 | MED | 7f4b24443 | cmd/meept/voice.go:422 | `case <-micDone:` discards the error. A symlink-refused `--in` returns immediately from `copyMicFile`, the caller ignores it, waits out the speaker silence hangup (~45-90 s), and exits 0 with no stderr. The input guard is surfaced by the helper and swallowed by the caller. |
| C1-C9 | MED | dd72e04f2 (in range) | internal/voicechild/haru_leg.go:391-397, 92 | While ducked the pacer never drains `micQ`; the queue is 64 frames (1.28 s) but the duck cap is 130 frames (2.6 s). Every inject longer than 1.28 s drops the OLDEST caller mic chunks — Haru resumes having never seen up to 2.6 s of speech. |
| C1-C10 | LOW | 624d9d372 | internal/daemon/voice_wiring.go:205-211, 888-889, 2102; voice_omni_wiring.go:25,181-187 | Dead code: `omniBindingSuppress`, `omniDedupeMu`, `dropOmniDedupe` remain after their only writer was deleted; header comment still names the retired types. |
| C1-C11 | LOW | 624d9d372 | internal/voicechild/omni_leg.go:883-906; talkloop.go:1035-1046, 1508-1511 | `Last` and `TurnSeq` on inject frames are unconsumed by the child (`omniHandleInject` reads neither). "exactly one last=true per turn" is unenforceable and in fact ZERO go out when the whole reply streamed (`flushTurnEnd` returns early on omni, `p.turnEnded` never set). The "A8 stale-inject guard correlates via turn_seq" claim is daemon-side only. |
| C1-C12 | LOW | 7f4b24443 | internal/voice/clientaudio.go:118-123 | The 5-line comment explaining the 44-byte WAV header strip (and the garbage-audio-not-crash posture) was deleted in the hunk. |
| C1-C13 | LOW | pre-existing | internal/voice/stream.go:104-112 | `sentenceTerminatorIndex` splits on the first `.` byte: "3.14", "Dr.", "e.g." each cut mid-token. Not in scope commits; noted because C1-C4 makes it moot for now but it will bite when token streaming is restored. |

---

## C1-C1 — `retract` frame is dead on arrival (HIGH)

`git show 292598f7e` adds the producer only. `grep -rn '"retract"' --include=*.go` at HEAD returns exactly one production hit (the producer). `internal/voiceframe/frame.go:107-182` has no `EventRetract`. The child:

```go
// internal/voicechild/child.go:549-555
	case "keys": // ...
		c.failCall(frame.CallID, c.handleKeysFrame(line), "keys")
	default:
		// Unknown events (dtmf and friends) decode fine per C1; log and
		// continue so a voicemail-tree "press 1" never errors the call.
		c.logger.Debug("voicechild: unhandled frame event", "event", frame.Event, "call_id", frame.CallID)
	}
```

**Why defect**: the commit message and the code comments claim "the child decodes the control frame … telling it to drop the affected tokens and re-render from the remaining boundary". No such decoder exists. The commit's own comment at talkloop.go:2607-2609 even admits "unknown events are ignored, so an old child is byte-identical" — but there is no NEW child either. The unit test (`TestTalkLoopFirstSentenceRetractControlFrame`) asserts only that the daemon's `Send` seam saw a frame; it never crosses the wire.

**Failure scenario**: none audible (the frame is inert) — which is the point: the feature is a dead seam. Any future work that relies on "retraction is implemented" is building on nothing. The commit's "Gate: … voice-omni e2e green" is vacuous for this change: nothing in e2e looks for a retract.

**Pin that should exist**: a `voiceframe.EventRetract` constant + a child-side handler test (real `Child.handleLine` with a `retract` frame → asserts the pipeline's re-render buffer changed), and an import pin that the daemon constant and the child constant are the same symbol.

## C1-C2 — Omni transcript rows duplicated after dedupe retirement (HIGH)

Pre-624d9d372: `omniDedupeSink` suppressed `Binding.RunTurn`'s rows while the director dispatch was in flight; the loop's `appendTurnRow` rows were the record. Post-624d9d372: the sink and runner are deleted, and BOTH writers land in the same store (`binding.go:267` registers `b.deps.Calls` as the `TurnTranscriptSink`, i.e. the same `CallStore` `RunTurn` writes to):

```go
// internal/voice/binding.go:320,345 — Binding.RunTurn (via bindingTurnRunner.Run, the Turns.Run the loop calls)
	if uErr := b.deps.Calls.AppendTranscript(ctx, ccid, TranscriptLine{Role: "user", Text: stored, At: time.Now().UTC()}); uErr != nil {
	...
		if aErr := b.deps.Calls.AppendTranscript(ctx, ccid, TranscriptLine{Role: "assistant", Text: reply, At: now, Source: RunTurnSourceFor(ccid)}); aErr != nil {
```

```go
// internal/voice/talkloop.go:1939-1941 — spawnPipeline
	if t.deps.OmniLeg {
		appendTurnRow(ctx, ccid, "user", prompt, "")
	}
// internal/voice/talkloop.go:2414-2416 — playVerdict omni branch (remainder / guard-handoff verdicts)
		appendTurnRow(context.Background(), ccid, "assistant", vr.sentence, TranscriptSourceOmniInjected)
```

**Why defect**: the commit's justification ("the streamed-say path never writes a loop-side row — CT7 P4") is true for `streamSayTurn` but ignores that the completion path still routes remainder verdicts through `playVerdict`, and that `spawnPipeline` stamps the user row unconditionally on omni. Result per omni turn: **2 user rows always**; **2 assistant rows whenever `streamRemainder` is non-empty** (binding: full reply; loop: remainder fragment only — so the second row is also a *partial* duplicate). The commit title says the old code "dropped the only DIRECTOR row"; the new code doubles it.

**Failure scenario**: `meept voice local` end-of-call transcript printout (`voice.local.transcript`) shows every caller utterance twice and the reply twice for long replies; any eval that counts turns from the transcript is wrong; the `heard`/`said` ring is unaffected (separate lane) so the operator's live view hides it.

**Pin that should exist**: an e2e/unit assertion on **row counts per role** for one omni turn (1 user, 1 assistant), not `omniAwaitTranscriptRow`'s exists-check. `grep` shows no test at HEAD asserts a count on the omni leg, and 624d9d372 shipped zero test files.

## C1-C3 — Retract never fires on the streaming path (HIGH)

```go
// internal/voice/talkloop.go:2346 — the ONLY production caller of publishFirstSentenceBoundary
	if vr.allowed && t.publishFirstSentenceBoundary(ccid, vr.sentence) {
```

`streamSayTurn` (2794-2891) is the streaming path; it calls `t.sayStream` / `sendInject` directly and never `playVerdict`. `p.firstSentenceBoundary` stays 0 for the whole streamed prefix, so `cancelPipeline`'s gate `p.firstSentenceBoundary > 0` (line 2568) is false. The retract can only fire for a sentence that went through the supervisor-checked `playVerdict` — i.e. the non-streaming path or the remainder.

**Failure scenario**: with `StreamEnabled` on (the production posture), a barge-in after sentence 1 emits no retract; the commit's feature is inert exactly where it was aimed.

**Pin**: drive `streamSayTurn` through a real loop with a sink, barge-in after the first say, assert a retract (or, once C1-C1 is fixed, assert the child dropped the tokens).

## C1-C4 — First-sentence-early is NOT restored; the agent bridge still buffers (HIGH)

```go
// internal/agent/loop.go:3025-3032 (doc) and 3091-3126 (code)
// FINAL-REPLY-ONLY GATE ... a final text iteration commits it as ONE
// batch after the stream completes (NO token-level streaming — the tool-call
// decision is only knowable after the full response).
func (l *AgentLoop) voiceDeltaCommit(reply string) {
	...
	l.voiceDeltaFlushed = true
	text := l.voiceDeltaBuf.String()
	...
	if text != "" {
		l.invokeVoiceDeltaSink(l.voiceDeltaSink, text)
	}
```

The sink receives the entire reply in one `OnDelta`. `streamSayTurn` then drains all sentences in a tight loop — the "streamed prefix" and the "remainder" are indistinguishable in time. The e2e acknowledges this verbatim:

```go
// e2e/suites/voice-local/voice_stream_test.go:861-867
// The 1200ms scripted SSE pacing is observable only while the loop
// forwards deltas live; a final-reply-boundary buffer flush (agent-loop V1)
// legitimately emits both says together, so this fixture pins the WIRE
// CONTRACT, not the buffer policy owned by internal/agent. First-sentence-early
// timing is pinned non-vacuously in TestStreamedFirstSentenceEarly via the real
// voice.StreamSink seam.
```

`TestStreamedFirstSentenceEarly` calls `sink.OnDelta` by hand — it proves the talk loop's streamer works if fed early, not that production feeds it early. **The prior wave's "NOT restored" item remains NOT restored.** The commit title "implement token-level first-sentence retraction" is false on two axes: nothing is token-level, and nothing is early.

**Pin that should exist**: an e2e that drives the REAL agent loop with a scripted SSE stream (sentence 1 at t=0, sentence 2 at t=1.2 s) through a voice turn and asserts the first `say` frame's wall time precedes the second SSE chunk's arrival by > 50% of the gap.

## C1-C5 — Retract arithmetic vacuous; lock discipline wrong; allow-by-default reason filter (MED)

```go
// internal/voice/talkloop.go:2568-2571 — called AFTER interruptMu.Unlock (line 2559)
	if reason != "teardown" && reason != "supersede" && p.firstSentenceBoundary > 0 {
		nsent := int(p.firstSentenceBoundary)
		t.unpublishFirstSentence(p, ccid, nsent, reason)
	}
// 2622-2626
	if nsent < 0 { nsent = 0 }
	old := p.firstSentenceBoundary
	p.firstSentenceBoundary = firstSentenceBoundary(int(p.firstSentenceBoundary) - nsent)
```

- `nsent` is always the full boundary → `boundary_after` is always 0. The log fields `tokens_sent`/`boundary_before`/`boundary_after` are tautological; the unit test asserts `boundary == 0` which is the only reachable value.
- `firstSentenceBoundary` is written under `interruptMu` inside `publishFirstSentenceBoundary` (via `t.cur`) but read+written **after** `Unlock` in `cancelPipeline`/`unpublishFirstSentence`. A cancel racing a publish is a data race. `-race` passes only because the single test cancels once with no concurrent publish.
- `publishFirstSentenceBoundary` re-reads `t.cur` instead of using the `p` the verdict belongs to; a verdict for a superseded draft can stamp the NEW draft's boundary.
- The filter excludes only `teardown`/`supersede`; `"farewell"` (line 1169) passes and emits a retract on every bye.

**Pin**: a race test with concurrent publish+cancel; a retract test with a PARTIAL nsent (requires the child to report progress, which it can't today — itself evidence the design is incomplete).

## C1-C6 — `--out` open failure silently disables recording (MED)

Before (75b2a74ef^):
```go
		f, ferr := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if ferr != nil {
			return fmt.Errorf("create out file: %w", ferr)
		}
```
After (HEAD 540-548):
```go
		f, ferr := openRecordingFile(outPath)
		if ferr != nil {
			slog.Debug("recording: create out file refused", "path", outPath, "err", ferr)
			f = nil
		} else {
			tightenRecordingMode(outPath)
		}
		if f == nil {
			// Recording off; no WAV header or sink to set up.
			return nil
		}
```

**Why defect**: `--out` is an explicit user request for a file. Every failure mode (symlink refusal, EACCES, ENOSPC, EISDIR, parent missing) now yields exit 0, no stderr, no file — the message is DEBUG (invisible at default log level). The commit's own comment says "Errors are DEBUG-only and never fail the call - raw audio recording is best-effort by contract", but that contract was written for the default-on tee, not for the explicit `--out` flag, and it contradicts the pre-change behaviour. The symlink refusal in particular is a *security* decision that is now invisible to the user it protects.

**Pin**: `drainSpeakerFile` with an `--out` path that is a symlink → assert non-nil error OR a stderr line (not DEBUG).

## C1-C7 — Symlink guard covers 1 of 4 output paths; parent-dir symlink unguarded (MED)

`openRecordingFile` is called only at voice.go:540 (`--out`). The other three writers:

```go
// voice.go:2754 — newSideRecorder: the DEFAULT-ON playback tee (<call>.raw) + link monitor
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
// voice.go:1094 — live-mode mic tee (<call>-mic.raw)
	mf, mErr := os.OpenFile(filepath.Join(recordDir, open.CallID+"-mic.raw"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
// voice.go:1281 / 2732 — meta JSON
	if err := os.WriteFile(metaPath, b, 0o600); err != nil {
```

`os.OpenFile`/`os.WriteFile` follow symlinks on every path component. `Lstat(path)` sees only the leaf: if `--record DIR` (user-supplied) or `$MEEPT_HOME/voice_recordings` is itself a symlink, every recording lands at the target and `tightenRecordingMode` chmods the target. The leaf-name exposure for the default-on paths is bounded (CallID is daemon-generated), but the directory exposure is total.

**Pin**: `newSideRecorder` and the mic tee with a symlinked leaf AND a symlinked parent dir → assert refusal; an `EvalSymlinks`-on-parent check would be the root-cause fix.

## C1-C8 — Symlink-refused `--in` is swallowed by the file-mode caller (MED)

```go
// cmd/meept/voice.go:407-428
	if inPath != "" {
		go func() { micDone <- copyMicFile(ctx, open.InPath, inPath) }()
	}
	...
	if inPath != "" {
		select {
		case <-micDone:        // <-- error value discarded
		case <-spkDone:
		case <-ctx.Done():
		}
	}
	select {
	case <-spkDone:
	case <-ctx.Done():
	}
	// ... voice.local.end ... return nil
```

7f4b24443 makes `NewRawMicCapture` return `"symlink input not allowed"`; `copyMicFile` returns it immediately into `micDone`; the caller ignores the value, then blocks on `spkDone` until the daemon's silence hangup fires (S=H=45 s default → ~90 s), then ends the call and exits 0. The user gets no stderr, no non-zero exit, ~90 s of dead air, and no transcript of their WAV. Same swallow for any other read error on `--in`.

**Pin**: file-mode run with a symlinked `--in` → assert exit != 0 or stderr within 2 s.

## C1-C9 — Haru ducked window stops draining the mic queue; queue (1.28 s) < duck cap (2.6 s) (MED)

```go
// internal/voicechild/haru_leg.go:389-397 — pacer
		ducked := l.ducked
		var payload []byte
		if !ducked {
			select {
			case ch := <-l.micQ:
				payload = ch
			default:
			}
		}
// haru_leg.go:88-92
// haruMicQueueDepth bounds the async fan-out queue (64 chunks = 1.28 s ...
// Overflow drops the OLDEST chunk: audio latency beats completeness
const haruMicQueueDepth = 64
// haruDefaultMaxDuckFrames = 130  (2.6 s)
```

The queue comment's "latency beats completeness" posture assumes the queue is being drained continuously. During a duck it is not: `haruEnqueueMic` keeps pushing (drop-oldest) while the pacer pulls nothing. After 1.28 s of a 2.6 s duck the queue is full and the OLDEST real caller chunks are discarded. On `closeDuck`/`capReengage`, Haru resumes and is fed a 1.28 s window that ends at "now" — but everything the caller said in the first ~1.3 s of the inject is gone. For an inject > 2.6 s the cap re-engages with Haru having heard only the last 1.28 s.

**Failure scenario**: long answer (typical), caller keeps talking during it; Haru's phatic reaction on resume is to stale/truncated context. STT is unaffected (own copy) so the main reply is right — this is a model-quality defect on the Haru lane only.

**Pin**: fake Haru session, duck for 130 frames while pushing 130 mic chunks, resume → assert Feed received the FIRST queued chunk (or assert the drop count and document it as accepted).

## C1-C10 — Dead dedupe scaffolding (LOW)

`voice_wiring.go:205-211` (`omniDedupeMu`, `omniBindingSuppress`), `:888-889` (init), `:2102` (`dropOmniDedupe` call), `voice_omni_wiring.go:25` (header still lists `omniDedupeSink + omniSuppressionRunner: handoff (i)`), `:181-187` (`dropOmniDedupe` deleting from a map nothing writes). Delete together.

## C1-C11 — `Last` / `TurnSeq` on omni inject are unconsumed; zero `last=true` on fully-streamed turns (LOW)

`omniHandleInject` (omni_leg.go:883-906) reads `frame.Text` and the pipeline's mode only. `grep -n 'TurnSeq' internal/voicechild/omni_leg.go` → no frame reads. So the commit's "every streamed sentence NON-FINAL per contract, the completion path owns last=true" is unverifiable on the consumer side, and in practice when `streamRemainder == ""` NO verdict reaches `p.checks`, `flushTurnEnd` returns early on `OmniLeg` (1509-1511), and `p.turnEnded` is never set. The wire fields are noise. Either make the child consume them or stop claiming them as contract.

## C1-C12 — Deleted header-strip rationale (LOW)

7f4b24443 removed the 5-line comment above `header := make([]byte, 44)` explaining the WAV header strip and the "garbage audio, not a crash" posture for non-WAV inputs. Code unchanged; the rationale is now only in git history.

## C1-C13 — Sentence splitter splits on every `.` byte (LOW, pre-existing)

`stream.go:104-112` returns the index of the first `.`, `!`, `?`, or `\n`. "3.14", "Dr.", "e.g.", "U.S." each yield a sentence break. Not introduced in range; matters the moment C1-C4 is fixed.

---

## Refuted

- **"S6 dual-boot race only fixed in the fixture"** — REFUTED. `omniPump` (omni_leg.go, e09615e1c) now latches `events := src.Events()` and re-latches only on close, exiting on `EventClosed` or a same-closed-channel. That is a real production fix for qwen's turn-scoped channel rotation. The fixture also changed (qwen-framing fake, reuse of the already-dialed client, classify script before mic writes, semantic-row diff) but each change is commented with the concrete RED it fixes and no assertion was removed.
- **"S4 barge-in driver weakened"** — REFUTED. Clear-line byte-exact, <1 s latency, and one-fire assertions all remain (scenarios_test.go:474-494). The 200 ms sleep is a pre-existing settle beat for the ev accept goroutine. The production S4 change is telemetry-only (`startedAt` fallback for `interrupt latency_ms=`).
- **"Retraction fires after the first sentence finished playing / stutter loop"** — REFUTED as stated, but only because the feature is inert (C1-C1/C1-C3). There is one retract per `cancelPipeline`, the boundary goes to 0, and `unpublish` guards `<= 0`, so a second cancel is a no-op. No cap is needed today; it would be if the decrement ever became real.
- **"7f4b24443 input guard missing on some input path"** — REFUTED at the helper level. `NewRawMicCapture` is the only file-input entry (`copyMicFile` → `--in`); the live-mode call passes `""`. The defect is the caller swallow (C1-C8), not a missing guard.
- **"Recordings no longer 0600"** — REFUTED. All four output paths create with `0o600` and call `tightenRecordingMode`; `TestSetupLiveSpeakerRecordingsOwnerOnly` + `_NegativeControl` pin it.
- **"Tool-call intermediate text leaks into speech (V1 regression)"** — REFUTED. `voiceDeltaDiscard` on tool-call iterations and `voiceDeltaCommit` only on the final-text path are intact (loop.go:3044-3126).
- **"Streaming path drops sentences between streamSayTurn and sendInject"** — REFUTED. `spoken.record(sentence)` happens after a successful `sendInject`; a failed send `return`s and the sentence stays in the remainder for `playVerdict`. No drop found.
- **"Run-turn source stamp registry under wrong lock / one leg only"** — REFUTED. Both legs call `RegisterRunTurnSource` (voice_wiring.go:1415/1417); `RunTurnSourceFor` takes the registry mutex; `releaseCall` unregisters (2111).

## Files read

- Full: `internal/voice/stream.go`, `internal/voice/turntranscript.go`, `internal/voice/AGENTS.md`, `docs/agents/voice-invariants.md`.
- Ranges: `internal/voice/talkloop.go` (1035-1075, 1140-1200, 1495-1570, 1740-1900, 1893-2290, 2325-2520, 2529-2665, 2680-2930, 2998-3045), `internal/voice/binding.go` (255-370), `internal/voicechild/child.go` (495-565), `internal/voicechild/omni_leg.go` (omniHandleInject, grep for TurnSeq/Last), `internal/voicechild/haru_leg.go` (250-467), `internal/voice/clientaudio.go` (105-130), `internal/agent/loop.go` (3015-3135), `cmd/meept/voice.go` (395-480, 505-560, 1080-1110, 1270-1290, 2735-2775), `internal/daemon/voice_wiring.go` (1400-1430, 2100-2115, 2688-2740), `internal/daemon/voice_omni_wiring.go` (via diff), `internal/voiceframe/frame.go` (25-60, constants), `e2e/suites/voice-omni/voice_omni_scenarios_test.go` (440-500, 640-740), `e2e/suites/voice-omni/fakelive_suite_test.go` (via diff), `e2e/suites/voice-local/voice_stream_test.go` (555-630, 805-893), `cmd/meept/voice_local_record_test.go` (symlink test), `internal/voice/clientaudio_test.go` (108-158).

## Not read

- `internal/voice/localsplice.go` (pacer/drain internals) — out of the named scope; the played-edge/duck-cap interplay with the splice was assessed only through the haru/omni leg code.
- `internal/voicechild/pipeline.go` beyond the dispatch switch — the `handleSay`/`clear` paths that would need to consume a `retract` event were not traced because no handler exists.
- `internal/voice/omni/` adapter package (Gemini/qwen `Events()` channel lifetimes) — S6 fix judged from the pump side only.
- `internal/voice/haru/` adapter — judged from the leg side only.
- `docs/plans/20261128-voice-omni-leg/master.md` beyond the one diffed line.
- The remaining ~40 commits in range (haru legs 01-06, llamaswap, docs) — not in the assigned scope list; only `dd72e04f2` (haru child leg) was opened for the duck-cap/played-edge question.
- e2e suites were NOT executed (`-tags e2e` skipped: not cheap; all findings are reachable by code reading and the unit pins that exist were run).
