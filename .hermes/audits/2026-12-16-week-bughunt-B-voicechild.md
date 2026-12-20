# Week Bughunt 2026-12-16 — Scope B: voicechild + voice + tts runtime (READ-ONLY audit)

Scope: commits `1a1680627..HEAD` touching `internal/voicechild/`, `internal/voice/`, `internal/tts/`, `internal/voiceframe/`.
In-scope commits reviewed: 514fd1b14, 93d3be48b, 845e4e722, b6ab43320, e8ac05692, 182930f93 (docs), b3d5b7f4c, e736cc13e, d552bb8b6, 578005c78 (10 non-docs; 12 total in wave). ff7fa80b6 (clock seam) is older but in-window and verified.
Out-of-scope but regression-checked: f25a46ed6 (resampler) — `git diff f25a46ed6..HEAD` shows the omniOutReader resampler hop untouched (still one converter per stream, NegotiatedOutputRate-driven); no later commit regressed it.

Verification runs: `go build` + `go vet` clean on voicechild/voice/tts/voiceframe; targeted greens:
- `go test ./internal/tts/ ./internal/voiceframe/` ok
- `go test ./internal/voicechild/ -run 'TestOmniBargeInLatchRearmsOnNextStream|TestOmniFallbackLatchCascadeLive|TestOmniLegClosedFrameCascadeRearm|TestOmniInjectFrameModeAndTurnSeq|TestOmniSplice|TestOmniInjectUnsupported'` ok (17.3s)
- `go test ./internal/voicechild/ -run TestEcho` ok; `go test ./internal/voice/ -run TestOmni` ok

---

## Findings

### B1. LOW — omni latch re-arm at stream install can consume an in-flight barge-in's pending clear window
- **File**: internal/voicechild/omni_leg.go:882-886 (`omniActivePipe`)
- **Evidence**:
  ```go
  p.dropQueued = false
  p.interrupted = false
  p.rmsRun = 0
  p.rmsEnergyRun = 0
  p.omniStream = s
  ```
  `omniActivePipe` runs on the **pump goroutine** (from `omniAudioChunk`, i.e. vendor EventAudioChunk). The barge-in sequence is: vendor EventInterrupted → `omniCloseStream(false)` + `omniNoteBargeIn` (sets `interrupted=true`) → daemon clear() → `dropQueued=true` + gen bump. If the vendor sends a **new EventAudioChunk after EventInterrupted but before the daemon's clear frame is processed** (the vendor's retry answer often starts arriving within tens of ms), the install resets `dropQueued`/`interrupted` and — critically — the gen re-check above it (`if p.playGen != gen`) only rejects a stream when clear has *already bumped* the gen. In the window between `interrupted=true` and the gen bump, the new stream installs, un-latches, and starts writing vendor audio that the daemon believes it cancelled. Consequences: (a) a short echo of the cancelled answer plays after the barge-in; (b) the cascade mirror `playbackStream:2738` does NOT have this hazard because it runs only for a fresh say (a new utterance legitimately re-arms), whereas the omni lane can re-arm **within the same barge-in transaction**. The commit's own pin (`TestOmniBargeInLatchRearmsOnNextStream`) sequences pushInterrupted → wait stream closed → sendRaw clear → wait dropQueued → pushAudio, i.e. it always lands the clear BEFORE the next burst and never exercises the interleaving.
- **Fix shape**: gate the re-arm on evidence the latch belongs to a *retired* generation: only reset `dropQueued`/`interrupted` when `playGen` still matches the stream's snapshot gen AND no `omniCloseStream(false)` fired since the last turn-final (e.g. compare against a `lastBargeInAt` stamp, or require the intervening `omniFinal`/turn boundary), or defer the re-arm until the first chunk arrives ≥ some epsilon after install. Cheap variant: skip the reset when `interrupted` was set by `omniNoteBargeIn` within the last ~500 ms and no new user turn-final has been observed since.

### B2. LOW — fade-out window and fade-in window overlap on very short bursts, double-attenuating the whole burst
- **File**: internal/tts/player.go:141-158 (`fadeBurstEdges`)
- **Evidence**: for `samples < inN+outN` (e.g. a 15-sample burst @16k: `inN=80`, `outN=160`, both clamp to `samples=15`), the two passes run over the **same samples**: sample 0 gets `v*i/inN = 0` from the fade-in pass, then the fade-out pass writes it again as `v*14/15`. The final amplitude of each sample is whichever pass ran last scaled from the *original* value, so a burst shorter than `inN+outN` (= 15 ms, 240 samples @16k) is shaped by a sawtooth (rises then resets), not a smooth attack→release. Real triggers: the 640-byte (20 ms = 320 samples) warm-up bursts in cmd/meept/voice.go:2844/2852 are fine (320 > 240), but any 1-byte..~240-sample burst (e.g. a truncating resampler hop tail or a tiny piper WAV) gets a non-monotonic envelope. No panic, no negative index — clamps are correct — it is purely a psychoacoustics defect (audible tick on micro-bursts, the very artifact the commit set out to remove).
- **Fix shape**: when `samples <= inN+outN`, apply a single triangular window over the whole burst (or fade the whole burst with one in-pass and skip the out-pass when `samples <= max(inN,outN)`).

### B3. LOW — fade is applied to piper WAV bytes whose sample rate may not match the oto context rate
- **File**: internal/tts/player.go:221 + internal/tts/piper.go:60,167
- **Evidence**: `NewAudioPlayer(cfg.Playback)` for the piper path passes `PlaybackConfig{Volume, Rate, AudioDevice}` — **no SampleRate field exists in TTSPlaybackConfig** (internal/config/schema.go:7660-7664), so `resolveSampleRate` returns `piperSampleRateDefault` (22050) and the oto context opens at 22050. The fade uses the same 22050 to map ms→samples — consistent with the context, so the ramp is timed correctly — BUT a piper model whose native output rate is not 22050 (piper .onnx.json carries its own `sample_rate`; nothing reads it) plays pitch-shifted AND its fade windows are proportionally mis-scaled. This is pre-existing (the context-rate assumption predates the wave); the fade commit inherits it rather than introducing it. Noted as class-2 due diligence: fade vs resampler interaction — the omni lane's f25a resampler is upstream of `.out` (child side) and never reaches tts.AudioPlayer, so no fade/resample interaction exists there. Verified non-issue for the voice local leg: `NewOtoPlayer` pins 16000 = MicSampleRate = the L16 wire rate, so the fade's ms math is exact on the leg the commit targets.
- **Fix shape**: none required for this wave; if piper rate mismatch matters later, derive the fade rate from the WAV fmt header the code already parses for the 44-byte skip.

### B4. MEDIUM — qwen (dashscope) adapter silently drops the wired omni_system_instruction
- **File**: internal/voicechild/providers/qwen.go:628-663 (`sessionUpdatePayload`), vs gemini.go:316-319
- **Evidence**: e736cc13e claims "omni_system_instruction produced end-to-end". The full chain is wired: config → `ResolveOmni` (omni_resolve.go:128, pinned row>global) → keys wire (voice_keys.go:617) → `KeysFrame.OmniSystemInstruction` → `omni.SessionConfig.SystemInstruction` (omni_leg.go:178). **But the qwen adapter never reads `cfg.SystemInstruction`**: `Connect` (qwen.go:258-260) stores only baseURL/apiKey/voiceID, and `sessionUpdatePayload` builds modalities/turn_detection/audio/tools with no `instructions` field (grep: zero occurrences of "Instruction"/"instruction" in qwen.go). Gemini consumes it (gemini.go:316). Net: on a dashscope→qwen leg — the vendor mapping e736cc13e itself arms — the employee's system instruction is silently discarded; the hosted model runs with vendor-default persona. No pin covers the qwen half (qwen_gate_test.go has zero system_instruction references; only the resolve/keys layers are pinned). The commit message says "wire (M20)" and the wire exists as far as the SessionConfig — the consumption half is missing on one of the two production vendors.
- **Fix shape**: qwen's realtime session.update supports `instructions` (OpenAI realtime-compatible shape): in `Connect` store `s.systemInstruction = cfg.SystemInstruction` and in `sessionUpdatePayload` add `if s.systemInstruction != "" { sess["instructions"] = s.systemInstruction }`; pin with a wire-shape assertion in qwen_gate_test.go.

### B5. LOW — post-degrade omni inject rides `enqueueSay` but the daemon keeps stamping inject frames NATIVE-only; confirm the child half consumes both legs
- **File**: internal/voicechild/omni_leg.go:1294-1325 (`omniHandleInject` nil-sess branch) + internal/daemon/voice_wiring.go:1466-1478
- **Evidence**: the task asked: is the `omni_leg_closed` re-arm frame consumed on BOTH legs (child + parent)? Child half: `omniPump` EventClosed → `emitOmniLegClosed` (keys.go:559) + `degradeToCascade` — verified audibly re-armed (pin TestOmniLegClosedFrameCascadeRearm greens: STT dialed, mic bytes flow, inject→say→.out audio). Parent half: daemon `routeFrame` case "omni_leg_closed" (voice_wiring.go:1466) appends the ring row; cmd/meept/voice.go:1650 and internal/tui render it. **Consumption gap that remains** (also self-declared in b6ab43320's commit message): the daemon consumer does NOT unset the loop's `OmniLeg` posture, so post-death director turns still route through `sayScripted`→`sendInject` (talkloop.go:1251); they only speak because the CHILD's nil-sess branch now forwards inject→`enqueueSay` (local TTS). That forwarding works (pin greens it), so the call is audible on both legs — but the daemon-side `omniLegActive` (recomputed per dispatch at voice_wiring.go:1638) can disagree with the child's degraded reality, and a director inject whose `Text` is empty is dropped with no surface (omni_leg.go:1300 `if frame.Text == "" { return }` — silent, but an empty inject is legitimately nothing to say). Severity LOW because the audible path works end-to-end; the stale-posture residue is bookkeeping-only and already recorded as known-as-shipped.
- **Fix shape**: on the daemon's omni_leg_closed consumer, mark the call's loop non-omni (clear the per-call OmniLeg dependency / re-register the cascade RunTurnSource) so post-death turns run the plain cascade say path instead of relying on the child's degrade-forwarding shim.

### B6. INFO — clock seam (ff7fa80b6) is genuinely used by production code (dead-twin check: PASS)
- **File**: internal/voicechild/pipeline.go:2123-2127 (`echoClock`), call sites 2176 (`echoDropLocked`) and omni_leg.go:551 (`omniRealSpeechGate`)
- **Evidence**: both echo-tail window comparisons route through `p.echoClock()`; the only remaining raw-clock reads in those functions are the `lastSelfAudioAt` stamps, which the commit deliberately kept on wall time (documented in the seam's doc comment). Constructor default `echoNow: time.Now` (pipeline.go:630) with nil fallback for zero-value pipelines. Production behavior byte-identical, tests drive the seam (`pipeline_echo_timing_pins_test.go:91,133`). NOT a dead twin.
- **Fix shape**: none.

### B7. INFO — b6ab43320 vacuity fixes spot-check (3 of 3: PASS, one residual nit)
- **Evidence**:
  1. **L28 wildcard**: `omniAwaitTranscriptRow`'s `source == ""` dual meaning replaced with explicit sentinels `omniSourceAny="*"` / `omniSourceEmpty=""` (e2e/suites/voice-omni/voice_omni_test.go:771-780, comparison at :803 `if source == omniSourceAny || src == source`). Six call sites that intended exact-empty now pass `omniSourceEmpty`. Real fix, would fail if reverted (a row with source stamped non-empty no longer satisfies an exact-empty pin).
  2. **Duck gate value-vs-presence**: the verbatim inject gate now requires `s.recorded().everMuted()` — an observed `Duck(true)` — instead of `duckState()` presence (omni_leg_gate_test.go:845-855). Would fail with the fix reverted.
  3. **Tag lift**: the three `omni_director_pending` suites are untagged and compile into every sweep; the two RED-at-lift tests were repaired against production reality (`blockingTurns.Run` now returns `ctx.Err()`, mirroring the real runner contract; `omniRowTurns` writes the user row inside Run like Binding.RunTurn). The drift repairs make the pins STRONGER (they now exercise the stale-row path with a real interrupted-reply contract), not weaker.
  - Residual nit (INFO): `TestOmniModePerTurnParamWins` now pins the *seam function* `ResolveOmniMode`'s own precedence while the file header admits production never calls the per-turn arg (zero production callers — "audit M21"). That test cannot catch a production regression because it tests a seam production doesn't use; it is documented, not hidden, but it is coverage-shaped like a behavior pin.
- **Fix shape**: none required; optionally re-label TestOmniModePerTurnParamWins as a seam-contract unit test in its name/comment (partially done in the header).

### B8. INFO — slice safety on short audio buffers (echo-tail / splice windows): PASS
- **Evidence**: no `s[i:j]` arithmetic on audio-length-derived indices in the wave's touched paths. `fadeBurstEdges` clamps (`inN > samples → inN = samples`), odd trailing bytes excluded (`(len-start)/2`), `len<2` early return. The echo window (`echo_window.go`) is string-based, no slicing. `trimEchoWindowByRunes` clamps `from<0→0`, `to>len(runes)→len`. omniOutReader reads into a fixed 960-byte buf and writes `buf[:n]` only. Splice loop reads ≤960 per Read. `omniStreamGapWatch`'s timer/void-drain shapes are correct. No panics reachable on short input.
- **Fix shape**: none.

### B9. INFO — degrade paths emit-audio check (dead-guard class): PASS with one residual
- **Evidence**: every degrade branch audited emits or forwards:
  - H1 keys-time fallback → degradeToCascade → constructProviders+startTranscripts (pin: mic bytes reach STT, inject→say audio on .out).
  - M2 paraphrase ErrUnsupported → omniVerbatimSplice (TTS called, duck verbs recorded, audio on .out — pin greens).
  - Unknown inject mode → splice (default arm).
  - Inject on degraded leg (sess nil, vendor "") → enqueueSay local TTS (pin greens).
  - M25 terminal EventClosed → omni_leg_closed frame + degradeToCascade (pin greens).
  - Duck error → Interrupt fallback + splice; Duck ErrUnsupported → Interrupt + splice; no-render → duck-only + best-effort unduck + leg survives (M27 (a)/(b)/(c) all green).
  - omniOutReader no-resampler → passthrough WARN (audio flows pitch-shifted, not silence).
  - Residual: splice resample failure (`omni_leg.go:1424-1429`) and no-resampler splice (`:1415-1421`) **drop the splice entirely** (unduck + return, WARN only) — the director reply is lost audibly. That is the pre-wave posture (a failed conversion was always a drop there) and the hosted lane's own comment says "pitch-shifted beats silence" for the stream reader but not for the splice; inconsistent degrade philosophy between the two lanes on the same file. Not a regression (514fd1b14 kept the old shape); INFO-level inconsistency.
- **Fix shape**: for the splice arms, degrade to passthrough like the stream reader (one WARN) instead of dropping, or at least emit a `tool`-free telemetry surface so the daemon knows the reply was voiced nowhere.

### B10. INFO — resampler regression check vs f25a46ed6: PASS
- **Evidence**: `git diff f25a46ed6..HEAD -- internal/voicechild/omni_leg.go` shows the resampler hop block unchanged (context-only lines at 462); clips.go and echo_window.go untouched by the whole wave (`git diff 1a1680627..HEAD --` on them is empty). NegotiatedOutputRate is still the FACT source; identityRate test mounts unchanged. 93d3be48b's latch reset touches only latch fields, not the reader's rate logic.

---

## DISCLOSURE

- Read-only audit; no repo file was edited. The report file itself is the only write (into .hermes/audits/, per instruction).
- Tests were RUN (targeted packages listed at top), not merely read. Full `go test ./...` was not executed; e2e voice-omni suite (`-tags e2e`) was NOT run (needs sqlite3 + harness stack; out of time budget) — b6ab43320's e2e claims rest on the commit's own VERIFY line plus the unit-level pins I re-ran.
- B1 (re-arm vs in-flight clear window) is a reasoned race analysis from source reading; I did NOT write a repro test for the interleaving (the task is read-only; a repro would need a new test file). The hazard window is the gap between EventInterrupted processing and the daemon clear frame's gen bump; the vendor's post-interrupt retry audio arriving inside that window is plausible (the wedge call-out this commit fixes proves vendors do send post-interrupt audio) but not proven with a live trace.
- B4 (qwen system_instruction) is verified by exhaustive grep (0 occurrences in qwen.go / qwen_gate_test.go) and the gemini contrast; the claim that DashScope realtime supports an `instructions` field comes from the adapter's OpenAI-realtime-compatible shape (its other fields mirror it) — I did not fetch DashScope docs to confirm the exact field name.
- B2's short-burst overlap math is from code reading plus arithmetic; TestPlayFadeShortBurst pins a 1-sample burst (passes trivially: one sample faded once, second pass rewrites same value×(0/outN)=0 → still ≤ full amp) and does not pin monotonicity for bursts in (1, inN+outN) samples, so the defect is unpinned by design, not observed in audio.
- Redaction note: `omni_leg.go:170` shows `APIKey: ***` in my terminal output — that is the tool layer's mask, verified as a display artifact by reading the surrounding struct (the field is a plain string pass-through); no real secret handled.
