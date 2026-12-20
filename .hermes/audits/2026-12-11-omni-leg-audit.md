# Omni voice leg thoroughness/completeness audit (2026-12-11)

ANCHOR: 9a0e49b9d..f25a46ed6 (HEAD f25a46ed6 at parent-verify time).
Method: 5 parallel read-only lane auditors (core/adapters, child leg,
daemon side, contracts/surfaces, test coverage) + parent re-verification
of every HIGH at HEAD. Scope: the hosted omni leg compared across the
TURN approach (server-VAD turns, paraphrase inject, native/director/auto
router) and the HYBRID approach (verbatim duck+local-TTS splice, vendor
tool round-trip). Full raw lane reports:
~/.hermes/cache/delegation/live/deleg_f7ff102d/task-{0..4}.log

Baseline: go build OK; go test -tags e2e -p 2 ./internal/voicechild/
./internal/voice/ ./internal/voice/omni/ ./internal/daemon/ -run Omni|Haru
all ok (2026-12-11).

## Withdrawn (fixed mid-audit by sibling commits)
- "Hosted output lane never resamples 24k->16k" (lane 2 F2) — FIXED by
  f25a46ed6 (omniOutReader resampler hop, verified at HEAD lines 830-860).
- "ResolveOmni reads global only for omni_voice" — FIXED by f7db594d0
  (row>global; lane 3 matrix confirms all 5 live selectors row-first).

## Confirmed findings (cluster -> owner fixer)

### F1 child-leg core (internal/voicechild/omni_leg.go, providers_wiring.go, pipeline.go)
- H1 HIGH fallback latch: handleKeys omni-start failure (providers_wiring.go
  438-449) arms cascade providers but NEVER clears p.omniVendor;
  pipeline.go:1979 `if p.omniSelected() { continue }` starves pcmCh (deaf)
  and omniHandleInject WARN-drops every daemon inject (mute,
  omni_leg.go:996-1000). Fix: clear omni selectors on fallback; optionally
  report the degrade so the daemon stops directing.
- M2 MED qwen silent-call trap: mode "" defaults PARAPHRASE
  (omni_leg.go:1001-1002); qwen InjectText always ErrUnsupported
  (qwen.go:513-516) -> WARN-drop (omni_leg.go:1006-1008). No degrade to
  the supported verbatim splice. Fix: fall through to omniVerbatimSplice
  on ErrUnsupported (+ INFO).
- M3 MED verbatim splice echo-blind: omniVerbatimSplice writes .out with no
  echoWin.add(text), no lastSelfAudioAt/lastSayActivity stamps
  (omni_leg.go:1117 area) -> re-heard director line dispatches as a caller
  turn (self-answer loop). Fix: add text to echoWin under playMu at splice
  start + stamp activity per write + stop-stamp on break.
- M4 MED hosted lane playback-state mirror missing: speaking/
  lastSelfAudioAt set only in playbackStream (pipeline.go:2724) ->
  rmsBargeInCheck omni branch unreachable (pipeline.go:3263-3265), C5
  gates dead (omni_leg.go:320/375), echoTimingEvidenceLocked can never
  fire (omni_leg.go:2115-2122, gate :422). Fix: set/clear speaking +
  self-audio stamps on omni stream open/close/reader writes.
- L5 LOW connect-race leak: p.omniSess published after Connect returns
  (omni_leg.go:164-166); teardown take at :605-609 sees nil -> orphaned
  vendor session. Fix: re-check ctx under playMu post-Connect, Close+abort.
- L6 LOW inject frame.Mode/TurnSeq ignored child-side (frame.go:91-92) —
  prefer frame.Mode when non-empty; enforce A8 TurnSeq stale-drop.
- L7 LOW omniTurnStartedAt never cleared (:302) -> S4 latency telemetry
  uses stale origin (:924-933). Fix: clear on turn close.

### F2 daemon omni tool lane (internal/daemon/voice_omni_wiring.go)
- H8 HIGH gate bypass: omniToolExecFor calls reg.Get(name)+tool.Execute
  directly (lines 160-173), skipping ValidateToolArgs +
  gate.BeforeExecute/AfterExecute (Registry.Dispatch,
  internal/tools/registry.go:320/353). File comment (138-140) falsely
  claims G1-G4 brackets. Fix: route through Dispatch; update comment;
  pin a blocked-tool error payload.
- M9 MED context detach: tool exec spawns context.Background()+30s
  (line 146) — a hung tool outlives the call; omniClassifyFor dials
  client.Chat(context.Background()) (line 111) — abandoned classify runs
  to the client's full timeout. Fix: derive from call-loop ctx.
- M10 MED silent downgrades: nil classifier -> native with NO log
  (talkloop.go:1007-1010 caller; wiring comment claims "loudly inert");
  resolveOmniLeg returns silently when ResolveModelRef yields nil
  (voice_keys.go:497-500 — cross-file: coordinate with F4, log in
  voice_keys.go). Fix: once-per-call INFO each.

### F3 vendor adapters (internal/voicechild/providers/gemini.go, qwen.go)
- H11 HIGH key leak: geminiDialURL puts ?key= in the URL (219-226);
  coder/websocket error text embeds the full URL; Connect wraps it
  (:303) and every failure path WARN-logs the secret-bearing err
  (providers_wiring.go:443, gemini.go:763 EventError). File header claims
  "never logged". Fix: sanitize the wrapped dial error (strip RawQuery);
  gate pin: 401 dial -> log line contains no key substring.
- H12 HIGH qwen tool round-trip broken: adapter auto-acks
  function_call_arguments.done with fabricated placeholder
  qwenToolAckOutput (106, 395-413) and has NO RespondToolResult ->
  leg's narrow-iface probe (omni_leg.go:1031-1037) WARN-drops the real
  result; the hosted model speaks as if the tool succeeded with no data.
  Fix: retain {call_id,item_id} on EventToolCall, implement
  RespondToolResult writing the REAL function_call_output +
  response.create; placeholder only as bounded-timeout fallback.
- H13 HIGH/C-O7 tools never declared: no adapter sends tools in
  setup/session.update (gemini.go 233-279, qwen.go 441-470;
  function_declarations grep: zero non-test) — the whole vendor-native
  tool route is unreachable in production (pitfall-49). Fix: carry tool
  declarations via SessionConfig (C-O1 amendment) or a pre-Connect
  capability setter, mapped from the employee's tool set; gate pin that
  the fake receives declarations before any tool_call scenario.
- M14 MED gemini Close never closes the socket: `s.conn = nil` then
  `conn := s.conn` (1011-1021) — closeConnLogged unreachable; vendor WS +
  fd leak per call. Fix: capture before nil; teardown pin (fake observes
  WS close).
- M15 MED emit-on-closed panic window: readPump reconnect paths emit
  EventError after terminal() closed s.events (403 emit, 763/833/852,
  860-873) -> send-on-closed PANIC kills the shared child (all calls).
  Fix: gate emit on the terminated latch under s.mu; -race teardown case.
- M16 MED Interrupt frame contradicts frozen doc: gemini.go:974-979 sends
  clientContent{turns:[], turnComplete:TRUE}; docs/research/
  gemini-live-wire.md §6 D5 (462-465) froze turnComplete:FALSE + gate on
  interrupted:true. No frame-shape pin exists. Fix: follow doc OR amend
  doc with live evidence in same commit + add exact-frame gate pin.
- L17 LOW EventGoAway/EventToolCallCancelled have no leg consumer
  (omni_leg.go:261-292 default DEBUG) — cancelled tool ids still answered
  via tool_response. Fix: consume ToolCallCancelled (suppress/undo);
  document goAway drop.
- L18 LOW hygiene: providers exports the gemini adapter as bare `Adapter`,
  NewGeminiAdapter zero prod callers; no `var _ omni.Session` compile
  pins; TestErrUnsupportedSentinel tautological.

### F4 config/keys wiring (internal/daemon/voice_keys.go, internal/config/schema.go, internal/voice/omni_resolve.go, config/models.json5)
- H19 HIGH vendor-name mismatch: kw.OmniVendor = mc.ProviderID
  (voice_keys.go:510) but the child registry knows only gemini/qwen;
  bundled rows "google" (models.json5:609) / "dashscope" (:642) —
  exactly what voice-sidecar.md:734-738 tells operators to use — arm an
  unregistered vendor -> child-only WARN + cascade, while the daemon
  stays OmniLeg=true and directs into a void (interacts with H1). Also
  secret naming: voiceSecret(ProviderID+"_api_key") means a 'qwen' row
  needs QWEN_API_KEY, not documented DASHSCOPE_API_KEY. Fix:
  ProviderID->adapter-key map (or adapter row names/aliases), daemon-side
  WARN when the stamped vendor is unregistered, doc + secret-name fix,
  golden test that bundled models.json5 arms both adapters.
- M20 MED omni_system_instruction dead: wire field + child consumption
  exist (voice_keys.go:163, keys.go:59, gemini.go:259) but NO config
  field and resolveOmniLeg never stamps it (479-535). Fix: add
  VoiceConfig + employee_leg row + stamp on admitted leg (preferred —
  persona feed) or delete the field repo-wide.
- M21 MED ResolveOmniMode per-turn seam dead (omni_resolve.go:111-116,
  zero prod callers; schema.go:6688-6690 promises it). Fix: wire it into
  the sendInject path (coordinate frame.Mode precedence with F1 L6) or
  delete + doc correction.
- M22 MED C-O10 retention: voice_audio_retention AGENT.md frontmatter
  override documented (docs/workflows/voice.md:516) but unwired; the
  ONLY production ResolveAudioRetention call hardcodes leg=LegPhone +
  agentFrontmatter="" (voice_keys.go:529-530); LegLocal branch
  unreachable; omni/link legs don't exist in dial.go. Fix: pass the real
  leg + definition field, or drop the frontmatter claim.
- L23 LOW OmniProfile.Provider/.Model read GLOBAL only while the sibling
  OmniModelRef path is row-first, and have no readers (omni_resolve.go
  91-102) — future consumer silently gets wrong precedence. Fix: resolve
  through row chain or delete fields. router_timeout tri-state: row 0 and
  negative both mean 400 despite the "explicit 0 is a real value"
  comment (omni_resolve.go:61-63 vs talkloop.go:1012-1014) — document/
  pin.

### F5 said consumer + surfaces (internal/daemon/voice_wiring.go, internal/voice/talkloop.go, internal/tui/, ui/flutter_ui/, cmd/meept/voice.go)
- H24 HIGH C-O9 native rows missing: child emits EventSaid
  (keys.go:468-481, omni_leg.go:967-981; comment: "RecordSpoken consumer
  is 04-branch work" — never landed); routeFrame (voice_wiring.go:1397-
  1472) has no said case; talkloop drops it; TranscriptSourceOmniNative
  (turntranscript.go:45) never written; cmd/meept/voice.go:3261 renders a
  value no code produces. Native turns leave ZERO assistant rows. Fix:
  EventSaid case -> ring row + RecordSpoken(ccid) + assistant transcript
  row (Final=true, native verdict) + AudioActive nudge feed.
- M25 MED degrade invisibility: terminal EventClosed mid-call leaves the
  pipeline omni-selected with a dead session (no re-arm, no frame to
  daemon; omni_leg.go:247-249) and the operator learns only from
  child.log. No omni TUI/Dart parity pin exists (haru has
  haru_status_test.go 148-169; flutter grep omni = 0). Fix: additive
  child->daemon frame (e.g. omni_leg_closed) -> ring + CLI/TUI/Dart
  render + parity test extension (coordinate child-side emit with F1).

### F6 test wave (internal/voice tests, internal/voiceframe, internal/config tests, e2e/suites/voice-omni)
- H26 HIGH dead gate layer: //go:build omni_director_pending on
  talkloop_omni_gate_test.go, config/voice_omni_gate_test.go,
  voiceframe/inject_gate_test.go; NO make/CI target passes it; manually
  lifted, TestOmniTranscripts (:304) and
  TestOmniStaleInjectBargeinMidRun (:610-612) are RED (drift since
  624d9d372). f7db594d0's own message acknowledges it. Fix: lift tags,
  repair drift, keep untagged; add pins for stale-inject DIRECTOR-midrun
  (contract demanded it; e2e S4 covers only ev-lane clear).
- M27 MED coverage holes (lane 5 grid): every verbatim degrade arm
  (Duck error, ErrUnsupported, no TTS factory, barge-in mid-splice),
  connect-fail->fallback (fake never refuses/401s), teardown paths
  (omniTeardown never driven; 16 U1000-pinned dead e2e helpers with
  never-written phone-leg/hangup drivers), turn_end-empty + unknown-mode
  branches, classifier-ERROR fail-open + native-x-verbatim rows,
  employee_leg-row verbatim through the real keys wire.
- L28 LOW vacuity: omniAwaitTranscriptRow source=="" is a WILDCARD (6
  call sites think they pin ""), duck gate passes on duckState present
  regardless of mute value; S6 diff = role+source strings only; fake
  accepts any path (omniFakeLiveBidiPath pinned by nobody).

### F7 docs/hygiene (internal/voice/AGENTS.md, docs/agents/voice-invariants.md, docs/workflows/voice-sidecar.md, voice.md, internal/voice/omni/doc.go, plan tree)
- M29 MED contract home gaps: internal/voice/AGENTS.md has NO omni
  section (3 incidental mentions in the HARU section; the C1 frame
  vocabulary line omits said/tool_call/inject/tool_response);
  docs/agents/voice-invariants.md zero omni; voice-sidecar.md leg matrix
  (1096-1115) has no omni row; agents-check doesn't enforce any of it.
- L30 LOW stale RED prose: omni/doc.go:18-20 + both gate-test headers
  still describe the pre-landing RED state and a nonexistent
  omni_gate_pending tag.
- L31 LOW all six plan-branch orchestrator.md tables still all-PENDING
  while master.md records COMPLETE (28/28 marker symbols verified at
  HEAD) — sync or stamp superseded.

## Turn-vs-hybrid asymmetries (headline)
- Turn path resample + resample pin: landed (f25a46ed6) mid-audit.
- Hybrid-only traps: qwen silent-call (M2), splice echo-blind (M3).
- Turn-only traps: hosted playback mirror (M4), said/native rows (H24),
  tool cancel (L17).
- Symmetric fatal: fallback latch (H1) + vendor mismatch (H19) compound:
  a misnamed row silently yields a deaf+mute directed call.

## Owner calls surfaced, not acted on
- O-A: M16 Interrupt frame — doc-faithful (turnComplete:false) vs live-
  observed (true). Fixer pins the doc shape unless it can show live
  evidence; flag in report.
- O-B: M20/M21 — wire-vs-delete decisions resolved toward WIRE for
  system_instruction (persona value) and wire-or-DELETE for
  ResolveOmniMode (owner: fixer wires sendInject if <40 lines, else
  deletes seam + doc claim).
- O-C: full tool-declaration feature (H13) may exceed a fix wave —
  authorized to land the SessionConfig carrier + mapping for the
  employee's already-allowed tools only.
