# Week bughunt — scope A: omni provider adapters + daemon routing (read-only regression audit)

Date: 2026-12-16. Branch `main` @ fada95296. Wave = `1a1680627..HEAD`; scope commits:
578005c78, d552bb8b6, e736cc13e, e8ac05692, b3d5b7f4c (provider/comm/daemon files only).

Baseline: `go build` internal+cmd green; `go test` run during this audit:
- `./internal/voicechild/providers` (full qwen/gemini gate suites) — ok
- `./internal/daemon -run 'TestOmniToolLane|TestVoiceKeysOmni|OmniResolveLeg|OmniVendor'` — ok
- `./internal/voice` + `./internal/voicechild -run Omni` — ok
- `go vet` on the three touched trees — clean

## Findings

### A1 — MED — gemini emits every `outputTranscription` chunk as a FINAL assistant said segment
`internal/voicechild/providers/gemini.go:715-719`:
```go
if ot, ok := sc["outputTranscription"].(map[string]any); ok {
    if text, _ := ot["text"].(string); text != "" {
        s.emit(omni.Event{Kind: omni.EventAssistantTranscript, Role: "assistant", Text: text, Final: true})
```
The frozen contract (docs/research/gemini-live-wire.md:483, 500-504) says the output
transcription is streamed incrementally with "The last output transcription of this
turn is sent before either generationComplete or interrupted", and pins "commit the
assistant row on the final segment". The adapter marks EVERY increment `Final:true`
with no accumulation and no generationComplete handling, so on gemini legs the child
emits one `said final:true` frame per vendor text chunk (omniSaid → daemon
`NoteHostedSaidFinal` → `appendTurnRow`, talkloop.go:1129-1142): a single hosted
answer fragments into N transcript rows, and the pinned commit-on-final-segment rule
cannot be honored. Qwen parity is delta(Final:false) + done(Final:true)
(qwen.go:428-434) — the two adapters present materially different said-frame
granularity for the same C-O9 row contract. Fix shape: accumulate
`outputTranscription` text per turn and emit the final said on
generationComplete/turnComplete/interrupted (the pinned commit edges).

### A2 — MED — `omni_system_instruction` silently dead-ends on qwen legs
e736cc13e produced the field end-to-end (row > global → ResolveOmni → keys line →
`omni_leg.go:178` → `omni.SessionConfig.SystemInstruction`), and gemini applies it
(gemini.go:316-320, `setup.systemInstruction`). The qwen adapter never reads it:
`sessionUpdatePayload` (qwen.go:628-668) has no instruction field, matching the
frozen qwen doc which quotes no such field (grep of
docs/research/qwen-omni-realtime-wire.md finds no system-instruction session field).
Result: an operator who sets `omni_system_instruction` (row or global) for a
dashscope/qwen omni leg gets a silently unapplied value — no WARN, no degrade line,
and the daemon-side M20 pins (voice_keys_omni_wire_pin_test.go) all pass while the
wire behavior differs per vendor. Additionally NO adapter gate test pins the
systemInstruction wire shape at all (gemini_gate_test.go:153 pins it as `""`; qwen
gate has zero references) — the M20 wire has config-side pins only. Fix shape: WARN
once per qwen session when `cfg.SystemInstruction != ""` (contract-faithful loud
degrade) plus a gemini setup pin asserting `systemInstruction.parts[].text`.

### A3 — MED — hosted tool-call correlation drops the call id at the frame boundary; concurrent calls answer the wrong id
`internal/voicechild/keys.go:613-623` (emitToolCall) sends only `"name args"` text;
the daemon's `tool_response` (talkloop.go:2249) carries no call id; the child then
answers by heuristic:
- gemini keeps a SINGLE-slot `{lastToolCallID,lastToolCallName}` (gemini.go:810-813)
  and `RespondToolResult` answers that last call (gemini.go:824-845) — but
  `dispatchToolCall` loops over `functionCalls[]` (gemini.go:795-816), so two calls
  in one frame (or rapid successive calls) leave only the last retained; a result
  for an earlier call goes out under the WRONG id (§9 matches by id → the vendor
  never sees the first call answered; the turn wedges).
- qwen retains a queue but `RespondToolResult` pops the OLDEST pending
  (qwen.go:548-549) regardless of which call the daemon's frame actually answers —
  same mismatch class from the other end.
Fix shape: carry the call id through the `tool_call`/`tool_response` frames
(voiceframe is additive-extendable, the TurnSeq precedent) and answer by id in both
adapters.

### A4 — LOW — gemini dial-error redaction clobbers non-key URL queries and is shape-keyed
`internal/voicechild/providers/gemini.go:140-152`: `geminiRedactURLQuery` replaces
EVERY matched URL's whole query with `?key=[REDACTED]` — a URL quoted in a dial
error carrying non-secret params (`?model=…&location=…`) loses them entirely
(diagnostic corruption, the non-key values are unrecoverable from logs), and the
regex only fires on the `scheme://…?…` shape, so an unexpected vendor error form
echoing the bare key value without a URL would pass through unredacted. The
primary `Get "<url>"` leak is covered (TestGeminiDialErrorRedactsAPIKey; chain
drop prevents Unwrap reachability). Fix shape: redact only the `key` parameter
(url.Parse/Query().Del("key")) instead of the whole query, keep the wrap-shape
regex as the backstop.

### A5 — LOW — qwen emit has no drop policy: a stalled consumer wedges the read pump
`internal/voicechild/providers/qwen.go:217-229`: `emit` selects `ch <- ev` or
`<-s.done` with no default — a full 256-event buffer (geminiEventBuffer-sized)
blocks the RUN goroutine, which is also the WS reader, so vendor frames stop being
read (audio stall, eventual vendor-side drop) until teardown unblocks via Close.
Gemini's twin degrades instead (drop-with-log + terminal-makes-room,
gemini.go:501-533). Consumer stall is rare (omniPump only exits on ctx cancel /
EventClosed, and Close runs on teardown), so this is a robustness asymmetry, not an
observed leak. Fix shape: mirror gemini's bounded-or-drop select with a
drop-and-WARN for audio kinds.

### A6 — LOW — gated-registry entry point is capability-probed, not type-proven
`internal/daemon/voice_omni_wiring.go:162-244`: `omniToolExecFor` probes
`reg.(omniGatedDispatcher)` and falls back to ungated `reg.Get` + `tool.Execute`
for any registry lacking `Execute`. Production `templateRegistry` returns the
agent loop's registry, which is `*tools.Registry` (gated path taken — verified
registry.go:309 runs ValidateToolArgs + BeforeExecute/AfterExecute), and the
fallback is documented as test-placeholder-only. But the gate is structural, not
nominal: any future production registry wrapper that doesn't re-export `Execute`
silently reroutes hosted tool calls past G1-G4 with zero log. Fix shape: WARN once
when the legacy fallback is selected on a non-nil production wiring (or drop the
fallback and require the interface).

### A7 — LOW — no e2e coverage of the hosted tool lane
`e2e/suites/voice-omni/voice_omni_scenarios_test.go` / `fakelive_suite_test.go`
have no `tool_call`/`tool_response` scenario (grep empty). The lane is covered only
by unit pins (daemon omni_tool_lane_pin_test.go; adapter gate tests
TestQwenInjectionTools / TestGeminiSetupCarriesFunctionDeclarations), so a
regression in the cross-binary frame shapes (A3's id-less protocol) passes e2e
green while dead-ending real tool calls. Fix shape: one fakelive scenario scripting
tool_call → tool_response → function_call_output.

## Checked and clean (evidence notes)

- close/emit races: ALL gemini sends route through emit/emitLocked under `s.mu`;
  `terminal()` emits → drains deferq → sets terminated → closes channel in one mu
  section (gemini.go:975-998); Close captures conn BEFORE nil (gemini.go:1151-1173).
  All qwen emit/closeEventStream callers are run-goroutine-only (documented +
  verified by grep); Close closes `done` before wg.Wait. No un-gated send site found.
- `qwenResponseCancel` raw literal (qwen.go:139): verified NOT the escaped-string
  bug it resembles — `od -c` on line 139 shows real JSON
  `` `{"type":"response.cancel"}` `` (the `{\"` display is a Hermes tool-layer
  masking artifact); gate test counts exactly 1 cancel via the fake's JSON decode.
- vendor mapping (e736cc13e): `omniAdapterVendor` is the single switch site
  (voice_keys.go:520-535, used at :601); reconnect/resume need no re-map — the
  vendor is stamped once per call onto the keys line and the child resolves the
  adapter per session; degrade-to-cascade clears it. Reverse direction unnecessary
  (child registry keys gemini/qwen; identity pass-through covers overlay rows).
- hosted-tool declarations end-to-end (e8ac05692): keys tags byte-exact both sides
  (voice_keys.go:247-251 vs voicechild/keys.go:223-227); startOmniLeg calls
  SetToolDecls BEFORE Connect (omni_leg.go:155-183); gemini re-dials carry decls via
  setupMessage (gemini.go:293, 343-361); qwen rebuilds carry via
  sessionUpdatePayload→snapshotToolDecls (qwen.go:661); constitution filter gates
  the producer (employeeVisibleTools, voice_keys.go:643-657).
- said-frame consumers: daemon routeFrame (voice_wiring.go:1428-1467) → ring row +
  RecordSpoken + NoteHostedSaidFinal; native-vs-director correlation via
  nativeTurnOn latch (talkloop.go:1095-1142) with the mis-attribution limitation
  honestly pinned; degrade/fallback rows: omni_leg_closed ring row + shared
  degradeToCascade; TUI/CLI/Dart omni_leg_closed strings byte-identical
  (omni_status.go:65, cmd/meept/voice.go:1650-1657, voice_service.dart:645-650),
  parity-pinned both directions.

## DISCLOSURE — not read / not run

- Did not run `go test -race` (the M15 8-goroutine pin claims race coverage; I read
  the lock structure but did not re-verify under -race).
- Did not read the full 1167-line omni_leg_gate_test.go, 312-line gemini_gate_test.go,
  or 266-line qwen_gate_test.go line-by-line; inspected via targeted greps + the
  selected pins quoted above.
- Did not read the plans/ orchestrator doc hunks of the wave commits beyond what the
  commit messages and referenced files required.
- No live vendor validation: gemini `systemInstruction`/`tools` and qwen
  `session.update tools` field names were checked against the committed frozen
  research docs only (gemini-live-wire.md, qwen-omni-realtime-wire.md), not against
  live vendor APIs; A1's "incremental chunk" reading of outputTranscription follows
  the committed doc's wording and Google's documented Live-API semantics, not a
  live capture.
- Did not diff the wave's TTS commits (845e4e722 fade burst) or the voicechild
  omni_leg/child-fallback commits (514fd1b14, 93d3be48b, b6ab43320) beyond the
  shared surfaces scope A touches (degradeToCascade, omni_leg_closed consumer).
